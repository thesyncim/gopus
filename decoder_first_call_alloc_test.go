//go:build !gopus_fixed_point && !gopus_dred && !gopus_osce

package gopus_test

import (
	"cmp"
	"fmt"
	"testing"

	"github.com/thesyncim/gopus"
)

// firstCallDecoder is the decoder surface the first-call allocation test uses.
type firstCallDecoder interface {
	Decode([]byte, []float32) (int, error)
	DecodeInt16([]byte, []int16) (int, error)
}

// silkCall is one decoder call: a packet, its FEC copy, or a loss.
type silkCall struct {
	name      string
	packet    []byte
	fec       bool
	frameSize int // at 48 kHz
}

// silkPacket codes one SILK packet that carries LBRR data.
func silkPacket(tb testing.TB, channels, coded int, bandwidth gopus.Bandwidth, ms int) []byte {
	tb.Helper()
	enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: 48000, Channels: channels, Application: gopus.ApplicationVoIP})
	if err != nil {
		tb.Fatal(err)
	}
	frame := 48 * ms
	err = cmp.Or(enc.SetFrameSize(frame), enc.SetMode(gopus.EncoderModeSILK), enc.SetBandwidth(bandwidth),
		enc.SetBitrate(32000*channels), enc.SetPacketLoss(30), enc.SetForceChannels(coded))
	if err != nil {
		tb.Fatal(err)
	}
	enc.SetFEC(true)
	pcm := make([]float32, frame*channels)
	buf := make([]byte, 4000)
	var packet []byte
	for f := range 50 {
		voicedSignal(pcm, channels, f*frame)
		n, err := enc.Encode(pcm, buf)
		if err != nil {
			tb.Fatal(err)
		}
		packet = buf[:n:n]
		if f >= 2 && seqHasLBRR(packet) {
			break
		}
	}
	toc := gopus.ParseTOC(packet[0])
	if toc.Mode != gopus.ModeSILK || toc.Bandwidth != bandwidth || toc.FrameSize != frame {
		tb.Fatalf("coded %+v, want SILK %v %d ms", toc, bandwidth, ms)
	}
	if toc.Stereo != (coded == 2) {
		tb.Fatalf("coded stereo %t, want %d channels", toc.Stereo, coded)
	}
	if !seqHasLBRR(packet) {
		tb.Fatalf("%v %d ms packet has no LBRR data", bandwidth, ms)
	}
	return packet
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

// TestSILKDecodeFirstCallsDoNotAllocate checks that construction sizes
// everything SILK decoding needs: no packet, loss or FEC call allocates, not
// even the first of its kind or the first after a bandwidth change.
func TestSILKDecodeFirstCallsDoNotAllocate(t *testing.T) {
	bandwidths := []gopus.Bandwidth{gopus.BandwidthNarrowband, gopus.BandwidthMediumband, gopus.BandwidthWideband}
	// Four channels are a multistream decoder with one coupled and two mono
	// streams.
	for _, channels := range []int{1, 2, 4} {
		var calls []silkCall
		for _, bw := range bandwidths {
			for _, ms := range []int{10, 20, 40, 60} {
				for c := min(channels, 2); c >= 1; c-- {
					name := fmt.Sprintf("%v %d ms coded %d", bw, ms, c)
					packet := silkPacket(t, min(channels, 2), c, bw, ms)
					if channels == 4 {
						mono := silkPacket(t, 1, 1, bw, ms)
						packet = append(seqSelfDelimit(t, nil, packet), seqSelfDelimit(t, nil, mono)...)
						packet = append(packet, mono...)
					}
					calls = append(calls, silkCall{name, packet, false, 48 * ms}, silkCall{name + " loss", nil, false, 48 * ms})
					if channels <= 2 {
						calls = append(calls, silkCall{name + " FEC", packet, true, 48 * ms})
					}
				}
			}
		}
		calls = append(calls, silkCall{"2.5 ms loss", nil, false, 120})
		rates := []int{8000, 12000, 16000, 24000, 48000}
		if _, err := gopus.NewDecoder(gopus.DefaultDecoderConfig(96000, 1)); err == nil {
			rates = append(rates, 96000)
		}
		for _, rate := range rates {
			t.Run(fmt.Sprintf("ch%d_%dHz", channels, rate), func(t *testing.T) {
				// Every call is the first one of some decoder; the ones after
				// it cover the transitions.
				for first := range calls {
					last := len(calls)
					if first > 0 {
						last = min(first+6, last)
					}
					// The counter is process-wide, so the runtime's own
					// goroutines can add to it. Decoding is deterministic: a
					// buffer Decode grows shows up on every fresh decoder.
					var got string
					for range 3 {
						if got = firstDecodeAllocations(t, channels, rate, calls[first:last]); got == "" {
							break
						}
					}
					if got != "" {
						t.Fatal(got)
					}
				}
			})
		}
	}
}

// firstDecodeAllocations runs calls on a new decoder and describes the first
// call that allocates, or returns "".
func firstDecodeAllocations(t *testing.T, channels, rate int, calls []silkCall) string {
	t.Helper()
	var dec firstCallDecoder
	var err error
	if channels <= 2 {
		dec, err = gopus.NewDecoder(gopus.DefaultDecoderConfig(rate, channels))
	} else {
		dec, err = gopus.NewMultistreamDecoder(rate, channels, 3, 1, []byte{0, 1, 2, 3})
	}
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]float32, rate*120/1000*channels)
	pcm16 := make([]int16, len(pcm))
	for i, call := range calls {
		n := call.frameSize * rate / 48000
		var got int
		var err error
		allocs := mallocsDuring(func() {
			switch {
			case call.fec:
				got, err = dec.(*gopus.Decoder).DecodeWithFEC(call.packet, pcm[:n*channels], true)
			case i%2 == 1 && channels <= 2:
				// Multistream decoders size their integer PCM on demand.
				got, err = dec.DecodeInt16(call.packet, pcm16[:n*channels])
			default:
				got, err = dec.Decode(call.packet, pcm[:n*channels])
			}
		})
		if err != nil || got != n {
			t.Fatalf("call %d (%s): %d samples, %v, want %d", i, call.name, got, err, n)
		}
		if allocs != 0 {
			return fmt.Sprintf("call %d (%s) of a fresh decoder: %d allocations", i, call.name, allocs)
		}
	}
	return ""
}
