//go:build !gopus_qext

package celt

type decoderQEXTFields struct{}

func (d *Decoder) initQEXTState() {}

func (d *Decoder) qextState() *decoderQEXTState {
	return nil
}

func (d *Decoder) clearQEXTState() {}
