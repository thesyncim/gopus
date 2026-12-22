//go:build gopus_fixed_point

package fixedpoint

import "testing"

// TestDecodeGainQ16MatchesLibopus checks values of
// celt_exp2(MULT16_16_P15(QCONST16(6.48814081e-4f, 25), gain)) computed by the
// FIXED_POINT libopus macros.
func TestDecodeGainQ16MatchesLibopus(t *testing.T) {
	for _, tc := range []struct {
		gain int
		want int32
	}{
		{-32768, 0}, {-6000, 4413}, {-1104, 39902}, {-669, 48522}, {-256, 58416}, {-1, 65486},
		{1, 65576}, {256, 73532}, {1107, 107788}, {6000, 973376}, {32767, 2130706432},
	} {
		if got := DecodeGainQ16(tc.gain); got != tc.want {
			t.Errorf("DecodeGainQ16(%d) = %d, want %d", tc.gain, got, tc.want)
		}
	}
}
