package gopus

import (
	"fmt"
	"testing"
)

// TestMultistreamPLCReportsRequestedDuration covers losses longer than the 20 ms
// concealment frame. libopus opus_decode_native stores the whole concealed count
// in last_packet_duration.
func TestMultistreamPLCReportsRequestedDuration(t *testing.T) {
	const sampleRate, channels = 48000, 2
	decoders := map[string]func(*MultistreamDecoder, int) (int, error){
		"float32": func(d *MultistreamDecoder, n int) (int, error) { return d.Decode(nil, make([]float32, n)) },
		"int16":   func(d *MultistreamDecoder, n int) (int, error) { return d.DecodeInt16(nil, make([]int16, n)) },
		"int24":   func(d *MultistreamDecoder, n int) (int, error) { return d.DecodeInt24(nil, make([]int32, n)) },
	}
	for name, decode := range decoders {
		for _, frameSize := range []int{120, 960, 1080, 1920, 2880, 5760} {
			t.Run(fmt.Sprintf("%s/%d", name, frameSize), func(t *testing.T) {
				dec, err := NewMultistreamDecoder(sampleRate, channels, 1, 1, []byte{0, 1})
				if err != nil {
					t.Fatal(err)
				}
				// A code-0 CELT fullband 20 ms stereo packet primes concealment.
				if _, err := dec.Decode([]byte{0xfc, 0xff, 0xff}, make([]float32, 960*channels)); err != nil {
					t.Fatal(err)
				}
				n, err := decode(dec, frameSize*channels)
				if err != nil {
					t.Fatal(err)
				}
				if n != frameSize {
					t.Fatalf("concealed %d samples, want %d", n, frameSize)
				}
				if got := dec.LastPacketDuration(); got != frameSize {
					t.Fatalf("LastPacketDuration()=%d, want %d", got, frameSize)
				}
			})
		}
	}
}
