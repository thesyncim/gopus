//go:build !gopus_dred && !gopus_osce

package gopus

// DNNBlob holds a validated, immutable copy of a USE_WEIGHTS_FILE blob and its
// pre-parsed neural model views. Build with -tags gopus_dred or -tags gopus_osce
// to load models.
type DNNBlob struct{}

// LoadDNNBlob returns ErrOptionalExtensionUnavailable in the default build.
// Build with -tags gopus_dred or -tags gopus_osce to enable model loading.
func LoadDNNBlob(_ []byte) (*DNNBlob, error) {
	return nil, ErrOptionalExtensionUnavailable
}
