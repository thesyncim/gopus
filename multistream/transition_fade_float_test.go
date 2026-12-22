//go:build !gopus_fixed_point

package multistream

import (
	"math"
	"testing"

	"github.com/thesyncim/gopus/internal/celt"
)

//go:noinline
func replayFadeMul(a, b float32) float32 { return a * b }

// replayFadeMulAdd lets the compiler contract the product and the sum, as C does
// for smooth_fade.
//
//go:noinline
func replayFadeMulAdd(a, b, c float32) float32 { return a*b + c }

//go:noinline
func replayFadeSub(a, b float32) float32 { return a - b }

// replayTransitionFade fades from to to into out. It logs how many samples a
// separately rounded first product changes against want.
func replayTransitionFade(t *testing.T, out, from, to, want []float32, overlap, channels int) {
	t.Helper()
	window := celt.GetWindowBufferF32(overlap)
	roundedDifferences := 0
	for i := range overlap {
		w := replayFadeMul(window[i], window[i])
		oneMinus := replayFadeSub(1, w)
		for ch := range channels {
			idx := i*channels + ch
			other := replayFadeMul(oneMinus, from[idx])
			out[idx] = replayFadeMulAdd(w, to[idx], other)
			if rounded := replayFadeMul(w, to[idx]) + other; math.Float32bits(rounded) != math.Float32bits(want[idx]) {
				roundedDifferences++
			}
		}
	}
	t.Logf("crossfade samples differing under separately rounded first product: %d", roundedDifferences)
}
