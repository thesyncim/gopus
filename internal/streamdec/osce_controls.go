//go:build gopus_osce

package streamdec

// SetOSCEBWE requests OSCE bandwidth extension (OPUS_SET_OSCE_BWE).
func (d *Decoder) SetOSCEBWE(enabled bool) { d.osceBWEEnabled = enabled }

// OSCEBWE reports the request set by SetOSCEBWE.
func (d *Decoder) OSCEBWE() bool { return d.osceBWEEnabled }

// SetOSCELACE overrides the complexity-based LACE/NoLACE selection.
func (d *Decoder) SetOSCELACE(enabled bool) {
	d.osceLACEEnabled = enabled
	d.osceLACEOverrideSet = true
}

// OSCELACE reports whether the override or the complexity enables LACE/NoLACE.
func (d *Decoder) OSCELACE() bool { return d.osceLACEEnabledForComplexity() }
