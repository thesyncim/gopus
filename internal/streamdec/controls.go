package streamdec

// Reset clears codec, packet, concealment, FEC, soft-clip and optional recovery
// history (OPUS_RESET_STATE). It keeps the configuration, controls and models.
func (d *Decoder) Reset() {
	d.pitchLagBeforeReset = int32(d.silkPitchLag())
	d.SILK.Reset()
	d.CELT.Reset()
	d.resetFixedCELT()
	d.resetFixedQEXTCELT()
	d.Hybrid.Reset()
	d.resetState()
	d.clearDREDPayloadState()
	d.resetDREDRuntimeState()
	d.resetDRED48kNeuralBridge()
	d.resetOSCELACEPostfilterState(d.channels == 2)
	d.resetOSCEBWEPostfilterState()
	d.clearFECState()
}

func (d *Decoder) clearSoftClipMem() {
	d.SoftClipMem[0] = 0
	d.SoftClipMem[1] = 0
}

// Channels returns the number of audio channels (1 or 2).
func (d *Decoder) Channels() int {
	return int(d.channels)
}

// SampleRate returns the sample rate in Hz.
func (d *Decoder) SampleRate() int {
	return int(d.sampleRate)
}

// MaxPacketSamples returns the limit on samples per channel in one coded packet.
func (d *Decoder) MaxPacketSamples() int {
	return d.maxPacketSamples
}

// MaxPacketBytes returns the limit on the length of one coded packet.
func (d *Decoder) MaxPacketBytes() int {
	return d.maxPacketBytes
}

// SetGain sets output gain in Q8 dB units (libopus OPUS_SET_GAIN semantics).
//
// Valid range is [-32768, 32767], where 256 = +1 dB and -256 = -1 dB.
func (d *Decoder) SetGain(gainQ8 int) error {
	if gainQ8 < -32768 || gainQ8 > 32767 {
		return ErrInvalidGain
	}
	d.decodeGainQ8 = int32(gainQ8)
	return nil
}

// Gain returns the current decoder output gain in Q8 dB units.
func (d *Decoder) Gain() int {
	return int(d.decodeGainQ8)
}

// SetPhaseInversionDisabled toggles CELT stereo phase inversion during decoding.
func (d *Decoder) SetPhaseInversionDisabled(disabled bool) {
	d.CELT.SetPhaseInversionDisabled(disabled)
	d.setFixedCELTPhaseInversionDisabled(disabled)
	d.setFixedQEXTPhaseInversionDisabled(disabled)
}

// PhaseInversionDisabled reports whether CELT stereo phase inversion is disabled.
func (d *Decoder) PhaseInversionDisabled() bool {
	return d.CELT.PhaseInversionDisabled()
}

// SetComplexity sets decoder complexity (0-10).
func (d *Decoder) SetComplexity(complexity int) error {
	if complexity < 0 || complexity > 10 {
		return ErrInvalidComplexity
	}
	if err := d.CELT.SetComplexity(complexity); err != nil {
		return err
	}
	if err := d.Hybrid.SetComplexity(complexity); err != nil {
		return err
	}
	d.complexity = int32(complexity)
	return nil
}

// Complexity returns the current decoder complexity setting.
func (d *Decoder) Complexity() int {
	return int(d.complexity)
}

// SetIgnoreExtensions controls whether packet-extension payloads supported by
// enabled optional features are used during decoding. Enabling it also clears
// any cached DRED payload. This mirrors libopus OPUS_SET_IGNORE_EXTENSIONS
// semantics.
func (d *Decoder) SetIgnoreExtensions(ignore bool) {
	d.ignoreExtensions = ignore
	if ignore {
		d.clearDREDPayloadState()
	}
}

// IgnoreExtensions reports whether supported packet-extension payloads are
// ignored during decoding.
func (d *Decoder) IgnoreExtensions() bool {
	return d.ignoreExtensions
}

// Pitch returns the decoded pitch period in 48 kHz-equivalent samples, matching
// libopus OPUS_GET_PITCH. CELT reports its postfilter period; SILK reports a lag
// only for voiced audio. It returns zero when neither decoder has a usable pitch.
//
// The mode is that of the last decoded or concealed frame (st->prev_mode), which
// a DTX packet's TOC does not change.
func (d *Decoder) Pitch() int {
	if d.PrevMode == ModeCELT {
		if d.CELT == nil {
			return 0
		}
		return d.CELT.PostfilterPeriod()
	}
	return d.silkPitchLag()
}

// silkPitchLag returns silk_DecControlStruct.prevPitchLag, which silk_Decode
// writes and OPUS_RESET_STATE keeps.
func (d *Decoder) silkPitchLag() int {
	if d.SILK == nil {
		return 0
	}
	if !d.SILK.HasDecoded() {
		return int(d.pitchLagBeforeReset)
	}
	if d.SILK.GetLastSignalType() != 2 {
		return 0
	}
	return d.SILK.GetLagPrev() * SilkPitchScale(d.SILK.GetSampleRateKHz())
}

// SilkPitchScale converts a lag at the SILK internal rate to 48 kHz samples
// (silk/dec_API.c: silk_Decode, mult_tab).
func SilkPitchScale(rateKHz int) int {
	switch rateKHz {
	case 8:
		return 6
	case 12:
		return 4
	default:
		return 3
	}
}

// Bandwidth returns the bandwidth of the last successfully decoded packet.
//
// Returns 0 before any non-PLC packet has been decoded, matching libopus
// OPUS_GET_BANDWIDTH which returns st->bandwidth (zeroed by OPUS_CLEAR at init
// and after OPUS_RESET_STATE).
//
// C ref: opus_decoder.c OPUS_GET_BANDWIDTH_REQUEST → "*value = st->bandwidth"
func (d *Decoder) Bandwidth() Bandwidth {
	if !d.BandwidthKnown {
		return 0
	}
	return d.LastBandwidth
}

// LastPacketDuration returns the most recent decoded or concealed duration in
// samples per channel at the decoder API rate. It is zero before the first
// decode and after Reset.
func (d *Decoder) LastPacketDuration() int {
	return int(d.State.LastPacketDuration)
}

// InDTX reports the libopus DTX indication from the recorded decode-data length.
// It is true for a recorded length of one or two bytes. Normal decoding records
// the packet length; FEC recovery records the recovered first-frame payload
// length. It is false before decoding and after packet-loss concealment.
func (d *Decoder) InDTX() bool {
	return d.LastDataLen > 0 && d.LastDataLen <= 2
}

// FinalRange reports the decoder's captured range state, matching libopus
// OPUS_GET_FINAL_RANGE. It is useful for bitstream verification.
//
// The main decode range is XORed with any redundancy-frame range. The result is
// zero when the decoded frame is empty or has at most one payload byte, including
// an empty or one-byte final frame in a multi-frame packet.
func (d *Decoder) FinalRange() uint32 {
	// Per libopus: if len <= 1, rangeFinal = 0
	if d.LastDataLen <= 1 {
		return 0
	}

	// Use the captured main decode range (not the current decoder state,
	// which may have been modified by redundancy decoding)
	return d.MainRange ^ d.RedundantRange
}
