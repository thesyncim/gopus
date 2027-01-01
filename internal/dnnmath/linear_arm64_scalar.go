//go:build !arm64 || !goexperiment.simd || nosimd || purego

package dnnmath

import "github.com/thesyncim/gopus/internal/dnnblob"

// ARM64VectorKernels is false outside the arm64 Go SIMD lane.
const ARM64VectorKernels = false

func CGEMV8x4NEON([]float32, dnnblob.Int8View, dnnblob.Float32View, int, int, []float32, []byte) {
	panic("dnnmath: NEON DNN kernels are not available in this build")
}

func SparseCGEMV8x4NEON([]float32, dnnblob.Int8View, dnnblob.Int32View, dnnblob.Float32View, int, int, []float32, []byte) {
	panic("dnnmath: NEON DNN kernels are not available in this build")
}

func SGEMVFusedNEON([]float32, dnnblob.Float32View, int, int, int, []float32) {
	panic("dnnmath: NEON DNN kernels are not available in this build")
}

func SGEMVSplitNEON([]float32, dnnblob.Float32View, int, int, int, []float32) {
	panic("dnnmath: NEON DNN kernels are not available in this build")
}

func SparseSGEMV8x4NEON([]float32, dnnblob.Float32View, dnnblob.Int32View, int, []float32) {
	panic("dnnmath: NEON DNN kernels are not available in this build")
}

func Conv2D3x3NEON([]float32, dnnblob.Float32View, int, int, []float32, int, int) {
	panic("dnnmath: NEON DNN kernels are not available in this build")
}
