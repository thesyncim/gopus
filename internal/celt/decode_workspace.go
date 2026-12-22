package celt

import (
	"github.com/thesyncim/gopus/internal/arena"
	"github.com/thesyncim/gopus/internal/extsupport"
)

// maxDecodeBands bounds the band count of every mode: compute_ebands() in
// celt/modes.c builds at most BARK_BANDS bands.
const maxDecodeBands = qextMaxBaseBands

// DecodeWorkspace is the per-frame scratch of a CELT decoder, the counterpart
// of the stack celt_decode_with_ec and celt_decode_lost (celt/celt_decoder.c)
// work on. A call writes every buffer before reading it, so the contents carry
// nothing from one call to the next and decoders that never run concurrently
// can share one workspace. Decoders that share must use the same mode: besides
// the scratch, the workspace keeps the squared window and the transforms of the
// mode.
//
// PCM returned by a decoder points into the workspace and is valid until the
// next call of any decoder sharing it.
//
// Reserve or the initialization of a Decoder sizes the buffers for the largest
// frame of the mode; decoding never grows them. A DecodeWorkspace must not be
// copied after that.
type DecodeWorkspace struct {
	scratchBands    bandDecodeScratch
	scratchIMDCTF32 imdctScratchF32

	// scratchStereoF32 and scratchSpecRF32 hold the denormalized left (or mono)
	// and right spectrum that the inverse MDCT reads.
	scratchStereoF32      []float32
	scratchSpecRF32       []float32
	scratchShortCoeffsF32 []float32 // one short block of a transient frame

	// scratchPLC holds interleaved samples of the active channels: concealed
	// audio with the MDCT overlap that follows it, or decoded PCM that is
	// returned to the caller.
	scratchPLC []float32

	// The buffers of the periodic concealment. The pitch search finishes before
	// the synthesis starts, so the two stages share memory.
	scratchPLCPitchHist   []celtSig
	scratchPLCPitchLP     []float32
	scratchPLCPitchSearch plcPitchSearchScratch
	scratchPLCExc         []celtSig
	scratchPLCFIRTmp      []celtSig
	scratchPLCWindowed    []celtSig
	scratchPLCIIRY        []float32
	scratchPLCBuf         []celtSig

	// postfilterWindowSqF32 holds the squares of the window that starts at
	// postfilterWindowSqOf.
	postfilterWindowSqF32 []float32
	postfilterWindowSqOf  *float32

	decodeWorkspaceQEXT

	floats   arena.Bump[float32]
	ints     arena.Bump[int32]
	geometry decodeGeometry

	// --- Pointer-free (noscan) tail ---

	scratchPrevEnergyGLog [2 * maxDecodeBands]celtGLog
	scratchEnergies       [2 * maxDecodeBands]celtGLog
	scratchStereoEnergies [2 * maxDecodeBands]celtGLog
	scratchTFRes          [maxDecodeBands]int32
	scratchOffsets        [maxDecodeBands]int32
	scratchPulses         [maxDecodeBands]int32
	scratchFineQuant      [maxDecodeBands]int32
	scratchFinePriority   [maxDecodeBands]int32
	scratchCaps           [maxDecodeBands]int32
	scratchAllocWork      [5 * maxDecodeBands]int32
	stdAlloc              stdAllocState
	collapseMasks         [2 * maxDecodeBands]byte
	cwrsRow               [maxPVQPulses + 2]uint32
}

// maxPVQPulses is CELT_MAX_PULSES (celt/rate.h), the largest pulse count of one
// PVQ codeword.
const maxPVQPulses = 128

// decodeGeometry is the set of mode sizes that the buffers of a DecodeWorkspace
// depend on.
type decodeGeometry struct {
	channels  int // decoder channels; the spectrum always has room for two
	frameSize int // samples per channel of the longest frame
	overlap   int
	history   int // decoded history in decode_mem
	normLen   int // folding history of one channel
	bandWidth int // widest band
}

// newDecodeGeometry derives the sizes for a mode whose longest frame has
// frameSize samples and whose band edges count bins of a shortSize MDCT.
func newDecodeGeometry(channels, frameSize, shortSize, overlap, history int, edges []int) decodeGeometry {
	g := decodeGeometry{channels: channels, frameSize: frameSize, overlap: overlap, history: history}
	g.addBands(frameSize/shortSize, edges)
	if extsupport.QEXT {
		g.addBands(frameSize/shortSize, qextEBands240[:])
		g.addBands(frameSize/shortSize, qextEBands180[:])
	}
	return g
}

// addBands makes room for quant_all_bands() over edges scaled by m.
func (g *decodeGeometry) addBands(m int, edges []int) {
	last := len(edges) - 1
	g.normLen = max(g.normLen, m*(edges[last-1]-edges[0]))
	for i := range last {
		g.bandWidth = max(g.bandWidth, m*(edges[i+1]-edges[i]))
	}
}

// union returns the smallest geometry that covers g and h.
func (g decodeGeometry) union(h decodeGeometry) decodeGeometry {
	return decodeGeometry{
		channels:  max(g.channels, h.channels),
		frameSize: max(g.frameSize, h.frameSize),
		overlap:   max(g.overlap, h.overlap),
		history:   max(g.history, h.history),
		normLen:   max(g.normLen, h.normLen),
		bandWidth: max(g.bandWidth, h.bandWidth),
	}
}

// Reserve sizes w for decoders of at most channels channels at sampleRate. All
// API rates up to 48 kHz decode at 48 kHz; 96 kHz is the native HD mode of
// builds with QEXT support.
func (w *DecodeWorkspace) Reserve(sampleRate, channels int) {
	if extsupport.QEXT && sampleRate == 96000 {
		w.reserve(newDecodeGeometry(channels, 1920, 240, 240, 2*plcDecodeBufferSize, EBands[:]))
		return
	}
	w.reserve(newDecodeGeometry(channels, 960, 120, Overlap, plcDecodeBufferSize, EBands[:]))
}

// reserve carves every buffer for g. It does nothing when the buffers already
// fit.
func (w *DecodeWorkspace) reserve(g decodeGeometry) {
	g = g.union(w.geometry)
	if g == w.geometry {
		return
	}
	w.geometry = g

	n, period := g.frameSize, g.history/2
	pcmLen := (n + g.overlap) * g.channels
	const (
		pitchLPLen = plcDecodeBufferSize / 2
		pitchXLen  = (plcDecodeBufferSize - plcPitchLagMax) / 4
		pitchYLen  = (plcDecodeBufferSize - plcPitchLagMin) / 4
		pitchCorr  = (plcPitchLagMax - plcPitchLagMin) / 2
	)
	pitchHistLen := 0
	if g.channels == 2 {
		pitchHistLen = 2 * g.history
	}
	searchLen := pitchHistLen + pitchLPLen + pitchXLen + pitchYLen + pitchCorr
	synthLen := period + celtPLCLPCOrder + // excitation
		period + // FIR output
		period + // windowed excitation
		n + g.overlap + celtPLCLPCOrder + // IIR output
		g.history + g.overlap // extrapolated history
	plcLen := max(searchLen, synthLen)

	bandsLen := 2*n + 2*g.normLen + 3*g.bandWidth
	w.floats.Ensure(bandsLen + 5*n + pcmLen + plcLen + g.overlap + qextFloatScratchLen(g))
	alloc := w.floats.AllocN

	w.scratchBands.left = alloc(n)
	w.scratchBands.right = alloc(n)
	w.scratchBands.norm = alloc(2 * g.normLen)
	w.scratchBands.lowband = alloc(g.bandWidth)
	w.scratchBands.hadamardTmpNorm = alloc(g.bandWidth)
	w.scratchBands.quantWork = alloc(g.bandWidth)
	w.scratchBands.collapse = w.collapseMasks[:]
	w.scratchBands.cwrsU = w.cwrsRow[:]
	w.ints.Ensure(2 * g.bandWidth)
	w.scratchBands.pvqPulses = w.ints.AllocN(g.bandWidth)
	w.scratchBands.pvqRefine = w.ints.AllocN(g.bandWidth)

	w.scratchStereoF32 = alloc(n)
	w.scratchSpecRF32 = alloc(n)
	w.scratchShortCoeffsF32 = alloc(n)
	w.scratchIMDCTF32.fftIn = alloc(n)
	w.scratchIMDCTF32.fftTmp = alloc(n)
	w.scratchPLC = alloc(pcmLen)
	w.postfilterWindowSqF32 = alloc(g.overlap)
	w.postfilterWindowSqOf = nil

	plcBuf := alloc(plcLen)
	carve := func(rest *[]float32, n int) []float32 {
		s := (*rest)[:n:n]
		*rest = (*rest)[n:]
		return s
	}
	search := plcBuf
	w.scratchPLCPitchHist = carve(&search, pitchHistLen)
	w.scratchPLCPitchLP = carve(&search, pitchLPLen)
	w.scratchPLCPitchSearch.xLP4 = carve(&search, pitchXLen)
	w.scratchPLCPitchSearch.yLP4 = carve(&search, pitchYLen)
	w.scratchPLCPitchSearch.xcorr = carve(&search, pitchCorr)
	synth := plcBuf
	w.scratchPLCExc = carve(&synth, period+celtPLCLPCOrder)
	w.scratchPLCFIRTmp = carve(&synth, period)
	w.scratchPLCWindowed = carve(&synth, period)
	w.scratchPLCIIRY = carve(&synth, n+g.overlap+celtPLCLPCOrder)
	w.scratchPLCBuf = carve(&synth, g.history+g.overlap)

	w.carveQEXT(g, plcBuf[:synthLen-len(w.scratchPLCBuf)])
}

// reserveWorkspace sizes the decoder's workspace for its mode.
func (d *Decoder) reserveWorkspace() {
	frameSize, shortSize := 960, 120
	switch {
	case d.customScaleBase > 0:
		frameSize, shortSize = d.customFrameSize, d.customScaleBase
	case d.synthOverlap == 240:
		frameSize, shortSize = 1920, 240
	}
	d.DecodeWorkspace.reserve(newDecodeGeometry(
		int(d.channels), frameSize, shortSize, d.synthOverlapLen(), d.decodeMemHistoryLen(), d.modeEdges()))
}
