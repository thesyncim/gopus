package gopus

import (
	"math"
	"testing"
)

// TestDecoderPitchUsesPreviousFrameMode checks that Pitch follows the mode and
// rate of the last decoded frame rather than the TOC of a DTX packet.
func TestDecoderPitchUsesPreviousFrameMode(t *testing.T) {
	enc, err := NewEncoder(EncoderConfig{SampleRate: 48000, Channels: 1, Application: ApplicationVoIP})
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.SetMode(EncoderModeSILK); err != nil {
		t.Fatal(err)
	}
	if err := enc.SetBandwidth(BandwidthWideband); err != nil {
		t.Fatal(err)
	}
	dec, err := NewDecoder(DefaultDecoderConfig(48000, 1))
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]float32, 960)
	out := make([]float32, 960)
	packet := make([]byte, 1500)
	for frame := range 20 {
		for i := range pcm {
			ts := float64(frame*len(pcm)+i) / 48000
			pcm[i] = 0
			for h := 1; h <= 12; h++ {
				pcm[i] += float32(0.2 / float64(h) * math.Sin(2*math.Pi*150*float64(h)*ts))
			}
		}
		n, err := enc.Encode(pcm, packet)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := dec.Decode(packet[:n], out); err != nil {
			t.Fatal(err)
		}
	}
	want := dec.Pitch()
	if want == 0 {
		t.Fatal("voiced SILK input reports no pitch")
	}
	// Each one-byte packet conceals in SILK mode, whatever its TOC announces.
	for _, toc := range []byte{31 << 3, 1 << 3} {
		if _, err := dec.Decode([]byte{toc}, out); err != nil {
			t.Fatal(err)
		}
		silkLag := dec.silkDecoder.GetLagPrev() * 3
		if got := dec.Pitch(); got == 0 || got != silkLag {
			t.Fatalf("config %d DTX: Pitch()=%d, want wideband SILK lag %d", toc>>3, got, silkLag)
		}
	}
}
