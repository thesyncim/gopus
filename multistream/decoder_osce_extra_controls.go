//go:build gopus_osce

package multistream

// OSCEModelsLoaded reports whether the retained blob contains the LACE and
// NoLACE OSCE model families.
func (d *Decoder) OSCEModelsLoaded() bool {
	return d.decoders[0].OSCEModelsLoaded
}

// OSCEBWEModelLoaded reports whether the retained blob contains the OSCE_BWE
// model family. OSCE methods in this file are available in builds tagged
// gopus_osce.
func (d *Decoder) OSCEBWEModelLoaded() bool {
	return d.decoders[0].OSCEBWEModelLoaded
}

// SetOSCEBWE stores the OSCE_BWE enable setting on every stream decoder,
// matching libopus OPUS_SET_OSCE_BWE. It does not load the OSCE_BWE model;
// SetDNNBlob handles model loading separately.
func (d *Decoder) SetOSCEBWE(enabled bool) {
	for i := range d.decoders {
		d.decoders[i].SetOSCEBWE(enabled)
	}
}

// OSCEBWE reports the stored tag-gated OSCE_BWE enable state.
func (d *Decoder) OSCEBWE() bool {
	return d.decoders[0].OSCEBWE()
}

// SetOSCELACE explicitly overrides the complexity-based OSCE LACE/NoLACE
// selection on every stream decoder. Without an explicit override, each stream
// follows libopus and selects no method below complexity 6, LACE at 6, and
// NoLACE at 7 or above.
func (d *Decoder) SetOSCELACE(enabled bool) {
	for i := range d.decoders {
		d.decoders[i].SetOSCELACE(enabled)
	}
}

// OSCELACE reports whether the OSCE LACE/NoLACE gate is enabled by the
// explicit override or by decoder complexity.
func (d *Decoder) OSCELACE() bool {
	return d != nil && d.decoders[0].OSCELACE()
}
