//go:build gopus_fixed_point

package fixedpoint

import "github.com/thesyncim/gopus/internal/arena"

// CELTDecodeWorkspace holds the working buffers of an integer CELT decoder.
// Their contents do not survive a call, so decoders that run one after another
// can share one workspace.
type CELTDecodeWorkspace struct {
	bandScratch          celtDecodeBandsScratch
	prefilterFoldScratch []int32 // etmp of prefilter_and_fold
	deemphasisScratch    []int32 // celt_sig of custom modes with a second deemphasis tap
	celtDecodeWorkspaceQEXT

	buf arena.Bump[int32]
}

// celtDecodeGeometry describes the longest frame of a CELT mode.
type celtDecodeGeometry struct {
	frameSize   int
	overlap     int
	maxLM       int
	eBands      []int16
	qextEdges   []int16 // nil without extension bands
	deemphasis2 bool    // the mode has a second deemphasis tap
}

// Reserve sizes w for the static mode that decodes to sampleRate.
func (w *CELTDecodeWorkspace) Reserve(sampleRate int) {
	coreRate := max(48000, sampleRate)
	shortMdctSize := coreRate / 400
	_, qextEdges, _, _, _ := fixedQEXTBandMode(coreRate, shortMdctSize)
	w.reserve(celtDecodeGeometry{
		frameSize: shortMdctSize << celtMaxLM,
		overlap:   shortMdctSize,
		maxLM:     celtMaxLM,
		eBands:    staticMDCT48000EBands[:],
		qextEdges: qextEdges,
	})
}

func (w *CELTDecodeWorkspace) reserve(g celtDecodeGeometry) {
	spectrum := 2 * g.frameSize // A packet can code two channels for a mono decoder.
	norm, lowband := g.bandScratchLen(g.eBands)
	qextNorm, qextLowband := g.bandScratchLen(g.qextEdges)
	norm, lowband = max(norm, qextNorm), max(lowband, qextLowband)
	deemphasis := 0
	if g.deemphasis2 {
		deemphasis = g.frameSize
	}

	w.buf.Ensure(spectrum + norm + lowband + g.overlap + deemphasis + qextWorkspaceLen(g))
	w.bandScratch.x = w.buf.AllocN(spectrum)
	w.bandScratch.norm = w.buf.AllocN(norm)
	w.bandScratch.lowband = w.buf.AllocN(lowband)
	w.prefilterFoldScratch = w.buf.AllocN(g.overlap)
	w.deemphasisScratch = w.buf.AllocN(deemphasis)
	w.carveQEXT(g)
}

// bandScratchLen returns the lengths of norm for two channels and of
// lowband_scratch that quant_all_bands needs for the given band edges.
func (g *celtDecodeGeometry) bandScratchLen(edges []int16) (norm, lowband int) {
	if len(edges) < 2 {
		return 0, 0
	}
	norm = 2 * int(edges[len(edges)-2]-edges[0]) << g.maxLM
	for i := range len(edges) - 1 {
		lowband = max(lowband, int(edges[i+1]-edges[i])<<g.maxLM)
	}
	return norm, lowband
}
