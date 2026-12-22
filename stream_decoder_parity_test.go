package gopus_test

import (
	"encoding/hex"
	"fmt"
	"math"
	"sort"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/internal/libopustest"
)

var streamDecoderSequenceHelper libopustest.HelperCache

func streamDecoderSequenceHelperPath() (string, error) {
	return streamDecoderSequenceHelper.Path(func() (string, error) {
		return libopustest.BuildPublicAPIHelper(libopustest.CHelperConfig{
			Label:      "stream decoder sequence",
			OutputBase: "gopus_stream_decoder_sequence",
			SourceFile: "libopus_stream_decoder_sequence.c",
			CFlags:     []string{"-DHAVE_CONFIG_H", "-O2"},
			DeadStrip:  true,
		})
	})
}

// seqReference is what libopus reports after one step.
type seqReference struct {
	code       int32
	finalRange uint32
	duration   int32
	bandwidth  int32
	pitch      int32
	pcm        []byte
}

func (r *seqReference) bits(format seqFormat, i int) uint32 {
	if format == seqInt16 {
		return uint32(r.pcm[2*i]) | uint32(r.pcm[2*i+1])<<8
	}
	return uint32(r.pcm[4*i]) | uint32(r.pcm[4*i+1])<<8 | uint32(r.pcm[4*i+2])<<16 | uint32(r.pcm[4*i+3])<<24
}

// goBandwidth maps OPUS_GET_BANDWIDTH to gopus.Bandwidth. Both APIs report zero
// before the first packet.
func (r *seqReference) goBandwidth() gopus.Bandwidth {
	if r.bandwidth == 0 {
		return 0
	}
	return gopus.Bandwidth(r.bandwidth - libopustest.OpusBandwidthNarrowband)
}

// calls is the number of libopus calls the program makes.
func (p *seqProgram) calls() int {
	n := len(p.steps)
	for i := range p.steps {
		if p.steps[i].reset {
			n++
		}
	}
	return n
}

func probeStreamDecoderSequences(helper string, programs []seqProgram) ([][]seqReference, error) {
	total := 0
	for i := range programs {
		total += programs[i].calls()
	}
	payload := libopustest.NewOraclePayloadVersion("GSQI", 1, uint32(len(programs)), uint32(total))
	for i := range programs {
		p := &programs[i]
		multistream := uint32(1)
		if p.layout.plain {
			multistream = 0
		}
		payload.U32s(multistream, uint32(p.rate), uint32(p.layout.channels), uint32(p.layout.streams), uint32(p.layout.coupled))
		payload.I32(int32(p.gain))
		payload.U32(uint32(p.calls()))
		payload.Raw(p.layout.mapping)
		for j := range p.steps {
			s := &p.steps[j]
			if s.reset {
				payload.U32s(uint32(seqReset), 0, 0, 0)
			}
			payload.U32s(uint32(s.op), uint32(s.format), uint32(s.frameSize), uint32(len(s.packet)))
			payload.Raw(s.packet)
		}
	}
	reader, err := libopustest.RunOracleVersion(helper, payload.Bytes(), "stream decoder sequence", "GSQO", 1)
	if err != nil {
		return nil, err
	}
	reader.Count(total)
	out := make([][]seqReference, len(programs))
	for i := range programs {
		out[i] = make([]seqReference, len(programs[i].steps))
		for j := range out[i] {
			r := &out[i][j]
			if programs[i].steps[j].reset {
				for range 5 {
					reader.U32()
				}
				reader.Bytes(int(reader.U32()))
			}
			r.code, r.finalRange, r.duration = reader.I32(), reader.U32(), reader.I32()
			r.bandwidth, r.pitch = reader.I32(), reader.I32()
			r.pcm = reader.Bytes(int(reader.U32()))
		}
	}
	return out, reader.ExpectConsumed()
}

// compareStreamDecoderStep describes every difference between gopus and libopus
// after one step. PCM must match bit for bit, as in the other stateful decoder
// comparisons against the reference build paired with this one. signal reports a
// difference in the result, the final range or the PCM, which later steps inherit.
func compareStreamDecoderStep(p *seqProgram, s *seqStep, dec seqDecoder, out *seqOutput, n int, err error, want *seqReference) (diffs []string, signal bool) {
	check := func(name string, got, want any) {
		if got != want {
			diffs = append(diffs, fmt.Sprintf("%s=%v, libopus %v", name, got, want))
		}
	}
	check("failed", err != nil, want.code < 0)
	check("FinalRange", fmt.Sprintf("%08x", dec.FinalRange()), fmt.Sprintf("%08x", want.finalRange))
	check("LastPacketDuration", dec.LastPacketDuration(), int(want.duration))
	check("Bandwidth", dec.Bandwidth(), want.goBandwidth())
	if plain, ok := dec.(*gopus.Decoder); ok {
		check("Pitch", plain.Pitch(), int(want.pitch))
	}
	signal = (err != nil) != (want.code < 0) || dec.FinalRange() != want.finalRange
	if err != nil || want.code < 0 {
		return diffs, signal
	}
	check("samples", n, int(want.code))
	if n != int(want.code) {
		return diffs, true
	}
	differing, first, worst := 0, -1, 0.0
	for i := range n * p.layout.channels {
		got, ref := out.bits(s, i), want.bits(s.format, i)
		if got == ref {
			continue
		}
		if differing == 0 {
			first = i
		}
		differing++
		delta := 0.0
		switch s.format {
		case seqFloat32:
			delta = float64(math.Float32frombits(got)) - float64(math.Float32frombits(ref))
		case seqInt16:
			delta = float64(int16(got)) - float64(int16(ref))
		default:
			delta = float64(int32(got)) - float64(int32(ref))
		}
		if math.IsNaN(delta) || math.Abs(delta) > worst {
			worst = math.Abs(delta)
		}
	}
	if differing > 0 {
		diffs = append(diffs, fmt.Sprintf("PCM differs in %d of %d samples, first at %d, worst %g", differing, n*p.layout.channels, first, worst))
		signal = true
	}
	return diffs, signal
}

// seqBatch is a run of consecutive seeds for one layout.
type seqBatch struct {
	layout   seqLayout
	programs int
}

const seqProgramsPerSubtest = 5

// runStreamDecoderParity compares every program against libopus, then checks
// that the generated programs cover the categories in want.
func runStreamDecoderParity(t *testing.T, profile seqProfile, seedBase int64, batches []seqBatch, steps int, want map[string]int) {
	libopustest.RequireOracle(t)
	helper, err := streamDecoderSequenceHelperPath()
	if err != nil {
		libopustest.HelperUnavailable(t, "stream decoder sequence", err)
	}
	var coverage seqCoverage
	var ran atomic.Int64
	subtests := int64(0)
	t.Cleanup(func() {
		if t.Skipped() || ran.Load() != subtests {
			return // A -run filter selected part of the matrix.
		}
		keys := make([]string, 0, len(coverage.counts))
		for k := range coverage.counts {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		var table strings.Builder
		for _, k := range keys {
			fmt.Fprintf(&table, "\n%6d %s", coverage.counts[k], k)
		}
		t.Logf("coverage:%s", table.String())
		for k, minimum := range want {
			if coverage.counts[k] < minimum {
				t.Errorf("programs cover %q %d times, want at least %d", k, coverage.counts[k], minimum)
			}
		}
	})
	for index, batch := range batches {
		for first := 0; first < batch.programs; first += seqProgramsPerSubtest {
			subtests++
			seed := seedBase + int64(index)*1000 + int64(first)
			count := min(seqProgramsPerSubtest, batch.programs-first)
			t.Run(fmt.Sprintf("%s/seeds=%d-%d", batch.layout.name, seed, seed+int64(count)-1), func(t *testing.T) {
				t.Parallel()
				programs := make([]seqProgram, count)
				for i := range programs {
					var counts map[string]int
					programs[i], counts = newSeqProgram(t, batch.layout, profile, seed+int64(i), steps)
					coverage.add(counts)
				}
				references, err := probeStreamDecoderSequences(helper, programs)
				if err != nil {
					t.Fatal(err)
				}
				for i := range programs {
					compareStreamDecoderProgram(t, &programs[i], references[i])
				}
				ran.Add(1)
			})
		}
	}
}

func (s *seqStep) describe() string {
	toc := "-"
	if len(s.packet) > 0 {
		parsed := gopus.ParseTOC(s.packet[0])
		toc = fmt.Sprintf("%s/%s/stereo=%t/code%d", seqModeNames[parsed.Mode], seqBandwidthNames[parsed.Bandwidth], parsed.Stereo, s.packet[0]&3)
	}
	return fmt.Sprintf("%s reset=%t frame=%d len=%d %s", s.kind, s.reset, s.frameSize, len(s.packet), toc)
}

// compareStreamDecoderProgram fails on the first step with a signal difference
// and on every step whose getters alone differ, reporting the first in full.
func compareStreamDecoderProgram(t *testing.T, p *seqProgram, want []seqReference) {
	t.Helper()
	dec, out := p.newDecoder(t), p.newOutput()
	getters := 0
	for i := range p.steps {
		s := &p.steps[i]
		if rejected := want[i].code < 0; rejected != (s.kind == "rejected") {
			t.Fatalf("%s step %d %s: libopus returns %d", p.name, i, s.kind, want[i].code)
		}
		n, err := s.run(dec, p.layout.channels, out)
		diffs, signal := compareStreamDecoderStep(p, s, dec, out, n, err, &want[i])
		if len(diffs) == 0 {
			continue
		}
		if !signal {
			getters++
		}
		if signal || getters == 1 {
			var history strings.Builder
			for j := max(0, i-5); j <= i; j++ {
				fmt.Fprintf(&history, "\n    %d: %s", j, p.steps[j].describe())
			}
			t.Errorf("%s rate=%d gain=%d step %d (%s, format %d, err %v): %s%s",
				p.name, p.rate, p.gain, i, s.kind, s.format, err, strings.Join(diffs, "; "), history.String())
		}
		if signal {
			break
		}
	}
	if getters > 1 {
		t.Errorf("%s: getters alone differ after %d steps", p.name, getters)
	}
}

var seqMultistreamBatches = []seqBatch{{seqMSMono, 60}, {seqMSCoupled, 60}, {seqMS51, 30}, {seqMSRouted, 20}}

// TestMultistreamDecoderSequencesMatchLibopus replays random packet, DTX, loss,
// error and reset sequences through MultistreamDecoder and OpusMSDecoder.
func TestMultistreamDecoderSequencesMatchLibopus(t *testing.T) {
	runStreamDecoderParity(t, seqProfile{}, 10000, seqMultistreamBatches, 50, seqRequiredCoverage())
}

// TestMultistreamDecoderUnevenConcealmentMatchesLibopus adds concealment sizes
// that opus_decode_frame rounds down to a frame duration and repeats.
func TestMultistreamDecoderUnevenConcealmentMatchesLibopus(t *testing.T) {
	runStreamDecoderParity(t, seqProfile{uneven: true}, 30000, []seqBatch{{seqMSMono, 20}, {seqMSCoupled, 20}, {seqMS51, 10}}, 50,
		map[string]int{"conceal 7.5ms": 10, "conceal 12.5ms": 10, "conceal 22.5ms": 10})
}

// TestMultistreamDecoderIdleSequencesMatchLibopus covers calls made while the
// decoder holds no packet.
func TestMultistreamDecoderIdleSequencesMatchLibopus(t *testing.T) {
	runStreamDecoderParity(t, seqProfile{idle: true}, 40000, []seqBatch{{seqMSMono, 20}, {seqMSCoupled, 20}, {seqMS51, 10}}, 50,
		map[string]int{"call without a packet": 50, "reset": 10})
}

// TestDecoderSequencesMatchLibopus replays the same kinds of sequence through
// Decoder and OpusDecoder.
func TestDecoderSequencesMatchLibopus(t *testing.T) {
	want := seqRequiredCoverage()
	for _, k := range []string{"conceal 7.5ms", "conceal 12.5ms", "conceal 22.5ms"} {
		want[k] = 10
	}
	runStreamDecoderParity(t, seqProfile{uneven: true}, 20000, []seqBatch{{seqPlainMono, 60}, {seqPlainStereo, 60}}, 50, want)
}

// TestDecoderIdleSequencesMatchLibopus covers calls made while the decoder holds
// no packet.
func TestDecoderIdleSequencesMatchLibopus(t *testing.T) {
	runStreamDecoderParity(t, seqProfile{uneven: true, idle: true}, 50000, []seqBatch{{seqPlainMono, 25}, {seqPlainStereo, 25}}, 50,
		map[string]int{"call without a packet": 50, "reset": 10})
}

// TestDecoderFECSequencesMatchLibopus adds in-band FEC recovery, including on a
// decoder that holds no packet.
func TestDecoderFECSequencesMatchLibopus(t *testing.T) {
	want := make(map[string]int)
	for _, k := range []string{
		"FEC", "FEC SILK", "FEC Hybrid", "FEC CELT", "FEC with LBRR", "FEC multi-frame",
		"FEC request below frame", "FEC request equals frame", "FEC request above frame",
	} {
		want[k] = 10
	}
	runStreamDecoderParity(t, seqProfile{fec: true, uneven: true, idle: true}, 60000, []seqBatch{{seqPlainMono, 60}, {seqPlainStereo, 60}}, 60, want)
}

func seqRequiredCoverage() map[string]int {
	want := make(map[string]int)
	for _, k := range []string{
		"packet SILK", "packet Hybrid", "packet CELT", "DTX packet",
		"mode SILK to Hybrid", "mode SILK to CELT", "mode Hybrid to SILK", "mode Hybrid to CELT", "mode CELT to SILK", "mode CELT to Hybrid",
		"bandwidth change", "coded stereo false to true", "coded stereo true to false",
		"duration 2.5ms", "duration 5ms", "duration 10ms", "duration 20ms", "duration 40ms", "duration 60ms", "duration 80ms", "duration 100ms", "duration 120ms",
		"conceal", "conceal 2.5ms", "conceal 120ms", "conceal over 20ms", "loss run over 100ms",
		"rate 8000", "rate 12000", "rate 16000", "rate 24000", "rate 48000",
		"float32 step", "int16 step", "int24 step", "gain", "rejected", "reset",
	} {
		want[k] = 10
	}
	return want
}

// TestDecoderPinnedSequencesMatchLibopus holds minimal sequences for situations
// that random programs reach rarely.
func TestDecoderPinnedSequencesMatchLibopus(t *testing.T) {
	libopustest.RequireOracle(t)
	helper, err := streamDecoderSequenceHelperPath()
	if err != nil {
		libopustest.HelperUnavailable(t, "stream decoder sequence", err)
	}
	type call struct {
		op     seqOp
		format seqFormat
		ms     float64
		packet string
	}
	for _, tc := range []struct {
		name   string
		layout seqLayout
		rate   int
		calls  []call
	}{
		{"collapsed Hybrid bands after near silence", seqMSCoupled, 48000, []call{
			{seqDecode, seqFloat32, 20, "780be4c136ecc58d8c56d3f93b4f1f64820bad7280"},
			{seqDecode, seqFloat32, 20, "78850716f937f396b102e93eb84b198258e9d6fbf2e25847cc7b7c6db0a27b5febc02f3d6b9aeb56039e"},
		}},
		{"CELT loss after mono, stereo DTX and mono", seqMSCoupled, 12000, []call{
			{seqDecode, seqFloat32, 20, "98fffe"},
			{seqDecode, seqFloat32, 20, "9c"},
			{seqDecode, seqFloat32, 20, "9c"},
			{seqDecode, seqFloat32, 20, "9c"},
			{seqDecode, seqFloat32, 20, "9c"},
			{seqDecode, seqFloat32, 20, "9c"},
			{seqDecode, seqFloat32, 20, "9c"},
			{seqDecode, seqFloat32, 2.5, "a0707701017ea72b77716ca0"},
			{seqDecode, seqInt16, 60, ""},
		}},
		{"SILK after Hybrid across 60 ms frames", seqMSCoupled, 48000, []call{
			{seqDecode, seqFloat32, 20, "7ca96a38afcdbe04be8a49cd629ab6fb1c8437d38d40fd995055d8ab449a557a1ed5f1f8b0be7f8151fdf418be00fc78c35d51d1e5acbdd6396f4e7bff9d488c386b24fb07f9dcd2065ed73e081d42ed9c0fa3f821a7e1364618653d3cc90f4d9ccef961741115e35612ab219ccb3edf84da0f00fb84977459b9dd4297eda11a97139c1d9e03b945466da453"},
			{seqDecode, seqFloat32, 120, "1e4fee9939d1d99f68dc69683a378089eec1857461bc213e9a6378ce320cb5ecd96d7c20f33afb0850fe143bbd5b84e113d30042aec623a415aa74eb618d3b973f768189bc714f367b8279962cb66d9010ee99a1f24fb0c2394f090a787b861c122a2500000b8e0f5c19b05e1700a8010d22e55179edc5f7edd855ff642e59e5fd6e1dcb9d70c2e31b0bd88faaf0082bcece054047f998bc8a48a7a97ebc6a6b62d1ea38b0a4cbde9d1aa8"},
		}},
		{"FEC of an empty frame before the first packet", seqPlainStereo, 48000, []call{
			{seqFEC, seqFloat32, 60, "5c"},
			{seqDecode, seqInt24, 60, "5c"},
		}},
		{"FEC after CELT and SILK DTX", seqPlainMono, 48000, []call{
			{seqDecode, seqFloat32, 5, "ac68eb4a010faf8088507813f45630f57ab3891163ab4631d7f1c9f2"},
			{seqDecode, seqFloat32, 120, "3703"},
			{seqFEC, seqFloat32, 10, "44a3a3663921f26261a22404854bcac7c68b3f5245ca77b6bbf1b1d4996c3a730286dde553fc9514eeda5bb9d04283d392c3d375595daef11d5eeb6dab7f64c82a80b3f74e16da7e1fbc122655c21c9a86d07cd8c83f29ac443c20a53bd9dbda1bdc7faf307880f859c3b12c01cf1a6a115d532dea4e9c8cc9c20f956793ed50f49dd94403c9b5eb8c126c8a7c0000771474524cfc37b91cfc41bded4b34bf5cd056df12e2cb32c07a4ba0bac3bd595e58d2471ee45160e0"},
		}},
		{"FEC longer than the packet frame", seqPlainMono, 24000, []call{
			{seqDecode, seqFloat32, 40, "3418000325ed412188e3d7d23971472e282285c700f22032f3ab0ebeedc9d6d2ff8762aa512cb0c32aa7e6690d4e0b352b0d6ebc78c5b67af9f62b66d410b9765f0816c51dc96bc2cfb38b2f09f6fbad41b2c3db265cd1f35c9434880d3a87db0dc645df81beed8b68a06319fcc768d451b336334795f852a933d8133155f90095bfcff4c249dc70764067e8bfb42e2715693c8f42cb29c891865bbd876c9528bb40ae3d0c9d33802a14e0417248281284902ef9fc3eed"},
			{seqFEC, seqFloat32, 60, "54d8e5ae6a0008f926aa526035650a19b7034caf2e37cf552f97537f8dcf23b278ff2e5f675096cc1a1b6acdf4263028715f711c90d3c85f72e74595f8ee8308b63e5028cfcca6f13fee02c29757f73642fc0ba4532791fc16447bbc9065cb37959fc38e5e679d999422c8484538c3ccd776ca79a90d4b075bbd56ec5215c2ea5fd3626da293497d0b5fba66697dacc75b7f1ba4e84f24ae"},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := seqProgram{name: tc.name, layout: tc.layout, rate: tc.rate, maxPacketSamples: 2 * 5760}
			for _, c := range tc.calls {
				packet, err := hex.DecodeString(c.packet)
				if err != nil {
					t.Fatal(err)
				}
				kind := "decode"
				if len(packet) == 0 {
					kind = "conceal"
				} else if c.op == seqFEC {
					kind = "FEC"
				}
				p.steps = append(p.steps, seqStep{op: c.op, format: c.format, frameSize: int(c.ms * float64(tc.rate) / 1000), packet: packet, kind: kind})
			}
			references, err := probeStreamDecoderSequences(helper, []seqProgram{p})
			if err != nil {
				t.Fatal(err)
			}
			compareStreamDecoderProgram(t, &p, references[0])
		})
	}
}
