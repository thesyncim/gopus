//go:build !gopus_dred && !gopus_osce

package streamdec

import "github.com/thesyncim/gopus/internal/dnnblob"

type decoderOSCEFields struct{}

func (d *Decoder) SetOSCEModelState(_ dnnblob.DecoderModelState) {}

func (d *Decoder) osceBWEActive() bool {
	return false
}
