//go:build gopus_fixed_point && gopus_qext

package fixedpoint

// celtDecodeWorkspaceQEXT holds the working buffers of QEXTCELTDecoder.
type celtDecodeWorkspaceQEXT struct {
	// qextBands shares norm and lowband with the main bands, which are decoded
	// before the extension bands. X and the collapse masks of both are live
	// together.
	qextBands   celtDecodeBandsScratch
	freq        []int32
	mdctScratch QEXTMDCTScratch
}

func qextWorkspaceLen(g celtDecodeGeometry) int {
	n := g.frameSize
	if len(g.qextEdges) > 0 {
		n += 2 * g.frameSize
	}
	return n
}

func (w *CELTDecodeWorkspace) carveQEXT(g celtDecodeGeometry) {
	w.freq = w.buf.AllocN(g.frameSize)
	if len(g.qextEdges) > 0 {
		w.qextBands.x = w.buf.AllocN(2 * g.frameSize)
		w.qextBands.norm = w.bandScratch.norm
		w.qextBands.lowband = w.bandScratch.lowband
	}
	if n := g.frameSize / 2; len(w.mdctScratch.fft) < n {
		w.mdctScratch.fft = make([]FFTCpx, n)
	}
}
