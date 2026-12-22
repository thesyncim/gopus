package gopus_test

import (
	"fmt"
	"math"
	"reflect"
	"testing"
	"unsafe"

	"github.com/thesyncim/gopus"
	"github.com/thesyncim/gopus/internal/extsupport"
)

// decodeScratch returns the streamdec.Scratch that all streams of dec share.
func decodeScratch(dec seqDecoder) reflect.Value {
	v := reflect.ValueOf(dec).Elem()
	for _, name := range []string{"dec", "scratch"} {
		v = v.FieldByName(name)
		if v.Kind() == reflect.Pointer {
			v = v.Elem()
		}
	}
	return accessible(v)
}

// accessible returns v without the write protection of unexported fields.
func accessible(v reflect.Value) reflect.Value {
	return reflect.NewAt(v.Type(), unsafe.Pointer(v.UnsafeAddr())).Elem()
}

// poisonScratch overwrites every buffer of scratch, slices to their full
// capacity, with NaN and arbitrary integers. It leaves the slice headers and the
// extension decode setup, which points at mode tables and the packet, and marks
// the squared window as not computed.
func poisonScratch(scratch reflect.Value) (elements int) {
	var walk func(v reflect.Value, inBuffer bool)
	walk = func(v reflect.Value, inBuffer bool) {
		switch v.Kind() {
		case reflect.Struct:
			if name := v.Type().Name(); name == "preparedQEXTDecode" || name == "Decoder" {
				return
			}
			for i := range v.NumField() {
				walk(accessible(v.Field(i)), inBuffer)
			}
		case reflect.Slice:
			full := v.Slice3(0, v.Cap(), v.Cap())
			for i := range full.Len() {
				walk(full.Index(i), true)
			}
		case reflect.Array:
			for i := range v.Len() {
				walk(v.Index(i), true)
			}
		case reflect.Float32:
			if inBuffer {
				v.SetFloat(math.NaN())
				elements++
			}
		case reflect.Int16, reflect.Int32:
			if inBuffer {
				v.SetInt(0x5555)
				elements++
			}
		case reflect.Uint8, reflect.Uint32:
			if inBuffer {
				v.SetUint(0xAA)
				elements++
			}
		}
	}
	walk(scratch, false)
	accessible(scratch.FieldByName("celt").FieldByName("postfilterWindowSqOf")).SetZero()
	return elements
}

// TestDecodeWorkspaceCarriesNoState checks the property that lets the streams
// of a decoder share their working buffers: overwriting the contents between
// calls changes neither the PCM nor the final range of any packet, loss or FEC call.
func TestDecodeWorkspaceCarriesNoState(t *testing.T) {
	for _, layout := range []seqLayout{seqPlainMono, seqPlainStereo, seqMSCoupled, seqMS51} {
		for seed := range int64(20) {
			t.Run(fmt.Sprintf("%s/seed%d", layout.name, seed), func(t *testing.T) {
				t.Parallel()
				profile := seqProfile{fec: layout.plain, idle: true, uneven: true}
				program, _ := newSeqProgram(t, layout, profile, seed, 80)
				requireWorkspaceUnused(t, &program)
			})
		}
	}
}

// requireWorkspaceUnused runs program on two decoders and poisons the working
// buffers of one of them before every call.
func requireWorkspaceUnused(t *testing.T, program *seqProgram) {
	t.Helper()
	clean, cleanOut := program.newDecoder(t), program.newOutput()
	poisoned, poisonedOut := program.newDecoder(t), program.newOutput()
	scratch := decodeScratch(poisoned)
	for i := range program.steps {
		step := &program.steps[i]
		if elements := poisonScratch(scratch); elements < 20000 {
			t.Fatalf("poisoned only %d elements", elements)
		}
		want, wantErr := step.run(clean, program.layout.channels, cleanOut)
		got, gotErr := step.run(poisoned, program.layout.channels, poisonedOut)
		if got != want || (gotErr == nil) != (wantErr == nil) {
			t.Fatalf("step %d (%s): n=%d err=%v, want n=%d err=%v", i, step.kind, got, gotErr, want, wantErr)
		}
		if g, w := poisoned.FinalRange(), clean.FinalRange(); g != w {
			t.Fatalf("step %d (%s): final range %08x, want %08x", i, step.kind, g, w)
		}
		for j := range want * program.layout.channels {
			if g, w := poisonedOut.bits(step, j), cleanOut.bits(step, j); g != w {
				t.Fatalf("step %d (%s): sample %d is %08x, want %08x: stale scratch reached the output", i, step.kind, j, g, w)
			}
		}
	}
}

// TestDecodeWorkspaceCarriesNoStateFirstCalls repeats the check of
// TestDecodeWorkspaceCarriesNoState on the CELT-only packets of the first-call
// allocation test, which carry QEXT payloads and run at 96 kHz in builds that
// support them.
func TestDecodeWorkspaceCarriesNoStateFirstCalls(t *testing.T) {
	rates := []int{48000}
	if extsupport.QEXT {
		rates = append(rates, 96000)
	}
	for _, layout := range []seqLayout{seqPlainMono, seqPlainStereo, seqMSCoupled} {
		for _, rate := range rates {
			for _, sequence := range firstCallSequences(firstCallPackets(t, gopus.ModeCELT, layout, rate), layout.plain, rate) {
				program := newFirstCallProgram(layout, rate, seqFloat32, sequence.steps)
				t.Run(fmt.Sprintf("%s/%dHz/%s", layout.name, rate, sequence.name), func(t *testing.T) {
					requireWorkspaceUnused(t, &program)
				})
			}
		}
	}
}
