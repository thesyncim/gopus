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

// SoftClipAndFloat32ToInt16Scalar is SoftClipAndFloat32ToInt16 with the scalar
// FLOAT2INT16 conversion, which rounds halves to even on every architecture.
func SoftClipAndFloat32ToInt16Scalar(dst []int16, src []float32, n, channels int, declipMem []float32) {
	if channels < 1 || n < 1 || len(src) == 0 || len(dst) == 0 {
		return
	}
	total := min(min(n*channels, len(src)), len(dst))
	if total <= 0 {
		return
	}
	opusmath.PCMSoftClip(src[:total], n, channels, declipMem)
	for i := 0; i < total; i++ {
		dst[i] = opusmath.Float32ToInt16(src[i])
	}
}

// Float32ToInt16NoSoftClipScalar is Float32ToInt16NoSoftClip with the scalar
// FLOAT2INT16 conversion.
func Float32ToInt16NoSoftClipScalar(dst []int16, src []float32, n, channels int) {
	if channels < 1 || n < 1 || len(src) == 0 || len(dst) == 0 {
		return
	}
	total := min(min(n*channels, len(src)), len(dst))
	for i := 0; i < total; i++ {
		dst[i] = opusmath.Float32ToInt16(src[i])
	}
}

func (d *Decoder) softClipToInt16(dst []int16, src []float32, n, channels int) {
	if d.scalarInt16 {
		SoftClipAndFloat32ToInt16Scalar(dst, src, n, channels, d.SoftClipMem[:])
		return
	}
	SoftClipAndFloat32ToInt16(dst, src, n, channels, d.SoftClipMem[:])
}

func (d *Decoder) toInt16(dst []int16, src []float32, n, channels int) {
	if d.scalarInt16 {
		Float32ToInt16NoSoftClipScalar(dst, src, n, channels)
		return
	}
	Float32ToInt16NoSoftClip(dst, src, n, channels)
}
