//go:build gopus_fixed_point

package fixedpoint

// ReserveFrameScratch sizes every working buffer for frames of frameSize samples
// per channel and payloads of up to maxPayloadBytes, so that encoding such frames
// never allocates. It preserves all CELT predictor and range-coder state.
func (e *CELTEncoder) ReserveFrameScratch(frameSize, maxPayloadBytes int) {
	if frameSize <= 0 || maxPayloadBytes <= 0 {
		return
	}
	n := frameSize * max(e.upsample, 1)
	channels := e.channels
	bands := len(e.eBands) - 1
	if bands <= 0 {
		return
	}
	s := e.ensureScratch()
	maxPeriod := e.maxPeriod
	maxPitch := max(maxPeriod-3*combFilterMinPeriod, 1)
	ensureInt32(&s.preStorage, channels*(n+maxPeriod))
	if cap(s.prePeriodic) < channels {
		s.prePeriodic = make([][]int32, channels)
	}
	ensureInt16(&s.pitchBuf, (maxPeriod+n)>>1)
	ensureInt16(&s.pitchXLP4, n>>2)
	ensureInt16(&s.pitchYLP4, (n+maxPitch)>>2)
	ensureInt32(&s.pitchXcor, maxPitch>>1)
	ensureInt32(&s.pitchYY, maxPeriod+1)
	ensureInt16(&s.pitchXX, n+maxPeriod)
	ensureInt(&s.offsets, bands)
	ensureInt(&s.importance, bands)
	ensureInt(&s.spreadWeight, bands)
	ensureInt(&s.tfMetric, bands)
	ensureInt(&s.tfPath0, bands)
	ensureInt(&s.tfPath1, bands)
	ensureInt32(&s.tfTmp, n)
	ensureInt32(&s.tfTmp1, n)
	ensureInt32(&s.qNorm, channels*n)
	ensureInt32(&s.qLowbandScratch, n)
	ensureInt32(&s.qXSave, n)
	ensureInt32(&s.qYSave, n)
	ensureInt32(&s.qXSave2, n)
	ensureInt32(&s.qYSave2, n)
	ensureInt32(&s.qNormSave2, n)
	overlap := e.overlap
	bandN := channels * bands
	for _, buf := range []*[]int32{&s.bandE, &s.bandLogE, &s.bandLogE2, &s.surroundDynalloc, &s.energyErr,
		&s.daFollower, &s.daNoise, &s.qceOldIntra, &s.qceErrIntra} {
		ensureInt32(buf, bandN)
	}
	for _, buf := range []*[]int32{&s.tfRes, &s.offsets32, &s.caps, &s.fineQuant, &s.finePriority, &s.pulses,
		&s.daBandLogE3, &s.daMask, &s.daSig} {
		ensureInt32(buf, bands)
	}
	ensureInt32(&s.in, channels*(n+overlap))
	ensureInt32(&s.freq, channels*n)
	ensureInt32(&s.bandX, channels*n)
	s.reserveMDCT(n)
	s.allocScratch.Reserve(bands)
	ensureInt32(&s.prefBefore, channels)
	ensureInt32(&s.prefAfter, channels)
	ensureByteScratch(&s.qCollapse, bandN)
	ensureInt32(&s.toneLPC, 2)
	ensureInt16(&s.toneX, n+overlap)
	ensureInt16(&s.transientTmp, n+overlap)

	// The widest band bounds the PVQ and Hadamard buffers.
	widest := 0
	for i := range bands {
		widest = max(widest, int(e.eBands[i+1]-e.eBands[i]))
	}
	widest *= max(n/e.shortMdctSize, 1)
	ensureInt32(&s.pvqIy, widest+3)
	ensureInt32(&s.pvqY, widest)
	ensureBool(&s.pvqSignx, widest)
	ensureInt32(&s.hadamardTmp, widest)

	s.qceEncStart.ReserveBufferCapacity(maxPayloadBytes)
	s.qceEncIntra.ReserveBufferCapacity(maxPayloadBytes)
	s.rdoSnapPre.ReserveBufferCapacity(maxPayloadBytes)
	s.rdoSnap2.ReserveBufferCapacity(maxPayloadBytes)
	s.qextRDOSnapPre.ReserveBufferCapacity(maxPayloadBytes)
	s.qextRDOSnap2.ReserveBufferCapacity(maxPayloadBytes)
}
