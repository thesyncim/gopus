//go:build gopus_fixed_point

package multistream

import "testing"

// replayTransitionFade fades from to to into out in the opus_res integer
// domain. RES2FLOAT scales by 2^-23, so 24-bit samples convert back exactly.
func replayTransitionFade(t *testing.T, out, from, to, _ []float32, overlap, channels int) {
	t.Helper()
	const scale = 1 << 23
	res := func(pcm []float32) []int32 {
		r := make([]int32, len(pcm))
		for i, v := range pcm {
			r[i] = int32(v * scale)
			if float32(r[i])/scale != v {
				t.Fatalf("sample %d (%g) is not an opus_res value", i, v)
			}
		}
		return r
	}
	faded := make([]int32, len(out))
	fixedSmoothFade(res(from), res(to), faded, overlap, channels, transitionStageSampleRate)
	for i, v := range faded {
		out[i] = float32(v) / scale
	}
}
