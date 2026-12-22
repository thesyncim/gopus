//go:build gopus_osce || gopus_dred

package multistream

// DREDModelLoaded reports whether the retained blob contains the DRED decoder
// model family. This method is available in builds tagged gopus_dred or
// gopus_osce.
func (d *Decoder) DREDModelLoaded() bool {
	if d == nil {
		return false
	}
	p := d.decoders[0].DREDPayloadState()
	return p != nil && p.ModelLoaded
}
