//go:build gopus_dred || gopus_osce

package gopus

import "github.com/thesyncim/gopus/internal/dnnmodels"

// DNNBlob holds a validated, immutable copy of a USE_WEIGHTS_FILE blob and its
// pre-parsed neural model views. It is safe to share concurrently across any
// number of Decoder, Encoder, MultistreamDecoder, MultistreamEncoder, and
// DREDDecoder instances via SetSharedDNNBlob.
type DNNBlob struct {
	bundle *dnnmodels.Bundle
}

// LoadDNNBlob copies and validates data and eagerly parses every compatible
// neural model family present in the blob so codecs bound via SetSharedDNNBlob
// share one copy of the weights without duplicating or re-parsing them. It
// returns ErrInvalidArgument for nil, malformed, incompatible, or empty blobs.
// This helper is available with the gopus_dred or gopus_osce build tag.
func LoadDNNBlob(data []byte) (*DNNBlob, error) {
	bundle, err := dnnmodels.Load(data)
	if err != nil {
		return nil, ErrInvalidArgument
	}
	return &DNNBlob{bundle: bundle}, nil
}
