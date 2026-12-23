//go:build !gopus_dred && !gopus_osce

package streamdec

import (
	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/opuspacket"
)

type decoderDREDFields struct{}

type DREDRuntime struct{}

type DREDRecovery struct {
	Recovery int
}

func (d *Decoder) DREDState() *DREDRuntime {
	return nil
}

func (d *Decoder) DREDRecoveryState() *DREDRecovery {
	return nil
}

// SetDNNBlob retains blob and the model families it carries.
func (d *Decoder) SetDNNBlob(blob *dnnblob.Blob) error {
	var models dnnblob.DecoderModelState
	if blob != nil {
		models = blob.DecoderModels()
	}
	d.DNNBlob = blob
	d.PitchDNNLoaded = models.PitchDNN
	d.PLCModelLoaded = models.PLC
	d.FARGANModelLoaded = models.FARGAN
	d.SetOSCEModelState(models)
	return nil
}

func (d *Decoder) DREDNeuralModelsLoaded() bool {
	return d != nil && (d.PitchDNNLoaded || d.PLCModelLoaded || d.FARGANModelLoaded)
}

func (d *Decoder) dredDecodeSidecarPossible() bool {
	return false
}

func (d *Decoder) DREDNeuralRuntimeLoaded() bool {
	return false
}

func (d *Decoder) DREDNeuralConcealmentReady() bool {
	return false
}

func (d *Decoder) DREDNeuralConcealmentAvailable() bool {
	return false
}

func (d *Decoder) dredFECFeaturesQueued() bool {
	return false
}

func (d *Decoder) DREDCachedPayloadActive() bool {
	return false
}

func (d *Decoder) DREDPayloadScannerActive() bool {
	return false
}

func (d *Decoder) DREDGoodPacketMarkerActive() bool {
	return false
}

func (d *Decoder) clearDREDPayloadState() {}

func (d *Decoder) invalidateDREDPayloadState() {}

func (d *Decoder) resetDRED48kNeuralBridge() {}

func (d *Decoder) resetDREDRuntimeState() {}

func (d *Decoder) decodeSILKNeuralPLCInto(_ []float32, _ int, _ PLCDecodeState) (int, bool, error) {
	return 0, false, nil
}

func (d *Decoder) decodeCELTNeuralPLCInto(_ []float32, _ int, _ PLCDecodeState) (int, bool, error) {
	return 0, false, nil
}

func (d *Decoder) beginHybridDREDLowbandHook() bool { return false }

func (d *Decoder) beginDREDFECLowbandHook() bool { return false }

func (d *Decoder) prepareDREDHistoryForSILKTransition() {}

func (d *Decoder) prepareDREDHistoryForCELTTransition() {}

func (d *Decoder) clearDREDBlendAfterCELTPacket() {}

func (d *Decoder) endHybridDREDLowbandHook() {}

func (d *Decoder) initDREDCaptureHooks() {}

func (d *Decoder) beginDREDRawMonoFrameCapture(_ Mode) bool { return false }

func (d *Decoder) endDREDRawMonoFrameCapture() {}

func (d *Decoder) maybeCacheDREDPayload(*opuspacket.Packet) {}

func (d *Decoder) markDREDConcealed() {}

func (d *Decoder) MarkDREDUpdatedPCM(_ []float32, _ int, _ Mode) {}
