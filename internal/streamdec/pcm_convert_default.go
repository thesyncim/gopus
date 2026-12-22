//go:build !arm64

package streamdec

import "github.com/thesyncim/gopus/internal/opusmath"

func convertFloat32ToInt16Unit(dst []int16, src []float32, n int) bool {
	return false
}

func convertFloat32ToInt16NoSoftClipUnit(dst []int16, src []float32, n int) {
	for i := 0; i < n; i++ {
		dst[i] = opusmath.Float32ToInt16(src[i])
	}
}
