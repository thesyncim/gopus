package streamdec

import (
	"github.com/thesyncim/gopus/internal/extsupport"
	"github.com/thesyncim/gopus/internal/opusmath"
	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/internal/silk"
)

// Decode decodes data into interleaved float32 PCM and returns the samples per
// channel (opus_decode_float). Empty data conceals len(pcm)/channels samples,
// which must be a positive multiple of 2.5 ms. It clears the int16 soft-clip
// history after a coded packet.
func (d *Decoder) Decode(data []byte, pcm []float32) (int, error) {
	if len(pcm) < int(d.channels) {
		// The public libopus wrappers reject frame_size <= 0 before packet parsing
		// (src/opus_decoder.c: opus_decode, opus_decode24, opus_decode_float).
		// gopus keeps ErrBufferTooSmall as its
		// empty-output facade result and returns before touching decoder state.
		return 0, ErrBufferTooSmall
	}
	if d.is96kHz() {
		return d.decode96kFloat32(data, pcm)
	}
	return d.decodePublicFloat32(data, false, pcm)
}

// decodeFloat32 is Decode without the soft-clip reset, unless
// clearSoftClipOnPacket is set.
func (d *Decoder) decodeFloat32(data []byte, pcm []float32, clearSoftClipOnPacket bool) (int, error) {
	return d.decodeFramedFloat32(data, false, pcm, clearSoftClipOnPacket)
}

// decodeFramedFloat32 is decodeFloat32 for a packet in standard or self-delimited
// framing (the self_delimited argument of opus_decode_native).
func (d *Decoder) decodeFramedFloat32(data []byte, selfDelimited bool, pcm []float32, clearSoftClipOnPacket bool) (int, error) {
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	dredPossible := false
	if extsupport.DREDRuntime {
		dredPossible = d.dredDecodeSidecarPossible()
	}

	if len(data) == 0 {
		return d.decodeLossFloat32(pcm, dredPossible)
	}

	if len(data) > d.maxPacketBytes {
		return 0, ErrPacketTooLarge
	}

	toc, frameCount, err := opuspacket.FrameCount(data)
	if err != nil {
		return 0, err
	}
	frameSize := opuspacket.SamplesPerFrame(data[0], sampleRate)
	totalSamples := frameSize * frameCount
	if totalSamples > d.maxPacketSamples {
		return 0, ErrPacketTooLarge
	}
	// opus_decode_native parses the whole packet before it checks the output
	// capacity and before any decoder state changes.
	var packet opuspacket.Packet
	if _, err := packet.Parse(data, selfDelimited); err != nil {
		return 0, err
	}
	if len(pcm) < totalSamples*channels {
		return 0, ErrBufferTooSmall
	}

	if extsupport.DREDRuntime && dredPossible && d.DREDCachedPayloadActive() {
		d.invalidateDREDPayloadState()
	}

	if d.beginDREDRawMonoFrameCapture(toc.Mode) {
		return d.decodePacketFloat32Captured(&packet, pcm, frameSize, dredPossible, clearSoftClipOnPacket)
	}
	return d.decodePacketFloat32(&packet, pcm, frameSize, dredPossible, clearSoftClipOnPacket)
}

// decodePacketFloat32Captured is decodePacketFloat32 inside a DRED raw mono
// frame capture, which it ends once the packet is decoded. The capture's defer
// lives here so decodeFramedFloat32 itself carries no defer.
func (d *Decoder) decodePacketFloat32Captured(packet *opuspacket.Packet, pcm []float32, frameSize int, dredPossible, clearSoftClipOnPacket bool) (int, error) {
	defer d.endDREDRawMonoFrameCapture()
	return d.decodePacketFloat32(packet, pcm, frameSize, dredPossible, clearSoftClipOnPacket)
}

// decodePacketFloat32 decodes the frames of a parsed packet into pcm and updates
// the per-packet decoder state.
func (d *Decoder) decodePacketFloat32(packet *opuspacket.Packet, pcm []float32, frameSize int, dredPossible, clearSoftClipOnPacket bool) (int, error) {
	channels := int(d.channels)
	toc := &packet.TOC
	totalSamples := frameSize * packet.FrameCount
	if err := d.decodePacketFrames(packet, pcm, frameSize); err != nil {
		return 0, err
	}

	// OSCE BWE transition bookkeeping: when the current packet does not
	// satisfy OSCE_MODE_SILK_BBWE (Hybrid or mono SILK NB/MB), clear the
	// previous-BWE-active flag so the next SILK WB packet does not
	// erroneously fade in. The SILK-only post-decode hook handles the
	// SILK -> SILK cross-fade itself; this catches Hybrid and CELT
	// transitions where the SILK helper is not invoked.
	if extsupport.OSCERuntime {
		d.osceBWEMarkInactiveIfModeIneligible(toc.Mode, toc.Bandwidth, pcm[:totalSamples*channels], totalSamples, toc.Stereo)
	}

	// OSCE LACE/NoLACE transition bookkeeping: clear the previous-LACE-
	// active flag when the current packet bypasses the postfilter (Hybrid
	// or CELT). Mirrors libopus `osce_reset` which gets called whenever
	// `osce_enhance_frame` exits early (e.g. fs_kHz != 16), priming the
	// reset counter so the next LACE-active frame runs the cross-fade.
	if extsupport.OSCERuntime {
		d.osceLACEMarkInactiveIfModeIneligible(toc.Mode, toc.Bandwidth)
	}

	d.LastFrameSize = int32(frameSize)
	d.State.LastPacketDuration = int32(totalSamples)
	d.LastBandwidth = toc.Bandwidth
	d.BandwidthKnown = true
	d.LastPacketMode = toc.Mode
	d.LastDataLen = int32(packet.Size)

	d.clearFECState()

	if dredPossible {
		if d.DREDPayloadScannerActive() {
			d.maybeCacheDREDPayload(packet)
		}
		if d.DREDGoodPacketMarkerActive() {
			if r := d.DREDRecoveryState(); r != nil && d.DREDNeuralModelsLoaded() {
				r.Recovery = 0
			}
			d.MarkDREDUpdatedPCM(pcm[:totalSamples*channels], totalSamples, toc.Mode)
		}
	}
	d.applyOutputGain(pcm[:totalSamples*channels])
	if clearSoftClipOnPacket {
		d.clearSoftClipMem()
	}
	return totalSamples, nil
}

// decodeLossFloat32 conceals one lost packet into pcm (decodeFloat32 with no
// data).
func (d *Decoder) decodeLossFloat32(pcm []float32, dredPossible bool) (int, error) {
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	frameSize, err := d.plcOutputFrameSize(len(pcm))
	if err != nil {
		return 0, err
	}
	packetFrameSize := int(d.LastFrameSize)
	if packetFrameSize <= 0 {
		packetFrameSize = frameSize
	}
	if d.PrevMode == ModeSILK || d.PrevMode == ModeHybrid {
		if d.beginDREDRawMonoFrameCapture(d.PrevMode) {
			defer d.endDREDRawMonoFrameCapture()
		}
	}
	// The public loss path passes no DRED feature queue to the codec.
	// libopus selects main-model neural PLC when deep PLC is enabled at
	// complexity 5 or higher; sidecar availability does not enable it.
	state := PLCDecodeState{
		PacketFrameSize: packetFrameSize,
		Mode:            d.PrevMode,
		Bandwidth:       d.LastBandwidth,
		PacketStereo:    d.PrevPacketStereo,
		UseDecoderState: true,
	}
	n, usedNeuralConcealment, err := d.decodeNeuralPLCInto(pcm, frameSize, state, false)
	if err != nil {
		return 0, err
	}
	// opus_decode(NULL,...) passes no DRED sidecar. Public loss follows the
	// selected PLC path, including neural concealment when its gates pass.
	// Cached DRED features are consumed only by explicit DRED decode.
	if !usedNeuralConcealment {
		n, err = d.decodePLCChunksInto(pcm, frameSize, state)
	}
	if err != nil {
		return 0, err
	}
	frameSize = n
	// libopus enables OSCE_MODE_SILK_BBWE during PLC whenever the
	// internal sample rate is 16 kHz and the API sample rate is 48 kHz
	// (`data == NULL` branch in opus_decoder.c). The gopus equivalent
	// gate uses the previous packet's mode/bandwidth as the BWE
	// eligibility signal: only SILK WB carries the 16 kHz internal SR
	// that BWE expects. Stereo and DRED neural concealment paths are
	// intentionally excluded so the BWE never overwrites richer
	// concealment output.
	//
	// LACE/NoLACE resets at each internal SILK loss boundary before CNG
	// and frame gluing. Optional BWE processes the resulting lowband here.
	if extsupport.OSCERuntime {
		packetStereoLocal := d.PrevPacketStereo
		if !usedNeuralConcealment && d.LastPacketMode == ModeSILK &&
			d.LastBandwidth == BandwidthWideband &&
			sampleRate == 48000 && d.osceBWEActive() {
			d.maybeApplyOSCEBWEPostSilk(pcm[:frameSize*channels], frameSize, ModeSILK, silk.BandwidthWideband, packetStereoLocal)
		}
	}
	d.applyOutputGain(pcm[:frameSize*channels])

	d.LastFrameSize = int32(packetFrameSize)
	d.State.LastPacketDuration = int32(frameSize)
	d.LastDataLen = 0
	if dredPossible && !usedNeuralConcealment && d.DREDGoodPacketMarkerActive() {
		d.markDREDConcealed()
	}
	return frameSize, nil
}

// decodePacketFrames decodes the frames of packet one after another into pcm.
func (d *Decoder) decodePacketFrames(packet *opuspacket.Packet, pcm []float32, frameSize int) error {
	toc := &packet.TOC
	var qextPayloads decoderQEXTPayloads
	hasQEXT := extsupport.QEXT && len(packet.Padding) != 0 && !d.ignoreExtensions && toc.Mode != ModeSILK
	if hasQEXT {
		qextPayloads.collect(packet.Padding, packet.FrameCount, opuspacket.QEXTExtensionID)
	}
	for i := range packet.FrameCount {
		var qextPayload []byte
		if hasQEXT {
			qextPayload = qextPayloads.frame(i)
		}
		n, err := d.DecodeOpusFrameIntoWithQEXT(pcm, packet.Frame(i), frameSize, frameSize,
			toc.Mode, toc.Bandwidth, toc.Stereo, qextPayload)
		if err != nil {
			return err
		}
		pcm = pcm[n*int(d.channels):]
		d.PrevPacketStereo = toc.Stereo
	}
	return nil
}

// DecodeWithFEC is Decode with opus_decode's decode_fec argument. When fec is
// true, data is the packet after a loss and len(pcm)/channels is the missing
// duration: the call recovers in-band FEC when present and conceals otherwise.
// It does not decode the packet's primary frames.
func (d *Decoder) DecodeWithFEC(data []byte, pcm []float32, fec bool) (int, error) {
	if len(pcm) < int(d.channels) {
		return 0, ErrBufferTooSmall
	}
	if !fec {
		return d.Decode(data, pcm)
	}
	return d.decodeFECPublicFloat32(data, pcm)
}

func (d *Decoder) decodeWithFECFloat32(data []byte, pcm []float32) (int, error) {
	sampleRate := int(d.sampleRate)

	if len(data) > 0 {
		if len(data) > d.maxPacketBytes {
			return 0, ErrPacketTooLarge
		}
		requestedFrameSize, err := d.requestedOutputFrameSize(len(pcm))
		if err != nil {
			return 0, err
		}
		// Match opus_decode_native in libopus src/opus_decoder.c: validate the
		// requested FEC duration before parsing the packet, then reject malformed
		// framing before attempting FEC or falling back to concealment.
		if err := opuspacket.ValidateFraming(data); err != nil {
			return 0, err
		}
		toc, frameCount, err := opuspacket.FrameCount(data)
		if err != nil {
			return 0, err
		}
		frameSize := toc.FrameSize
		if toc.Mode == ModeSILK || toc.Mode == ModeCELT || toc.Mode == ModeHybrid {
			frameSize = opuspacket.SamplesPerFrame(data[0], sampleRate)
		}
		if frameSize <= 0 {
			frameSize = int(d.LastFrameSize)
		}
		if frameSize <= 0 {
			frameSize = sampleRate / 50
		}

		prevPacketMode := d.LastPacketMode
		if requestedFrameSize < frameSize || toc.Mode == ModeCELT || prevPacketMode == ModeCELT {
			d.clearFECState()
			plcSize, err := d.plcOutputFrameSize(len(pcm))
			if err != nil {
				return 0, err
			}
			return d.decodePLCForFEC(pcm, plcSize)
		}
		if toc.Mode == ModeSILK || toc.Mode == ModeHybrid {
			firstFrameData, err := opuspacket.FirstFrame(data, toc)
			if err != nil {
				return 0, err
			}
			if !opuspacket.HasLBRR(firstFrameData, toc) {
				d.clearFECState()
				if extsupport.DREDRuntime && d.DREDCachedPayloadActive() {
					n, err := d.DecodePLCForFECWithState(pcm, requestedFrameSize, PLCDecodeState{
						PacketFrameSize: frameSize,
						Mode:            toc.Mode,
						Bandwidth:       toc.Bandwidth,
						PacketStereo:    toc.Stereo,
					})
					if err == nil {
						d.LastPacketMode = toc.Mode
					}
					return n, err
				}
				d.storeFECDataForDecode(firstFrameData, toc, frameCount, frameSize)
				n, err := d.DecodeFECFrame(pcm, requestedFrameSize)
				if err != nil {
					d.clearFECState()
					return 0, err
				}
				return n, nil
			}
			d.StoreFECData(firstFrameData, toc, frameCount, frameSize)
			if n, err := d.DecodeFECFrame(pcm, requestedFrameSize); err == nil {
				return n, nil
			}
			d.clearFECState()
		}
		n, err := d.DecodePLCForFECWithState(pcm, requestedFrameSize, PLCDecodeState{
			PacketFrameSize: frameSize,
			Mode:            toc.Mode,
			Bandwidth:       toc.Bandwidth,
			PacketStereo:    toc.Stereo,
		})
		if err == nil {
			d.LastPacketMode = toc.Mode
		}
		return n, err
	}

	d.clearFECState()
	frameSize, err := d.plcOutputFrameSize(len(pcm))
	if err != nil {
		return 0, err
	}
	return d.decodePLCForFEC(pcm, frameSize)
}

// DecodeInt16 is Decode with soft-clipped int16 output (opus_decode). Concealed
// audio is not soft-clipped.
func (d *Decoder) DecodeInt16(data []byte, pcm []int16) (int, error) {
	if len(pcm) < int(d.channels) {
		return 0, ErrBufferTooSmall
	}
	if d.is96kHz() {
		return d.decodeInt1696k(data, pcm)
	}
	d.beginFixedPacket()
	defer d.endFixedPacket()
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	if len(data) == 0 {
		frameSize, err := d.plcOutputFrameSize(len(pcm))
		if err != nil {
			return 0, err
		}

		needed := frameSize * channels
		d.scratch.ensurePCM(needed)
		n, err := d.decodeFloat32(data, d.scratch.PCM, false)
		if err != nil {
			return 0, err
		}
		// CELT-only packet loss is concealed bit-exact by the integer
		// FIXED_POINT path under -tags gopus_fixed_point; otherwise the float PLC
		// output is quantized without soft clip (concealed audio is never
		// clipped), matching the default build.
		d.fixedApplyDecodeGain(n * channels)
		if !d.fixedInt16PLCOutput(pcm, n, channels) {
			Float32ToInt16NoSoftClip(pcm, d.scratch.PCM, n, channels)
		}
		return n, nil
	}

	if len(data) > d.maxPacketBytes {
		return 0, ErrPacketTooLarge
	}

	if len(pcm) >= d.maxPacketSamples*channels {
		d.scratch.ensurePCM(d.maxPacketSamples * channels)
		n, err := d.decodeFloat32(data, d.scratch.PCM, false)
		if err != nil {
			return 0, err
		}
		d.fixedApplyDecodeGain(n * channels)
		d.finishInt16Output(pcm, d.scratch.PCM, n, channels)
		return n, nil
	}

	toc, frameCount, err := opuspacket.FrameCount(data)
	if err != nil {
		return 0, err
	}
	frameSize := toc.FrameSize
	if toc.Mode == ModeSILK || toc.Mode == ModeCELT || toc.Mode == ModeHybrid {
		frameSize = opuspacket.SamplesPerFrame(data[0], sampleRate)
	}
	totalSamples := frameSize * frameCount
	if totalSamples > d.maxPacketSamples {
		return 0, ErrPacketTooLarge
	}
	needed := totalSamples * channels
	if len(pcm) < needed {
		if err := opuspacket.ValidateFraming(data); err != nil {
			return 0, err
		}
		return 0, ErrBufferTooSmall
	}

	d.scratch.ensurePCM(needed)
	n, err := d.decodeFloat32(data, d.scratch.PCM, false)
	if err != nil {
		return 0, err
	}
	d.fixedApplyDecodeGain(n * channels)
	d.finishInt16Output(pcm, d.scratch.PCM, n, channels)
	return n, nil
}

// DecodeInt24 is Decode with 24-bit-scale int32 output (opus_decode24). The
// RES2INT24 conversion neither soft-clips nor saturates.
func (d *Decoder) DecodeInt24(data []byte, pcm []int32) (int, error) {
	if len(pcm) < int(d.channels) {
		return 0, ErrBufferTooSmall
	}
	if d.is96kHz() {
		return d.decodeInt2496k(data, pcm)
	}
	d.beginFixedPacket()
	defer d.endFixedPacket()
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	if len(data) == 0 {
		frameSize, err := d.plcOutputFrameSize(len(pcm))
		if err != nil {
			return 0, err
		}

		needed := frameSize * channels
		d.scratch.ensurePCM(needed)
		n, err := d.decodeFloat32(data, d.scratch.PCM, false)
		if err != nil {
			return 0, err
		}
		d.fixedApplyDecodeGain(n * channels)
		if !d.fixedInt24PLCOutput(pcm, n, channels) {
			float32ToInt24Slice(pcm, d.scratch.PCM, n, channels)
		}
		return n, nil
	}

	if len(data) > d.maxPacketBytes {
		return 0, ErrPacketTooLarge
	}

	if len(pcm) >= d.maxPacketSamples*channels {
		d.scratch.ensurePCM(d.maxPacketSamples * channels)
		// opus_decode24 disables output soft clipping and clears the int16
		// soft-clip history after a received packet. PLC returns before that
		// state update, so keep its separate path above unchanged.
		n, err := d.decodeFloat32(data, d.scratch.PCM, true)
		if err != nil {
			return 0, err
		}
		d.fixedApplyDecodeGain(n * channels)
		d.finishInt24Output(pcm, d.scratch.PCM, n, channels)
		return n, nil
	}

	toc, frameCount, err := opuspacket.FrameCount(data)
	if err != nil {
		return 0, err
	}
	frameSize := toc.FrameSize
	if toc.Mode == ModeSILK || toc.Mode == ModeCELT || toc.Mode == ModeHybrid {
		frameSize = opuspacket.SamplesPerFrame(data[0], sampleRate)
	}
	totalSamples := frameSize * frameCount
	if totalSamples > d.maxPacketSamples {
		return 0, ErrPacketTooLarge
	}
	needed := totalSamples * channels
	if len(pcm) < needed {
		if err := opuspacket.ValidateFraming(data); err != nil {
			return 0, err
		}
		return 0, ErrBufferTooSmall
	}

	d.scratch.ensurePCM(needed)
	n, err := d.decodeFloat32(data, d.scratch.PCM, true)
	if err != nil {
		return 0, err
	}
	d.fixedApplyDecodeGain(n * channels)
	d.finishInt24Output(pcm, d.scratch.PCM, n, channels)
	return n, nil
}

// float32ToInt24Slice converts n*channels float32 samples to int32 using the
// libopus 24-bit PCM conversion (RES2INT24 in arch.h for the float build).
func float32ToInt24Slice(dst []int32, src []float32, n, channels int) {
	if channels < 1 || n < 1 || len(src) == 0 || len(dst) == 0 {
		return
	}
	total := min(min(n*channels, len(src)), len(dst))
	if total <= 0 {
		return
	}
	for i := 0; i < total; i++ {
		dst[i] = opusmath.Float32ToInt24(src[i])
	}
}
