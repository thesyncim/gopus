package celt

// EncodeWorkspace is the per-frame scratch of a CELT encoder, the counterpart
// of the stack celt_encode_with_ec (celt/celt_encoder.c) works on. A frame
// writes every buffer before reading it, so the contents carry nothing from one
// frame to the next and encoders that never run concurrently can share one
// workspace. Encoders that share must use the same mode tables: the workspace
// keeps the transforms of a scaled custom mode.
//
// A packet or QEXT payload returned by EncodeFrame points into the workspace
// and is valid until the next frame of any encoder sharing it.
//
// The zero value is ready to use. Buffers grow to the largest frame seen and
// never shrink; Encoder.ReserveEncodeScratch sizes them ahead of time.
type EncodeWorkspace struct {
	tonalityScratch tonalityScratch
	bandEncScratch  bandEncodeScratch
	scratch         encoderScratch
	tfScratch       TFAnalysisScratch
	dynallocScratch DynallocScratch

	// gen counts the times a buffer was carved anew. An encoder whose last
	// sizing has the current gen finds every buffer with the capacity it needs.
	gen uint64
}
