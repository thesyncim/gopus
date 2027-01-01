//go:build gopus_osce

package dnnmodels

import (
	"github.com/thesyncim/gopus/internal/dnnblob"
	osceBWE "github.com/thesyncim/gopus/internal/osce/bwe"
	osceLACE "github.com/thesyncim/gopus/internal/osce/lace"
)

type osceModels struct {
	OSCEBWE  *osceBWE.Model
	OSCELACE *osceLACE.Model
}

func (b *osceModels) loadOSCE(blob *dnnblob.Blob, models dnnblob.DecoderModelState) error {
	if models.OSCEBWE {
		m, err := osceBWE.LoadModel(blob)
		if err != nil {
			return err
		}
		b.OSCEBWE = m
	}
	if models.OSCE {
		m, err := osceLACE.Load(blob)
		if err != nil {
			return err
		}
		b.OSCELACE = m
	}
	return nil
}
