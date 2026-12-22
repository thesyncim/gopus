package gopus_test

import (
	"fmt"
	"testing"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/internal/extsupport"
)

// firstCallStep is one decoder call of the first-call allocation test.
type firstCallStep struct {
	seqStep
	label string
}

// firstCallPackets returns CELT-only packets of every CELT frame size and
// bandwidth, mono and stereo coded, plus multi-frame and empty-frame packets.
// Each elementary stream of layout carries the same packet.
func firstCallPackets(t *testing.T, layout seqLayout, rate int) []firstCallStep {
	t.Helper()
	bandwidths := []gopus.Bandwidth{
		gopus.BandwidthNarrowband, gopus.BandwidthWideband, gopus.BandwidthSuperwideband, gopus.BandwidthFullband,
	}
	encoderRate := max(48000, rate)
	extended := false
	var steps []firstCallStep
	add := func(label string, packet []byte) {
		info, err := gopus.ParsePacket(packet)
		if err != nil {
			t.Fatal(err)
		}
		if info.TOC.Mode != gopus.ModeCELT {
			t.Fatalf("%s: mode %v, want CELT", label, info.TOC.Mode)
		}
		extended = extended || info.Padding > 0
		var joined []byte
		for range layout.streams - 1 {
			joined = seqSelfDelimit(t, joined, packet)
		}
		joined = append(joined, packet...)
		size := info.TOC.FrameSize * info.FrameCount * rate / 48000
		steps = append(steps, firstCallStep{seqStep{frameSize: size, packet: joined}, label})
	}
	for _, channels := range []int{2, 1} {
		enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: encoderRate, Channels: channels, Application: gopus.ApplicationAudio})
		if err != nil {
			t.Fatal(err)
		}
		if err := enc.SetMode(gopus.EncoderModeCELT); err != nil {
			t.Fatal(err)
		}
		if err := enc.SetForceChannels(channels); err != nil {
			t.Fatal(err)
		}
		pos := 0
		packet := make([]byte, 4000)
		for _, bandwidth := range bandwidths {
			for _, bitrate := range []int{24000, 510000} {
				durations := []int{960, 120, 240, 480, 5760}
				if bitrate == 510000 {
					durations = durations[:4] // 120 ms exceed the default MaxPacketBytes.
				}
				for _, duration := range durations {
					if err := enc.SetBandwidth(bandwidth); err != nil {
						t.Fatal(err)
					}
					if err := enc.SetBitrate(bitrate); err != nil {
						t.Fatal(err)
					}
					if err := enc.SetFrameSize(duration * encoderRate / 48000); err != nil {
						t.Fatal(err)
					}
					if qext, ok := any(enc).(interface{ SetQEXT(bool) error }); ok {
						if err := qext.SetQEXT(bitrate == 510000); err != nil {
							t.Fatal(err)
						}
					}
					pcm := make([]float32, duration*encoderRate/48000*channels)
					for i := range pcm {
						at := (pos + i/channels*48000/encoderRate) % seqSignalSamples
						pcm[i] = seqSignal()[2*at+i%channels]
					}
					pos += duration
					n, err := enc.Encode(pcm, packet)
					if err != nil {
						t.Fatal(err)
					}
					label := fmt.Sprintf("bandwidth %v, %d channels, %d bit/s, %d samples", bandwidth, channels, bitrate, duration)
					add(label, append([]byte(nil), packet[:n]...))
				}
			}
		}
		stereoBit := byte(channels-1) << 2
		add("empty 20 ms frame", []byte{31<<3 | stereoBit})
		add("two empty 10 ms frames", []byte{30<<3 | stereoBit | 1})
	}
	if extsupport.QEXT && !extended {
		t.Fatal("no packet carries a QEXT payload")
	}
	return steps
}

// firstCallSequence is the life of one decoder.
type firstCallSequence struct {
	name  string
	steps []firstCallStep
}

// firstCallSequences orders the packets of firstCallPackets so that every kind
// of call is the first one of some decoder.
func firstCallSequences(packets []firstCallStep, plain bool, rate int) []firstCallSequence {
	conceal := func(at48k int) firstCallStep {
		return firstCallStep{seqStep{frameSize: at48k * rate / 48000}, fmt.Sprintf("conceal %d samples", at48k)}
	}
	fec := func(s firstCallStep) firstCallStep {
		s.op = seqFEC
		s.label = "FEC request, " + s.label
		return s
	}
	reset := firstCallStep{seqStep{op: seqReset}, "reset"}

	// Loss runs start with periodic PLC and turn to noise after 100 ms.
	var losses []firstCallStep
	for _, duration := range []int{960, 120, 240, 480, 960, 1920, 960, 960, 960, 960, 960, 5760} {
		losses = append(losses, conceal(duration))
	}
	sequences := []firstCallSequence{{"packets", packets}, {"loss", losses}}
	for i, start := range []int{0, 6, len(packets) - 7} {
		packet := packets[start]
		seq := append([]firstCallStep{packet}, losses...)
		// The packet after a loss overlaps with the concealed signal.
		seq = append(seq, packet, reset, conceal(960), packet, conceal(480), packets[start+1])
		sequences = append(sequences, firstCallSequence{fmt.Sprintf("packet %d then loss", i), seq})
		if plain {
			steps := []firstCallStep{fec(packet), packet, fec(packet), packet}
			sequences = append(sequences, firstCallSequence{fmt.Sprintf("FEC %d", i), steps})
		}
	}
	var mixed []firstCallStep
	for i, packet := range packets {
		mixed = append(mixed, packet)
		if i%3 == 0 {
			mixed = append(mixed, conceal([]int{120, 240, 480, 960}[i/3%4]))
		}
		if plain && i%4 == 0 && packet.frameSize <= 960*rate/48000 {
			mixed = append(mixed, fec(packet))
		}
	}
	return append(sequences, firstCallSequence{"packets with losses", mixed})
}

// TestDecodeCELTFirstCallsDoNotAllocate checks that construction sizes
// everything CELT decoding needs: no packet, loss or FEC request allocates, not
// even the first call of a new decoder.
func TestDecodeCELTFirstCallsDoNotAllocate(t *testing.T) {
	rates := []int{8000, 12000, 16000, 24000, 48000}
	if extsupport.QEXT {
		rates = append(rates, 96000)
	}
	for _, layout := range []seqLayout{seqPlainMono, seqPlainStereo, seqMSMono, seqMSCoupled, seqMS51} {
		for _, rate := range rates {
			sequences := firstCallSequences(firstCallPackets(t, layout, rate), layout.plain, rate)
			for _, sequence := range sequences {
				for format := range seqFormats {
					if !layout.plain && format != seqFloat32 {
						// Integer output of a multistream decoder goes through a
						// float32 buffer that grows with the request.
						continue
					}
					t.Run(fmt.Sprintf("%s/%dHz/%s/format%d", layout.name, rate, sequence.name, format), func(t *testing.T) {
						// The counter is process-wide, so the runtime's own
						// goroutines can add to it. Decoding is deterministic: a
						// buffer a call grows shows up on every fresh decoder.
						var got string
						for range 3 {
							if got = firstDecodeAllocation(t, layout, rate, format, sequence.steps); got == "" {
								return
							}
						}
						t.Error(got)
					})
				}
			}
		}
	}
}

// newFirstCallProgram returns the program that runs steps on one decoder.
func newFirstCallProgram(layout seqLayout, rate int, format seqFormat, steps []firstCallStep) seqProgram {
	program := seqProgram{name: "first calls", layout: layout, rate: rate}
	if layout.plain {
		// A request of exactly MaxPacketSamples conceals the last packet
		// duration, so a larger limit lets 120 ms requests mean 120 ms.
		program.maxPacketSamples = 2 * rate * 3 / 25
	}
	for i := range steps {
		step := steps[i].seqStep
		step.format = format
		program.steps = append(program.steps, step)
	}
	return program
}

// firstDecodeAllocation runs steps on a new decoder and describes the first one
// that allocates, or returns "".
func firstDecodeAllocation(t *testing.T, layout seqLayout, rate int, format seqFormat, steps []firstCallStep) string {
	t.Helper()
	program := newFirstCallProgram(layout, rate, format, steps)
	dec, out := program.newDecoder(t), program.newOutput()
	audible := false
	for i := range program.steps {
		step := &program.steps[i]
		var n int
		var err error
		allocs := mallocsDuring(func() { n, err = step.run(dec, layout.channels, out) })
		if err != nil {
			t.Fatalf("call %d (%s): %v", i, steps[i].label, err)
		}
		if step.op != seqReset && n != step.frameSize {
			t.Fatalf("call %d (%s): %d samples, want %d", i, steps[i].label, n, step.frameSize)
		}
		if allocs != 0 {
			return fmt.Sprintf("call %d (%s): %d allocations", i, steps[i].label, allocs)
		}
		for j := range n * layout.channels {
			audible = audible || step.op == seqDecode && out.bits(step, j) != 0
		}
	}
	if hasPacket := len(steps[0].packet) > 0; hasPacket && !audible {
		t.Fatal("the decoder produced only silence")
	}
	return ""
}
