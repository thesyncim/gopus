package streamdec

import (
	"math"
	"runtime"
	"strconv"
	"testing"

	"github.com/thesyncim/gopus/internal/opusmath"
)

func TestConvertFloat32ToInt16Unit(t *testing.T) {
	src := []float32{
		-1, -0.875, -0.75, -0.5,
		-1.5 / 32768, -0.5 / 32768, 0, 0.5 / 32768,
		1.5 / 32768, 0.125, 0.25, 0.5,
		0.75, 0.875, 0.99999, 1,
		-0.25, -0.125, 0.33325, -0.33325,
	}
	dst := make([]int16, len(src))
	ok := convertFloat32ToInt16Unit(dst, src, len(src))
	if runtime.GOARCH != "arm64" {
		if ok {
			t.Fatal("default conversion unexpectedly handled the vector")
		}
		return
	}
	if !ok {
		t.Fatal("arm64 conversion rejected in-range samples")
	}
	for i, v := range src {
		want := opusmath.Float32ToInt16(v)
		if pcmInt16VectorTiesAway && i < len(src)&^15 {
			// celt_float2int16_neon uses FCVTAS for complete 16-sample
			// blocks and FCVTNS for the remainder.
			rounded := int32(math.Round(float64(v * 32768)))
			want = int16(max(-32768, min(32767, rounded)))
		}
		if dst[i] != want {
			t.Fatalf("dst[%d] = %d, want %d", i, dst[i], want)
		}
	}

	outOfRange := append([]float32(nil), src...)
	outOfRange[8] = 1.01
	if convertFloat32ToInt16Unit(make([]int16, len(outOfRange)), outOfRange, len(outOfRange)) {
		t.Fatal("arm64 conversion accepted out-of-range samples")
	}
}

func TestConvertFloat32ToInt16UnitRejectsEveryInvalidVectorLane(t *testing.T) {
	if runtime.GOARCH != "arm64" {
		t.Skip("unit SIMD conversion is arm64-only")
	}
	const n = 16
	valid := make([]float32, n)
	for i := range valid {
		valid[i] = 0.5
	}
	if !convertFloat32ToInt16Unit(make([]int16, n), valid, n) {
		t.Fatal("unit conversion rejected a fully valid vector")
	}

	invalidValues := []struct {
		name  string
		value float32
	}{
		{name: "above-one", value: math.Nextafter32(1, float32(math.Inf(1)))},
		{name: "below-minus-one", value: math.Nextafter32(-1, float32(math.Inf(-1)))},
		{name: "positive-infinity", value: float32(math.Inf(1))},
		{name: "negative-infinity", value: float32(math.Inf(-1))},
		{name: "quiet-nan", value: math.Float32frombits(0x7fc12345)},
		{name: "signaling-nan", value: math.Float32frombits(0x7fa12345)},
	}
	for _, invalid := range invalidValues {
		for lane := 0; lane < n; lane++ {
			t.Run(invalid.name+"/lane_"+strconv.Itoa(lane), func(t *testing.T) {
				src := append([]float32(nil), valid...)
				src[lane] = invalid.value
				if convertFloat32ToInt16Unit(make([]int16, n), src, n) {
					t.Fatalf("accepted %s in lane %d", invalid.name, lane)
				}
			})
		}
	}
}
