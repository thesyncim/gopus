package streamdec

import "github.com/thesyncim/gopus/internal/opusmath"

// SoftClipAndFloat32ToInt16 converts with the libopus soft clip. Samples already
// inside [-1, 1] with no pending clip history take the direct conversion.
func SoftClipAndFloat32ToInt16(dst []int16, src []float32, n, channels int, declipMem []float32) {
	if channels < 1 || n < 1 || len(src) == 0 || len(dst) == 0 {
		return
	}
	total := min(min(n*channels, len(src)), len(dst))
	if total <= 0 {
		return
	}

	if len(declipMem) >= channels {
		for c := range channels {
			if declipMem[c] != 0 {
				goto fallback
			}
		}
		if convertFloat32ToInt16Unit(dst, src, total) {
			clear(declipMem[:channels])
			return
		}
		_ = src[total-1]
		_ = dst[total-1]
		for i := 0; i < total; i++ {
			v := src[i]
			if !(v >= -1 && v <= 1) {
				goto fallback
			}
			dst[i] = opusmath.Float32ToInt16(v)
		}
		clear(declipMem[:channels])
		return
	}

fallback:
	opusmath.PCMSoftClip(src[:total], n, channels, declipMem)
	convertFloat32ToInt16NoSoftClipUnit(dst, src, total)
}

func Float32ToInt16NoSoftClip(dst []int16, src []float32, n, channels int) {
	if channels < 1 || n < 1 || len(src) == 0 || len(dst) == 0 {
		return
	}
	total := min(min(n*channels, len(src)), len(dst))
	if total <= 0 {
		return
	}
	convertFloat32ToInt16NoSoftClipUnit(dst, src, total)
}
