//go:build gopus_fixed_point

package encoder

import "github.com/thesyncim/gopus/internal/celt"

// reserveFixedInput sizes the Q8 input path for packets of frameSize samples per
// channel.
func (e *Encoder) reserveFixedInput(frameSize int) {
	fs := int(e.sampleRate)
	channels := int(e.channels)
	reserveInt32(&e.fixedRawRes, frameSize*channels)
	reserveInt32(&e.fixedFiltered, frameSize*channels)
	reserveInt32(&e.fixedDelayed, min(frameSize, fs*3/50)*channels)
	reserveInt32(&e.fixedSilkPrefillQ8, fs/100*channels)
	reserveInt32(&e.fixedCELTPrefillQ8, fs/400*channels)
	if len(e.fixedDelayBuffer) == 0 {
		e.fixedDelayBuffer = make([]int32, fs/100*channels)
	}
}

// reserveInt32 raises the capacity of buf to n and keeps its contents.
func reserveInt32(buf *[]int32, n int) {
	if cap(*buf) < n {
		*buf = append(make([]int32, 0, n), *buf...)
	}
}

func (e *Encoder) reserveFixedCELT(frameSize, maxDataBytes int) {
	if !e.celtFixedFrameSizeInScope(frameSize) {
		return
	}
	st := e.ensureFixedCELT(int(e.channels))
	reserveInt32(&e.fixedEnergyMask, celt.MaxBands*int(e.channels))
	st.enc.ReserveFrameScratch(frameSize, maxDataBytes)
	if cap(st.rng.Buffer()) < maxDataBytes {
		st.rng.Init(make([]byte, maxDataBytes))
	}
	if cap(e.fixedCELTOut) < maxDataBytes {
		buf := make([]byte, len(e.fixedCELTOut), maxDataBytes)
		copy(buf, e.fixedCELTOut)
		e.fixedCELTOut = buf
	}
}
