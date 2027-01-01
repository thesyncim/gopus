//go:build gopus_dred || gopus_osce

// USE_WEIGHTS_FILE control surface. libopus only exposes OPUS_SET_DNN_BLOB when
// a model-consuming runtime is compiled in (ENABLE_DRED/ENABLE_OSCE/
// ENABLE_DEEP_PLC). gopus compiles these model-loading SetDNNBlob controls with
// gopus_dred or gopus_osce; default builds return
// ErrOptionalExtensionUnavailable from dnn_blob_controls_default.go.

package gopus

import "github.com/thesyncim/gopus/internal/dnnmodels"

// SetDNNBlob validates and loads the optional USE_WEIGHTS_FILE decoder model
// blob. It copies data before retaining it, returns ErrInvalidArgument for nil,
// malformed, or incompatible data, and retains the blob across Reset. This
// control is available with the gopus_dred or gopus_osce build tag.
func (d *Decoder) SetDNNBlob(data []byte) error {
	bundle, err := dnnmodels.LoadDecoder(data)
	if err != nil {
		return ErrInvalidArgument
	}
	if err := d.dec.SetDNNModels(bundle); err != nil {
		return ErrInvalidArgument
	}
	return nil
}

// SetSharedDNNBlob binds a pre-validated, immutable DNNBlob loaded via
// LoadDNNBlob without copying or re-parsing weights. A nil blob or a blob
// missing required decoder model families returns ErrInvalidArgument and leaves
// any currently bound model unchanged. This control is available with the
// gopus_dred or gopus_osce build tag.
func (d *Decoder) SetSharedDNNBlob(blob *DNNBlob) error {
	if d == nil || blob == nil || blob.bundle.ValidateDecoder() != nil {
		return ErrInvalidArgument
	}
	if err := d.dec.SetDNNModels(blob.bundle); err != nil {
		return ErrInvalidArgument
	}
	return nil
}

// SetDNNBlob validates and loads the optional USE_WEIGHTS_FILE encoder model
// blob. It copies data before retaining it, returns ErrInvalidArgument for nil,
// malformed, or incompatible data, and retains the blob across Reset. This
// control is available with the gopus_dred or gopus_osce build tag.
func (e *Encoder) SetDNNBlob(data []byte) error {
	bundle, err := dnnmodels.LoadEncoder(data)
	if err != nil {
		return ErrInvalidArgument
	}
	e.dnnBlob = bundle.Blob
	e.enc.SetDNNModels(bundle)
	return nil
}

// SetSharedDNNBlob binds a pre-validated, immutable DNNBlob loaded via
// LoadDNNBlob without copying or re-parsing weights. A nil blob or a blob
// missing required encoder model families returns ErrInvalidArgument and leaves
// any currently bound model unchanged. This control is available with the
// gopus_dred or gopus_osce build tag.
func (e *Encoder) SetSharedDNNBlob(blob *DNNBlob) error {
	if e == nil || blob == nil || blob.bundle.ValidateEncoder() != nil {
		return ErrInvalidArgument
	}
	e.dnnBlob = blob.bundle.Blob
	e.enc.SetDNNModels(blob.bundle)
	return nil
}

// SetDNNBlob validates and loads the optional USE_WEIGHTS_FILE encoder model
// blob. It copies data before retaining it, returns ErrInvalidArgument for nil,
// malformed, or incompatible data, and retains the blob across Reset. This
// control is available with the gopus_dred or gopus_osce build tag.
func (e *MultistreamEncoder) SetDNNBlob(data []byte) error {
	bundle, err := dnnmodels.LoadEncoder(data)
	if err != nil {
		return ErrInvalidArgument
	}
	e.dnnBlob = bundle.Blob
	e.enc.SetDNNModels(bundle)
	return nil
}

// SetSharedDNNBlob binds a pre-validated, immutable DNNBlob loaded via
// LoadDNNBlob without copying or re-parsing weights. A nil blob or a blob
// missing required encoder model families returns ErrInvalidArgument and leaves
// any currently bound model unchanged. This control is available with the
// gopus_dred or gopus_osce build tag.
func (e *MultistreamEncoder) SetSharedDNNBlob(blob *DNNBlob) error {
	if e == nil || blob == nil || blob.bundle.ValidateEncoder() != nil {
		return ErrInvalidArgument
	}
	e.dnnBlob = blob.bundle.Blob
	e.enc.SetDNNModels(blob.bundle)
	return nil
}

// SetDNNBlob validates and loads the optional USE_WEIGHTS_FILE decoder model
// blob. It copies data before retaining it, returns ErrInvalidArgument for nil,
// malformed, or incompatible data, and retains the blob across Reset. This
// control is available with the gopus_dred or gopus_osce build tag.
func (d *MultistreamDecoder) SetDNNBlob(data []byte) error {
	bundle, err := dnnmodels.LoadDecoder(data)
	if err != nil {
		return ErrInvalidArgument
	}
	if err := d.dec.SetDNNModels(bundle); err != nil {
		return ErrInvalidArgument
	}
	d.dnnBlob = bundle.Blob
	return nil
}

// SetSharedDNNBlob binds a pre-validated, immutable DNNBlob loaded via
// LoadDNNBlob without copying or re-parsing weights. A nil blob or a blob
// missing required decoder model families returns ErrInvalidArgument and leaves
// any currently bound model unchanged. This control is available with the
// gopus_dred or gopus_osce build tag.
func (d *MultistreamDecoder) SetSharedDNNBlob(blob *DNNBlob) error {
	if d == nil || blob == nil || blob.bundle.ValidateDecoder() != nil {
		return ErrInvalidArgument
	}
	if err := d.dec.SetDNNModels(blob.bundle); err != nil {
		return ErrInvalidArgument
	}
	d.dnnBlob = blob.bundle.Blob
	return nil
}
