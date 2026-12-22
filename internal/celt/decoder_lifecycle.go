package celt

import (
	"github.com/thesyncim/gopus/internal/extsupport"
	"github.com/thesyncim/gopus/internal/plc"
	"github.com/thesyncim/gopus/internal/rangecoding"
)

// NewDecoder creates a new CELT decoder with the given number of channels.
// Valid channel counts are 1 (mono) or 2 (stereo).
// The decoder is ready to process CELT frames after creation.
func NewDecoder(channels int) *Decoder {
	d := &Decoder{}
	d.Init(channels)
	return d
}

// Init initializes d in place for channels (1 or 2) with a workspace of its
// own, so callers can embed celt.Decoder inline.
func (d *Decoder) Init(channels int) {
	d.InitWithWorkspace(channels, new(DecodeWorkspace))
}

// InitWithWorkspace is Init with ws as the decoder's working buffers. Decoders
// of the same mode that never run concurrently may share ws.
func (d *Decoder) InitWithWorkspace(channels int, ws *DecodeWorkspace) {
	if channels < 1 {
		channels = 1
	}
	if channels > 2 {
		channels = 2
	}

	// Carve fixed-size float32 state slices from d.stateBuf in the noscan tail
	// to avoid a separate heap allocation per Decoder.
	const energyLen = MaxBands * 2
	plcLPCLen := celtPLCLPCOrder * channels
	stateSlab := d.stateBuf[:4*energyLen+channels+plcLPCLen]
	off := 0
	carve := func(n int) []float32 {
		s := stateSlab[off : off+n : off+n]
		off += n
		return s
	}

	d.DecodeWorkspace = ws
	d.channels = int32(channels)
	d.sampleRate = 48000 // Standard-mode default; EnableHD96kMode selects 96 kHz.
	d.downsample = 1

	// Energy-prediction history is sized to two channels regardless of the
	// decoder channel count, matching libopus, which always allocates
	// oldBandE/oldLogE/oldLogE2/backgroundLogE as 2*nbEBands. A mono stream
	// keeps the right-channel slot as a shadow copy of the left (libopus
	// `if (C==1) OPUS_COPY(&oldBandE[nbEBands], oldBandE, nbEBands)`), which the
	// loss-recovery prediction folds back in after a concealed gap.
	d.prevEnergy = carve(energyLen)
	d.prevLogE = carve(energyLen)
	d.prevLogE2 = carve(energyLen)
	d.backgroundEnergy = carve(energyLen)

	// De-emphasis filter state, one per channel
	d.preemphState = carve(channels)
	d.plcLPC = carve(plcLPCLen)

	// RNG state (libopus initializes to zero)
	d.rng = 0
	d.bandwidth = CELTFullband
	d.phaseInversionDisabled = channels == 1
	d.plcStateVal.Init()
	d.plcState = &d.plcStateVal
	d.initQEXTState()
	d.reserveWorkspace()

	// Match libopus init/reset defaults (oldLogE/oldLogE2 = -28, buffers cleared).
	d.Reset()
}

// SetPhaseInversionDisabled toggles stereo phase inversion during CELT decoding.
func (d *Decoder) SetPhaseInversionDisabled(disabled bool) {
	d.phaseInversionDisabled = disabled
}

// PhaseInversionDisabled reports whether stereo phase inversion is disabled.
func (d *Decoder) PhaseInversionDisabled() bool {
	return d.phaseInversionDisabled
}

// Reset clears decoder state for a new stream.
// It clears frame, synthesis, prediction, and PLC history while retaining the
// channel count, sample rate, and mode geometry. It resets bandwidth to
// CELTFullband.
func (d *Decoder) Reset() {
	channels := int(d.channels)
	if channels < 1 {
		channels = 1
	} else if channels > 2 {
		channels = 2
	}
	sampleRate := int(d.sampleRate)
	if sampleRate == 0 {
		sampleRate = 48000
	}
	downsample := int(d.downsample)
	if downsample <= 0 {
		downsample = 1
	}
	phaseInversionDisabled := d.phaseInversionDisabled
	complexity := d.complexity
	customEndBand := d.customEndBand

	// Energy-prediction history is always two channels wide (libopus 2*nbEBands),
	// even for mono, so the right-channel shadow survives a concealed loss gap.
	prevEnergy := ensureGLogSlice(&d.prevEnergy, d.predStride()*2)
	prevLogE := ensureGLogSlice(&d.prevLogE, d.predStride()*2)
	prevLogE2 := ensureGLogSlice(&d.prevLogE2, d.predStride()*2)
	backgroundEnergy := ensureGLogSlice(&d.backgroundEnergy, d.predStride()*2)
	preemphState := ensureSigSlice(&d.preemphState, channels)
	plcLPC := ensureFloat32Slice(&d.plcLPC, celtPLCLPCOrder*channels)
	clear(prevEnergy)
	clear(prevLogE)
	clear(prevLogE2)
	clear(backgroundEnergy)
	clear(preemphState)
	clear(plcLPC)
	plcState := d.plcState
	if plcState == nil {
		plcState = plc.NewState()
	} else {
		plcState.Reset()
		plcState.SetLastFrameParams(plc.ModeSILK, 960, 1)
	}

	d.prevEnergy = prevEnergy
	d.prevLogE = prevLogE
	d.prevLogE2 = prevLogE2
	d.backgroundEnergy = backgroundEnergy
	d.preemphState = preemphState
	d.plcLPC = plcLPC

	d.channels = int32(channels)
	d.clearDecodeMem()
	d.sampleRate = int32(sampleRate)
	d.downsample = int32(downsample)
	d.bandwidth = CELTFullband
	d.customEndBand = customEndBand
	d.phaseInversionDisabled = phaseInversionDisabled
	d.complexity = complexity
	d.plcState = plcState
	d.plcSkip = true
	d.plcLastFrameType = frameNone
	d.rangeDecoder = nil
	d.rangeDecoderScratch = rangecoding.Decoder{}
	d.directOutPCM = nil
	d.directOutAccum = false
	d.rng = 0
	d.prevStreamChannels = 0
	d.postfilterPeriod = 0
	d.postfilterGain = 0
	d.postfilterTapset = 0
	d.postfilterPeriodOld = 0
	d.postfilterGainOld = 0
	d.postfilterTapsetOld = 0
	d.plcLastPitchPeriod = 0
	d.plcPrevLossWasPeriodic = false
	d.plcPrefilterAndFoldPending = false
	d.plcLossDuration = 0
	d.plcDuration = 0
	d.collapseMask = 0
	d.redundancyActive = false
	d.redundancyRange = 0
	d.redundancyFrameSize = 0

	for i := range d.prevLogE {
		d.prevLogE[i] = -28.0
		d.prevLogE2[i] = -28.0
	}
	if extsupport.QEXT {
		d.clearQEXTState()
	}
}
