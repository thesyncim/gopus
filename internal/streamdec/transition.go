package streamdec

import (
	"github.com/thesyncim/gopus/internal/extsupport"
	"github.com/thesyncim/gopus/internal/opuspacket"
)

// decodeCELTToHybridTransition is decodeCELTTransition for a Hybrid frame whose
// integer highband hook is armed. opus_decode_frame does so after SILK
// decodes and before the CELT end band and state change.
func (d *Decoder) decodeCELTToHybridTransition(transSize, packetFrameSize int) ([]float32, error) {
	// The integer CELT decoder conceals here. The recursive float decode below
	// only fills the float transition buffer: it neither advances the integer
	// CELT state again nor declines the frame's integer output.
	d.fixedDecodeTransitionPLC(transSize)
	n, usedNeural, err := d.decodeCELTTransitionNeural(transSize, packetFrameSize)
	if err != nil {
		return nil, err
	}
	if !usedNeural {
		handled := d.fixedSnapshotHandled()
		suppressed := d.fixedSuppressCELTPLC(true)
		n, err = d.DecodeOpusFrameInto(d.scratch.transition, nil, transSize, packetFrameSize, d.PrevMode, d.LastBandwidth, d.PrevPacketStereo)
		d.fixedSuppressCELTPLC(suppressed)
		d.fixedRestoreHandled(handled)
		if err != nil {
			return nil, err
		}
	}
	return d.finishCELTTransition(n, usedNeural)
}

// decodeCELTTransition conceals transSize samples in the previous CELT mode for
// a SILK or FEC frame to fade from.
func (d *Decoder) decodeCELTTransition(transSize, packetFrameSize int) ([]float32, error) {
	fixedCursor := d.fixedOutputCursor()
	mainRange := d.MainRange
	n, usedNeural, err := d.decodeCELTTransitionNeural(transSize, packetFrameSize)
	if err != nil {
		return nil, err
	}
	if usedNeural {
		if extsupport.QEXT {
			if !d.decodeFixedQEXTCELTLostFrame(transSize) {
				d.markFixedUnhandled()
			}
		} else if !d.celtDecodeLostFixedAPIRate(transSize) {
			d.markFixedUnhandled()
		}
	} else {
		n, err = d.DecodeOpusFrameInto(d.scratch.transition, nil, transSize, packetFrameSize, d.PrevMode, d.LastBandwidth, d.PrevPacketStereo)
		if err != nil {
			return nil, err
		}
	}
	// The recursive PLC frame has its own zero range; the enclosing packet
	// reports the SILK range decoder's value.
	d.MainRange = mainRange
	if n < 0 || n*int(d.channels) > len(d.scratch.transition) {
		return nil, opuspacket.ErrInvalidPacket
	}
	d.fixedCaptureRecursiveTransition(fixedCursor, n*int(d.channels))
	return d.finishCELTTransition(n, usedNeural)
}

func (d *Decoder) decodeCELTTransitionNeural(transSize, packetFrameSize int) (int, bool, error) {
	if d.PrevMode != ModeCELT || d.complexity < 5 || !d.DREDNeuralConcealmentAvailable() {
		return 0, false, nil
	}
	d.prepareDREDHistoryForCELTTransition()
	return d.decodeCELTNeuralPLCInto(d.scratch.transition, transSize, PLCDecodeState{
		PacketFrameSize: packetFrameSize,
		Mode:            d.PrevMode,
		Bandwidth:       d.LastBandwidth,
		PacketStereo:    d.PrevPacketStereo,
		UseDecoderState: true,
	})
}

// finishCELTTransition applies decode_gain as the recursive
// opus_decode_frame(NULL) does; the enclosing frame applies it again after the
// fade.
func (d *Decoder) finishCELTTransition(n int, usedNeural bool) ([]float32, error) {
	pcm := d.scratch.transition[:n*int(d.channels)]
	if !usedNeural {
		d.applyOutputGain(pcm)
	}
	return pcm, nil
}

// applyTransition fades from the previous mode's concealment into the frame.
func (d *Decoder) applyTransition(out, pcmTransition []float32, frameSize int, fixedHybridFrame bool) {
	fs := int(d.sampleRate)
	channels := int(d.channels)
	f2_5 := fs / 400
	if fixedHybridFrame || d.fixedTransitionAvailable() {
		d.fixedApplyTransition(frameSize, frameSize, fs)
	} else {
		// The crossfade rewrites the float output after the main decode, so the
		// integer output no longer matches it.
		d.markFixedUnhandled()
	}
	if frameSize >= 2*f2_5 {
		overlap := f2_5 * channels
		copy(out[:overlap], pcmTransition[:overlap])
		SmoothFade(pcmTransition[overlap:], out[overlap:], out[overlap:], f2_5, channels, fs)
	} else {
		SmoothFade(pcmTransition, out, out, f2_5, channels, fs)
	}
}
