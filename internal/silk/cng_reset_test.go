package silk

import "testing"

// TestCNGResetKeepsSynthesisState checks the state silk_CNG_Reset() leaves
// alone. After a change from 16 kHz to 8 or 12 kHz, silk_CNG() clears only the
// first LPC_order entries of CNG_synth_state, so a later loss filters from the
// rest.
func TestCNGResetKeepsSynthesisState(t *testing.T) {
	st := &decoderState{lpcOrder: minLPCOrder}
	for i := range st.cng.synthStateQ14 {
		st.cng.synthStateQ14[i] = int32(i + 1)
	}
	st.cng.smthGainQ16 = 5
	silkCNGReset(st)
	for i, v := range st.cng.synthStateQ14 {
		if v != int32(i+1) {
			t.Errorf("synthesis state %d = %d, want %d", i, v, i+1)
		}
	}
	if st.cng.smthGainQ16 != 0 || st.cng.randSeed != 3176576 {
		t.Errorf("gain=%d seed=%d, want 0 and 3176576", st.cng.smthGainQ16, st.cng.randSeed)
	}
}
