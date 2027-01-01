package gopus_test

import (
	"cmp"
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

// firstCallPackets returns packets of one mode. Each elementary stream of layout
// carries the same packet.
func firstCallPackets(t *testing.T, mode gopus.Mode, layout seqLayout, rate int) []firstCallStep {
	t.Helper()
	var steps []firstCallStep
	add := func(label string, packet []byte) {
		info, err := gopus.ParsePacket(packet)
		if err != nil {
			t.Fatal(err)
		}
		if info.TOC.Mode != mode {
			t.Fatalf("%s: mode %v, want %v", label, info.TOC.Mode, mode)
		}
		var joined []byte
		for range layout.streams - 1 {
			joined = seqSelfDelimit(t, joined, packet)
		}
		joined = append(joined, packet...)
		size := info.TOC.FrameSize * info.FrameCount * rate / 48000
		steps = append(steps, firstCallStep{seqStep{frameSize: size, packet: joined}, label})
	}
	switch mode {
	case gopus.ModeSILK:
		addSpeechPackets(t, gopus.EncoderModeSILK, []int{10, 20, 40, 60}, add,
			gopus.BandwidthNarrowband, gopus.BandwidthMediumband, gopus.BandwidthWideband)
	case gopus.ModeHybrid:
		addSpeechPackets(t, gopus.EncoderModeHybrid, []int{10, 20}, add,
			gopus.BandwidthSuperwideband, gopus.BandwidthFullband)
	default:
		addCELTPackets(t, rate, add)
		if !layout.plain { // They exceed the default MaxPacketBytes.
			add("6 largest frames", largestCELTPacket(6))
		}
	}
	return steps
}

// largestCELTPacket returns a stereo packet of 20 ms fullband frames of the
// largest size.
func largestCELTPacket(frames int) []byte {
	packet := []byte{31<<3 | 1<<2 | 3, byte(frames)}
	for i := range frames * 1275 {
		packet = append(packet, byte(i*i>>3))
	}
	return packet
}

// addSpeechPackets adds SILK or Hybrid packets with LBRR data.
func addSpeechPackets(t *testing.T, mode gopus.EncoderMode, durations []int, add func(string, []byte), bandwidths ...gopus.Bandwidth) {
	t.Helper()
	for _, bandwidth := range bandwidths {
		for _, ms := range durations {
			for _, channels := range []int{2, 1} {
				packet := speechPacket(t, mode, channels, bandwidth, ms)
				add(fmt.Sprintf("%v, %d channels, %d ms", bandwidth, channels, ms), packet)
			}
		}
	}
}

// speechPacket codes one SILK or Hybrid packet that carries LBRR data.
func speechPacket(t *testing.T, mode gopus.EncoderMode, channels int, bandwidth gopus.Bandwidth, ms int) []byte {
	t.Helper()
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: 48000, Channels: channels, Application: gopus.ApplicationVoIP})
	if err != nil {
		t.Fatal(err)
	}
	frame := 48 * ms
	err = cmp.Or(enc.SetFrameSize(frame), enc.SetMode(mode), enc.SetBandwidth(bandwidth),
		enc.SetBitrate(32000*channels), enc.SetPacketLoss(30), enc.SetForceChannels(channels))
	if err != nil {
		t.Fatal(err)
	}
	enc.SetFEC(true)
	pcm := make([]float32, frame*channels)
	buf := make([]byte, 4000)
	for f := range 50 {
		voicedSignal(pcm, channels, f*frame)
		n, err := enc.Encode(pcm, buf)
		if err != nil {
			t.Fatal(err)
		}
		if packet := buf[:n]; f >= 2 && seqHasLBRR(packet) {
			toc := gopus.ParseTOC(packet[0])
			if toc.Bandwidth != bandwidth || toc.FrameSize != frame || toc.Stereo != (channels == 2) {
				t.Fatalf("coded %+v, want %v, %d ms, %d channels", toc, bandwidth, ms, channels)
			}
			return packet
		}
	}
	t.Fatalf("no %v %d ms packet has LBRR data", bandwidth, ms)
	return nil
}

// voicedSignal fills pcm with a pitched signal that differs between channels.
func voicedSignal(pcm []float32, channels, offset int) {
	for i := range pcm {
		n := offset + i/channels
		phase := n % (320 + 7*(i%channels)) // about 150 Hz at 48 kHz
		pcm[i] = 0.4*float32(phase)/320 - 0.2
		if n/9600%2 == 1 {
			pcm[i] /= 2
		}
	}
}

// addCELTPackets adds CELT-only packets of every CELT frame size and bandwidth,
// mono and stereo coded, plus multi-frame and empty-frame packets.
func addCELTPackets(t *testing.T, rate int, add func(string, []byte)) {
	t.Helper()
	bandwidths := []gopus.Bandwidth{
		gopus.BandwidthNarrowband, gopus.BandwidthWideband, gopus.BandwidthSuperwideband, gopus.BandwidthFullband,
	}
	encoderRate := max(48000, rate)
	extended := false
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
					info, err := gopus.ParsePacket(packet[:n])
					if err != nil {
						t.Fatal(err)
					}
					extended = extended || info.Padding > 0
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
	if plain {
		losses = append(losses, conceal(9600))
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
	// Every packet, its loss and its FEC copy are the first call of a decoder.
	for i, packet := range packets {
		next := packets[(i+1)%len(packets)]
		steps := []firstCallStep{packet, conceal(packet.frameSize * 48000 / rate), next}
		sequences = append(sequences, firstCallSequence{"first " + packet.label, steps})
		if plain {
			steps := []firstCallStep{fec(packet), packet, fec(next), next}
			sequences = append(sequences, firstCallSequence{"first FEC " + packet.label, steps})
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

// modeChangeSequence alternates between the packets of all modes, with a loss
// after some of them.
func modeChangeSequence(modes [][]firstCallStep, rate int) firstCallSequence {
	var steps []firstCallStep
	for i := range 48 {
		packets := modes[i%len(modes)]
		steps = append(steps, packets[i%len(packets)])
		if i%5 == 0 {
			steps = append(steps, firstCallStep{seqStep{frameSize: rate / 50}, "conceal 960 samples"})
		}
	}
	return firstCallSequence{"mode changes", steps}
}

// TestDecodeFirstCallsDoNotAllocate checks that construction sizes everything
// decoding needs: no packet, loss or FEC request allocates, not even the first
// call of a new decoder or the first one after a mode change.
func TestDecodeFirstCallsDoNotAllocate(t *testing.T) {
	rates := []int{8000, 12000, 16000, 24000, 48000}
	if extsupport.QEXT {
		rates = append(rates, 96000)
	}
	for _, layout := range []seqLayout{seqPlainMono, seqPlainStereo, seqMSMono, seqMSCoupled, seqMS51} {
		for _, rate := range rates {
			var modes [][]firstCallStep
			for i, mode := range []gopus.Mode{gopus.ModeSILK, gopus.ModeHybrid, gopus.ModeCELT} {
				packets := firstCallPackets(t, mode, layout, rate)
				modes = append(modes, packets)
				testFirstCalls(t, fmt.Sprintf("%s/%dHz/%s", layout.name, rate, [...]string{"SILK", "Hybrid", "CELT"}[i]), layout, rate,
					firstCallSequences(packets, layout.plain, rate))
			}
			testFirstCalls(t, fmt.Sprintf("%s/%dHz/mode changes", layout.name, rate), layout, rate,
				[]firstCallSequence{modeChangeSequence(modes, rate)})
		}
	}
}

// testFirstCalls runs every sequence on new decoders in each output format.
func testFirstCalls(t *testing.T, name string, layout seqLayout, rate int, sequences []firstCallSequence) {
	for format := range seqFormats {
		t.Run(fmt.Sprintf("%s/format%d", name, format), func(t *testing.T) {
			for _, sequence := range sequences {
				// The counter is process-wide, so the runtime's own goroutines
				// can add to it. Decoding is deterministic: a buffer a call grows
				// shows up on every fresh decoder.
				var got string
				for range 3 {
					if got = firstDecodeAllocation(t, layout, rate, format, sequence.steps); got == "" {
						break
					}
				}
				if got != "" {
					t.Errorf("%s: %s", sequence.name, got)
				}
			}
		})
	}
}

// newFirstCallProgram returns the program that runs steps on one decoder.
func newFirstCallProgram(layout seqLayout, rate int, format seqFormat, steps []firstCallStep) seqProgram {
	program := seqProgram{name: "first calls", layout: layout, rate: rate}
	if layout.plain {
		// A request of exactly MaxPacketSamples conceals the last packet
		// duration, so a larger limit lets 120 ms requests mean 120 ms. It also
		// admits the 200 ms request of the loss runs.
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
	coded, audible := false, false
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
		coded = coded || step.op == seqDecode && len(step.packet) > 4*layout.streams // not just empty frames
		for j := range n * layout.channels {
			audible = audible || step.op == seqDecode && out.bits(step, j) != 0
		}
	}
	if coded && !audible {
		t.Fatal("the decoder produced only silence")
	}
	return ""
}
