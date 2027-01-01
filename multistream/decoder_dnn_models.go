//go:build gopus_dred || gopus_osce

package multistream

import "github.com/thesyncim/gopus/internal/dnnmodels"

// SetDNNModels binds pre-parsed, immutable neural model views from bundle onto
// every elementary stream decoder without copying or re-parsing weights.
func (d *Decoder) SetDNNModels(bundle *dnnmodels.Bundle) error {
	for i := range d.decoders {
		if err := d.decoders[i].SetDNNModels(bundle); err != nil {
			return err
		}
	}
	if bundle != nil {
		d.dnnBlob = bundle.Blob
	} else {
		d.dnnBlob = nil
	}
	return nil
}
