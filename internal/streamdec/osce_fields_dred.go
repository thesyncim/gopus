//go:build gopus_dred && !gopus_osce

package streamdec

import "github.com/thesyncim/gopus/internal/dnnblob"

type decoderOSCEFields struct {
	OSCEModelsLoaded    bool
	OSCELACEModelLoaded bool
	OSCEBWEModelLoaded  bool
}

func (d *Decoder) SetOSCEModelState(models dnnblob.DecoderModelState) {
	d.OSCEModelsLoaded = models.OSCE
	d.OSCELACEModelLoaded = models.OSCE
	d.OSCEBWEModelLoaded = models.OSCEBWE
}

func (d *Decoder) osceBWEActive() bool {
	return false
}
