package multistream

// Reserve sizes every buffer for packets of frameSize samples per channel, so
// that encoding such packets never allocates. Reserving a smaller size than
// before changes nothing.
func (e *Encoder) Reserve(frameSize int) {
	if frameSize <= 0 {
		return
	}
	e.reservedFrameSize = max(e.reservedFrameSize, int32(frameSize))
	for i, enc := range e.encoders {
		enc.Reserve(frameSize, e.alwaysCELT(i))
	}
	e.streamInputScratch = ensureStreamBuffers(e.streamInputScratch, frameSize, e.coupledStreams, e.streams)
	if e.mappingFamily == 3 {
		e.analysisInputScratch = ensureStreamBuffers(e.analysisInputScratch, frameSize, e.coupledStreams, e.streams)
	}
	if n := frameSize * e.inputChannels; cap(e.int16Scratch) < n {
		e.int16Scratch = make([]float32, n)
	}
	// An Opus packet holds at most 48 frames.
	e.packetParser.sizes(maxPacketExtensionFrames)
	e.packetParser.frameSlots(maxPacketExtensionFrames)
	e.packetParser.lengthSlots(maxPacketExtensionFrames)
	if e.isSurroundMapping() && !e.restrictedSilk {
		e.surroundAnalysis.reserve(frameSize * resamplingFactor(int(e.sampleRate)))
	}
}

// alwaysCELT reports whether applyPerStreamPolicy forces stream to CELT.
func (e *Encoder) alwaysCELT(stream int) bool {
	return !e.restrictedSilk &&
		(e.isSurroundMapping() && (stream < e.coupledStreams || stream == e.lfeStream) || e.isAmbisonicsMapping())
}
