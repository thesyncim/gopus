package gopus

import (
	"fmt"
	"math"
	"testing"
)

// TestMultistreamFinalRangeMatchesEncoderAcrossModeSwitches checks the encoder's
// final range against the multistream decoder's. Leaving Hybrid for CELT appends
// a redundant CELT frame, whose range is XORed with the main frame's.
func TestMultistreamFinalRangeMatchesEncoderAcrossModeSwitches(t *testing.T) {
	const frameSize = 960
	for channels := 1; channels <= 2; channels++ {
		t.Run(fmt.Sprintf("channels=%d", channels), func(t *testing.T) {
			enc, err := NewEncoder(EncoderConfig{SampleRate: 48000, Channels: channels, Application: ApplicationAudio})
			if err != nil {
				t.Fatal(err)
			}
			if err := enc.SetBitrate(48000 * channels); err != nil {
				t.Fatal(err)
			}
			dec, err := NewMultistreamDecoder(48000, channels, 1, channels-1, []byte{0, 1}[:channels])
			if err != nil {
				t.Fatal(err)
			}
			pcm := make([]float32, frameSize*channels)
			out := make([]float32, frameSize*channels)
			packet := make([]byte, 1500)
			for frame := range 40 {
				mode := EncoderModeHybrid
				if (frame/5)%2 == 1 {
					mode = EncoderModeCELT
				}
				if err := enc.SetMode(mode); err != nil {
					t.Fatal(err)
				}
				for i := range pcm {
					ts := float64(frame*frameSize+i/channels) / 48000
					pcm[i] = float32(0.3*math.Sin(2*math.Pi*220*ts) + 0.1*math.Sin(2*math.Pi*3100*ts+float64(i%channels)))
				}
				n, err := enc.Encode(pcm, packet)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := dec.Decode(packet[:n], out); err != nil {
					t.Fatal(err)
				}
				if got, want := dec.FinalRange(), enc.FinalRange(); got != want {
					t.Fatalf("frame %d config %d: FinalRange()=%08x, encoder=%08x", frame, packet[0]>>3, got, want)
				}
			}
		})
	}
}
