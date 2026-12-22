//go:build amd64 && goexperiment.simd && !nosimd && !purego

package silk

import "simd/archsimd"

func interleaveInt16AsFloat32Core(dst []float32, left, right []int16) {
	const inv32768 = float32(1.0 / 32768.0)
	n := len(left)
	if n <= 0 {
		return
	}
	left = left[:n:n]
	right = right[:n:n]
	dst = dst[: 2*n : 2*n]
	i := 0
	if int16ToFloat32UsesAVX2 && n >= 8 {
		i = interleaveInt16AsFloat32CoreAVX2(dst, left, right)
	}
	for ; i < n; i++ {
		dst[2*i] = float32(left[i]) * inv32768
		dst[2*i+1] = float32(right[i]) * inv32768
	}
}

//go:noinline
func interleaveInt16AsFloat32CoreAVX2(dst []float32, left, right []int16) int {
	const inv32768 = float32(1.0 / 32768.0)
	n := len(left)
	scale := archsimd.BroadcastFloat32x4(inv32768)
	var zero archsimd.Int16x8
	i := 0
	for ; i+8 <= n; i += 8 {
		l := archsimd.LoadInt16x8Array((*[8]int16)(left[i : i+8]))
		r := archsimd.LoadInt16x8Array((*[8]int16)(right[i : i+8]))
		lLo := l.ExtendLo4ToInt32().ConvertToFloat32().Mul(scale).ToBits()
		rLo := r.ExtendLo4ToInt32().ConvertToFloat32().Mul(scale).ToBits()
		k := 2 * i
		lLo.InterleaveLo(rLo).BitsToFloat32().StoreArray((*[4]float32)(dst[k : k+4]))
		lLo.InterleaveHi(rLo).BitsToFloat32().StoreArray((*[4]float32)(dst[k+4 : k+8]))

		lHi := zero.InterleaveHi(l).AsInt32x4().ShiftAllRight(16).ConvertToFloat32().Mul(scale).ToBits()
		rHi := zero.InterleaveHi(r).AsInt32x4().ShiftAllRight(16).ConvertToFloat32().Mul(scale).ToBits()
		lHi.InterleaveLo(rHi).BitsToFloat32().StoreArray((*[4]float32)(dst[k+8 : k+12]))
		lHi.InterleaveHi(rHi).BitsToFloat32().StoreArray((*[4]float32)(dst[k+12 : k+16]))
	}
	return i
}
