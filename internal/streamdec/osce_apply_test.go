//go:build gopus_osce

package streamdec

import (
	"testing"

	"github.com/thesyncim/gopus/internal/silk"
)

func TestStreamOSCELACEComplexityMode(t *testing.T) {
	for _, tc := range []struct {
		complexity int
		want       OSCELACEMode
	}{
		{complexity: 0, want: OSCELACEModeNone},
		{complexity: 5, want: OSCELACEModeNone},
		{complexity: 6, want: OSCELACEModeLACE},
		{complexity: 7, want: OSCELACEModeNoLACE},
		{complexity: 10, want: OSCELACEModeNoLACE},
	} {
		if got := PickOSCELACEMode(tc.complexity); got != tc.want {
			t.Fatalf("PickOSCELACEMode(%d)=%v want %v", tc.complexity, got, tc.want)
		}
	}
}

func TestStreamOSCELACEComplexityEnablePrecedence(t *testing.T) {
	for _, tc := range []struct {
		name            string
		complexity      int32
		overrideSet     bool
		overrideEnabled bool
		wantEnabled     bool
		wantMode        OSCELACEMode
	}{
		{name: "automatic below threshold", complexity: 5, wantEnabled: false, wantMode: OSCELACEModeNone},
		{name: "automatic LACE", complexity: 6, wantEnabled: true, wantMode: OSCELACEModeLACE},
		{name: "automatic NoLACE", complexity: 7, wantEnabled: true, wantMode: OSCELACEModeNoLACE},
		{name: "explicit false suppresses auto", complexity: 6, overrideSet: true, wantEnabled: false, wantMode: OSCELACEModeLACE},
		{name: "explicit true below threshold has no method", complexity: 5, overrideSet: true, overrideEnabled: true, wantEnabled: true, wantMode: OSCELACEModeNone},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := &Decoder{
				complexity: tc.complexity,
				decoderOSCEFields: decoderOSCEFields{
					osceLACEOverrideSet: tc.overrideSet,
					osceLACEEnabled:     tc.overrideEnabled,
				},
			}
			if got := st.osceLACEEnabledForComplexity(); got != tc.wantEnabled {
				t.Fatalf("enabled=%t want %t", got, tc.wantEnabled)
			}
			if got := PickOSCELACEMode(int(tc.complexity)); got != tc.wantMode {
				t.Fatalf("mode=%v want %v", got, tc.wantMode)
			}
		})
	}
}

func TestStreamOSCELACEOutputResetMatchesLibopusSequence(t *testing.T) {
	var state decoderOSCELACEState
	var work osceLACEScratch
	state.ResetFrames[0] = 2
	for i := 0; i < OSCELACEFrameSamples; i++ {
		work.applyInFloat[i] = -0.25
		work.applyOutFloat[i] = 0.75
	}
	state.applyOSCELACEOutputReset(&work, 0)
	if state.ResetFrames[0] != 1 {
		t.Fatalf("after raw reset frame countdown=%d want 1", state.ResetFrames[0])
	}
	for i := 0; i < OSCELACEFrameSamples; i++ {
		if got := work.applyOutFloat[i]; got != work.applyInFloat[i] {
			t.Fatalf("raw reset frame sample %d=%g want %g", i, got, work.applyInFloat[i])
		}
		work.applyOutFloat[i] = 0.75
	}
	state.applyOSCELACEOutputReset(&work, 0)
	if state.ResetFrames[0] != 0 {
		t.Fatalf("after cross-fade reset frame countdown=%d want 0", state.ResetFrames[0])
	}
	firstWant := osceWindow[0]*0.75 + (1.0-osceWindow[0])*(-0.25)
	if got := work.applyOutFloat[0]; got != firstWant {
		t.Fatalf("cross-fade sample 0=%g want %g", got, firstWant)
	}
	if got := work.applyOutFloat[159]; got == 0.75 || got == -0.25 {
		t.Fatalf("cross-fade sample 159=%g, want blended value", got)
	}
	if got := work.applyOutFloat[160]; got != 0.75 {
		t.Fatalf("cross-fade touched trailing sample 160=%g want 0.75", got)
	}
}

func TestStreamOSCECELTMarkPreservesSILKState(t *testing.T) {
	st := &Decoder{
		channels:   2,
		sampleRate: 48000,
		decoderOSCEFields: decoderOSCEFields{
			LACE: &decoderOSCELACEState{PrevActive: true, Method: OSCELACEModeLACE},
			BWE:  &decoderOSCEBWEState{PrevActive: true},
		},
	}
	st.LACE.ResetFrames[0] = 1
	st.LACE.ResetFrames[1] = 2

	// libopus src/opus_decoder.c::opus_decode_frame skips its SILK block for
	// MODE_CELT_ONLY, so the per-SILK OSCE state remains untouched by this frame.
	st.osceBWEMarkInactiveIfModeIneligible(ModeCELT, BandwidthFullband, make([]float32, 960*2), 960, true)
	st.osceLACEMarkInactiveIfModeIneligible(ModeCELT, BandwidthFullband)

	if !st.LACE.PrevActive {
		t.Fatal("CELT-only frame cleared the retained SILK LACE state")
	}
	if st.BWE.PrevActive {
		t.Fatal("CELT transition left BWE active")
	}
	if st.LACE.Method != OSCELACEModeLACE {
		t.Fatalf("CELT-only frame changed laceMethod=%v want LACE", st.LACE.Method)
	}
	if got, want := st.LACE.ResetFrames, [2]int{1, 2}; got != want {
		t.Fatalf("CELT-only frame changed LACE reset countdowns=%v want %v", got, want)
	}
	if st.BWE.prevExtendedMode != bweModeCeltOnly {
		t.Fatalf("previous OSCE extended mode=%v want CELT-only", st.BWE.prevExtendedMode)
	}
}

func TestStreamOSCEInactiveMarkKeepsSILKWBState(t *testing.T) {
	st := &Decoder{
		channels:   1,
		sampleRate: 48000,
		decoderOSCEFields: decoderOSCEFields{
			LACE: &decoderOSCELACEState{PrevActive: true, Method: OSCELACEModeLACE},
			BWE:  &decoderOSCEBWEState{PrevActive: true},
		},
	}

	st.osceBWEMarkInactiveIfModeIneligible(ModeSILK, BandwidthWideband, make([]float32, 960), 960, false)
	st.osceLACEMarkInactiveIfModeIneligible(ModeSILK, BandwidthWideband)

	if !st.LACE.PrevActive {
		t.Fatal("SILK WB transition unexpectedly cleared LACE")
	}
	if !st.BWE.PrevActive {
		t.Fatal("SILK WB transition unexpectedly cleared BWE")
	}
}

func TestStreamOSCEPLCSilkResetsLACEAndClearsInactiveBWE(t *testing.T) {
	st := &Decoder{
		channels:   1,
		sampleRate: 48000,
		decoderOSCEFields: decoderOSCEFields{
			osceLACEEnabled:     true,
			osceLACEOverrideSet: true,
			osceBWEEnabled:      true,
			LACE:                &decoderOSCELACEState{PrevActive: true, Method: OSCELACEModeLACE},
			BWE:                 &decoderOSCEBWEState{PrevActive: true},
		},
	}

	st.resetOSCELACELostChannel(0)
	st.maybeApplyOSCEBWEPostSilk(make([]float32, 960), 960, ModeSILK, silk.BandwidthWideband, false)

	if st.LACE.Method != OSCELACEModeLACE || st.LACE.ResetFrames[0] != 2 {
		t.Fatal("SILK WB PLC must preserve the selected method and arm its output reset")
	}
	if st.BWE.PrevActive {
		t.Fatal("SILK WB PLC without model left BWE active")
	}
}

func TestStreamOSCEFloatToInt16MatchesLibopusScaleOutput(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   float32
		want int16
	}{
		{name: "positive clamp", in: 1.5, want: 32767},
		{name: "negative clamp", in: -1.5, want: -32767},
		{name: "negative full scale", in: -1.0, want: -32767},
		{name: "half tie to even", in: float32(0.5 / 32768.0), want: 0},
		{name: "one point five tie to even", in: float32(1.5 / 32768.0), want: 2},
		{name: "two point five tie to even", in: float32(2.5 / 32768.0), want: 2},
		{name: "negative one point five tie to even", in: float32(-1.5 / 32768.0), want: -2},
	} {
		if got := OSCEFloatToInt16(tc.in); got != tc.want {
			t.Fatalf("%s: OSCEFloatToInt16(%g)=%d want %d", tc.name, tc.in, got, tc.want)
		}
	}
}
