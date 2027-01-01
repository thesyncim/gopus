package dnnmath

import (
	"math"
	"testing"
)

func TestReciprocalEstimate32FiniteAndBounded(t *testing.T) {
	for _, x := range []float32{0.125, 0.25, 0.5, 1, 2, 8, 31.5, 128, 1024} {
		got := reciprocalEstimate32(x)
		want := 1 / x
		if math.IsNaN(float64(got)) || math.IsInf(float64(got), 0) {
			t.Fatalf("reciprocalEstimate32(%g) = %g, want finite", x, got)
		}
		rel := math.Abs(float64((got - want) / want))
		if rel > 0.01 {
			t.Fatalf("reciprocalEstimate32(%g) = %g, want about %g, rel=%g", x, got, want, rel)
		}
	}
}

func TestReciprocalEstimate32TableMatchesFormula(t *testing.T) {
	for i := range 256 {
		scaled := uint64(i) | 0x100
		wantFrac := (uint32(recipEstimateInt(scaled)) & 0xFF) << 15
		if recipEstimateFracTable[i] != wantFrac {
			t.Fatalf("table[%d] = 0x%08x want 0x%08x", i, recipEstimateFracTable[i], wantFrac)
		}
	}
	// Verify boundary exponents and special IEEE-754 values match the exact formula.
	for _, x := range []float32{
		0,
		float32(math.Copysign(0, -1)),
		math.Float32frombits(0x0000_0001), // subnormal
		math.Float32frombits(0x0080_0000), // exp=1
		math.Float32frombits(0x7e00_0000), // exp=252
		math.Float32frombits(0x7e80_0000), // exp=253 (underflows resultExp to 0)
		float32(math.Inf(1)),
		float32(math.Inf(-1)),
	} {
		got := reciprocalEstimate32(x)
		bits := math.Float32bits(x)
		sign := bits & 0x8000_0000
		exp := (bits >> 23) & 0xFF
		frac := bits & 0x007F_FFFF
		var want uint32
		switch {
		case exp == 0xFF:
			want = sign
		case exp == 0:
			want = sign | 0x7F80_0000
		default:
			resultExp := int32(253) - int32(exp)
			if resultExp < 1 {
				want = sign
			} else {
				want = sign | (uint32(resultExp) << 23) | ((uint32(recipEstimateInt(uint64(frac>>15)|0x100)) & 0xFF) << 15)
			}
		}
		if math.Float32bits(got) != want {
			t.Fatalf("reciprocalEstimate32(0x%08x) = 0x%08x want 0x%08x", bits, math.Float32bits(got), want)
		}
	}
	nanOut := math.Float32bits(reciprocalEstimate32(math.Float32frombits(0x7f80_0001)))
	if nanOut != 0x7fc0_0001 {
		t.Fatalf("reciprocalEstimate32(sNaN) = 0x%08x want 0x7fc00001", nanOut)
	}
}

func FuzzReciprocalEstimate32FiniteAndBounded(f *testing.F) {
	for _, bits := range []uint32{0x3e000000, 0x3f000000, 0x3f800000, 0x40000000, 0x41000000, 0x42fc0000} {
		f.Add(bits)
	}
	f.Fuzz(func(t *testing.T, bits uint32) {
		x := math.Float32frombits((bits & 0x7fffff) | 0x3f000000)
		got := reciprocalEstimate32(x)
		want := 1 / x
		rel := math.Abs(float64((got - want) / want))
		if math.IsNaN(float64(got)) || math.IsInf(float64(got), 0) || rel > 0.01 {
			t.Fatalf("reciprocalEstimate32(%g) = %g, want about %g, rel=%g", x, got, want, rel)
		}
	})
}
