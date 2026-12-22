package gopus

import "github.com/thesyncim/gopus/internal/opusmath"

// PCMSoftClip soft-clips interleaved float32 PCM in place. Samples should be
// normalized to roughly [-1, 1]. channels is the channel count, and softclipMem
// must hold at least one state value per channel. Pass zeroed state on the first
// call and reuse it for successive blocks from the same stream. The function
// processes complete interleaved frames; an incomplete trailing frame is ignored.
// Invalid channel counts or a short state slice leave pcm unchanged.
//
// This mirrors opus_pcm_soft_clip() / opus_pcm_soft_clip_impl() from src/opus.c and
// celt/celt.c in libopus 1.6.1.
func PCMSoftClip(pcm []float32, channels int, softclipMem []float32) {
	if channels < 1 || len(pcm) == 0 || len(softclipMem) < channels {
		return
	}
	n := len(pcm) / channels
	if n < 1 {
		return
	}
	opusmath.PCMSoftClip(pcm, n, channels, softclipMem)
}

func softClipAndFloat32ToInt16Scalar(dst []int16, src []float32, n, channels int, declipMem []float32) {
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

func float32ToInt16NoSoftClipScalar(dst []int16, src []float32, n, channels int) {
	if channels < 1 || n < 1 || len(src) == 0 || len(dst) == 0 {
		return
	}
	total := min(min(n*channels, len(src)), len(dst))
	for i := 0; i < total; i++ {
		dst[i] = opusmath.Float32ToInt16(src[i])
	}
}
