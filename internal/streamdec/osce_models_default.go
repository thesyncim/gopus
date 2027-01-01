//go:build gopus_dred && !gopus_osce

package streamdec

import (
	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/dnnmodels"
)

func (d *Decoder) bindOSCEPrepared(_ *dnnmodels.Bundle) {}

func (d *Decoder) BindOSCELACEModel(_ *dnnblob.Blob, _ bool) error {
	return nil
}
