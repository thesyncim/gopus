//go:build gopus_qext

package celt

type decoderQEXTFields struct {
	qext    *decoderQEXTState
	qextVal decoderQEXTState
}

func (d *Decoder) initQEXTState() {
	d.qext = &d.qextVal
}

func (d *Decoder) qextState() *decoderQEXTState {
	return d.qext
}

func (d *Decoder) clearQEXTState() {
	d.qext.pendingPayload = nil
	clear(d.qext.oldBandE)
}
