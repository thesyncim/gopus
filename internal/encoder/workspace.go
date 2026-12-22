package encoder

import (
	"github.com/thesyncim/gopus/internal/arena"
	"github.com/thesyncim/gopus/internal/celt"
	"github.com/thesyncim/gopus/internal/silk"
)

// Workspace is the per-packet scratch of an Opus encoder: the counterpart of
// the stack opus_encode_native (src/opus_encoder.c) and the SILK and CELT
// encoders below it work on. A packet writes every buffer before reading it, so
// the contents carry nothing from one packet to the next. Encoders that never
// run concurrently can share one, as the streams of a multistream encoder do;
// opus_multistream_encode_native reuses the stack the same way.
//
// The zero value is ready to use. Buffers grow to the largest packet seen and
// never shrink.
type Workspace struct {
	celtWorkspace celt.EncodeWorkspace
	silkWorkspace *silk.EncodeWorkspace // allocated by the first SILK encoder

	// framePayload is the buffer the frame's range coder writes.
	framePayload []byte

	// pcmBump backs scratchDCPCM, scratchDelayedPCM and scratchTransitionPrefill.
	pcmBump                  arena.Bump[opusRes]
	scratchDCPCM             []opusRes // DC rejected PCM buffer
	scratchDelayedPCM        []opusRes // Delay-compensated CELT input
	scratchTransitionPrefill []opusRes // Delay-history CELT transition prefill window (Fs/400)
	scratchSilkPrefill       []opusRes
	scratchCELTPrefill       []opusRes // CELT transition prefill source (Fs/400 * channels)

	scratchFrameSlots       [6][]byte // Per-subframe slice headers for long packets
	scratchFrameBytes       []byte    // Backing storage for kept subframe payloads
	scratchQEXTPayloadBytes []byte    // Backing storage for kept QEXT payloads
}

// reservePCM backs the PCM buffers for a packet of n interleaved samples and a
// CELT transition prefill of prefill samples.
func (w *Workspace) reservePCM(n, prefill int) {
	need := 2*n + prefill
	if w.pcmBump.Cap() >= need {
		return
	}
	w.pcmBump.Ensure(need)
	w.scratchDCPCM = w.pcmBump.AllocN(n)
	w.scratchDelayedPCM = w.pcmBump.AllocN(n)
	w.scratchTransitionPrefill = w.pcmBump.AllocN(prefill)
}

// silkScratch returns the SILK workspace, allocating it on first use.
func (w *Workspace) silkScratch() *silk.EncodeWorkspace {
	if w.silkWorkspace == nil {
		w.silkWorkspace = silk.NewEncodeWorkspace()
	}
	return w.silkWorkspace
}

// CELT returns the CELT workspace for a band analysis that runs between the
// packets of the encoders sharing w.
func (w *Workspace) CELT() *celt.EncodeWorkspace { return &w.celtWorkspace }
