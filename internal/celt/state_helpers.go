package celt

// handleChannelTransition mirrors CELT_SET_CHANNELS in celt_decoder.c.
// Received mono frames update both energy histories during decoding; changing
// the coded channel count preserves each output channel's overlap and PLC state.
func (d *Decoder) handleChannelTransition(streamChannels int) bool {
	previous := d.prevStreamChannels
	d.prevStreamChannels = int32(streamChannels)
	return d.channels == 2 && previous != 0 && previous != int32(streamChannels)
}

// qextOldBandE returns st->qext_oldBandE with room for the active channels.
func (d *Decoder) qextOldBandE() []celtGLog {
	state := d.qextState()
	if needed := nbQEXTBands * int(d.channels); len(state.oldBandE) < needed {
		state.oldBandE = state.oldBandEBuf[:needed]
	}
	return state.oldBandE
}

// prepareMonoEnergyFromStereo mirrors libopus behavior for mono streams by
// using the max of L/R energies for prediction when stereo history exists.
func (d *Decoder) prepareMonoEnergyFromStereo() {
	stride := d.predStride()
	if d.channels != 1 || len(d.prevEnergy) < stride*2 {
		return
	}
	left := d.prevEnergy[:stride]
	right := d.prevEnergy[stride : 2*stride]
	right = right[:len(left)]
	for i, r := range right {
		if r > left[i] {
			left[i] = r
		}
	}
}

// PrevEnergy returns the previous frame's band energies.
// Used for inter-frame energy prediction in coarse energy decoding.
// Layout: [band0_ch0, band1_ch0, ..., band20_ch0, band0_ch1, ..., band20_ch1]
func (d *Decoder) PrevEnergy() []float32 {
	out := make([]float32, len(d.prevEnergy))
	copy(out, d.prevEnergy)
	return out
}

// SetPrevEnergy copies the given energies to the previous energy buffer.
func (d *Decoder) SetPrevEnergy(energies []float32) {
	copy(d.prevEnergy, energies)
}

// setPrevEnergyGLog stores the decoded band energies, in the compact layout
// [c*nbBands+band], into the prediction-stride energy history
// [c*predStride+band] (oldBandE).
func (d *Decoder) setPrevEnergyGLog(energies []celtGLog) {
	channels := int(d.channels)
	nbBands := min(len(energies)/channels, d.predStride())
	stride := d.predStride()
	for c := range channels {
		copy(d.prevEnergy[c*stride:c*stride+nbBands], energies[c*nbBands:(c+1)*nbBands])
	}
}

func (d *Decoder) updateLogEGLog(energies []celtGLog, nbBands int, transient bool) {
	if nbBands > d.predStride() {
		nbBands = d.predStride()
	}
	if nbBands <= 0 {
		return
	}
	channels := int(d.channels)
	if len(energies) < nbBands*channels {
		nbBands = len(energies) / channels
	}
	if nbBands <= 0 {
		return
	}

	if !transient {
		copy(d.prevLogE2, d.prevLogE)
	}
	stride := d.predStride()
	for c := range channels {
		src := energies[c*nbBands : (c+1)*nbBands]
		dst := d.prevLogE[c*stride : c*stride+nbBands]
		if !transient {
			copy(dst, src)
			continue
		}
		for band, e := range src {
			if e < dst[band] {
				dst[band] = e
			}
		}
	}
}

func (d *Decoder) updateBackgroundEnergy(lm int) {
	if lm < 0 {
		lm = 0
	}
	if lm > 30 {
		lm = 30
	}
	m := 1 << uint(lm)
	maxIncUnits := min(int(d.plcLossDuration)+m, 160)
	maxBackgroundIncrease := celtGLog(float32(maxIncUnits) * 0.001)
	background := d.backgroundEnergy
	prev := d.prevEnergy[:len(background)]
	for i, bg := range background {
		bg += maxBackgroundIncrease
		if e := prev[i]; bg > e {
			bg = e
		}
		background[i] = bg
	}
}
