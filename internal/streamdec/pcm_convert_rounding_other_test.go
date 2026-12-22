//go:build !arm64 || !goexperiment.simd || nosimd || purego

package streamdec

const pcmInt16VectorTiesAway = false
