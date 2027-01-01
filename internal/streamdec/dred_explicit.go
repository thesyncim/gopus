//go:build gopus_osce || gopus_dred

package streamdec

import (
	internaldred "github.com/thesyncim/gopus/internal/dred"
	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/internal/silk"
)

// ProcessedDRED is a parsed and processed DRED payload (libopus OpusDRED after
// opus_dred_process). The zero value holds no payload.
type ProcessedDRED struct {
	Parsed  *internaldred.Parsed
	Decoded *internaldred.Decoded
}

func (d *Decoder) explicitDREDResultForDecode(dred ProcessedDRED) internaldred.Result {
	sampleRate := d.dredRuntimeSampleRate()
	if d == nil || dred.Decoded == nil || sampleRate <= 0 {
		return internaldred.Result{}
	}
	maxDREDSamples := d.maxCachedDREDSamples()
	if maxDREDSamples <= 0 {
		maxDREDSamples = internaldred.MaxLatents * internaldred.LatentSpanSamples(sampleRate)
	}
	return dred.Parsed.ForRequest(internaldred.Request{
		MaxDREDSamples: maxDREDSamples,
		SampleRate:     sampleRate,
	})
}

func (d *Decoder) QueueExplicitDREDRecovery(dred ProcessedDRED, dredOffsetSamples, frameSizeSamples int) internaldred.FeatureWindow {
	r := d.DREDRecoveryState()
	if d == nil || r == nil || dred.Decoded == nil || frameSizeSamples <= 0 {
		return internaldred.FeatureWindow{}
	}
	initFrames := 0
	if r.PLC.Blend() == 0 {
		initFrames = 2
	}
	return internaldred.QueueProcessedFeaturesWithInitFrames(
		&r.PLC,
		d.explicitDREDResultForDecode(dred),
		dred.Decoded,
		dredOffsetSamples,
		frameSizeSamples,
		initFrames,
	)
}

// DecodeDRED conceals frameSizeSamples per channel from a processed DRED payload
// (opus_decoder_dred_decode_float).
func (d *Decoder) DecodeDRED(dred ProcessedDRED, dredOffsetSamples int, pcm []float32, frameSizeSamples int) (int, error) {
	if d == nil || dred.Decoded == nil {
		return 0, ErrInvalidArgument
	}
	if !d.DREDNeuralConcealmentReady() {
		return 0, ErrOptionalExtensionUnavailable
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	if r == nil || n == nil {
		return 0, ErrInvalidArgument
	}
	if frameSizeSamples <= 0 {
		return 0, ErrInvalidArgument
	}
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	lossQuantum := sampleRate / 400
	if channels <= 0 || lossQuantum <= 0 || frameSizeSamples < lossQuantum || frameSizeSamples%lossQuantum != 0 {
		return 0, ErrInvalidArgument
	}
	if frameSizeSamples > len(pcm)/channels {
		return 0, ErrBufferTooSmall
	}
	needed := frameSizeSamples * channels

	// Explicit DRED queues FEC features before concealment; analysis priming is
	// only for non-FEC neural PLC entry history.
	if d.PrevMode == ModeHybrid && channels >= 1 && channels <= 2 {
		return d.decodeExplicitHybridDREDFloat(dred, dredOffsetSamples, pcm[:needed], frameSizeSamples)
	}
	if d.PrevMode == ModeSILK && (channels == 1 || channels == 2) {
		// SILK-only previous mode: libopus runs the standard SILK PLC path
		// with lpcnet FEC features queued; the SILK DeepPLC hook produces
		// the 16 kHz neural concealment lowband and SILK upsamples to the
		// output rate. The neural runtime needs its 16 kHz PCM history
		// primed from the prior SILK decode so FARGAN/LPCNet enter with the
		// voiced trajectory rather than zeros.
		//
		// Stereo SILK DRED uses libopus's single LPCNetPLCState path: seed
		// from native SILK channel 0 and let SILK PLC/resampling emit the API
		// channels.
		return d.decodeExplicitSILKDREDFloat(dred, dredOffsetSamples, pcm[:needed], frameSizeSamples)
	}
	return d.decodeExplicitDRED48kNeuralFloat(dred, dredOffsetSamples, pcm[:needed], frameSizeSamples)
}

func (d *Decoder) decodeExplicitDRED48kNeuralFloat(dred ProcessedDRED, dredOffsetSamples int, pcm []float32, frameSizeSamples int) (int, error) {
	if d == nil {
		return 0, ErrInvalidArgument
	}
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	if channels <= 0 || frameSizeSamples <= 0 || frameSizeSamples > len(pcm)/channels {
		return 0, ErrBufferTooSmall
	}
	needed := frameSizeSamples * channels
	d.QueueExplicitDREDRecovery(dred, dredOffsetSamples, frameSizeSamples)
	// Standalone DRED has already queued its parsed features. Keep cached
	// sidecar scheduling out of this path so it cannot replace the explicit
	// queue with state from the previous decoded packet.
	if d.CELT != nil && !d.CELT.LastPLCFrameWasNeural() {
		d.PrimeDREDCELTEntryHistory(d.PrevMode, false)
	}

	chunkLimit := sampleRate / 25 * 3
	if chunkLimit <= 0 || frameSizeSamples <= chunkLimit {
		if !d.applyDREDNeuralConcealment48kMono(pcm[:needed], frameSizeSamples) {
			return 0, opuspacket.ErrInvalidPacket
		}
	} else {
		remaining := frameSizeSamples
		offset := 0
		for remaining > 0 {
			chunk := nextPLCChunkSamples(sampleRate, d.PrevMode, remaining)
			if chunk <= 0 {
				return 0, opuspacket.ErrInvalidPacket
			}
			start := offset * channels
			end := start + chunk*channels
			if end > len(pcm) || !d.applyDREDNeuralConcealment48kMono(pcm[start:end], chunk) {
				packetFrameSize := d.LastFrameSize
				if packetFrameSize <= 0 {
					packetFrameSize = int32(chunk)
				}
				n, err := d.decodePLCChunksInto(pcm[start:needed], remaining, PLCDecodeState{
					PacketFrameSize: int(packetFrameSize),
					Mode:            d.PrevMode,
					Bandwidth:       d.LastBandwidth,
					PacketStereo:    d.PrevPacketStereo,
					UseDecoderState: true,
				})
				if err != nil {
					return 0, err
				}
				remaining -= n
				break
			}
			offset += chunk
			remaining -= chunk
		}
		if remaining != 0 {
			return 0, opuspacket.ErrInvalidPacket
		}
	}
	d.applyOutputGain(pcm[:needed])
	d.LastFrameSize = int32(frameSizeSamples)
	d.State.LastPacketDuration = int32(frameSizeSamples)
	d.LastDataLen = 0
	return frameSizeSamples, nil
}

func (d *Decoder) decodeExplicitHybridDREDFloat(dred ProcessedDRED, dredOffsetSamples int, pcm []float32, frameSizeSamples int) (int, error) {
	if d == nil {
		return 0, ErrInvalidArgument
	}
	d.primeHybridDREDEntryHistory(frameSizeSamples)
	queued := d.QueueExplicitDREDRecovery(dred, dredOffsetSamples, frameSizeSamples)
	var lowbandSnapshot *silk.DeepPLCLowbandSnapshot
	hookInstalled := false
	if d.DREDNeuralConcealmentAvailable() && d.SILK != nil {
		snapshot := &d.reserveDREDStorage().lowbandSnapshot
		if d.SILK.SnapshotDeepPLCLowbandMono(snapshot) {
			lowbandSnapshot = snapshot
		}
		hookInstalled = d.beginHybridDREDLowbandHook()
	}
	if hookInstalled {
		defer d.endHybridDREDLowbandHook()
	}
	n, err := d.decodePLCChunksInto(pcm, frameSizeSamples, PLCDecodeState{
		PacketFrameSize: frameSizeSamples,
		Mode:            d.PrevMode,
		Bandwidth:       d.LastBandwidth,
		PacketStereo:    d.PrevPacketStereo,
		UseDecoderState: true,
	})
	if err != nil {
		return 0, err
	}
	if d.deepPLCHookUsed {
		d.finishActiveDREDRecovery(n)
	} else if queued.NeededFeatureFrames > 0 || d.DREDRecoveryState() != nil {
		d.advanceHybridDREDLowbandState(n, lowbandSnapshot)
	}
	d.applyOutputGain(pcm[:n*int(d.channels)])
	d.LastFrameSize = int32(n)
	d.State.LastPacketDuration = int32(n)
	d.LastDataLen = 0
	return n, nil
}

func (d *Decoder) primeHybridDREDEntryHistory(frameSizeSamples int) {
	if d == nil || d.SILK == nil {
		return
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	if r == nil || n == nil || n.RawHistoryUpdated {
		return
	}
	if r.PLC.Blend() != 0 || r.PLC.FECReadPos() != 0 || r.PLC.FECFillPos() != 0 || r.PLC.FECSkip() != 0 {
		return
	}
	d.refreshDREDHistoryFromHybridDecoder(frameSizeSamples)
}

// decodeExplicitSILKDREDFloat mirrors libopus opus_decode_native()'s SILK-only
// DRED branch: queue lpcnet FEC features, prime the DeepPLC entry history from
// the prior SILK lowband decode, install the SILK DeepPLC hook so SILK PLC
// pulls neural concealment instead of running its classical periodic/random
// LPC concealment, then run standard SILK PLC via decodePLCChunksInto. SILK
// upsamples the neural lowband to the API sample rate using its existing
// resampler, matching libopus's `silk_Decode(lost_flag=1)` flow.
//
// Stereo SILK DRED still uses one LPCNetPLCState, as in opus_decoder.c. The
// entry history comes from native SILK channel 0, then normal SILK PLC and
// resampling produce the caller-visible channels.
func (d *Decoder) decodeExplicitSILKDREDFloat(dred ProcessedDRED, dredOffsetSamples int, pcm []float32, frameSizeSamples int) (int, error) {
	if d == nil {
		return 0, ErrInvalidArgument
	}
	d.PrimeExplicitSILKDREDEntryHistory()
	d.QueueExplicitDREDRecovery(dred, dredOffsetSamples, frameSizeSamples)
	hookInstalled := false
	if d.DREDNeuralConcealmentAvailable() && d.SILK != nil {
		hookInstalled = d.beginHybridDREDLowbandHook()
	}
	if hookInstalled {
		defer d.endHybridDREDLowbandHook()
	}
	n, err := d.decodePLCChunksInto(pcm, frameSizeSamples, PLCDecodeState{
		PacketFrameSize: frameSizeSamples,
		Mode:            d.PrevMode,
		Bandwidth:       d.LastBandwidth,
		PacketStereo:    d.PrevPacketStereo,
		UseDecoderState: true,
	})
	if err != nil {
		return 0, err
	}
	// libopus passes the single LPCNetPLCState only to SILK channel 0. If
	// the lowband hook fired, it already consumed the queued FEC features.
	// Older stereo paths that cannot fire the hook still need an explicit
	// state advance so retained lpcnet/FARGAN continuity matches libopus.
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	if d.deepPLCHookUsed {
		d.finishActiveDREDRecovery(n)
	} else if channels == 2 && n > 0 && sampleRate > 0 {
		// DRED neural concealment runs at 16 kHz; convert decoder-rate
		// samples to lpcnet 16 kHz sample count. Skip if the conversion
		// is non-integral or yields a non-FrameSize multiple.
		nativeSamples := n * 16000 / sampleRate
		if nativeSamples > 0 && n*16000%sampleRate == 0 {
			_ = d.generateDREDNeuralFrames16k(nil, nativeSamples)
		}
	}
	d.applyOutputGain(pcm[:n*channels])
	d.LastFrameSize = int32(n)
	d.State.LastPacketDuration = int32(n)
	d.LastDataLen = 0
	return n, nil
}

// decodeCELTNeuralPLCInto runs libopus FRAME_PLC_NEURAL concealment for a lost
// CELT/Hybrid frame on the public Decode(nil) path. libopus celt_decode_lost()
// (celt_decoder.c:727-735) selects FRAME_PLC_NEURAL whenever start==0, the
// lpcnet model is loaded, complexity>=5, plc_duration<80 and !skip_plc -- and it
// runs that pure LPCNet concealment regardless of whether any DRED packet was
// queued. opus_decode(NULL) passes dred==NULL, so the cached-DRED FEC feature
// feed (opus_decoder.c:736) is skipped: fec_fill_pos stays <= fec_read_pos and
// the FRAME_DRED branch is not taken. We mirror that here by priming the neural
// entry history but never queuing cached DRED features, so
// applyDREDNeuralConcealment48kMono runs the neural-PLC (not DRED) branch.
func (d *Decoder) decodeCELTNeuralPLCInto(pcm []float32, frameSizeSamples int, state PLCDecodeState) (int, bool, error) {
	if d == nil || d.sampleRate == 96000 || (state.Mode != ModeCELT && state.Mode != ModeHybrid) {
		return 0, false, nil
	}
	if d.channels < 1 || d.channels > 2 || d.CELT == nil || !d.DREDNeuralConcealmentAvailable() {
		return 0, false, nil
	}
	channels := int(d.channels)
	if frameSizeSamples <= 0 || frameSizeSamples > len(pcm)/channels {
		return 0, false, ErrBufferTooSmall
	}
	needed := frameSizeSamples * channels
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return 0, false, nil
	}
	sampleRate := int(d.sampleRate)
	// opus_decode_native() runs lost requests longer than F20 as a sequence
	// of at-most-20 ms opus_decode_frame() calls. The neural CELT state and
	// crossfade advance after each of those frames.
	chunkLimit := sampleRate / 50
	if chunkLimit <= 0 || frameSizeSamples <= chunkLimit {
		// Prime the neural entry history (no cached-DRED queue) then run a single
		// neural-PLC concealment frame.
		if !d.CELT.LastPLCFrameWasNeural() {
			d.PrimeDREDCELTEntryHistory(state.Mode, false)
		}
		if !d.applyDREDNeuralConcealment48kMono(pcm[:needed], frameSizeSamples) {
			return 0, false, nil
		}
		return frameSizeSamples, true, nil
	}
	remaining := frameSizeSamples
	offset := 0
	for remaining > 0 {
		chunk := nextPLCChunkSamples(sampleRate, state.Mode, remaining)
		if chunk <= 0 {
			return offset, false, nil
		}
		start := offset * channels
		end := start + chunk*channels
		if end > len(pcm) {
			return offset, false, nil
		}
		if !d.CELT.LastPLCFrameWasNeural() {
			d.PrimeDREDCELTEntryHistory(state.Mode, false)
		}
		if !d.applyDREDNeuralConcealment48kMono(pcm[start:end], chunk) {
			return offset, false, nil
		}
		offset += chunk
		remaining -= chunk
	}
	return frameSizeSamples, true, nil
}

func (d *Decoder) decodeSILKNeuralPLCInto(pcm []float32, frameSizeSamples int, state PLCDecodeState) (int, bool, error) {
	if d == nil || (state.Mode != ModeSILK && state.Mode != ModeHybrid) || d.SILK == nil || !d.DREDNeuralConcealmentAvailable() {
		return 0, false, nil
	}
	if d.channels < 1 || d.channels > 2 {
		return 0, false, nil
	}
	channels := int(d.channels)
	if frameSizeSamples <= 0 || frameSizeSamples > len(pcm)/channels {
		return 0, false, ErrBufferTooSmall
	}
	needed := frameSizeSamples * channels
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return 0, false, nil
	}
	if r := d.DREDRecoveryState(); r != nil &&
		r.PLC.Blend() == 0 &&
		r.PLC.FECReadPos() == 0 &&
		r.PLC.FECFillPos() == 0 &&
		r.PLC.FECSkip() == 0 {
		// Public Decode(nil) supplies no DRED feature queue, but main-model
		// neural PLC still starts from the SILK PLC state's retained PCM history.
		d.RefreshDREDHistoryFromSILKDecoder()
	}

	hookInstalled := d.beginHybridDREDLowbandHook()
	if hookInstalled {
		defer d.endHybridDREDLowbandHook()
	}
	n, err := d.decodePLCChunksInto(pcm[:needed], frameSizeSamples, state)
	if err != nil {
		return n, false, err
	}
	return n, d.deepPLCHookUsed, nil
}

// PrimeExplicitSILKDREDEntryHistory seeds the DRED neural concealment entry
// history from the SILK-only native lowband produced by the previous decode.
// Without this priming, the FARGAN renderer enters concealment with a zeroed
// PCM history and produces near-silent output instead of the voiced trajectory
// libopus emits. Mirrors the Hybrid priming flow but pulls the native PCM via
// silk.Decoder.LatestNativeMono() since the SILK-only path produces a full
// native lowband (not just the Hybrid lowband portion).
func (d *Decoder) PrimeExplicitSILKDREDEntryHistory() {
	if d == nil || d.SILK == nil {
		return
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	if r == nil || n == nil || n.RawHistoryUpdated {
		return
	}
	if r.PLC.Blend() != 0 || r.PLC.FECReadPos() != 0 || r.PLC.FECFillPos() != 0 || r.PLC.FECSkip() != 0 {
		return
	}
	d.RefreshDREDHistoryFromSILKDecoder()
}

// DecodeDREDInt24 is DecodeDRED with 24-bit-scale int32 output
// (opus_decoder_dred_decode24).
func (d *Decoder) DecodeDREDInt24(dred ProcessedDRED, dredOffsetSamples int, pcm []int32, frameSizeSamples int) (int, error) {
	if d == nil || dred.Decoded == nil {
		return 0, ErrInvalidArgument
	}
	if !d.DREDNeuralConcealmentReady() {
		return 0, ErrOptionalExtensionUnavailable
	}
	if frameSizeSamples <= 0 {
		return 0, ErrInvalidArgument
	}
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	lossQuantum := sampleRate / 400
	if channels <= 0 || lossQuantum <= 0 || frameSizeSamples < lossQuantum || frameSizeSamples%lossQuantum != 0 {
		return 0, ErrInvalidArgument
	}
	if frameSizeSamples > len(pcm)/channels {
		return 0, ErrBufferTooSmall
	}
	needed := frameSizeSamples * channels
	d.scratch.ensurePCM(needed)
	n, err := d.DecodeDRED(dred, dredOffsetSamples, d.scratch.PCM[:needed], frameSizeSamples)
	if err != nil {
		return 0, err
	}
	float32ToInt24Slice(pcm, d.scratch.PCM, n, channels)
	return n, nil
}
