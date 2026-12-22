package celt

import (
	"fmt"
	"testing"
)

// TestSilentFrameLowersNoiseFloorOfEveryBand decodes a silent narrowband frame.
// celt_decode_with_ec() sets oldBandE to -28 for all nbEBands, including those
// above the coded bandwidth, and backgroundLogE follows it down. Noise
// concealment at a wider bandwidth later reads those bands.
func TestSilentFrameLowersNoiseFloorOfEveryBand(t *testing.T) {
	for _, channels := range []int{1, 2} {
		for _, packetStereo := range []bool{false, true} {
			t.Run(fmt.Sprintf("channels=%d/packetStereo=%v", channels, packetStereo), func(t *testing.T) {
				d := NewDecoder(channels)
				d.SetBandwidth(CELTNarrowband)
				if _, err := d.DecodeFrameWithPacketStereo([]byte{0xff, 0xfe}, 960, packetStereo); err != nil {
					t.Fatal(err)
				}
				for i, e := range d.backgroundEnergy[:channels*MaxBands] {
					if e != -28 {
						t.Errorf("noise floor of channel %d band %d = %g, want -28", i/MaxBands, i%MaxBands, float32(e))
					}
				}
			})
		}
	}
}
