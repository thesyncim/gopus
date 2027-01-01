//go:build arm64 && goexperiment.simd && !nosimd && !purego

package lpcnetplc

import "simd/archsimd"

func pitchXCorrFloatNEON(dst, x, y []float32, length, maxPitch int) {
	if maxPitch <= 0 || length <= 0 {
		return
	}
	_ = dst[maxPitch-1]
	_ = x[length-1]
	_ = y[maxPitch+length-2]
	i := 0
	for ; i < maxPitch-3; i += 4 {
		var acc archsimd.Float32x4
		yr := y[i : i+length+3]
		for j := range length {
			acc = archsimd.LoadFloat32x4Array((*[4]float32)(yr[j : j+4])).MulAdd(archsimd.BroadcastFloat32x4(x[j]), acc)
		}
		acc.StoreArray((*[4]float32)(dst[i : i+4]))
	}
	for ; i < maxPitch; i++ {
		dst[i] = innerProdFloatNEON(x, y[i:], length)
	}
}
