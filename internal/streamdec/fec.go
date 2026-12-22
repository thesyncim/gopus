package streamdec

import (
	"github.com/thesyncim/gopus/internal/celt"
	"github.com/thesyncim/gopus/internal/extsupport"
	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/internal/silk"
)

// FECState is the packet staged for the current decode_fec call.
type FECState struct {
	Data       []byte // payload of the packet's first frame; aliases the caller's packet
	FrameSize  int
	FrameCount int
	Mode       Mode
	Bandwidth  Bandwidth
	Stereo     bool
	Valid      bool
}

func (d *Decoder) decodePLCForFEC(pcm []float32, frameSize int) (int, error) {
	packetFrameSize := int(d.LastFrameSize)
	if packetFrameSize <= 0 {
		packetFrameSize = frameSize
	}
	mode := d.PrevMode
	if d.PrevRedundancy {
		// libopus opus_decode_frame selects CELT PLC when the preceding Hybrid
		// frame ends with CELT redundancy, even though prev_mode remains Hybrid.
		mode = ModeCELT
	}
	// opus_decode_native falls back to ordinary NULL-packet decoding when FEC
	// is unavailable. Preserve SILK's active rate and channel layout even when
	// a DTX packet's TOC differs (src/opus_decoder.c: opus_decode_frame).
	return d.DecodePLCForFECWithState(pcm, frameSize, PLCDecodeState{
		PacketFrameSize: packetFrameSize,
		Mode:            mode,
		Bandwidth:       d.LastBandwidth,
		PacketStereo:    d.PrevPacketStereo,
		UseDecoderState: true,
	})
}

func (d *Decoder) DecodePLCForFECWithState(pcm []float32, frameSize int, state PLCDecodeState) (int, error) {
	channels := int(d.channels)
	if state.PacketFrameSize <= 0 {
		state.PacketFrameSize = frameSize
	}
	if extsupport.DREDRuntime && (state.Mode == ModeSILK || state.Mode == ModeHybrid) {
		if d.beginDREDRawMonoFrameCapture(state.Mode) {
			defer d.endDREDRawMonoFrameCapture()
		}
	}
	usedNeuralConcealment := false
	var n int
	var err error
	n, usedNeuralConcealment, err = d.decodeNeuralPLCInto(pcm, frameSize, state, true)
	if err != nil {
		return 0, err
	}
	// FEC fallback has no DRED sidecar. Public loss uses the model-gated PLC
	// path, and cached DRED features are consumed only by explicit DRED decode.
	if !usedNeuralConcealment {
		n, err = d.decodePLCChunksInto(pcm, frameSize, state)
	}
	if err != nil {
		return 0, err
	}
	frameSize = n
	d.applyOutputGain(pcm[:frameSize*channels])
	d.LastFrameSize = int32(state.PacketFrameSize)
	d.State.LastPacketDuration = int32(frameSize)
	d.LastDataLen = 0
	if extsupport.DREDRuntime && !usedNeuralConcealment && d.DREDGoodPacketMarkerActive() {
		d.markDREDConcealed()
	}
	return frameSize, nil
}

// decodeNeuralPLCInto selects the libopus loss path for the current mode. FEC
// recursion can also enter SILK deep PLC below complexity 5 when queued FEC
// features remain; ordinary public loss uses only the complexity gate.
func (d *Decoder) decodeNeuralPLCInto(pcm []float32, frameSize int, state PLCDecodeState, allowQueuedFEC bool) (int, bool, error) {
	if !extsupport.DREDRuntime || d == nil || d.channels < 1 || d.channels > 2 ||
		!d.DREDNeuralConcealmentAvailable() {
		return 0, false, nil
	}
	deepPLCEnabled := d.complexity >= 5
	if allowQueuedFEC && (state.Mode == ModeSILK || state.Mode == ModeHybrid) && d.dredFECFeaturesQueued() {
		deepPLCEnabled = true
	}
	if !deepPLCEnabled {
		return 0, false, nil
	}
	switch state.Mode {
	case ModeSILK, ModeHybrid:
		return d.decodeSILKNeuralPLCInto(pcm, frameSize, state)
	case ModeCELT:
		if d.complexity >= 5 {
			return d.decodeCELTNeuralPLCInto(pcm, frameSize, state)
		}
	}
	return 0, false, nil
}

// StoreFECData prepares the current packet's first-frame LBRR payload for one
// provided-packet decode_fec call.
func (d *Decoder) StoreFECData(data []byte, toc opuspacket.TOC, frameCount, frameSize int) {
	if !opuspacket.HasLBRR(data, toc) {
		d.clearFECState()
		return
	}
	d.storeFECDataForDecode(data, toc, frameCount, frameSize)
}

// opus_decode_frame passes a SILK or Hybrid packet to silk_Decode with
// lostFlag=FLAG_DECODE_LBRR even when every LBRR flag is zero. SILK parses the
// packet header and then conceals the absent LBRR frame, updating its packet
// cadence and resampler state. Keep that packet available for this decode call.
func (d *Decoder) storeFECDataForDecode(data []byte, toc opuspacket.TOC, frameCount, frameSize int) {
	d.FEC = FECState{
		Data:       data,
		FrameSize:  frameSize,
		FrameCount: frameCount,
		Mode:       toc.Mode,
		Bandwidth:  toc.Bandwidth,
		Stereo:     toc.Stereo,
		Valid:      true,
	}
}

// DecodeFECFrame decodes LBRR data from the stored FEC packet.
// This is used to recover a lost frame using forward error correction.
func (d *Decoder) DecodeFECFrame(pcm []float32, requestedFrameSize int) (int, error) {
	if !d.FEC.Valid {
		return 0, errNoFECData
	}
	channels := int(d.channels)

	packetFrameSize := d.FEC.FrameSize
	if packetFrameSize <= 0 {
		packetFrameSize = int(d.LastFrameSize)
	}
	if packetFrameSize <= 0 {
		packetFrameSize = int(d.sampleRate) / 50
	}
	if packetFrameSize > d.maxPacketSamples {
		return 0, ErrPacketTooLarge
	}

	frameSize := requestedFrameSize
	if frameSize <= 0 {
		frameSize = packetFrameSize
	}

	needed := frameSize * channels
	if len(pcm) < needed {
		return 0, ErrBufferTooSmall
	}

	if frameSize < packetFrameSize {
		d.clearFECState()
		return d.decodePLCForFEC(pcm, frameSize)
	}

	prefixSize := frameSize - packetFrameSize
	captureMode := d.FEC.Mode
	if prefixSize > 0 && (d.PrevMode == ModeSILK || d.PrevMode == ModeHybrid) {
		captureMode = d.PrevMode
	}
	if extsupport.DREDRuntime {
		if d.beginDREDRawMonoFrameCapture(captureMode) {
			defer d.endDREDRawMonoFrameCapture()
		}
	}

	if prefixSize > 0 {
		prefixPacketFrameSize := int(d.LastFrameSize)
		if prefixPacketFrameSize <= 0 {
			prefixPacketFrameSize = packetFrameSize
		}
		prefixState := PLCDecodeState{
			PacketFrameSize: prefixPacketFrameSize,
			Mode:            d.PrevMode,
			Bandwidth:       d.LastBandwidth,
			PacketStereo:    d.PrevPacketStereo,
			UseDecoderState: true,
		}
		n, usedNeuralConcealment, err := d.decodeNeuralPLCInto(pcm, prefixSize, prefixState, true)
		if err != nil {
			return 0, err
		}
		if !usedNeuralConcealment {
			n, err = d.decodePLCChunksInto(pcm, prefixSize, prefixState)
		}
		if err != nil {
			return 0, err
		}
		if n != prefixSize {
			return 0, ErrInvalidFrameSize
		}
	}

	fecPCM := pcm[prefixSize*channels:]

	n, err := d.decodeLBRRFrames(fecPCM, packetFrameSize)
	if err != nil {
		return 0, err
	}
	frameSize = prefixSize + n
	if extsupport.DREDRuntime {
		if d.DREDGoodPacketMarkerActive() {
			if r := d.DREDRecoveryState(); r != nil && d.DREDNeuralModelsLoaded() {
				r.Recovery = 0
			}
			d.MarkDREDUpdatedPCM(pcm[:frameSize*channels], frameSize, d.FEC.Mode)
		}
	}
	d.applyOutputGain(pcm[:frameSize*channels])

	// opus_decode_frame treats payloads of at most one byte as PLC, so its
	// previous mode remains the concealment mode even though opus_decode_native
	// selected the packet mode before entering the frame decoder.
	if len(d.FEC.Data) > 1 {
		d.PrevMode = d.FEC.Mode
		d.PrevRedundancy = false
		d.HaveDecoded = true
	}
	d.LastPacketMode = d.FEC.Mode
	d.LastBandwidth = d.FEC.Bandwidth
	d.BandwidthKnown = true
	d.PrevPacketStereo = d.FEC.Stereo
	d.LastFrameSize = int32(packetFrameSize)
	d.State.LastPacketDuration = int32(frameSize)
	d.LastDataLen = int32(len(d.FEC.Data))

	d.clearFECState()

	return frameSize, nil
}

func (d *Decoder) clearFECState() {
	d.FEC = FECState{Mode: ModeHybrid, Bandwidth: BandwidthFullband}
}

// decodeLBRRFrames decodes LBRR (FEC) data from the stored packet.
func (d *Decoder) decodeLBRRFrames(pcm []float32, frameSize int) (int, error) {
	if len(d.FEC.Data) <= 1 {
		state := PLCDecodeState{
			PacketFrameSize: frameSize,
			Mode:            d.FEC.Mode,
			Bandwidth:       d.FEC.Bandwidth,
			PacketStereo:    d.FEC.Stereo,
			UseDecoderState: true,
		}
		n, usedNeuralConcealment, err := d.decodeNeuralPLCInto(pcm, frameSize, state, true)
		if err != nil || usedNeuralConcealment {
			return n, err
		}
		return d.decodePLCChunksInto(pcm, frameSize, state)
	}
	switch d.FEC.Mode {
	case ModeSILK:
		return d.decodeSILKFEC(pcm, frameSize)
	case ModeHybrid:
		return d.decodeHybridFEC(pcm, frameSize)
	default:
		return 0, errNoFECData
	}
}

// fecFollowsCELT reports whether the FEC frame ends a run of CELT audio. A DTX
// packet changes the packet mode without producing audio, so this can hold
// after a SILK or Hybrid packet.
func (d *Decoder) fecFollowsCELT() bool {
	return d.HaveDecoded && d.PrevMode == ModeCELT
}

func (d *Decoder) decodeFECViaSILK(pcm []float32, frameSize int) (int, error) {
	if d.fecFollowsCELT() {
		d.SILK.Reset()
	}
	silkBW, ok := silk.BandwidthFromOpus(int(d.FEC.Bandwidth))
	if !ok {
		silkBW = silk.BandwidthWideband
	}
	if extsupport.OSCERuntime {
		d.installOSCELACESilkPostfilterHook(d.FEC.Mode, silkBW, d.FEC.Stereo)
		defer d.clearOSCELACESilkPostfilterHook()
	}
	if extsupport.DREDRuntime && d.beginDREDFECLowbandHook() {
		defer d.endHybridDREDLowbandHook()
	}
	// silk_Decode initializes channel_state[1] and resets the stereo
	// predictor/resampler when internal channel count grows from mono to stereo.
	// The regular frame path performs this setup before entering SILK; FEC can
	// arrive after a PLC prefix, so apply the transition here immediately before
	// decoding the redundant stereo frame.
	d.prepareStereoTransition(d.FEC.Stereo, silkBW)
	stereoToMono := d.SILK.ShouldUseStereoToMonoHistory(silkBW, !d.FEC.Stereo && d.SILK.InternalStereo())

	needed, err := d.SILK.DecodeFECInto(d.FEC.Data, silkBW, frameSize, d.FEC.Stereo, stereoToMono, int(d.channels), pcm)
	if err != nil {
		return 0, err
	}
	d.SILK.SetInternalStereo(d.FEC.Stereo)

	return needed, nil
}

// decodeSILKFEC decodes SILK LBRR data for FEC recovery.
func (d *Decoder) decodeSILKFEC(pcm []float32, frameSize int) (int, error) {
	n, err := d.decodeFECViaSILK(pcm, frameSize)
	if err != nil {
		return 0, err
	}
	if n != frameSize*int(d.channels) || !d.fixedCaptureSILKOutput(pcm[:n]) {
		d.markFixedUnhandled()
	}
	d.MainRange = d.SILK.FinalRange()
	var pcmTransition []float32
	if d.fecFollowsCELT() {
		pcmTransition, err = d.decodeCELTTransition(int(d.sampleRate)/200, frameSize)
		if err != nil {
			return 0, err
		}
	}
	d.CELT.SetBandwidth(celt.BandwidthFromOpusConfig(int(d.FEC.Bandwidth)))
	if err := d.applyFECHybridToSILKFade(pcm, frameSize); err != nil {
		return 0, err
	}
	if len(pcmTransition) > 0 {
		d.applyTransition(pcm, pcmTransition, frameSize, false)
	}
	d.RedundantRange = 0
	return frameSize, nil
}

// applyFECHybridToSILKFade mirrors opus_decode_frame's 2.5 ms CELT silence
// accumulation when a SILK FEC frame follows a Hybrid frame. The public FEC
// path decodes SILK directly, so it does not pass through the ordinary frame
// dispatcher that applies this CELT overlap fade.
func (d *Decoder) applyFECHybridToSILKFade(pcm []float32, frameSize int) error {
	if !d.HaveDecoded || d.PrevMode != ModeHybrid {
		return nil
	}

	fadeSamples := int(d.sampleRate) / 400
	channels := int(d.channels)
	if fadeSamples <= 0 || fadeSamples > frameSize || len(pcm) < fadeSamples*channels {
		return ErrInvalidFrameSize
	}

	// opus_decode_frame sets CELT's end band from the packet bandwidth, its
	// stream channel count from the packet TOC, and start band to zero before
	// decoding the 0xffff silence frame with celt_accum=1.
	celtBW := celt.BandwidthFromOpusConfig(int(d.FEC.Bandwidth))
	if !d.fixedAccumulateHybridToSILKFade(frameSize, fadeSamples, d.FEC.Stereo, celtBW) {
		d.markFixedUnhandled()
	}
	return d.CELT.AccumulateFrameWithPacketStereoAtAPIRate(
		celtSilenceFrame2B[:], fadeSamples, d.FEC.Stereo, pcm[:fadeSamples*channels],
	)
}

// decodeHybridFEC decodes Hybrid mode LBRR data for FEC recovery.
func (d *Decoder) decodeHybridFEC(pcm []float32, frameSize int) (int, error) {
	channels := int(d.channels)
	needed, err := d.decodeFECViaSILK(pcm, frameSize)
	if err != nil {
		return 0, err
	}

	var pcmTransition []float32
	if d.fecFollowsCELT() {
		pcmTransition, err = d.decodeCELTTransition(int(d.sampleRate)/200, frameSize)
		if err != nil {
			return 0, err
		}
	}
	celtBW := celt.BandwidthFromOpusConfig(int(d.FEC.Bandwidth))
	d.CELT.SetBandwidth(celtBW)
	if d.HaveDecoded && d.PrevMode != ModeHybrid && !d.PrevRedundancy {
		d.CELT.Reset()
		d.CELT.SetBandwidth(celtBW)
	}
	d.Hybrid.RecordPLCLoss()
	// libopus conceals at most a 20 ms CELT frame and accumulates it onto the
	// SILK LBRR output (celt_decode_with_ec(NULL, celt_accum=1)); samples past
	// 20 ms keep the SILK output alone. libopus src/opus_decoder.c:304,601 uses
	// F20=Fs/50 and passes the active CELT rate to PLC, so native 96 kHz CELT
	// receives a 96 kHz frame size. The fixed-point bridge below continues to
	// receive the equivalent 48 kHz frame size.
	celtFrameSize := min(d.frameSize48FromAPI(frameSize), 48000/50)
	celtAPIFrames := min(frameSize, celtFrameSize*int(d.sampleRate)/48000)
	fixedHybridFrame := d.fixedDecodeHybridFEC(pcm[:needed], frameSize, celtFrameSize, celtBW)
	if !fixedHybridFrame {
		d.markFixedUnhandled()
	}
	celtPLCFrameSize := celtFrameSize
	if d.is96kHz() {
		celtPLCFrameSize = celtAPIFrames
	}
	if err := d.CELT.DecodeHybridFECPLC(celtPLCFrameSize, pcm[:min(needed, celtAPIFrames*channels)]); err != nil {
		return 0, err
	}
	if len(pcmTransition) > 0 {
		d.applyTransition(pcm, pcmTransition, frameSize, fixedHybridFrame)
	}
	d.MainRange = d.CELT.FinalRange()
	d.RedundantRange = 0

	return frameSize, nil
}
