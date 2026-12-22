//go:build !((arm64 || amd64) && goexperiment.simd && !nosimd && !purego)

package silk

func interleaveInt16AsFloat32Core(dst []float32, left, right []int16) {
	const inv32768 = 1.0 / 32768.0
	right = right[:len(left)]
	dst = dst[:2*len(left)]
	for i, l := range left {
		pair := (*[2]float32)(dst[2*i : 2*i+2])
		pair[0] = float32(l) * inv32768
		pair[1] = float32(right[i]) * inv32768
	}
}
