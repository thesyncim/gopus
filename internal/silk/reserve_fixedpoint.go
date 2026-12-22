//go:build gopus_fixed_point

package silk

// reserveFixed sizes the integer encoder's scratch and the LBRR pulses it keeps
// for the next packet.
func (e *Encoder) reserveFixed(maxPayloadBytes int) {
	if e.fixed == nil {
		return
	}
	e.fixed.scratchBuf().reserve(maxPayloadBytes)
	for i := range e.lbrrPulses {
		if cap(e.lbrrPulses[i]) < maxFrameLength {
			e.lbrrPulses[i] = append(make([]int8, 0, maxFrameLength), e.lbrrPulses[i]...)
		}
	}
}

// reserve sizes every buffer for the longest frame at the highest internal rate,
// 20 ms at 16 kHz, and range coder buffers of up to maxPayloadBytes.
func (sc *silkFixedEncodeScratch) reserve(maxPayloadBytes int) {
	const (
		ltpMemLength = ltpMemLengthMs * maxFsKHz
		subfrLength  = maxFrameLength / maxNbSubfr
		pitchFrame   = (peLTPMemLengthMS + maxNbSubfr*peSubfrLengthMS) * maxFsKHz
		// find_pitch_lags whitens the LTP memory, the frame and the look-ahead.
		pitchBufLen = ltpMemLength + maxFrameLength + laPitchMs*maxFsKHz
		pitchWinLen = (ltpMemLengthMs + 2*laPitchMs) * maxFsKHz
		shapeWinLen = subfrLength + 2*laShapeMs*maxFsKHz
	)
	for _, buf := range []*[]int32{&sc.resNrgQ, &sc.gainsQ16, &sc.harmShapeGainQ14, &sc.tiltQ14, &sc.lfShpQ14,
		&sc.pitchLQ, &sc.gq, &sc.lbrrTempGainsQ16, &sc.fpResNrg, &sc.pgGainsUnqQ16} {
		ensureInt32Slice(buf, maxNbSubfr)
	}
	ensureInt16Slice(&sc.predCoefFlat, 2*maxLPCOrder)
	ensureInt16Slice(&sc.arQ13, maxNbSubfr*maxShapeLpcOrder)
	ensureInt16Slice(&sc.ltpCoefQ14, maxNbSubfr*ltpOrderConst)
	ensureInt8Slice(&sc.gainIndices, maxNbSubfr)
	ensureByteSlice(&sc.ecBufCopy, maxPayloadBytes)
	ensureInt8Slice(&sc.pulses, maxFrameLength)
	ensureInt8Slice(&sc.lbrrPulses, maxFrameLength)
	ensureInt16Slice(&sc.lpcInPre, maxNbSubfr*maxLPCOrder+maxFrameLength)
	ensureInt16Slice(&sc.fpLTPCoefQ14, maxNbSubfr*ltpOrderConst)
	ensureInt32Slice(&sc.xXLTPQ17, maxNbSubfr*ltpOrderConst)
	ensureInt32Slice(&sc.XXLTPQ17, maxNbSubfr*ltpOrderConst*ltpOrderConst)
	ensureIntSlice(&sc.fpResNrgQ, maxNbSubfr)
	for _, buf := range []*[]int16{&sc.fpNLSFQ15, &sc.fpPrevNLSFQ15, &sc.nlsfWQW, &sc.nlsf0TempQ15,
		&sc.nlsfW0TempQW, &sc.predCoefQ12_0, &sc.predCoefQ12_1} {
		ensureInt16Slice(buf, maxLPCOrder)
	}
	ensureInt8Slice(&sc.nlsfIndices, maxLPCOrder+1)
	ensureInt8Slice(&sc.pgGainsIndices, maxNbSubfr)
	ensureInt16Slice(&sc.findLPCRes, 2*(subfrLength+maxLPCOrder))
	ensureInt16Slice(&sc.flWsig, pitchWinLen)
	ensureInt32Slice(&sc.flAutoCorr, maxFindPitchLPCOrder+1)
	ensureInt16Slice(&sc.flRes, pitchBufLen)
	ensureInt32Slice(&sc.nsAutoCorr, maxShapeLpcOrder+1)
	ensureInt32Slice(&sc.nsReflCoefQ16, maxShapeLpcOrder)
	ensureInt32Slice(&sc.nsArQ24, maxShapeLpcOrder)
	ensureInt16Slice(&sc.nsXWindowed, shapeWinLen)
	ensureInt16Slice(&sc.vadX, maxFrameLength+maxFrameLength/4)
	ensureInt16Slice(&sc.reLpcRes, maxNbSubfr/2*(maxLPCOrder+subfrLength))
	ensureInt16Slice(&sc.acXX, pitchWinLen)
	ensureInt16Slice(&sc.paFrameScaled, pitchFrame)
	ensureInt16Slice(&sc.paFrame8kHzBuf, pitchFrame/2)
	ensureInt32Slice(&sc.paResScratch, pitchFrame+4)
	ensureInt16Slice(&sc.paFrame4kHz, pitchFrame/4)
	ensureInt16Slice(&sc.paC, maxNbSubfr*peCStride8kHz)
	ensureInt32Slice(&sc.paXcorr32, peMaxLag4kHz-peMinLag4kHz+1)
	ensureIntSlice(&sc.paDSrch, peDSrchLength)
	ensureInt16Slice(&sc.paDComp, peDCompStride)
	ensureStage3LagSlice(&sc.paEnergiesSt3, maxNbSubfr*peNbCbksStage3Max)
	ensureStage3LagSlice(&sc.paCrossCorrSt3, maxNbSubfr*peNbCbksStage3Max)
	ensureInt32Slice(&sc.nsqSLTPQ15, ltpMemLength+maxFrameLength)
	ensureInt16Slice(&sc.nsqSLTP, ltpMemLength+maxFrameLength)
	ensureInt32Slice(&sc.nsqXScQ10, subfrLength)
	ensureNSQDelDecSlice(&sc.nsqDelDec, maxDelDecStates)
	ensureNSQSamplePairSlice(&sc.nsqSampleState, maxDelDecStates)
}
