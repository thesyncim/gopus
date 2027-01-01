//go:build !arm64 || !goexperiment.simd || nosimd || purego

package lpcnetplc

func pitchXCorrFloatNEON(dst, x, y []float32, length, maxPitch int) {
	i := 0
	for ; i < maxPitch-3; i += 4 {
		var sum0, sum1, sum2, sum3 float32
		for j := range length {
			xj := x[j]
			base := i + j
			sum0 = fma32(xj, y[base], sum0)
			sum1 = fma32(xj, y[base+1], sum1)
			sum2 = fma32(xj, y[base+2], sum2)
			sum3 = fma32(xj, y[base+3], sum3)
		}
		dst[i] = sum0
		dst[i+1] = sum1
		dst[i+2] = sum2
		dst[i+3] = sum3
	}
	for ; i < maxPitch; i++ {
		dst[i] = innerProdFloatNEON(x, y[i:], length)
	}
}
