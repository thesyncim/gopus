//go:build gopus_osce

package streamdec

import (
	"github.com/thesyncim/gopus/internal/dnnblob"
	osceLACE "github.com/thesyncim/gopus/internal/osce/lace"
	"github.com/thesyncim/gopus/internal/silk"
)

type OSCELACEMode int

const (
	OSCELACEModeNone   OSCELACEMode = 0
	OSCELACEModeLACE   OSCELACEMode = 1
	OSCELACEModeNoLACE OSCELACEMode = 2
)

func PickOSCELACEMode(complexity int) OSCELACEMode {
	if complexity >= 7 {
		return OSCELACEModeNoLACE
	}
	if complexity >= 6 {
		return OSCELACEModeLACE
	}
	return OSCELACEModeNone
}

func (d *Decoder) osceLACEEnabledForComplexity() bool {
	if d == nil {
		return false
	}
	if d.osceLACEOverrideSet {
		return d.osceLACEEnabled
	}
	return d.complexity >= 6
}

func (d *Decoder) installOSCELACESilkPostfilterHook(mode Mode, _ silk.Bandwidth, packetStereoLocal bool) {
	if d == nil || d.SILK == nil {
		return
	}
	d.SILK.SetNativePostfilterHook(nil)
	if mode != ModeSILK && mode != ModeHybrid {
		return
	}
	pickedMode := OSCELACEModeNone
	if d.osceLACEEnabledForComplexity() {
		pickedMode = PickOSCELACEMode(int(d.complexity))
	}

	channels := 1
	if packetStereoLocal && d.channels == 2 {
		channels = 2
	}
	d.prepareOSCELACEPostfilter(pickedMode, channels)
	d.osceLACEHookChannels = channels
	d.osceLACEHookStereo = packetStereoLocal
	d.osceLACEHookMode = pickedMode
	d.SILK.SetNativePostfilterHook(d.osceLACEHook)
}

func (d *Decoder) clearOSCELACESilkPostfilterHook() {
	if d != nil && d.SILK != nil {
		d.SILK.SetNativePostfilterHook(nil)
	}
}

func (d *Decoder) processOSCELACESilkPostfilter(channel int, samples []int16, ctrl silk.LatestDecoderControl) bool {
	if channel < 0 || channel >= d.osceLACEHookChannels {
		return false
	}
	if ctrl.FsKHz != 16 || ctrl.NbSubfr != osceLACESubframesPerFrame || len(samples) < OSCELACEFrameSamples {
		d.resetOSCELACEChannel(channel, d.osceLACEHookMode)
		return false
	}
	if !d.applyOSCELACEMonoChannelWithControl(samples, d.osceLACEHookMode, channel, ctrl, true) {
		d.resetOSCELACEChannel(channel, d.osceLACEHookMode)
		return false
	}
	return true
}

func (d *Decoder) applyOSCELACEMonoChannelWithControl(native []int16, mode OSCELACEMode, channelIdx int, ctrl silk.LatestDecoderControl, ctrlOK bool) bool {
	if d == nil || d.LACE == nil {
		return false
	}
	if channelIdx < 0 || channelIdx > 1 {
		return false
	}
	state, work := d.LACE, &d.scratch.osceLACE
	// libopus scales by 1/32768.f at the start of osce_enhance_frame; mirror
	// that so the forward pass receives float32 input. Capture the
	// pre-enhancement int16 view in applyIn16 so the cross-fade has the raw
	// input available even after the enhancement overwrites the native lowband.
	for i := 0; i < OSCELACEFrameSamples; i++ {
		work.applyIn16[i] = native[i]
		work.applyInFloat[i] = float32(native[i]) * (1.0 / 32768.0)
	}
	// Populate features via the libopus-parity OSCE feature extractor.
	// libopus calls `osce_calculate_features(psDec, psDecCtrl, features,
	// numbits, periods, xq, num_bits)` at the top of `osce_enhance_frame`;
	// we mirror that by reading the cached `silk_decoder_control` for the
	// channel (decoded in the latest finalizeDecodedChannelFrame call) and
	// running the gopus port of the feature extractor on the int16 lowband
	// captured in `applyIn16`.
	//
	// When no decoder control has been cached yet (e.g. the latest decode
	// was a PLC frame which bypasses `finalizeDecodedChannelFrame`), we
	// fall back to zero features + OSCE_NO_PITCH_VALUE periods so the
	// forward pass still runs but the AdaComb stages degenerate to a no-op
	// pitch lag instead of over-reading their history buffers.
	for i := range work.applyFeatures {
		work.applyFeatures[i] = 0
	}
	for i := range work.applyNumBits {
		work.applyNumBits[i] = 0
	}
	for i := range work.applyPeriods {
		work.applyPeriods[i] = 7
	}
	if ctrlOK && ctrl.FsKHz == 16 && ctrl.NbSubfr == osceLACESubframesPerFrame {
		var fc osceLACE.FeatureControl
		fc.LPCOrder = ctrl.LPCOrder
		fc.PredCoefQ12[0] = ctrl.PredCoefQ12[0]
		fc.PredCoefQ12[1] = ctrl.PredCoefQ12[1]
		fc.LTPCoefQ14 = ctrl.LTPCoefQ14
		for sf := 0; sf < osceLACESubframesPerFrame; sf++ {
			fc.GainsQ16[sf] = ctrl.GainsQ16[sf]
			fc.PitchL[sf] = ctrl.PitchL[sf]
		}
		fc.SignalType = ctrl.SignalType
		numBits := ctrl.NumBits
		if numBits < 0 {
			numBits = 0
		}
		state.Features[channelIdx].CalculateFeatures(
			work.applyFeatures[:],
			work.applyNumBits[:],
			work.applyPeriods[:],
			work.applyIn16[:OSCELACEFrameSamples],
			&fc,
			numBits,
		)
	}
	modelLoaded := d.OSCELACEModelLoaded && state.osceLACEModel != nil && state.osceLACEModel.Loaded()
	if !modelLoaded {
		mode = OSCELACEModeNone
	}
	switch mode {
	case OSCELACEModeNone:
		copy(work.applyOutFloat[:OSCELACEFrameSamples], work.applyInFloat[:OSCELACEFrameSamples])
	case OSCELACEModeNoLACE:
		if err := state.osceNoLACERuntime[channelIdx].Process(
			work.applyInFloat[:OSCELACEFrameSamples],
			work.applyOutFloat[:OSCELACEFrameSamples],
			work.applyFeatures[:],
			work.applyNumBits[:],
			work.applyPeriods[:],
		); err != nil {
			return false
		}
	default:
		if err := state.osceLACERuntime[channelIdx].Process(
			work.applyInFloat[:OSCELACEFrameSamples],
			work.applyOutFloat[:OSCELACEFrameSamples],
			work.applyFeatures[:],
			work.applyNumBits[:],
			work.applyPeriods[:],
		); err != nil {
			return false
		}
	}
	state.applyOSCELACEOutputReset(work, channelIdx)
	// Requantise to int16 and write back into the native lowband so the
	// downstream silk_resampler / OSCE BWE consumer reads the postfilter
	// output. libopus mutates psDec->outBuf in place; we mirror that by
	// overwriting the scratch slice returned by LatestNativeMono /
	// LatestNativeStereo.
	for i := 0; i < OSCELACEFrameSamples; i++ {
		native[i] = OSCEFloatToInt16(work.applyOutFloat[i])
	}
	return true
}

func (d *Decoder) prepareOSCELACEPostfilter(mode OSCELACEMode, channels int) {
	if d == nil || d.LACE == nil {
		return
	}
	state := d.LACE
	if channels < 1 {
		channels = 1
	}
	if channels > len(state.ResetFrames) {
		channels = len(state.ResetFrames)
	}
	if !state.PrevActive || state.Method != mode {
		for ch := 0; ch < channels; ch++ {
			state.Features[ch].Reset()
			switch mode {
			case OSCELACEModeLACE:
				state.osceLACERuntime[ch].Reset()
			case OSCELACEModeNoLACE:
				state.osceNoLACERuntime[ch].Reset()
			default:
				state.osceLACERuntime[ch].Reset()
				state.osceNoLACERuntime[ch].Reset()
			}
			state.ResetFrames[ch] = 2
		}
	}
	state.Method = mode
	state.PrevActive = true
}

func (state *decoderOSCELACEState) applyOSCELACEOutputReset(work *osceLACEScratch, channelIdx int) {
	if state == nil || channelIdx < 0 || channelIdx >= len(state.ResetFrames) {
		return
	}
	switch state.ResetFrames[channelIdx] {
	case 0:
		return
	case 1:
		osceLACECrossFade10ms(work.applyOutFloat[:OSCELACEFrameSamples], work.applyInFloat[:OSCELACEFrameSamples], OSCELACEFrameSamples)
		state.ResetFrames[channelIdx] = 0
	default:
		copy(work.applyOutFloat[:OSCELACEFrameSamples], work.applyInFloat[:OSCELACEFrameSamples])
		state.ResetFrames[channelIdx]--
	}
}

// osceLACEMarkInactiveIfModeIneligible clears the LACE-active flag when the
// current packet's mode/bandwidth does not satisfy the LACE/NoLACE gate
// (SILK-only at 16 kHz internal). This catches Hybrid / CELT / SILK-NB
// packets where the native SILK postfilter hook is not installed but the
// `PrevActive` transition tracking still needs to be updated.
//
// Without this clearing the next SILK WB packet would incorrectly skip
// the LACE fade-in cross-fade because `PrevActive` could still be true
// from many packets ago.
func (d *Decoder) osceLACEMarkInactiveIfModeIneligible(_ Mode, _ Bandwidth) {
	// SILK invokes the native OSCE hook for every decoded frame; the hook
	// resets its channel state when the internal rate or frame duration is
	// unsupported. Hybrid uses the same native 16 kHz post-SILK hook. CELT
	// frames do not enter SILK and leave its OSCE state untouched.
}

func (d *Decoder) resetOSCELACEPostfilterState(packetStereoLocal bool) {
	if d == nil || d.LACE == nil {
		return
	}
	channels := 1
	if packetStereoLocal && d.channels == 2 {
		channels = 2
	}
	for ch := 0; ch < channels; ch++ {
		d.LACE.Features[ch].Reset()
		d.LACE.osceLACERuntime[ch].Reset()
		d.LACE.osceNoLACERuntime[ch].Reset()
		d.LACE.ResetFrames[ch] = 0
	}
	d.LACE.PrevActive = false
	d.LACE.Method = OSCELACEModeNone
}

func (d *Decoder) resetOSCELACEChannel(channel int, mode OSCELACEMode) {
	state := d.LACE
	if state == nil || channel < 0 || channel >= len(state.ResetFrames) {
		return
	}
	state.Features[channel].Reset()
	switch mode {
	case OSCELACEModeLACE:
		state.osceLACERuntime[channel].Reset()
	case OSCELACEModeNoLACE:
		state.osceNoLACERuntime[channel].Reset()
	}
	state.Method = mode
	state.PrevActive = true
	state.ResetFrames[channel] = 2
}

func osceLACECrossFade10ms(xEnhanced, xIn []float32, length int) {
	if length < 160 {
		return
	}
	if len(xEnhanced) < 160 || len(xIn) < 160 {
		return
	}
	for i := 0; i < 160; i++ {
		w := osceWindow[i]
		raw := float32((1.0 - w) * xIn[i])
		xEnhanced[i] = w*xEnhanced[i] + raw
	}
}

func validateOSCELACEModel(blob *dnnblob.Blob, supported bool) error {
	if blob == nil || !supported {
		return nil
	}
	_, err := osceLACE.Load(blob)
	return err
}

// BindOSCELACEModel binds the LACE and NoLACE weights of blob, or unbinds them
// when blob is nil, unsupported or does not load. The filter and feature history
// of each channel stays, as in silk_LoadOSCEModels (silk/dec_API.c).
func (d *Decoder) BindOSCELACEModel(blob *dnnblob.Blob, supported bool) error {
	if d == nil {
		return nil
	}
	var model *osceLACE.Model
	var err error
	if blob != nil && supported {
		model, err = osceLACE.Load(blob)
		if err != nil {
			model = nil
		}
	}
	state := d.LACE
	state.osceLACEModel = model
	for ch := range int(d.channels) {
		if model != nil && state.osceLACERuntime[ch] == nil {
			state.osceLACERuntime[ch] = new(osceLACE.LACEState)
			state.osceNoLACERuntime[ch] = new(osceLACE.NoLACEState)
		}
		if state.osceLACERuntime[ch] != nil {
			_ = state.osceLACERuntime[ch].SetModelPreservingState(model)
			_ = state.osceNoLACERuntime[ch].SetModelPreservingState(model)
		}
	}
	return err
}

// OSCELACEModelLoadedRuntime reports whether the decoder currently has a
// bound OSCE LACE/NoLACE model that the runtime can use. The bool mirrors
// the OSCE BWE `OSCEBWEModelLoadedRuntime` accessor and is intended for
// test parity assertions.
func (d *Decoder) OSCELACEModelLoadedRuntime() bool {
	if d == nil || d.LACE == nil {
		return false
	}
	return d.LACE.osceLACEModel != nil && d.LACE.osceLACEModel.Loaded()
}

// Compile-time sanity: keep the model alias visible so we don't drop the
// dependency when refactoring.
var _ = (*osceLACE.Model)(nil)

const (
	// OSCELACEFrameSamples is the int16 sample count one libopus
	// `osce_enhance_frame` invocation consumes / produces (20 ms @ 16
	// kHz). Both LACE and NoLACE share this footprint.
	OSCELACEFrameSamples = 320
	// osceLACEFeatureDim mirrors libopus dnn/osce_config.h
	// `OSCE_FEATURE_DIM = 93`. Features are emitted at the SILK
	// sub-frame cadence (4 sub-frames per 20 ms frame).
	osceLACEFeatureDim = 93
	// osceLACESubframesPerFrame matches libopus `psDec->nb_subfr` when
	// the postfilter is enabled (the LACE/NoLACE path is only valid
	// for 4-subframe frames at 16 kHz; see dnn/osce.c::osce_enhance_frame).
	osceLACESubframesPerFrame = 4
)

// osceLACEScratch holds the working buffers of one osce_enhance_frame call.
type osceLACEScratch struct {
	applyIn16     [OSCELACEFrameSamples]int16   // decoded lowband
	applyInFloat  [OSCELACEFrameSamples]float32 // applyIn16 scaled by 1/32768
	applyOutFloat [OSCELACEFrameSamples]float32 // enhanced lowband

	// Conditioning features of the LACE and NoLACE networks.
	applyFeatures [osceLACESubframesPerFrame * osceLACEFeatureDim]float32
	applyNumBits  [2]float32
	applyPeriods  [osceLACESubframesPerFrame]int
}

type decoderOSCELACEState struct {
	osceLACEModel *osceLACE.Model

	// Per-channel forward-pass runtime state mirroring libopus
	// `silk_channel_state.osce.state.{lace,nolace}`. The decoder keeps both
	// LACE and NoLACE state slots per channel because `PickOSCELACEMode`
	// can switch between the two modes from one packet to the next (e.g.
	// SILK NB -> SILK WB transition). libopus calls `osce_reset` on a mode
	// change; here we keep the inactive runtime's history zeroed via
	// Reset() so a return to that mode starts from a clean state.
	//
	// Slot 0 carries the mid/left channel, slot 1 the side/right channel
	// when a stereo packet is decoded on a stereo decoder. Mono decode
	// paths only use slot 0.
	//
	// Only a loaded model advances these states, so they are nil, which Reset
	// accepts, until the first model is bound.
	osceLACERuntime   [2]*osceLACE.LACEState
	osceNoLACERuntime [2]*osceLACE.NoLACEState

	// Per-channel OSCE feature extractor state mirroring libopus
	// `silk_channel_state.osce.features` (the `OSCEFeatureState` struct):
	// the rolling 350-sample signal history, smoothed bit count and
	// pitch-hangover bookkeeping. Both LACE and NoLACE share one feature
	// extractor per channel because libopus emits a single 4 * 93 feature
	// vector per 20 ms frame independent of the postfilter method.
	Features [2]osceLACE.FeatureState

	// PrevActive tracks whether the previous decoded frame ran LACE /
	// NoLACE. Method and ResetFrames mirror libopus osce.method and
	// features.reset: after a reset, the first eligible frame passes raw and
	// the second eligible frame cross-fades before steady enhancement resumes.
	PrevActive  bool
	Method      OSCELACEMode
	ResetFrames [2]int
}

// initOSCELACE creates the postfilter state and binds its SILK hooks.
func (d *Decoder) initOSCELACE() {
	d.LACE = new(decoderOSCELACEState)
	d.osceLACEHook = d.processOSCELACESilkPostfilter
	d.SILK.SetNativeLossHook(d.resetOSCELACELostChannel)
}

// resetOSCELACELostChannel mirrors osce_reset in silk/decode_frame.c. A lost
// channel resets its selected filter and two-frame fade without changing the
// other channel's state or the selected method.
func (d *Decoder) resetOSCELACELostChannel(channel int) {
	s := d.LACE
	if s == nil || channel < 0 || channel >= len(s.ResetFrames) {
		return
	}
	s.Features[channel].Reset()
	switch s.Method {
	case OSCELACEModeLACE:
		s.osceLACERuntime[channel].Reset()
	case OSCELACEModeNoLACE:
		s.osceNoLACERuntime[channel].Reset()
	}
	s.ResetFrames[channel] = 2
}

type decoderOSCEFields struct {
	// The callback is bound once; per-packet context stays decoder-owned.
	osceLACEHook         silk.NativePostfilterHook
	osceLACEHookChannels int
	osceLACEHookStereo   bool
	osceLACEHookMode     OSCELACEMode

	OSCEModelsLoaded    bool
	OSCELACEModelLoaded bool
	OSCEBWEModelLoaded  bool
	osceBWEEnabled      bool
	BWE                 *decoderOSCEBWEState
	osceLACEEnabled     bool
	osceLACEOverrideSet bool
	LACE                *decoderOSCELACEState
}

func (d *Decoder) SetOSCEModelState(models dnnblob.DecoderModelState) {
	d.OSCEModelsLoaded = models.OSCE
	d.OSCELACEModelLoaded = models.OSCE
	d.OSCEBWEModelLoaded = models.OSCEBWE
}

func (d *Decoder) osceBWEActive() bool {
	return d != nil && d.osceBWEEnabled
}

type scratchOSCEFields struct{ osceLACE osceLACEScratch }
