//go:build gopus_fixed_point && gopus_qext

package streamdec

import (
	"testing"

	"github.com/thesyncim/gopus/internal/celt"
)

// TestFixedHybridFECWithoutQEXTDecoder covers the integer Hybrid FEC of a
// stream whose QEXT decoder has lost track of the packet sequence.
func TestFixedHybridFECWithoutQEXTDecoder(t *testing.T) {
	for _, rate := range []int{8000, 48000, 96000} {
		scratch := new(Scratch)
		if err := scratch.Init(rate, 2, rate*3/25); err != nil {
			t.Fatal(err)
		}
		d := new(Decoder)
		cfg := Config{SampleRate: rate, Channels: 2, MaxPacketSamples: rate * 3 / 25, MaxPacketBytes: 1500}
		if err := d.Init(cfg, scratch); err != nil {
			t.Fatal(err)
		}
		d.beginFixedPacket()
		d.invalidateFixedQEXTCELT()
		frameSize := rate / 50
		if !d.fixedDecodeHybridFEC(make([]float32, 2*frameSize), frameSize, 960, celt.CELTFullband) {
			t.Fatalf("%d Hz: not handled", rate)
		}
		if got := len(scratch.fixedRes); got != 2*frameSize {
			t.Fatalf("%d Hz: %d samples, want %d", rate, got, 2*frameSize)
		}
	}
}
