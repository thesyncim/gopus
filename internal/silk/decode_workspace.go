package silk

import "github.com/thesyncim/gopus/internal/plc"

const (
	// maxPacketNativeSamples is the longest SILK packet, 60 ms, at 16 kHz.
	maxPacketNativeSamples = maxFramesPerPacket * maxFrameLength

	// Work buffers of a resampler taking the 16 kHz internal rate to or from
	// the API rate: silk_resampler_private_IIR_FIR's buf and
	// silk_resampler_private_down_FIR's buf (silk/resampler_private.h).
	maxResamplerBatch    = resamplerMaxBatchSizeMs * maxFsKHz
	maxResamplerIIRFIR   = 2*maxResamplerBatch + resamplerOrderFIR12
	maxResamplerDownFIR  = maxResamplerBatch + resamplerDownOrderFIR2
	maxResamplerInputLen = resamplerMaxFrameMs * maxFsKHz
)

// DecodeWorkspace is the working memory of the SILK decoder, the counterpart of
// the stack silk_Decode (silk/dec_API.c), silk_decode_frame
// (silk/decode_frame.c) and silk_resampler (silk/resampler.c) work on. A call
// writes every buffer before reading it, so the contents carry nothing from one
// call to the next: decoders that never run concurrently can share one.
type DecodeWorkspace struct {
	// native is nil in the builds whose decoders keep their own.
	native *nativeLowband

	// resampler holds the input, output and FIR buffers of one resampler per
	// channel, for API rates up to apiSampleRate. A stereo frame reads both
	// outputs together.
	resampler     [2][]int16
	apiSampleRate int

	// --- Pointer-free (noscan) tail ---

	resamplerFIR [maxResamplerDownFIR]int32

	pulses [maxFrameLength]int16 // one frame's excitation, rounded up to whole shell blocks

	// packet accumulates a packet that is not decoded in place: DecodeFEC
	// conceals frames without LBRR through native.mono, and DecodeFrame delays
	// its output.
	packet [maxPacketNativeSamples]int16

	resamplerIn [maxPacketNativeSamples]int16 // the frame delayed by one sample through sMid

	// midFrame and sideFrame are samplesOut1_tmp: a frame after the two samples
	// of history silk_stereo_MS_to_LR filters across. Concealment runs it over
	// a whole request.
	midFrame  [maxPacketNativeSamples + 2]int16
	sideFrame [maxPacketNativeSamples + 2]int16

	concealedQ0 [maxPacketNativeSamples]int16   // silk_PLC_conceal output
	mid         [maxPacketNativeSamples]float32 // decoded or concealed mono/mid signal
	side        [maxPacketNativeSamples]float32 // concealed side signal
	plc         plc.SILKPLCScratch
	cngSigQ14   [maxLPCOrder + maxPacketNativeSamples]int32 // silk_CNG's CNG_sig_Q14
}

// nativeLowband holds the last packet at the internal sample rate, before
// resampling. The gopus_dred and gopus_osce builds read it back through the
// LatestNative accessors, also on later calls, so there it belongs to the
// decoder; elsewhere it is part of the workspace.
type nativeLowband struct {
	mono  [maxPacketNativeSamples]int16
	left  [maxPacketNativeSamples]int16
	right [maxPacketNativeSamples]int16
	mid   [maxPacketNativeSamples]int16
}

// NewDecodeWorkspace returns a workspace for decoders with an API sample rate
// of at most sampleRate.
func NewDecodeWorkspace(sampleRate int) *DecodeWorkspace {
	ws := &DecodeWorkspace{}
	if !nativeLowbandCaptureEnabled {
		ws.native = &nativeLowband{}
	}
	ws.reserve(sampleRate)
	return ws
}

// reserve sizes the resampler buffers for sampleRate. Only a decoder that is
// switched to a higher rate than its workspace was made for makes them grow.
func (ws *DecodeWorkspace) reserve(sampleRate int) {
	if sampleRate <= ws.apiSampleRate {
		return
	}
	ws.apiSampleRate = sampleRate
	n := maxResamplerInputLen + resamplerMaxFrameMs*sampleRate/1000 + maxResamplerIIRFIR
	buf := make([]int16, 2*n)
	ws.resampler = [2][]int16{buf[:n:n], buf[n:]}
}
