//go:build gopus_dred && !gopus_osce

package dnnmodels

import "github.com/thesyncim/gopus/internal/dnnblob"

type osceModels struct{}

func (b *osceModels) loadOSCE(_ *dnnblob.Blob, _ dnnblob.DecoderModelState) error {
	return nil
}
