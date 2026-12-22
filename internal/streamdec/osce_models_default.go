//go:build gopus_dred && !gopus_osce

package streamdec

import (
	"github.com/thesyncim/gopus/internal/dnnblob"
)

func validateOSCEBWEModel(_ *dnnblob.Blob, _ bool) error {
	return nil
}

func (d *Decoder) bindOSCEBWEModel(_ *dnnblob.Blob, _ bool) error {
	return nil
}

func validateOSCELACEModel(_ *dnnblob.Blob, _ bool) error {
	return nil
}

func (d *Decoder) BindOSCELACEModel(_ *dnnblob.Blob, _ bool) error {
	return nil
}
