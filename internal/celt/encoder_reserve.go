package celt

// ReserveEncodeScratch sizes the buffers reached when an Opus child encoder
// switches into CELT, including the analysis buffers that EncodeFrame grows
// after its ordinary frame scratch has been prepared.
func (e *Encoder) ReserveEncodeScratch(frameSize int) {
	if frameSize <= 0 {
		return
	}
	e.ensureScratch(frameSize)
	e.reserveRangeCoderSnapshots()
	if e.upsample > 1 {
		ensureFloat32Slice(&e.scratch.upsampleStuff, frameSize*int(e.channels))
	}
	ensureByteSlice(&e.scratch.reBuf, int(e.packetSizeCap()))
	if n := MaxBands * int(e.channels); cap(e.energyMask) < n {
		e.energyMask = append(make([]celtGLog, 0, n), e.energyMask...)
	}
	bands := e.predStride()
	channels := int(e.channels)
	needed := bands * channels
	if cap(e.lastBandLogE) < needed {
		grown := make([]celtGLog, len(e.lastBandLogE), needed)
		copy(grown, e.lastBandLogE)
		e.lastBandLogE = grown
	}
	if cap(e.lastBandLogE2) < needed {
		grown := make([]celtGLog, len(e.lastBandLogE2), needed)
		copy(grown, e.lastBandLogE2)
		e.lastBandLogE2 = grown
	}
	e.scratch.dynallocOldBandE = ensureGLogSlice(&e.scratch.dynallocOldBandE, needed)
	e.dynallocScratch.EnsureDynallocScratch(bands, channels)
}

// reserveRangeCoderSnapshots sizes the range coder snapshots of the coarse
// energy trial and the theta RDO for a full packet. Complexity decides per frame
// which of them a frame takes.
func (e *Encoder) reserveRangeCoderSnapshots() {
	e.scratch.coarseStartState.ReserveBufferCapacity(celtPacketSizeCap)
	e.scratch.coarseIntraState.ReserveBufferCapacity(celtPacketSizeCap)
	if e.channels == 2 {
		e.bandEncScratch.ecSave.ReserveBufferCapacity(celtPacketSizeCap)
		e.bandEncScratch.ecSave0.ReserveBufferCapacity(celtPacketSizeCap)
	}
	n := e.predStride() * int(e.channels)
	ensureGLogSliceNoClear(&e.scratch.coarseIntraOldE, n)
	ensureGLogSliceNoClear(&e.scratch.coarseIntraErr, n)
	ensureFloat32Slice(&e.tonalityScratch.Powers, int(e.scratchShape.frameSize))
	ensureFloat32Slice(&e.tonalityScratch.BandTonality, MaxBands)
}
