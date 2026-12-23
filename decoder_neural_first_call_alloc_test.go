//go:build (gopus_dred || gopus_osce) && !gopus_fixed_point

package gopus

import (
	"fmt"
	"runtime"
	"testing"

	"github.com/thesyncim/gopus/internal/libopustest"
)

// neuralStep is one call on a decoder with loaded models. A nil packet conceals.
type neuralStep struct {
	label  string
	packet []byte
	fec    bool
	dred   *DRED
	reset  bool
	size   int // samples at 48 kHz
}

// TestNeuralDecodeFirstCallsDoNotAllocate checks that loading models reserves
// everything the neural paths need: no packet, loss, FEC or DRED request
// allocates, not even the first one of a decoder or the first one after Reset.
func TestNeuralDecodeFirstCallsDoNotAllocate(t *testing.T) {
	libopustest.RequireOracle(t)
	model := dredHistoryDecoderModelBlob(t)
	_, dred, _, _, _ := prepareExplicitDREDDecodeParityState(t)

	packets := map[string][]byte{
		"SILK":   makeValidMonoSILKPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthWideband),
		"Hybrid": makeValidMonoHybridPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthFullband),
		"CELT":   makeValidMonoCELTPacketForFrameSizeForDREDTest(t, 960),
	}
	stereo := map[string][]byte{
		"Hybrid": makeValidStereoHybridPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthFullband),
		"CELT":   makeValidStereoCELTPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthFullband),
	}
	loss := func(size int) neuralStep { return neuralStep{label: "loss", size: size} }
	explicit := neuralStep{label: "DRED", dred: dred, size: 960}
	reset := neuralStep{label: "reset", reset: true}
	sequences := map[string][]neuralStep{
		"loss first": {loss(960), loss(480), loss(120), loss(1920)},
		"DRED first": {explicit, loss(960), explicit},
	}
	addPacket := func(name string, packet []byte) {
		p := neuralStep{label: name, packet: packet, size: 960}
		fec := neuralStep{label: name + " FEC", packet: packet, fec: true, size: 960}
		sequences[name] = []neuralStep{p, loss(960), loss(960), loss(480), loss(240), loss(120), p, loss(960), reset, loss(960), p, loss(960)}
		sequences[name+" then DRED"] = []neuralStep{p, explicit, explicit, p, reset, p, explicit}
		sequences[name+" FEC"] = []neuralStep{fec, p, fec, p, loss(960), fec, p}
	}
	for name, packet := range packets {
		addPacket(name, packet)
		for other, next := range packets {
			if other != name {
				first := neuralStep{label: name, packet: packet, size: 960}
				second := neuralStep{label: other, packet: next, size: 960}
				sequences[name+" to "+other] = []neuralStep{first, second, loss(960), first, loss(960), second}
			}
		}
	}
	for name, packet := range stereo {
		addPacket(name+" stereo", packet)
	}

	for _, rate := range []int{8000, 12000, 16000, 24000, 48000} {
		for _, channels := range []int{1, 2} {
			for _, format := range []string{"float32", "int16", "int24"} {
				t.Run(fmt.Sprintf("%dHz/%dch/%s", rate, channels, format), func(t *testing.T) {
					for name, steps := range sequences {
						// Other goroutines can add to the process-wide counter,
						// but a buffer that a call grows shows up every time.
						var got string
						for range 3 {
							if got = firstNeuralAllocation(t, model, rate, channels, format, steps); got == "" {
								break
							}
						}
						if got != "" {
							t.Errorf("%s: %s", name, got)
						}
					}
				})
			}
		}
	}
}

// TestNeuralMultistreamFirstCallsDoNotAllocate checks the same for the streams of
// a multistream decoder.
func TestNeuralMultistreamFirstCallsDoNotAllocate(t *testing.T) {
	libopustest.RequireOracle(t)
	model := dredHistoryDecoderModelBlob(t)
	packet := makeValidStereoHybridPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthFullband)
	for _, channels := range []int{2, 6} {
		run := func() string {
			dec := mustNewDefaultMultistreamDecoder(t, 48000, channels)
			if err := dec.SetComplexity(10); err != nil {
				t.Fatal(err)
			}
			if err := dec.SetDNNBlob(model); err != nil {
				t.Fatal(err)
			}
			pcm := make([]float32, 960*channels)
			packets := [][]byte{nil, nil, nil}
			if channels == 2 {
				packets = [][]byte{nil, packet, nil, packet, packet, nil}
			}
			defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
			for i, data := range append(packets, packets...) {
				if i == len(packets) {
					dec.Reset()
				}
				var before, after runtime.MemStats
				runtime.ReadMemStats(&before)
				n, err := dec.Decode(data, pcm)
				runtime.ReadMemStats(&after)
				if err != nil || n != 960 {
					t.Fatalf("%d channels, call %d: %d samples, error %v", channels, i, n, err)
				}
				if allocs := after.Mallocs - before.Mallocs; allocs != 0 {
					return fmt.Sprintf("%d channels, call %d: %d allocations", channels, i, allocs)
				}
			}
			return ""
		}
		var got string
		for range 3 {
			if got = run(); got == "" {
				break
			}
		}
		if got != "" {
			t.Error(got)
		}
	}
}

// firstNeuralAllocation runs steps on a new decoder and describes the first one
// that allocates, or returns "".
func firstNeuralAllocation(t *testing.T, model []byte, rate, channels int, format string, steps []neuralStep) string {
	t.Helper()
	dec, err := NewDecoder(DefaultDecoderConfig(rate, channels))
	if err != nil {
		t.Fatal(err)
	}
	if err := dec.SetComplexity(10); err != nil {
		t.Fatal(err)
	}
	if err := dec.SetDNNBlob(model); err != nil {
		t.Fatal(err)
	}
	if bwe, ok := any(dec).(interface{ SetOSCEBWE(bool) error }); ok {
		if err := bwe.SetOSCEBWE(true); err != nil {
			t.Fatal(err)
		}
	}
	samples := channels * dec.dec.MaxPacketSamples()
	pcm, pcm16, pcm24 := make([]float32, samples), make([]int16, samples), make([]int32, samples)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	for i, step := range steps {
		size := step.size * rate / 48000
		want := size
		var n int
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		switch {
		case step.reset:
			dec.Reset()
		case step.dred != nil && format == "int24":
			n, err = dec.DecodeDREDInt24(step.dred, size, pcm24, size)
		case step.dred != nil:
			n, err = dec.DecodeDRED(step.dred, size, pcm, size)
		case step.fec:
			n, err = dec.DecodeWithFEC(step.packet, pcm[:size*channels], true)
		case format == "int16":
			n, err = dec.DecodeInt16(step.packet, pcm16[:size*channels])
		case format == "int24":
			n, err = dec.DecodeInt24(step.packet, pcm24[:size*channels])
		default:
			n, err = dec.Decode(step.packet, pcm[:size*channels])
		}
		runtime.ReadMemStats(&after)
		if err != nil || n != want {
			t.Fatalf("call %d (%s): %d samples, want %d, error %v", i, step.label, n, want, err)
		}
		if allocs := after.Mallocs - before.Mallocs; allocs != 0 {
			return fmt.Sprintf("call %d (%s): %d allocations, %d bytes", i, step.label, allocs, after.TotalAlloc-before.TotalAlloc)
		}
	}
	return ""
}
