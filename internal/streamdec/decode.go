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
	return d.decodePublicFloat32(data, pcm)
}

func (d *Decoder) decodeFloat32(data []byte, pcm []float32, clearSoftClipOnPacket bool) (int, error) {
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

	tocValue, frameCount, err := opuspacket.FrameCount(data)
	if err != nil {
		return 0, err
	}
	toc := &tocValue
	frameCode := data[0] & 0x03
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
		// libopus parses the complete packet before it checks the output
		// capacity. Keep malformed framing ahead of ErrBufferTooSmall while
		// limiting this extra parse to the rejected-buffer path.
		if err := opuspacket.ValidateFraming(data); err != nil {
			return 0, err
		}
		return 0, ErrBufferTooSmall
	}

	if extsupport.DREDRuntime && dredPossible && d.DREDCachedPayloadActive() {
		d.invalidateDREDPayloadState()
	}

	if d.beginDREDRawMonoFrameCapture(toc.Mode) {
		return d.decodePacketFloat32Captured(data, pcm, toc, frameCode, frameSize, totalSamples, dredPossible, clearSoftClipOnPacket)
	}
	return d.decodePacketFloat32(data, pcm, toc, frameCode, frameSize, totalSamples, dredPossible, clearSoftClipOnPacket)
}

// decodePacketFloat32Captured is decodePacketFloat32 inside a DRED raw mono
// frame capture, which it ends once the packet is decoded. The capture's defer
// lives here so decodeFloat32 itself carries no defer.
func (d *Decoder) decodePacketFloat32Captured(data []byte, pcm []float32, toc *opuspacket.TOC, frameCode byte, frameSize, totalSamples int, dredPossible, clearSoftClipOnPacket bool) (int, error) {
	defer d.endDREDRawMonoFrameCapture()
	return d.decodePacketFloat32(data, pcm, toc, frameCode, frameSize, totalSamples, dredPossible, clearSoftClipOnPacket)
}

// decodePacketFloat32 decodes the frames of a validated packet into pcm and
// updates the per-packet decoder state.
func (d *Decoder) decodePacketFloat32(data []byte, pcm []float32, toc *opuspacket.TOC, frameCode byte, frameSize, totalSamples int, dredPossible, clearSoftClipOnPacket bool) (int, error) {
	channels := int(d.channels)
	if frameCode == 0 {
		// libopus opus_packet_parse_impl (src/opus.c): non-self-delimited last
		// frame must not exceed 1275 bytes ("last_size > 1275 → OPUS_INVALID_PACKET").
		// For code-0 the only frame fills all of data[1:].
		if len(data)-1 > opuspacket.MaxFrameBytes {
			return 0, opuspacket.ErrInvalidPacket
		}
		_, err := d.DecodeOpusFrameIntoWithQEXT(
			pcm,
			data[1:],
			frameSize,
			frameSize,
			toc.Mode,
			toc.Bandwidth,
			toc.Stereo,
			nil,
		)
		if err != nil {
			return 0, err
		}
		d.PrevPacketStereo = toc.Stereo
	} else {
		_, err := d.decodeMultiFrameFloat32(pcm, data, toc, frameCode, frameSize)
		if err != nil {
			return 0, err
		}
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
	d.LastDataLen = int32(len(data))

	d.clearFECState()

	if dredPossible {
		if d.DREDPayloadScannerActive() {
			d.maybeCacheDREDPayload(data)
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

func (d *Decoder) decodeMultiFrameFloat32(pcm []float32, data []byte, toc *opuspacket.TOC, frameCode byte, frameSize int) (int, error) {
	channels := int(d.channels)
	offsetSamples := 0
	var qextPayloads decoderQEXTPayloads
	decodeFrame := func(frameIndex int, frameData []byte) error {
		var qextPayload []byte
		if extsupport.QEXT && !d.ignoreExtensions {
			qextPayload = qextPayloads.frame(frameIndex)
		}
		n, err := d.DecodeOpusFrameIntoWithQEXT(
			pcm[offsetSamples*channels:],
			frameData,
			frameSize,
			frameSize,
			toc.Mode,
			toc.Bandwidth,
			toc.Stereo,
			qextPayload,
		)
		if err != nil {
			return err
		}
		offsetSamples += n
		d.PrevPacketStereo = toc.Stereo
		return nil
	}

	switch frameCode {
	case 1:
		frameDataLen := len(data) - 1
		if frameDataLen%2 != 0 {
			return 0, opuspacket.ErrInvalidPacket
		}
		frameLen := frameDataLen / 2
		// libopus opus_packet_parse_impl (src/opus.c): the implicit (CBR) per-frame
		// size is not coded, so it can exceed 1275; reject when last_size = len/2
		// > 1275 ("last_size > 1275 → OPUS_INVALID_PACKET").
		if frameLen > opuspacket.MaxFrameBytes {
			return 0, opuspacket.ErrInvalidPacket
		}
		offset := 1
		for i := range 2 {
			if offset+frameLen > len(data) {
				return 0, opuspacket.ErrInvalidPacket
			}
			if err := decodeFrame(i, data[offset:offset+frameLen]); err != nil {
				return 0, err
			}
			offset += frameLen
		}
	case 2:
		if len(data) < 2 {
			return 0, opuspacket.ErrTooShort
		}
		frame1Len, bytesRead, err := opuspacket.ParseFrameLength(data, 1)
		if err != nil {
			return 0, err
		}
		headerLen := 1 + bytesRead
		frame2Len := len(data) - headerLen - frame1Len
		if frame2Len < 0 {
			return 0, opuspacket.ErrInvalidPacket
		}
		if headerLen+frame1Len > len(data) {
			return 0, opuspacket.ErrInvalidPacket
		}
		// libopus opus_packet_parse_impl (src/opus.c): non-self-delimited last
		// frame must not exceed 1275 bytes ("last_size > 1275 → OPUS_INVALID_PACKET").
		// For code-2 the last (second) frame is frame2Len.
		if frame2Len > opuspacket.MaxFrameBytes {
			return 0, opuspacket.ErrInvalidPacket
		}
		if err := decodeFrame(0, data[headerLen:headerLen+frame1Len]); err != nil {
			return 0, err
		}
		offset := headerLen + frame1Len
		if offset+frame2Len > len(data) {
			return 0, opuspacket.ErrInvalidPacket
		}
		if err := decodeFrame(1, data[offset:offset+frame2Len]); err != nil {
			return 0, err
		}
	case 3:
		if len(data) < 2 {
			return 0, opuspacket.ErrTooShort
		}
		frameCountByte := data[1]
		vbr := (frameCountByte & 0x80) != 0
		hasPadding := (frameCountByte & 0x40) != 0
		m := int(frameCountByte & 0x3F)
		if m == 0 || m > 48 {
			return 0, opuspacket.ErrInvalidFrameCount
		}

		offset := 2
		padding := 0

		if hasPadding {
			var err error
			offset, padding, err = opuspacket.ParseCode3Padding(data, offset)
			if err != nil {
				return 0, err
			}
			if extsupport.QEXT && !d.ignoreExtensions && toc.Mode != ModeSILK {
				qextPayloads.collect(data[len(data)-padding:], m, opuspacket.QEXTExtensionID)
			}
		}

		if vbr {
			var frameLens [48]int
			explicitTotal := 0
			for i := 0; i < m-1; i++ {
				frameLen, bytesRead, err := opuspacket.ParseFrameLength(data, offset)
				if err != nil {
					return 0, err
				}
				offset += bytesRead
				frameLens[i] = frameLen
				explicitTotal += frameLen
			}
			// opus_packet_parse_impl validates every length before opus_decode
			// advances any frame state, including the implicit final length.
			lastFrameLen := len(data) - offset - padding - explicitTotal
			if lastFrameLen < 0 || lastFrameLen > opuspacket.MaxFrameBytes {
				return 0, opuspacket.ErrInvalidPacket
			}
			frameLens[m-1] = lastFrameLen
			frameDataOffset := offset
			for i := range m {
				frameLen := frameLens[i]
				if err := decodeFrame(i, data[frameDataOffset:frameDataOffset+frameLen]); err != nil {
					return 0, err
				}
				frameDataOffset += frameLen
			}
		} else {
			frameDataLen := len(data) - offset - padding
			if frameDataLen < 0 {
				return 0, opuspacket.ErrInvalidPacket
			}
			if frameDataLen%m != 0 {
				return 0, opuspacket.ErrInvalidPacket
			}
			frameLen := frameDataLen / m
			// libopus opus_packet_parse_impl (src/opus.c): for the implicit CBR
			// framing the per-frame size (applied to all frames) is not coded, so
			// it can exceed 1275; reject when last_size = len/count > 1275.
			if frameLen > opuspacket.MaxFrameBytes {
				return 0, opuspacket.ErrInvalidPacket
			}
			for i := range m {
				if offset+frameLen > len(data)-padding {
					return 0, opuspacket.ErrInvalidPacket
				}
				if err := decodeFrame(i, data[offset:offset+frameLen]); err != nil {
					return 0, err
				}
				offset += frameLen
			}
		}
	}

	return offsetSamples, nil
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
