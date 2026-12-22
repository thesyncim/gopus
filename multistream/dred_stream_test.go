//go:build gopus_dred || gopus_osce

package multistream

import (
	"testing"

	"github.com/thesyncim/gopus/internal/dnnblob"
	internaldred "github.com/thesyncim/gopus/internal/dred"
	"github.com/thesyncim/gopus/internal/streamdec"
)

func setDNNBlobForTest(t *testing.T, dec *Decoder, blob *dnnblob.Blob) {
	t.Helper()
	if err := dec.SetDNNBlob(blob); err != nil {
		t.Fatalf("SetDNNBlob: %v", err)
	}
}

// setDREDDecoderBlobForTest arms the standalone DRED decoder model on every
// stream.
func setDREDDecoderBlobForTest(dec *Decoder, blob *dnnblob.Blob) {
	for i := range dec.decoders {
		dec.decoders[i].SetDREDDecoderBlob(blob)
	}
}

// dredStates returns the DRED state of the streams that hold any.
func dredStates(dec *Decoder) []*streamdec.DREDRuntime {
	var states []*streamdec.DREDRuntime
	for i := range dec.decoders {
		if s := dec.decoders[i].DREDState(); s != nil {
			states = append(states, s)
		}
	}
	return states
}

func dredPayloadAllocated(dec *Decoder) bool {
	for i := range dec.decoders {
		if dec.decoders[i].DREDPayloadState() != nil {
			return true
		}
	}
	return false
}

func dredCache(dec *Decoder, stream int) internaldred.Cache {
	if p := dec.decoders[stream].DREDPayloadState(); p != nil {
		return p.Cache
	}
	return internaldred.Cache{}
}

func dredRecovery(dec *Decoder, stream int) int {
	if r := dec.decoders[stream].DREDRecoveryState(); r != nil {
		return r.Recovery
	}
	return 0
}

func dredBlend(dec *Decoder, stream int) int {
	if r := dec.decoders[stream].DREDRecoveryState(); r != nil {
		return r.PLC.Blend()
	}
	return 0
}

// dredSidecarActive reports whether any stream holds a cached payload, a
// recovery cursor or a live 48 kHz neural bridge.
func dredSidecarActive(dec *Decoder) bool {
	for i := range dec.decoders {
		cache := dredCache(dec, i)
		if !cache.Empty() || dredRecovery(dec, i) != 0 {
			return true
		}
		if b := dec.decoders[i].DRED48kBridgeState(); b != nil && (b.LastNeural || b.PLCFill != 0) {
			return true
		}
	}
	return false
}
