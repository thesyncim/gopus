package multistream

import "github.com/thesyncim/gopus/internal/dnnblob"

// SetDNNBlob retains a validated USE_WEIGHTS_FILE blob and binds its models to
// every elementary stream decoder. A nil blob clears the model bindings. When a
// model family fails to load it returns the error and keeps the current blob.
func (d *Decoder) SetDNNBlob(blob *dnnblob.Blob) error {
	for i := range d.decoders {
		if err := d.decoders[i].SetDNNBlob(blob); err != nil {
			return err
		}
	}
	d.dnnBlob = blob
	return nil
}

// DNNBlobLoaded reports whether a validated model blob is retained.
func (d *Decoder) DNNBlobLoaded() bool {
	return d.dnnBlob != nil
}

// PitchDNNLoaded reports whether the retained blob contains libopus's shared
// decoder pitch model family.
func (d *Decoder) PitchDNNLoaded() bool {
	return d.decoders[0].PitchDNNLoaded
}

// PLCModelLoaded reports whether the retained blob contains the PLC model family.
func (d *Decoder) PLCModelLoaded() bool {
	return d.decoders[0].PLCModelLoaded
}

// FARGANModelLoaded reports whether the retained blob contains the FARGAN model family.
func (d *Decoder) FARGANModelLoaded() bool {
	return d.decoders[0].FARGANModelLoaded
}
