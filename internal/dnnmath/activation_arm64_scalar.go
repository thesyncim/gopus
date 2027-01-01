//go:build !arm64 || !goexperiment.simd || nosimd || purego

package dnnmath

func sigmoidVectorNEON([]float32, []float32, int) {
	panic("dnnmath: NEON DNN activations are not available in this build")
}

func tanhVectorNEON([]float32, []float32, int) {
	panic("dnnmath: NEON DNN activations are not available in this build")
}

func expVectorNEON([]float32, []float32, int) {
	panic("dnnmath: NEON DNN activations are not available in this build")
}
