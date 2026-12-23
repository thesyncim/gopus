//go:build !gopus_fixed_point

package gopus

// The fixed-point integer multistream output helpers are no-ops in the default
// build. These stubs keep the call sites identical across builds at zero cost.
func (d *MultistreamDecoder) fixedDecodeInt16(_ []byte, _ []int16, _ int) (bool, error) {
	return false, nil
}

func (d *MultistreamDecoder) fixedDecodeInt24(_ []byte, _ []int32, _ int) (bool, error) {
	return false, nil
}

// reserveIntegerOutput sizes the float32 mix that DecodeInt16 and DecodeInt24
// convert for the longest packet.
func (d *MultistreamDecoder) reserveIntegerOutput() {
	d.decodeScratch = make([]float32, int(d.sampleRate)*3/25*int(d.channels))
}
