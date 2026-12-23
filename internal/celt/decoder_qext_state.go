package celt

import "github.com/thesyncim/gopus/internal/rangecoding"

// decoderQEXTState is the QEXT state one decoder keeps between calls.
type decoderQEXTState struct {
	pendingPayload []byte
	// oldBandE is st->qext_oldBandE, stored in oldBandEBuf. It is empty until
	// the first extension payload that carries extension bands.
	oldBandE    []celtGLog
	oldBandEBuf [2 * nbQEXTBands]celtGLog
}

// qextDecodeScratch is the QEXT part of a DecodeWorkspace.
type qextDecodeScratch struct {
	decode       preparedQEXTDecode
	bands        bandDecodeScratch
	combPhase    hd96kCombPhase
	rangeDecoder rangecoding.Decoder

	collapseMasks [2 * nbQEXTBands]byte
	energies      [2 * nbQEXTBands]celtGLog
	extraPulses   [qextMaxBaseBands + nbQEXTBands]int32
	extraQuant    [qextMaxBaseBands + nbQEXTBands]int32
}

// hd96kCombPhase holds the even/odd phase buffers of the native 96 kHz comb
// filter (comb_filter_qext).
type hd96kCombPhase struct {
	window []float32
	phase  []float32
}
