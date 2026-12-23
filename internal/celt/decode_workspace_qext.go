//go:build gopus_qext

package celt

type decodeWorkspaceQEXT struct {
	qext qextDecodeScratch
}

func (w *DecodeWorkspace) qextScratch() *qextDecodeScratch { return &w.qext }

// qextFloatScratchLen is the length of the buffers carveQEXT adds: those of
// comb_filter_qext, which only the modes with a 240-sample overlap use.
func qextFloatScratchLen(g decodeGeometry) int {
	if g.overlap < 240 {
		return 0
	}
	return g.overlap/2 + combFilterMaxPeriod + g.frameSize/2
}

// carveQEXT sets up the extension-band scratch. The extension bands are decoded
// after quant_all_bands() has returned the main bands, so only the results of
// the main bands need buffers of their own. The extension spectrum lives in
// concealment, the part of the concealment buffers that a received frame, which
// only folds the overlap in scratchPLCBuf, leaves alone.
func (w *DecodeWorkspace) carveQEXT(g decodeGeometry, concealment []float32) {
	q := &w.qext
	q.bands = w.scratchBands
	n := g.frameSize
	q.bands.left = concealment[:n:n]
	q.bands.right = concealment[n : 2*n : 2*n]
	q.bands.collapse = q.collapseMasks[:]
	if n := qextFloatScratchLen(g); n > 0 {
		q.combPhase.window = w.floats.AllocN(g.overlap / 2)
		q.combPhase.phase = w.floats.AllocN(n - g.overlap/2)
	}
}
