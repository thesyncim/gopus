//go:build gopus_dred || gopus_osce

package streamdec

import (
	"github.com/thesyncim/gopus/internal/dnnblob"
	internaldred "github.com/thesyncim/gopus/internal/dred"
	"github.com/thesyncim/gopus/internal/dred/rdovae"
	"github.com/thesyncim/gopus/internal/lpcnetplc"
	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/internal/silk"
)

func (d *Decoder) applyDREDNeuralConcealment48kMono(pcm []float32, samplesPerChannel int) bool {
	if d == nil || d.sampleRate == 96000 || d.channels < 1 || d.channels > 2 || samplesPerChannel <= 0 {
		return false
	}
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	if len(pcm) < samplesPerChannel*channels {
		return false
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	b := d.DRED48kBridgeState()
	if r == nil || n == nil || b == nil || d.CELT == nil {
		return false
	}

	generate := func(frame []float32) bool {
		if len(frame) < lpcnetplc.FrameSize {
			return false
		}
		if r.PLC.Blend() == 0 {
			return r.PLC.GenerateConcealedFrameFloatWithAnalysis(&n.Analysis, &n.Predictor, &n.FARGAN, frame[:lpcnetplc.FrameSize])
		}
		return r.PLC.GenerateConcealedFrameFloat(&n.Predictor, &n.FARGAN, frame[:lpcnetplc.FrameSize])
	}
	frameSize48 := samplesPerChannel
	downsample := 1
	celtPCM := pcm[:samplesPerChannel*channels]
	if sampleRate != 48000 {
		frameSize48 = d.frameSize48FromAPI(samplesPerChannel)
		downsample = 48000 / sampleRate
	}
	// Mono-downmix-in / mono-duplicate-out: the stereo path runs the mono
	// CELT neural concealment helper against the channel-0 slot of the CELT
	// state and mirrors the channel-0 result into channel-1 for both the
	// retained CELT state and the interleaved output PCM.
	var ok bool
	if r.PLC.FECFillPos() > r.PLC.FECReadPos() {
		ok = d.CELT.ConcealDRED48kDownsampleToFloat32(
			celtPCM,
			frameSize48,
			downsample,
			&b.LastNeural,
			b.PLCPCM[:],
			&b.PLCFill,
			&b.PLCPreemphMem,
			generate,
		)
	} else {
		ok = d.CELT.ConcealPLCNeural48kDownsampleToFloat32(
			celtPCM,
			frameSize48,
			downsample,
			&b.LastNeural,
			b.PLCPCM[:],
			&b.PLCFill,
			&b.PLCPreemphMem,
			generate,
		)
	}
	if !ok {
		return false
	}
	return true
}

type decoderDREDFields struct {
	// dred and the parts it points to are nil while dormant. Active parts live in
	// dredStorage.
	dred        *DREDRuntime
	dredStorage *dredStorage

	// rawSILKHistory retains the PCM passed to lpcnet_plc_update without loading
	// the neural runtime. libopus updates it on each good 16 kHz SILK frame and
	// on classical loss frames when the PLC model is loaded.
	rawSILKHistory       [lpcnetplc.PLCBufSize]int16
	RawSILKHistoryPos    int
	RawSILKHistoryFill   int
	PCMHistorySynced     bool
	directRawCapture     bool
	rawSILKFrameHook     silk.RawMonoFrameHook
	rawSILKLossFrameHook silk.RawMonoFrameHook
	deepPLCLossHook      silk.DeepPLCLossMonoHook
	deepPLCHookUsed      bool
}

func (d *Decoder) DREDState() *DREDRuntime {
	if d == nil {
		return nil
	}
	return d.dred
}

func (d *Decoder) ensureDREDState() *DREDRuntime {
	if d == nil {
		return nil
	}
	if d.dred == nil {
		runtime := &d.reserveDREDStorage().runtime
		*runtime = DREDRuntime{}
		d.dred = runtime
	}
	return d.dred
}

// reserveDREDStorage returns the memory of the neural state. SetDNNBlob reserves
// it, so that activating the state does not allocate.
func (d *Decoder) reserveDREDStorage() *dredStorage {
	if d.dredStorage == nil {
		d.dredStorage = new(dredStorage)
	}
	return d.dredStorage
}

func (d *Decoder) DREDPayloadState() *DREDPayload {
	if s := d.DREDState(); s != nil {
		return s.DREDPayload
	}
	return nil
}

func (d *Decoder) DREDRecoveryState() *DREDRecovery {
	if s := d.DREDState(); s != nil {
		return s.DREDRecovery
	}
	return nil
}

func (d *Decoder) DREDNeuralState() *DREDNeural {
	if s := d.DREDState(); s != nil {
		return s.DREDNeural
	}
	return nil
}

func (d *Decoder) DRED48kBridgeState() *DREDBridge48k {
	if s := d.DREDState(); s != nil {
		return s.DREDBridge48k
	}
	return nil
}

func (d *Decoder) ensureDREDPayloadState() *DREDPayload {
	s := d.ensureDREDState()
	if s == nil {
		return nil
	}
	if s.DREDPayload == nil {
		s.DREDPayload = &DREDPayload{}
	}
	return s.DREDPayload
}

func (d *Decoder) EnsureDREDRecoveryState() *DREDRecovery {
	s := d.ensureDREDState()
	if s == nil {
		return nil
	}
	if s.DREDRecovery == nil {
		s.DREDRecovery = &d.reserveDREDStorage().recovery
		*s.DREDRecovery = DREDRecovery{}
		// PCMHistorySynced describes this particular PLC state. A new state
		// must be primed from retained history before any stale "synced" value
		// can suppress replay.
		d.PCMHistorySynced = false
	}
	return s.DREDRecovery
}

func (d *Decoder) ensureDRED48kBridgeState() *DREDBridge48k {
	s := d.ensureDREDState()
	if s == nil {
		return nil
	}
	if s.DREDBridge48k == nil {
		s.DREDBridge48k = &d.reserveDREDStorage().bridge48k
		*s.DREDBridge48k = DREDBridge48k{}
	}
	return s.DREDBridge48k
}

func (d *Decoder) DREDNeuralModelsLoaded() bool {
	if d == nil {
		return false
	}
	return d.PitchDNNLoaded || d.PLCModelLoaded || d.FARGANModelLoaded
}

func (d *Decoder) dredDecodeSidecarPossible() bool {
	return d != nil && (d.DREDPayloadScannerActive() || d.DREDCachedPayloadActive() || d.DREDGoodPacketMarkerActive())
}

func (d *Decoder) DREDNeuralRuntimeLoaded() bool {
	n := d.DREDNeuralState()
	return n != nil &&
		(!d.PitchDNNLoaded || (n.pitchDNNLoaded && n.Analysis.Loaded())) &&
		(!d.PLCModelLoaded || (n.plcModelLoaded && n.Predictor.Loaded())) &&
		(!d.FARGANModelLoaded || (n.farganModelLoaded && n.FARGAN.Loaded()))
}

func (d *Decoder) resetDREDNeuralRuntime() {
	n := d.DREDNeuralState()
	if n == nil {
		return
	}
	n.RawHistoryUpdated = false
	n.pitchDNNLoaded = false
	n.plcModelLoaded = false
	n.farganModelLoaded = false
	n.Analysis.Reset()
	n.Predictor.Reset()
	n.FARGAN.Reset()
}

func (d *Decoder) ensureDREDNeuralRuntimeLoaded() bool {
	if d == nil || !d.DREDNeuralModelsLoaded() || d.DNNBlob == nil {
		return false
	}
	if d.DREDNeuralRuntimeLoaded() {
		return true
	}
	// SetDNNBlob bound the models.
	n := &d.reserveDREDStorage().neural
	n.RawHistoryUpdated = false
	n.Analysis.Reset()
	n.Predictor.Reset()
	n.FARGAN.Reset()
	n.pitchDNNLoaded = d.PitchDNNLoaded && n.Analysis.Loaded()
	n.plcModelLoaded = d.PLCModelLoaded && n.Predictor.Loaded()
	n.farganModelLoaded = d.FARGANModelLoaded && n.FARGAN.Loaded()
	d.ensureDREDState().DREDNeural = n
	return d.DREDNeuralRuntimeLoaded()
}

func (d *Decoder) dropDREDPayloadStateIfDormant() {
	if d == nil {
		return
	}
	p := d.DREDPayloadState()
	if p == nil {
		return
	}
	if p.DecoderBlob == nil && !p.ModelLoaded {
		d.dred.DREDPayload = nil
	}
	d.maybeDropDREDState()
}

func (d *Decoder) dropDREDRecoveryStateIfDormant() {
	if d == nil {
		return
	}
	r := d.DREDRecoveryState()
	if r == nil {
		return
	}
	if (d.DREDPayloadState() == nil || !d.DREDPayloadState().ModelLoaded) && !d.DREDNeuralModelsLoaded() {
		d.dred.DREDRecovery = nil
		d.PCMHistorySynced = false
	}
	d.maybeDropDREDState()
}

func (d *Decoder) dropDREDNeuralStateIfDormant() {
	if d == nil {
		return
	}
	n := d.DREDNeuralState()
	if n == nil {
		return
	}
	if !n.pitchDNNLoaded && !n.plcModelLoaded && !n.farganModelLoaded {
		d.dred.DREDNeural = nil
	}
	d.dropDRED48kBridgeStateIfDormant()
	d.dropDREDRecoveryStateIfDormant()
	d.maybeDropDREDState()
}

func (d *Decoder) dropDRED48kBridgeStateIfDormant() {
	if d == nil {
		return
	}
	b := d.DRED48kBridgeState()
	if b == nil {
		return
	}
	if !d.DREDNeuralModelsLoaded() {
		d.dred.DREDBridge48k = nil
	}
	d.maybeDropDREDState()
}

func (d *Decoder) maybeDropDREDState() {
	if d == nil || d.dred == nil {
		return
	}
	if d.dred.DREDPayload == nil &&
		d.dred.DREDRecovery == nil &&
		d.dred.DREDNeural == nil &&
		d.dred.DREDBridge48k == nil {
		d.dred = nil
	}
}

func (d *Decoder) resetDREDRuntimeState() {
	d.clearDREDSILKRawHistory()
	if s := d.DREDState(); s != nil {
		if p := s.DREDPayload; p != nil {
			p.Data = nil
			p.Processor = rdovae.Processor{}
		}
		s.DREDRecovery = nil
		s.DREDNeural = nil
		s.DREDBridge48k = nil
		d.maybeDropDREDState()
	}
}

func (d *Decoder) clearDREDSILKRawHistory() {
	if d == nil {
		return
	}
	clear(d.rawSILKHistory[:])
	d.RawSILKHistoryPos = 0
	d.RawSILKHistoryFill = 0
	d.PCMHistorySynced = false
	d.directRawCapture = false
}

func (d *Decoder) discardDREDSILKRawHistory() {
	if d == nil {
		return
	}
	clear(d.rawSILKHistory[:])
	d.RawSILKHistoryPos = 0
	d.RawSILKHistoryFill = 0
}

func (d *Decoder) dredNeuralConfigEligible() bool {
	if d == nil || d.channels < 1 || d.channels > 2 {
		return false
	}
	switch d.sampleRate {
	case 8000, 12000, 16000, 24000, 48000, 96000:
		return true
	default:
		return false
	}
}

func (d *Decoder) dredRuntimeSampleRate() int {
	if d == nil {
		return 0
	}
	return int(d.sampleRate)
}

// ValidateOSCEModels reports whether the OSCE model families blob carries load in
// this build. Builds without gopus_osce accept any blob.
func ValidateOSCEModels(blob *dnnblob.Blob) error {
	models := blob.DecoderModels()
	if err := validateOSCEBWEModel(blob, models.OSCEBWE); err != nil {
		return err
	}
	return validateOSCELACEModel(blob, models.OSCE)
}

// SetDNNBlob mirrors the main libopus decoder OPUS_SET_DNN_BLOB surface.
func (d *Decoder) SetDNNBlob(blob *dnnblob.Blob) error {
	var models dnnblob.DecoderModelState
	if blob != nil {
		models = blob.DecoderModels()
		if models.PitchDNN {
			if _, err := lpcnetplc.LoadPitchDNNModel(blob); err != nil {
				return err
			}
		}
		if models.PLC {
			if _, err := lpcnetplc.LoadModel(blob); err != nil {
				return err
			}
		}
		if models.FARGAN {
			if _, err := lpcnetplc.LoadFARGANModel(blob); err != nil {
				return err
			}
		}
		if err := ValidateOSCEModels(blob); err != nil {
			return err
		}
	}

	d.DNNBlob = blob
	d.PitchDNNLoaded = models.PitchDNN
	d.PLCModelLoaded = models.PLC
	d.FARGANModelLoaded = models.FARGAN
	if !models.PLC {
		// silk_PLC() retains each good 16 kHz frame through lpcnet_plc_update()
		// even before model loading. Keep that PCM across model loads, and drop
		// it when no PLC model can consume the history.
		d.clearDREDSILKRawHistory()
	}
	d.SetOSCEModelState(models)
	// Bind the extra-control OSCE BWE model when its weights are present. The
	// helper is a no-op outside of `gopus_osce` builds so the
	// shared DRED path remains untouched.
	if err := d.bindOSCEBWEModel(blob, models.OSCEBWE); err != nil {
		return err
	}
	// Bind the extra-control OSCE LACE/NoLACE postfilter models when their
	// weights are present. Same optional-model pattern as bindOSCEBWEModel.
	if err := d.BindOSCELACEModel(blob, models.OSCE); err != nil {
		return err
	}

	n := d.DREDNeuralState()
	if !models.PitchDNN && !models.PLC && !models.FARGAN {
		if n != nil {
			d.resetDREDNeuralRuntime()
			d.resetDRED48kNeuralBridge()
			d.dropDREDNeuralStateIfDormant()
		}
		return nil
	}

	if !d.dredNeuralConfigEligible() {
		if n != nil {
			d.resetDREDNeuralRuntime()
			d.resetDRED48kNeuralBridge()
			d.dropDREDNeuralStateIfDormant()
		}
		return nil
	}

	// A model reload keeps the state of an active runtime.
	active := n != nil
	if !active {
		n = &d.reserveDREDStorage().neural
	}
	if models.PitchDNN {
		if err := n.Analysis.SetModelPreservingState(blob); err != nil {
			return err
		}
	} else {
		n.Analysis = lpcnetplc.Analysis{}
	}
	if models.PLC {
		if err := n.Predictor.SetModelPreservingState(blob); err != nil {
			return err
		}
	} else {
		n.Predictor = lpcnetplc.Predictor{}
	}
	if models.FARGAN {
		if err := n.FARGAN.SetModelPreservingState(blob); err != nil {
			return err
		}
	} else {
		n.FARGAN = lpcnetplc.FARGAN{}
	}
	if active {
		n.pitchDNNLoaded = models.PitchDNN && n.Analysis.Loaded()
		n.plcModelLoaded = models.PLC && n.Predictor.Loaded()
		n.farganModelLoaded = models.FARGAN && n.FARGAN.Loaded()
	}
	return nil
}

// SetDREDDecoderBlob mirrors the standalone libopus OpusDREDDecoder
// OPUS_SET_DNN_BLOB path.
func (d *Decoder) SetDREDDecoderBlob(blob *dnnblob.Blob) {
	if d == nil {
		return
	}

	p := d.DREDPayloadState()
	if blob == nil {
		if p != nil {
			p.DecoderBlob = nil
			p.Model = nil
			p.ModelLoaded = false
			p.Processor = rdovae.Processor{}
			p.Data = nil
			d.clearDREDPayloadState()
			d.resetDRED48kNeuralBridge()
			d.dropDREDPayloadStateIfDormant()
			d.dropDREDRecoveryStateIfDormant()
		}
		return
	}

	p = d.ensureDREDPayloadState()
	p.DecoderBlob = blob
	p.Model = nil
	p.ModelLoaded = false
	if blob.SupportsDREDDecoder() {
		if model, err := rdovae.LoadDecoder(blob); err == nil {
			p.Model = model
			p.ModelLoaded = true
		}
	}
	if !p.ModelLoaded {
		d.clearDREDPayloadState()
		p.Data = nil
		p.Processor = rdovae.Processor{}
		d.resetDRED48kNeuralBridge()
		d.dropDREDPayloadStateIfDormant()
		d.dropDREDRecoveryStateIfDormant()
	}
}

func (d *Decoder) ensureDREDPayloadBuffer() {
	p := d.DREDPayloadState()
	if p == nil || len(p.Data) >= internaldred.MaxDataSize {
		return
	}
	p.Data = make([]byte, internaldred.MaxDataSize)
}

func (d *Decoder) clearDREDPayloadState() {
	p := d.DREDPayloadState()
	r := d.DREDRecoveryState()
	if p == nil && r == nil {
		return
	}
	if p != nil {
		p.Cache.Clear()
		p.Decoded.Clear()
	}
	if r != nil {
		r.PLC.FECClear()
		r.Blend = r.PLC.Blend()
		r.Recovery = 0
	}
	d.resetDRED48kNeuralBridge()
}

func (d *Decoder) invalidateDREDPayloadState() {
	p := d.DREDPayloadState()
	r := d.DREDRecoveryState()
	if p == nil && r == nil {
		return
	}
	if p != nil {
		p.Cache.Invalidate()
		p.Decoded.Invalidate()
	}
	if r != nil {
		r.Blend = max(r.Blend, r.PLC.Blend())
		r.Recovery = 0
	}
}

func (d *Decoder) resetDRED48kNeuralBridge() {
	b := d.DRED48kBridgeState()
	if b == nil {
		return
	}
	b.PLCFill = 0
	b.PLCPreemphMem = 0
	b.LastNeural = false
}

func (d *Decoder) dredSidecarActive() bool {
	p := d.DREDPayloadState()
	r := d.DREDRecoveryState()
	b := d.DRED48kBridgeState()
	return (p != nil && p.ModelLoaded) || r != nil || b != nil
}

func (d *Decoder) DREDPayloadScannerActive() bool {
	p := d.DREDPayloadState()
	return p != nil && p.ModelLoaded && !d.ignoreExtensions
}

func (d *Decoder) DREDCachedPayloadActive() bool {
	p := d.DREDPayloadState()
	return p != nil && p.ModelLoaded && !d.ignoreExtensions && !p.Cache.Empty()
}

func (d *Decoder) DREDGoodPacketMarkerActive() bool {
	return d.DREDRecoveryState() != nil || d.DRED48kBridgeState() != nil
}

func (d *Decoder) DREDNeuralConcealmentReady() bool {
	return d.EnsureDREDNeuralConcealmentRuntime()
}

func (d *Decoder) DREDNeuralConcealmentAvailable() bool {
	if !d.dredNeuralConfigEligible() {
		return false
	}
	return d.PitchDNNLoaded && d.PLCModelLoaded && d.FARGANModelLoaded
}

func (d *Decoder) dredFECFeaturesQueued() bool {
	r := d.DREDRecoveryState()
	return r != nil && r.PLC.FECFillPos() != 0
}

func (d *Decoder) EnsureDREDNeuralConcealmentRuntime() bool {
	if !d.DREDNeuralConcealmentAvailable() {
		return false
	}
	if !d.ensureDREDNeuralRuntimeLoaded() {
		return false
	}
	r := d.EnsureDREDRecoveryState()
	if r == nil {
		return false
	}
	if d.ensureDRED48kBridgeState() == nil {
		return false
	}
	return true
}

func (d *Decoder) maybeCacheDREDPayload(packet []byte) {
	p := d.DREDPayloadState()
	if p == nil || !p.ModelLoaded || d.ignoreExtensions || len(packet) == 0 {
		return
	}
	payload, frameOffset, ok, err := opuspacket.FindDREDPayload(packet)
	if err != nil || !ok {
		return
	}
	d.ensureDREDPayloadBuffer()
	if len(payload) > len(p.Data) {
		return
	}
	r := d.EnsureDREDRecoveryState()
	if r != nil {
		r.Blend = max(r.Blend, r.PLC.Blend())
	}
	if err := p.Cache.Store(p.Data, payload, frameOffset); err != nil {
		return
	}
	minFeatureFrames := 2 * internaldred.NumRedundancyFrames
	if _, err := p.Decoded.Decode(payload, frameOffset, minFeatureFrames); err != nil {
		d.invalidateDREDPayloadState()
		return
	}
	p.Model.DecodeAllWithProcessor(&p.Processor, p.Decoded.Features[:], p.Decoded.State[:], p.Decoded.Latents[:], p.Decoded.NbLatents)
}

func (d *Decoder) CachedDREDMaxAvailableSamples(maxDredSamples int) int {
	return d.CachedDREDResult(maxDredSamples).MaxAvailableSamples()
}

func (d *Decoder) CachedDREDResult(maxDredSamples int) internaldred.Result {
	p := d.DREDPayloadState()
	if p == nil || p.Cache.Empty() || !p.ModelLoaded || d.ignoreExtensions {
		return internaldred.Result{}
	}
	sampleRate := d.dredRuntimeSampleRate()
	if sampleRate <= 0 {
		return internaldred.Result{}
	}
	return p.Cache.Result(internaldred.Request{
		MaxDREDSamples: maxDredSamples,
		SampleRate:     sampleRate,
	})
}

func (d *Decoder) maxCachedDREDSamples() int {
	if d == nil {
		return 0
	}
	maxDredSamples := d.maxPacketSamples
	if maxDredSamples <= 0 {
		maxDredSamples = DefaultMaxPacketSamples
	}
	sampleRate := int(d.sampleRate)
	if sampleRate > 0 && sampleRate != 48000 && maxDredSamples == DefaultMaxPacketSamples {
		if scaled := maxDredSamples * sampleRate / 48000; scaled > 0 {
			return scaled
		}
	}
	return maxDredSamples
}

func (d *Decoder) CachedDREDFeatureWindow(maxDredSamples, decodeOffsetSamples, frameSizeSamples, initFrames int) internaldred.FeatureWindow {
	p := d.DREDPayloadState()
	if p == nil {
		return internaldred.FeatureWindow{}
	}
	result := d.CachedDREDResult(maxDredSamples)
	return internaldred.ProcessedFeatureWindow(result, &p.Decoded, decodeOffsetSamples, frameSizeSamples, initFrames)
}

func (d *Decoder) CachedDREDRecoveryWindow(maxDredSamples, decodeOffsetSamples, frameSizeSamples int) internaldred.FeatureWindow {
	r := d.DREDRecoveryState()
	if r == nil {
		return internaldred.FeatureWindow{}
	}
	initFrames := 0
	if r.Blend == 0 {
		initFrames = 2
	}
	return d.CachedDREDFeatureWindow(maxDredSamples, decodeOffsetSamples, frameSizeSamples, initFrames)
}

func (d *Decoder) QueueCachedDREDRecovery(maxDredSamples, decodeOffsetSamples, frameSizeSamples int) internaldred.FeatureWindow {
	p := d.DREDPayloadState()
	r := d.DREDRecoveryState()
	if p == nil || r == nil {
		return internaldred.FeatureWindow{}
	}
	initFrames := 0
	if r.Blend == 0 {
		initFrames = 2
	}
	return internaldred.QueueProcessedFeaturesWithInitFrames(&r.PLC, d.CachedDREDResult(maxDredSamples), &p.Decoded, decodeOffsetSamples, frameSizeSamples, initFrames)
}

func (d *Decoder) finishActiveDREDRecovery(frameSizeSamples int) {
	r := d.DREDRecoveryState()
	if r == nil || frameSizeSamples <= 0 {
		return
	}
	r.Blend = max(r.Blend, r.PLC.Blend())
	r.Recovery += frameSizeSamples
}

func (d *Decoder) hybridDREDLowbandEligible() bool {
	return d != nil && d.SILK != nil && d.channels >= 1 && d.channels <= 2 && d.dredNeuralConfigEligible()
}

func (d *Decoder) silkDREDLowbandHookEligible() bool {
	return d != nil && d.SILK != nil && d.channels >= 1 && d.channels <= 2 && d.dredNeuralConfigEligible()
}

func (d *Decoder) hybridDREDLowbandSamples(frameSizeSamples int) (int, bool) {
	if !d.hybridDREDLowbandEligible() || frameSizeSamples <= 0 {
		return 0, false
	}
	nativeSamples := frameSizeSamples * 16000
	sampleRate := int(d.sampleRate)
	if sampleRate <= 0 || nativeSamples%sampleRate != 0 {
		return 0, false
	}
	return nativeSamples / sampleRate, true
}

// prepareDREDHistoryForSILKTransition primes a fresh neural PLC state from
// retained SILK PCM before the recursive transition concealment runs.
func (d *Decoder) prepareDREDHistoryForSILKTransition() {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return
	}
	r := d.DREDRecoveryState()
	if r == nil || r.PLC.Blend() != 0 || r.PLC.FECReadPos() != 0 ||
		r.PLC.FECFillPos() != 0 || r.PLC.FECSkip() != 0 {
		return
	}
	d.RefreshDREDHistoryFromSILKDecoder()
}

// prepareDREDHistoryForCELTTransition applies good SILK PCM decoded before a
// recursive CELT transition PLC frame when the live neural state is dormant.
func (d *Decoder) prepareDREDHistoryForCELTTransition() {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return
	}
	r := d.DREDRecoveryState()
	if r == nil || r.PLC.Blend() != 0 || r.PLC.FECReadPos() != 0 ||
		r.PLC.FECFillPos() != 0 || r.PLC.FECSkip() != 0 {
		return
	}
	d.RefreshDREDHistoryFromSILKDecoder()
}

// clearDREDBlendAfterCELTPacket mirrors celt_decoder.c clearing the retained
// LPCNet blend flag when a real CELT packet exits concealment.
func (d *Decoder) clearDREDBlendAfterCELTPacket() {
	if r := d.DREDRecoveryState(); r != nil {
		r.PLC.ClearBlend()
	}
}

// beginHybridDREDLowbandHook installs the cached callback that renders
// neural lowband frames inside the SILK PLC path.
func (d *Decoder) beginHybridDREDLowbandHook() bool {
	if d != nil {
		d.deepPLCHookUsed = false
	}
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return false
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	if !d.silkDREDLowbandHookEligible() || r == nil || n == nil {
		return false
	}
	d.SILK.SetDeepPLCLossMonoHook(d.deepPLCLossHook)
	return true
}

// beginDREDFECLowbandHook follows silk/PLC.c's deep-loss gate for absent
// LBRR frames: deep PLC runs at complexity 5+, or whenever the DRED PLC state
// has queued FEC features.
func (d *Decoder) beginDREDFECLowbandHook() bool {
	if d == nil {
		return false
	}
	d.deepPLCHookUsed = false
	deepPLCEnabled := d.complexity >= 5
	if r := d.DREDRecoveryState(); r != nil && r.PLC.FECFillPos() != 0 {
		deepPLCEnabled = true
	}
	if !deepPLCEnabled {
		return false
	}
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return false
	}
	if r := d.DREDRecoveryState(); r != nil &&
		r.PLC.Blend() == 0 && r.PLC.FECReadPos() == 0 &&
		r.PLC.FECFillPos() == 0 && r.PLC.FECSkip() == 0 {
		// A decoder without a DRED sidecar keeps raw SILK history without
		// advancing the dormant LPCNet state. Prime the same retained window
		// that the ordinary SILK neural-PLC entry path uses before FEC loss.
		d.RefreshDREDHistoryFromSILKDecoder()
	}
	return d.beginHybridDREDLowbandHook()
}

func (d *Decoder) endHybridDREDLowbandHook() {
	if d != nil && d.SILK != nil {
		d.SILK.SetDeepPLCLossMonoHook(nil)
	}
}

func (d *Decoder) renderDeepPLCLossMono(concealed []float32) (bool, int) {
	if d == nil || len(concealed) < lpcnetplc.FrameSize || len(concealed)%lpcnetplc.FrameSize != 0 {
		return false, 0
	}
	if !d.generateDREDNeuralFrames16k(concealed, len(concealed)) {
		return false, 0
	}
	d.deepPLCHookUsed = true
	return true, 0
}

func (d *Decoder) markDREDConcealed() {
	r := d.DREDRecoveryState()
	if r == nil || !d.dredSidecarActive() {
		return
	}
	d.resetDRED48kNeuralBridge()
	r.PLC.MarkConcealed()
	r.Blend = max(r.Blend, r.PLC.Blend())
}

func (d *Decoder) updateDREDPCMHistory(frames []float32) {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return
	}
	r := d.DREDRecoveryState()
	if r == nil || len(frames) < lpcnetplc.FrameSize {
		return
	}
	for offset := 0; offset+lpcnetplc.FrameSize <= len(frames); offset += lpcnetplc.FrameSize {
		r.PLC.MarkUpdatedFrameFloat(frames[offset : offset+lpcnetplc.FrameSize])
	}
	d.PCMHistorySynced = true
}

func (d *Decoder) updateDREDPCMHistoryInt16(frames []int16) {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	if r == nil || n == nil || len(frames) < lpcnetplc.FrameSize {
		return
	}
	for offset := 0; offset+lpcnetplc.FrameSize <= len(frames); offset += lpcnetplc.FrameSize {
		r.PLC.MarkUpdatedFrameInt16(frames[offset : offset+lpcnetplc.FrameSize])
		n.RawHistoryUpdated = true
	}
	d.PCMHistorySynced = true
}

func (d *Decoder) PrimeDREDPCMHistoryInt16(frames []int16) {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	if r == nil || n == nil || len(frames) < lpcnetplc.FrameSize {
		return
	}
	for offset := 0; offset+lpcnetplc.FrameSize <= len(frames); offset += lpcnetplc.FrameSize {
		r.PLC.MarkUpdatedFrameInt16(frames[offset : offset+lpcnetplc.FrameSize])
		n.RawHistoryUpdated = true
	}
	d.PCMHistorySynced = true
}

func (d *Decoder) recordDREDRawMonoGoodFrame(samples []int16) {
	if d == nil || len(samples) < lpcnetplc.FrameSize {
		return
	}
	d.appendDREDSILKRawHistory(samples)
	if d.directRawCapture {
		d.PrimeDREDPCMHistoryInt16(samples)
	}
}

func (d *Decoder) recordDREDRawMonoLossFrame(samples []int16) {
	if d == nil || !d.PLCModelLoaded {
		return
	}
	d.recordDREDRawMonoGoodFrame(samples)
}

func (d *Decoder) appendDREDSILKRawHistory(samples []int16) {
	capacity := len(d.rawSILKHistory)
	if capacity < lpcnetplc.FrameSize {
		return
	}
	for offset := 0; offset+lpcnetplc.FrameSize <= len(samples); offset += lpcnetplc.FrameSize {
		copy(d.rawSILKHistory[d.RawSILKHistoryPos:], samples[offset:offset+lpcnetplc.FrameSize])
		d.RawSILKHistoryPos = (d.RawSILKHistoryPos + lpcnetplc.FrameSize) % capacity
		if d.RawSILKHistoryFill < capacity {
			d.RawSILKHistoryFill += lpcnetplc.FrameSize
		}
	}
}

// replayDREDSILKRawHistory applies the retained native SILK frames in the
// same 10 ms order as silk/PLC.c's lpcnet_plc_update loop. The ring capacity
// matches LPCNet's PCM history, so replaying its chronological contents
// reconstructs the same PCM window and analysis/prediction cursors.
func (d *Decoder) replayDREDSILKRawHistory() bool {
	if d == nil || d.RawSILKHistoryFill < lpcnetplc.FrameSize || d.PCMHistorySynced {
		return false
	}
	r := d.DREDRecoveryState()
	if r == nil {
		return false
	}
	capacity := len(d.rawSILKHistory)
	start := (d.RawSILKHistoryPos - d.RawSILKHistoryFill + capacity) % capacity
	for offset := 0; offset < d.RawSILKHistoryFill; offset += lpcnetplc.FrameSize {
		frameStart := (start + offset) % capacity
		r.PLC.MarkUpdatedFrameInt16(d.rawSILKHistory[frameStart : frameStart+lpcnetplc.FrameSize])
	}
	d.PCMHistorySynced = true
	if n := d.DREDNeuralState(); n != nil {
		n.RawHistoryUpdated = true
	}
	return true
}

// initDREDCaptureHooks binds the SILK frame hooks beginDREDRawMonoFrameCapture
// installs.
func (d *Decoder) initDREDCaptureHooks() {
	d.rawSILKFrameHook = d.recordDREDRawMonoGoodFrame
	d.rawSILKLossFrameHook = d.recordDREDRawMonoLossFrame
	d.deepPLCLossHook = d.renderDeepPLCLossMono
}

// beginDREDRawMonoFrameCapture retains raw 16 kHz SILK frames and advances
// the live PLC state when the DRED sidecar is active, matching silk/PLC.c's
// lpcnet_plc_update cadence before and after the PLC model is loaded.
func (d *Decoder) beginDREDRawMonoFrameCapture(mode Mode) bool {
	if d == nil || d.SILK == nil || d.channels < 1 || d.channels > 2 {
		return false
	}
	if mode != ModeHybrid && mode != ModeSILK {
		return false
	}
	d.directRawCapture = d.dredSidecarActive() && d.DREDNeuralConcealmentAvailable()
	if d.directRawCapture {
		if !d.EnsureDREDNeuralConcealmentRuntime() {
			d.directRawCapture = false
		} else {
			d.replayDREDSILKRawHistory()
			if n := d.DREDNeuralState(); n != nil {
				n.RawHistoryUpdated = false
			}
		}
	}
	d.SILK.SetRawMonoFrameHook(d.rawSILKFrameHook)
	if d.PLCModelLoaded {
		d.SILK.SetRawMonoLossFrameHook(d.rawSILKLossFrameHook)
	} else {
		d.SILK.SetRawMonoLossFrameHook(nil)
	}
	return true
}

func (d *Decoder) endDREDRawMonoFrameCapture() {
	if d == nil {
		return
	}
	if d.SILK != nil {
		d.SILK.SetRawMonoFrameHook(nil)
		d.SILK.SetRawMonoLossFrameHook(nil)
	}
	d.directRawCapture = false
}

func (d *Decoder) refreshDREDHistoryFromHybridDecoder(samplesPerChannel int) bool {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return false
	}
	nativeSamples, ok := d.hybridDREDLowbandSamples(samplesPerChannel)
	if !ok {
		return false
	}
	n := d.DREDNeuralState()
	if n == nil {
		return false
	}
	if nativeSamples < lpcnetplc.FrameSize || nativeSamples > len(n.UpdateFrames) || nativeSamples%lpcnetplc.FrameSize != 0 {
		return false
	}
	if got := d.SILK.FillMonoOutBufTailFloat(n.UpdateFrames[:nativeSamples], nativeSamples); got != nativeSamples {
		return false
	}
	d.updateDREDPCMHistory(n.UpdateFrames[:nativeSamples])
	n.RawHistoryUpdated = true
	d.discardDREDSILKRawHistory()
	return true
}

// RefreshDREDHistoryFromSILKDecoder seeds the LPCNet/FARGAN entry history from
// retained native int16 SILK lowband. It replays the last LPCNet PCM window
// in 10 ms blocks and falls back to the latest native output when no retained
// history is available. DRED neural concealment runs at 16 kHz, so the raw
// callback accepts only SILK WB samples.
//
// For stereo decoders, the LPCNet/FARGAN entry history remains mono. libopus
// passes the single lpcnet_state only to SILK channel 0 (`n == 0 ? lpcnet :
// NULL` in dec_API.c), so use the native internal mid/channel-0 samples rather
// than post-MS->LR left/right output.
func (d *Decoder) RefreshDREDHistoryFromSILKDecoder() bool {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return false
	}
	if d == nil || d.SILK == nil {
		return false
	}
	if d.RawSILKHistoryFill > 0 {
		if d.PCMHistorySynced {
			return true
		}
		return d.replayDREDSILKRawHistory()
	}
	n := d.DREDNeuralState()
	if n == nil {
		return false
	}
	var (
		nativeLen int
		fsKHz     int
		native    []int16
	)
	if d.channels == 2 {
		var kHz int
		native, kHz = d.SILK.LatestNativeMid()
		if native == nil || kHz != 16 {
			native, kHz = d.SILK.LatestNativeMono()
		}
		if native == nil || kHz != 16 {
			return false
		}
		nativeLen = len(native)
		fsKHz = kHz
	} else {
		var kHz int
		native, kHz = d.SILK.LatestNativeMono()
		if native == nil || kHz != 16 {
			return false
		}
		nativeLen = len(native)
		fsKHz = kHz
	}
	if fsKHz != 16 || nativeLen <= 0 {
		return false
	}
	// DRED runs at 16 kHz; clamp to whole lpcnetplc 10 ms frames and to the
	// retained dredPLCUpdate scratch capacity.
	usable := nativeLen - (nativeLen % lpcnetplc.FrameSize)
	if usable > len(n.UpdateFrames) {
		usable = len(n.UpdateFrames) - (len(n.UpdateFrames) % lpcnetplc.FrameSize)
	}
	if usable < lpcnetplc.FrameSize {
		return false
	}
	start := nativeLen - usable
	d.updateDREDPCMHistoryInt16(native[start : start+usable])
	n.RawHistoryUpdated = true
	return true
}

func (d *Decoder) PrimeDREDCELTEntryHistory(mode Mode, primeAnalysis bool) int {
	// celt_decode_lost excludes the native 96 kHz mode from neural PLC.
	if d == nil || d.sampleRate == 96000 {
		return 0
	}
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return 0
	}
	r := d.DREDRecoveryState()
	neural := d.DREDNeuralState()
	if r == nil || neural == nil || r.PLC.Blend() != 0 || d.CELT == nil {
		return 0
	}
	if mode != ModeCELT && mode != ModeHybrid {
		return 0
	}
	b := d.ensureDRED48kBridgeState()
	var preemphMem float32
	samples, preemphMem := d.CELT.FillPLCUpdate16kMonoWithPreemphasisMem(neural.UpdateFrames[:])
	if b != nil {
		b.PLCPreemphMem = preemphMem
	}
	if samples == 0 {
		return 0
	}
	total := 0
	for offset := 0; offset+lpcnetplc.FrameSize <= samples; offset += lpcnetplc.FrameSize {
		total += r.PLC.MarkUpdatedFrameFloat(neural.UpdateFrames[offset : offset+lpcnetplc.FrameSize])
	}
	if total > 0 {
		// CELT history is reconstructed from the current CELT decode buffer;
		// retained SILK blocks no longer describe this PLC state.
		d.discardDREDSILKRawHistory()
		d.PCMHistorySynced = true
	}
	if primeAnalysis && total > 0 {
		neural.Analysis.Reset()
		if got := neural.Analysis.PrimeHistoryFramesFloat(neural.UpdateFrames[:total]); got != total {
			return 0
		}
	}
	return total
}

func (d *Decoder) generateDREDNeuralFrames16k(dst []float32, samplesPerChannel int) bool {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return false
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	if r == nil || n == nil || samplesPerChannel < lpcnetplc.FrameSize || samplesPerChannel%lpcnetplc.FrameSize != 0 {
		return false
	}
	if dst == nil {
		if samplesPerChannel > len(n.UpdateFrames) {
			return false
		}
		dst = n.UpdateFrames[:samplesPerChannel]
	} else if len(dst) < samplesPerChannel {
		return false
	}
	for offset := 0; offset+lpcnetplc.FrameSize <= samplesPerChannel; offset += lpcnetplc.FrameSize {
		frame := dst[offset : offset+lpcnetplc.FrameSize]
		if r.PLC.Blend() == 0 {
			if !r.PLC.GenerateConcealedFrameFloatWithAnalysis(&n.Analysis, &n.Predictor, &n.FARGAN, frame) {
				return false
			}
		} else {
			if !r.PLC.GenerateConcealedFrameFloat(&n.Predictor, &n.FARGAN, frame) {
				return false
			}
		}
	}
	return true
}

func (d *Decoder) advanceHybridDREDLowbandState(frameSizeSamples int, lowbandSnapshot *silk.DeepPLCLowbandSnapshot) bool {
	if !d.EnsureDREDNeuralConcealmentRuntime() {
		return false
	}
	r := d.DREDRecoveryState()
	n := d.DREDNeuralState()
	nativeSamples, ok := d.hybridDREDLowbandSamples(frameSizeSamples)
	if r == nil || n == nil || !ok {
		return false
	}
	if nativeSamples < lpcnetplc.FrameSize || nativeSamples > len(n.UpdateFrames) || nativeSamples%lpcnetplc.FrameSize != 0 {
		return false
	}
	if !d.generateDREDNeuralFrames16k(n.UpdateFrames[:nativeSamples], nativeSamples) {
		return false
	}
	if lowbandSnapshot != nil {
		d.SILK.RestoreDeepPLCLowbandMono(lowbandSnapshot)
	}
	rendered := n.RenderFrames[:nativeSamples]
	if d.SILK.ApplyDeepPLCLossMono(n.UpdateFrames[:nativeSamples], rendered, n.FARGAN.LastPeriod()) != nativeSamples {
		return false
	}
	if lowbandSnapshot != nil {
		d.SILK.AdvanceDeepPLCLowbandMono(rendered)
	}
	r.Blend = max(r.Blend, r.PLC.Blend())
	r.Recovery += frameSizeSamples
	return true
}

func (d *Decoder) MarkDREDUpdatedPCM(pcm []float32, samplesPerChannel int, mode Mode) {
	if !d.dredSidecarActive() {
		return
	}
	if b := d.DRED48kBridgeState(); b != nil {
		b.LastNeural = false
	}
	r := d.DREDRecoveryState()
	if !d.DREDNeuralConcealmentAvailable() {
		if r != nil {
			r.PLC.ClearBlend()
		}
		return
	}
	if r == nil {
		return
	}
	r.PLC.ClearBlend()
	if mode == ModeSILK {
		n := d.DREDNeuralState()
		if n != nil && n.RawHistoryUpdated {
			return
		}
		if d.RefreshDREDHistoryFromSILKDecoder() {
			return
		}
		if d.sampleRate != 16000 || samplesPerChannel < lpcnetplc.FrameSize || samplesPerChannel%lpcnetplc.FrameSize != 0 {
			return
		}
		switch {
		case d.channels == 1 && len(pcm) >= samplesPerChannel:
			d.updateDREDPCMHistory(pcm[:samplesPerChannel])
		case d.channels == 2 && len(pcm) >= 2*samplesPerChannel:
			if n == nil || samplesPerChannel > len(n.UpdateFrames) {
				return
			}
			mono := n.UpdateFrames[:samplesPerChannel]
			for i := 0; i < samplesPerChannel; i++ {
				mono[i] = 0.5 * (pcm[2*i] + pcm[2*i+1])
			}
			d.updateDREDPCMHistory(mono)
		}
	}
}

type DREDPayload struct {
	DecoderBlob *dnnblob.Blob
	Data        []byte
	Cache       internaldred.Cache
	Decoded     internaldred.Decoded
	Model       *rdovae.Decoder
	Processor   rdovae.Processor
	ModelLoaded bool
}

type DREDRecovery struct {
	PLC      lpcnetplc.State
	Blend    int
	Recovery int
}

type DREDNeural struct {
	Analysis     lpcnetplc.Analysis
	Predictor    lpcnetplc.Predictor
	FARGAN       lpcnetplc.FARGAN
	UpdateFrames [4 * lpcnetplc.FrameSize]float32
	RenderFrames [4 * lpcnetplc.FrameSize]float32

	RawHistoryUpdated bool

	pitchDNNLoaded    bool
	plcModelLoaded    bool
	farganModelLoaded bool
}

type DREDBridge48k struct {
	PLCPCM        [4 * lpcnetplc.FrameSize]int16
	PLCFill       int
	PLCPreemphMem float32
	LastNeural    bool
}

type DREDRuntime struct {
	*DREDPayload
	*DREDRecovery
	*DREDNeural
	*DREDBridge48k
}

// dredStorage is the memory behind DREDRuntime.
type dredStorage struct {
	runtime   DREDRuntime
	recovery  DREDRecovery
	neural    DREDNeural
	bridge48k DREDBridge48k

	lowbandSnapshot silk.DeepPLCLowbandSnapshot // of one DecodeDRED call
}
