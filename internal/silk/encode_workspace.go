package silk

import "github.com/thesyncim/gopus/internal/arena"

// EncodeWorkspace is the per-frame scratch of the SILK encoder channels, the
// counterpart of the stack silk_Encode (silk/enc_API.c) and
// silk_encode_frame_FLP (silk/float/encode_frame_FLP.c) work on. A frame writes
// every buffer before reading it, so the contents carry nothing from one frame
// to the next: the two channels of a packet share one workspace, and so can
// encoders that never run concurrently.
type EncodeWorkspace struct {
	// Per-type scratch arenas carved in NewEncodeWorkspace.
	encScratchF32 arena.Bump[float32]
	encScratchI16 arena.Bump[int16]
	encScratchI32 arena.Bump[int32]

	// silk_setup_resamplers scratch: x_buf as int16 at the internal rate and
	// at the API rate, and the resampler taking x_buf back to the API rate.
	xBufFix         []int16
	xBufAPI         []int16
	xBufAPIResample LibopusResampler

	vadScratch []int16

	// Scratch buffers for zero-allocation encoding
	scratchPaddedPulses []int8  // encodePulses: padded pulses
	scratchAbsPulses    []int32 // encodePulses: absolute value pulses (opus_int-width)
	scratchSumPulses    []int32 // encodePulses: sum per shell block (opus_int-width)
	scratchNRshifts     []int32 // encodePulses: right shifts per shell block (opus_int-width)

	// Pitch detection scratch buffers
	scratchFrame8kHz      []float32 // detectPitch: downsampled to 8kHz
	scratchFrame4kHz      []float32 // detectPitch: downsampled to 4kHz
	scratchFrame16Fix     []int16   // detectPitch: input in int16 scale
	scratchFrame8Fix      []int16   // detectPitch: 8kHz int16 samples
	scratchFrame4Fix      []int16   // detectPitch: 4kHz int16 samples
	scratchResampler      []int32   // detectPitch: resampler buffer (int32)
	scratchPitchC         []float32 // detectPitch: autocorrelation (silk_float)
	scratchDSrch          []int32   // detectPitch: candidate lags
	scratchDComp          []int16   // detectPitch: expanded search
	scratchPitchLags      []int32   // detectPitch: output pitch lags
	scratchPitchCorrSt3   []float32 // detectPitch: stage3 correlations (silk_float)
	scratchPitchEnergySt3 []float32 // detectPitch: stage3 energies (silk_float)
	scratchPitchXcorr     []float32 // detectPitch: celt_pitch_xcorr scratch

	// NSQ (computeNSQExcitation) scratch buffers
	scratchInputQ0     []int16 // PCM converted to int16
	scratchArShpQ13    []int16 // AR shaping coefficients
	scratchLtpCoefQ14  []int16 // LTP coefficients
	scratchPredCoefQ12 []int16 // prediction coefficients
	scratchEcBufCopy   []byte  // range encoder buffer snapshot

	// LPC/Burg scratch buffers. The Burg work arrays mirror C double arrays
	// in libopus silk/float/burg_modified_FLP.c; input/output stay silk_float.
	scratchBurgAf        []silkCReal // burgModifiedFLPZeroAllocF32: Af buffer
	scratchBurgCFirstRow []silkCReal // burgModifiedFLPZeroAllocF32: CFirstRow
	scratchBurgCLastRow  []silkCReal // burgModifiedFLPZeroAllocF32: CLastRow
	scratchBurgCAf       []silkCReal // burgModifiedFLPZeroAllocF32: CAf
	scratchBurgCAb       []silkCReal // burgModifiedFLPZeroAllocF32: CAb
	scratchBurgResult    []float32   // burgModifiedFLPZeroAllocF32: result (silk_float)

	// LTP analysis scratch buffers
	scratchPitchRes32   []float32 // Pitch analysis: residual as float32
	scratchPitchInput32 []float32 // Pitch analysis: input buffer (float32)
	scratchPitchWsig32  []float32 // Pitch analysis: windowed signal (float32)

	scratchLtpResF32 []float32 // LTP analysis: LTP residual with pre-length
	scratchLpcResF32 []float32 // Residual energy: LPC residual scratch (float32)

	// FindLPC interpolation scratch buffers
	scratchLpcX        []float32 // FindLPC input (silk_float)
	scratchLpcResidual []float32 // LPC residual for energy (silk_float)

	// LSF quantization scratch buffers
	scratchLsfResiduals []int32 // computeStage2ResidualsLibopus: residuals

	// frameF32 holds the LP-filtered frame as silk_float normalized to [-1, 1].
	frameF32 []float32

	// API-rate int16 input block (buf in silk_Encode) and the stereo
	// conversion buffers.
	buf           []int16
	stereoScratch stereoLRToMSScratch

	// --- Pointer-free (noscan) tail ---

	// Noise shaping quantizer working buffers.
	nsq nsqScratch

	// Inline fixed-bound scratch arrays (pointer-free, zero GC scanning).
	scratchLSFQ15           [maxLPCOrder]int16
	scratchLPCQ16           [maxLPCOrder]int32
	scratchGainsUnqQ16      [maxNbSubfr]int32
	scratchGainsQ16         [maxNbSubfr]int32
	scratchLBRRGainsQ16     [maxNbSubfr]int32
	scratchPitchL           [maxNbSubfr]int32
	scratchHarmShapeGainQ14 [maxNbSubfr]int32
	scratchTiltQ14          [maxNbSubfr]int32
	scratchLfShpQ14         [maxNbSubfr]int32
	scratchLpcQ12           [maxLPCOrder]int16
	scratchPitchAuto32      [maxShapeLpcOrder + 1]float32
	scratchPitchRefl32      [maxShapeLpcOrder + 1]float32
	scratchPitchA32         [maxShapeLpcOrder + 1]float32
	scratchResNrg           [maxNbSubfr]float32
	scratchPredCoefF32A     [maxLPCOrder]float32
	scratchPredCoefF32B     [maxLPCOrder]float32
	scratchEcIx             [maxLPCOrder]int16
	scratchPredQ8           [maxLPCOrder]uint8
	scratchResQ10           [maxLPCOrder]int16
	scratchNLSFIndices      [maxLPCOrder + 1]int8
	scratchNLSFWeights      [maxLPCOrder]int16
	scratchNLSFWeightsTmp   [maxLPCOrder]int16
	scratchNLSFTempQ15      [maxLPCOrder]int16
	scratchGains            [maxNbSubfr]float32
	scratchGainInd          [maxNbSubfr]int8

	// Inline backing arrays for the Burg work buffers and scratchPaddedPulses.
	scratchCRealBuf [5*silkMaxOrderLPC + 2]silkCReal
	scratchI8Buf    [maxFrameLength]int8

	// nsqLowerCopy is sNSQ_copy[1] of silk_encode_frame_FLP: the persistent NSQ
	// state of the best under-budget gain pass, written only when that pass is
	// found. Stored as pointer-free nsqCore to avoid write barriers on snapshot.
	nsqLowerCopy nsqCore
}

// xBufLen is the length of x_buf at the highest internal rate.
const xBufLen = (ltpMemLengthMs+laShapeMs)*maxFsKHz + maxFrameLength // 720

// NewEncodeWorkspace returns a workspace with its fixed-size buffers allocated.
func NewEncodeWorkspace() *EncodeWorkspace {
	const (
		pitchResLen    = (ltpMemLengthMs+laPitchMs)*maxFsKHz + maxFrameLength // 704
		maxLag4kHz     = peMaxLagMS * 4                                       // 72
		dCompLen       = peMaxLagMS*8 + 5                                     // 149
		st3Len         = maxNbSubfr * peNbCbksStage3Max * peNbStage3Lags      // 680
		maxPitchWinLen = (ltpMemLengthMs+laPitchMs)*maxFsKHz + maxFrameLength // 704
		maxLtpResLen   = maxFrameLength + maxLPCOrder + ltpMemLength          // 656
		maxIter        = (maxFrameLength >> log2ShellCodecFrameLength) + 1    // 21
	)
	ws := &EncodeWorkspace{}

	// Carve Burg CReal scratch from inline buffer (0 allocs).
	cr := ws.scratchCRealBuf[:]
	ws.scratchBurgAf = cr[:silkMaxOrderLPC]
	cr = cr[silkMaxOrderLPC:]
	ws.scratchBurgCFirstRow = cr[:silkMaxOrderLPC]
	cr = cr[silkMaxOrderLPC:]
	ws.scratchBurgCLastRow = cr[:silkMaxOrderLPC]
	cr = cr[silkMaxOrderLPC:]
	ws.scratchBurgCAf = cr[:silkMaxOrderLPC+1]
	cr = cr[silkMaxOrderLPC+1:]
	ws.scratchBurgCAb = cr[:silkMaxOrderLPC+1]

	// Carve small int8/uint8 scratch from inline buffers (0 allocs).
	i8 := ws.scratchI8Buf[:]
	ws.scratchPaddedPulses = i8[:maxFrameLength]

	// Carve all float32 scratch from one contiguous noscan arena.
	ws.encScratchF32.Ensure(
		pitchResLen + maxFrameLength + maxFrameLength/2 +
			(maxLag4kHz + 5) + (maxLag4kHz + 1) + 2*st3Len +
			maxLPCOrder + maxPitchWinLen + maxPitchWinLen +
			(maxLPCOrder + 1) + 2*maxLPCOrder + maxLtpResLen +
			maxLtpResLen + maxNbSubfr + 2*maxLPCOrder +
			xBufLen + maxLtpResLen + maxNbSubfr + maxFrameLength,
	)
	ws.scratchPitchRes32 = ws.encScratchF32.AllocN(pitchResLen)
	ws.scratchFrame8kHz = ws.encScratchF32.AllocN(maxFrameLength)
	ws.scratchFrame4kHz = ws.encScratchF32.AllocN(maxFrameLength / 2)
	ws.scratchPitchC = ws.encScratchF32.AllocN(maxLag4kHz + 5)
	ws.scratchPitchXcorr = ws.encScratchF32.AllocN(maxLag4kHz + 1)
	ws.scratchPitchCorrSt3 = ws.encScratchF32.AllocN(st3Len)
	ws.scratchPitchEnergySt3 = ws.encScratchF32.AllocN(st3Len)
	ws.scratchBurgResult = ws.encScratchF32.AllocN(maxLPCOrder)
	ws.scratchPitchInput32 = ws.encScratchF32.AllocN(maxPitchWinLen)
	ws.scratchPitchWsig32 = ws.encScratchF32.AllocN(maxPitchWinLen)
	ws.scratchLtpResF32 = ws.encScratchF32.AllocN(maxLtpResLen)
	ws.scratchLpcResF32 = ws.encScratchF32.AllocN(maxLtpResLen)
	ws.scratchLpcX = ws.encScratchF32.AllocN(xBufLen)
	ws.scratchLpcResidual = ws.encScratchF32.AllocN(maxLtpResLen)
	ws.frameF32 = ws.encScratchF32.AllocN(maxFrameLength)

	// detectPitch reads the LTP memory and the frame, 40 ms at 16 kHz.
	const maxPitchFrameLen = (peLTPMemLengthMS + maxNbSubfr*peSubfrLengthMS) * maxFsKHz
	// silk_VAD_GetSA_Q8 decimates a frame into 5/4 of its length.
	const vadScratchLen = maxFrameLength + maxFrameLength/4

	// Carve all int16 scratch from one contiguous noscan arena.
	ws.encScratchI16.Ensure(
		maxPitchFrameLen + maxPitchFrameLen/2 + maxPitchFrameLen/4 +
			dCompLen + maxFrameLength + maxNbSubfr*maxShapeLpcOrder +
			maxNbSubfr*ltpOrderConst + 2*maxLPCOrder + vadScratchLen,
	)
	ws.scratchFrame16Fix = ws.encScratchI16.AllocN(maxPitchFrameLen)
	ws.scratchFrame8Fix = ws.encScratchI16.AllocN(maxPitchFrameLen / 2)
	ws.scratchFrame4Fix = ws.encScratchI16.AllocN(maxPitchFrameLen / 4)
	ws.scratchDComp = ws.encScratchI16.AllocN(dCompLen)
	ws.scratchInputQ0 = ws.encScratchI16.AllocN(maxFrameLength)
	ws.scratchArShpQ13 = ws.encScratchI16.AllocN(maxNbSubfr * maxShapeLpcOrder)
	ws.scratchLtpCoefQ14 = ws.encScratchI16.AllocN(maxNbSubfr * ltpOrderConst)
	ws.scratchPredCoefQ12 = ws.encScratchI16.AllocN(2 * maxLPCOrder)
	ws.vadScratch = ws.encScratchI16.AllocN(vadScratchLen)

	// Carve all int32 scratch from one contiguous noscan arena.
	ws.encScratchI32.Ensure(
		maxFrameLength + 2*maxIter + maxLPCOrder + (maxPitchFrameLen + 4) +
			peDSrchLength + maxNbSubfr + 7*maxNbSubfr + maxLPCOrder,
	)
	ws.scratchAbsPulses = ws.encScratchI32.AllocN(maxFrameLength)
	ws.scratchSumPulses = ws.encScratchI32.AllocN(maxIter)
	ws.scratchNRshifts = ws.encScratchI32.AllocN(maxIter)
	ws.scratchResampler = ws.encScratchI32.AllocN(maxPitchFrameLen + 4)
	ws.scratchDSrch = ws.encScratchI32.AllocN(peDSrchLength)
	ws.scratchPitchLags = ws.encScratchI32.AllocN(maxNbSubfr)
	ws.scratchLsfResiduals = ws.encScratchI32.AllocN(maxLPCOrder)

	return ws
}

// silkInternalRatesHz lists the internal sampling rates SILK codes at.
var silkInternalRatesHz = [...]int{8000, 12000, 16000}

// Reserve sizes the workspace and the input resamplers of every channel, so
// that no later Encode call grows them. See EncodeWorkspace.Reserve.
func (s *PacketEncoder) Reserve(apiFsHz, frameSize, maxPayloadBytes int) {
	s.ws.Reserve(apiFsHz, frameSize, maxPayloadBytes)
	for _, enc := range s.state {
		if enc == nil {
			continue
		}
		enc.reserveFixed(maxPayloadBytes)
		// setupResamplers initializes the resampler of an encoder that has no
		// internal rate yet, so its state is free to size buffers with.
		if enc.fsKHz != 0 {
			continue
		}
		for _, fsHz := range silkInternalRatesHz {
			enc.resampler.init(apiFsHz, fsHz, true)
		}
	}
}

// Reserve sizes the buffers whose length depends on the API sampling rate or on
// the packet for frameSize samples per channel at apiFsHz and range
// coder buffers of up to maxPayloadBytes, so that no later Encode call grows them.
func (ws *EncodeWorkspace) Reserve(apiFsHz, frameSize, maxPayloadBytes int) {
	// silk_setup_resamplers buffers bufLengthMs of x_buf.
	const bufLengthMs = maxNbSubfr*5<<1 + laShapeMs
	ensureInt16Slice(&ws.xBufFix, bufLengthMs*maxFsKHz)
	ensureInt16Slice(&ws.xBufAPI, bufLengthMs*(apiFsHz/1000))
	for _, fsHz := range silkInternalRatesHz {
		ws.xBufAPIResample.init(fsHz, apiFsHz, false)
	}
	// silk_Encode buffers the input of a whole packet, at most 60 ms.
	ensureInt16Slice(&ws.buf, min(frameSize, 60*(apiFsHz/1000)))
	ensureInt16Slice(&ws.stereoScratch.slab, maxFrameLength+2+4*maxFrameLength)
	ensureByteSlice(&ws.scratchEcBufCopy, maxPayloadBytes)
}
