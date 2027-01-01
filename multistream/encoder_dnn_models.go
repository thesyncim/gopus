//go:build gopus_dred || gopus_osce

package multistream

import "github.com/thesyncim/gopus/internal/dnnmodels"

// SetDNNModels binds pre-parsed, immutable encoder models from bundle onto all
// child stream encoders without copying or re-parsing weights.
func (e *Encoder) SetDNNModels(bundle *dnnmodels.Bundle) {
	if bundle != nil {
		e.dnnBlob = bundle.Blob
	} else {
		e.dnnBlob = nil
	}
	for _, enc := range e.encoders {
		enc.SetDNNModels(bundle)
	}
}
