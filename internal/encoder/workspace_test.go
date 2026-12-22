package encoder

import (
	"bytes"
	"fmt"
	"math"
	"math/rand"
	"reflect"
	"testing"
	"unsafe"

	"github.com/thesyncim/gopus/types"
)

// poisonWorkspace overwrites the contents of every buffer of w, slices to their
// full capacity, with NaN and arbitrary integers. Lengths, arena offsets and
// other bookkeeping outside the buffers stay as they are.
func poisonWorkspace(w *Workspace) (elements int) {
	var walk func(v reflect.Value, inBuffer bool)
	walk = func(v reflect.Value, inBuffer bool) {
		switch v.Kind() {
		case reflect.Pointer:
			if !v.IsNil() && v.Type().Elem().Kind() == reflect.Struct && v.Type().Elem().Name() == "EncodeWorkspace" {
				walk(v.Elem(), false)
			}
		case reflect.Struct:
			for i := range v.NumField() {
				f := v.Field(i)
				if f.CanAddr() {
					f = reflect.NewAt(f.Type(), unsafe.Pointer(f.UnsafeAddr())).Elem()
				}
				walk(f, inBuffer)
			}
		case reflect.Slice:
			if v.Type().Elem().Kind() == reflect.Slice {
				return
			}
			full := v.Slice3(0, v.Cap(), v.Cap())
			for i := range full.Len() {
				walk(full.Index(i), true)
			}
		case reflect.Array:
			if v.Type().Elem().Kind() == reflect.Slice {
				return
			}
			for i := range v.Len() {
				walk(v.Index(i), true)
			}
		case reflect.Float32, reflect.Float64:
			if inBuffer {
				v.SetFloat(math.NaN())
				elements++
			}
		case reflect.Complex64:
			if inBuffer {
				v.SetComplex(complex(math.NaN(), math.NaN()))
				elements++
			}
		case reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64, reflect.Int:
			if inBuffer {
				v.SetInt(0x55)
				elements++
			}
		case reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
			if inBuffer {
				v.SetUint(0xAA)
				elements++
			}
		}
	}
	walk(reflect.ValueOf(w).Elem(), false)
	return elements
}

// TestWorkspaceCarriesNoState checks the property that lets encoders share a
// Workspace: overwriting its contents between packets changes neither the
// packets nor the final ranges, across modes, durations and controls.
func TestWorkspaceCarriesNoState(t *testing.T) {
	for _, channels := range []int{1, 2} {
		for seed := range 6 {
			t.Run(fmt.Sprintf("ch%d_seed%d", channels, seed), func(t *testing.T) {
				t.Parallel()
				rng := rand.New(rand.NewSource(int64(seed)))
				rate := []int{48000, 48000, 24000, 16000, 12000, 8000}[seed]
				clean := NewEncoder(rate, channels)
				poisoned := NewEncoder(rate, channels)
				pos, elements := 0, 0
				for packet := range 60 {
					if packet%5 == 0 {
						mode := []Mode{ModeAuto, ModeSILK, ModeHybrid, ModeCELT}[rng.Intn(4)]
						bitrate := (8000 + rng.Intn(90000)) * channels
						complexity := rng.Intn(11)
						fec := rng.Intn(2) == 0
						force := []int{-1, 1}[rng.Intn(2)]
						for _, e := range []*Encoder{clean, poisoned} {
							e.SetMode(mode)
							e.SetBitrate(bitrate)
							e.SetComplexity(complexity)
							e.SetFEC(fec)
							e.SetPacketLoss(15)
							e.SetForceChannels(force)
							e.SetBandwidth(types.BandwidthFullband)
							e.SetBandwidthAuto()
						}
					}
					frameSize := []int{120, 240, 480, 960, 960, 1920, 2880}[rng.Intn(7)] * rate / 48000
					pcm := make([]float32, frameSize*channels)
					for i := range pcm {
						n := float64(pos + i/channels)
						pcm[i] = float32(0.3*math.Sin(n*0.05*float64(1+i%channels)) + 0.05*rng.NormFloat64())
					}
					pos += frameSize

					elements = poisonWorkspace(poisoned.Workspace)
					want, wantErr := clean.Encode(pcm, frameSize)
					got, gotErr := poisoned.Encode(pcm, frameSize)
					if (wantErr == nil) != (gotErr == nil) {
						t.Fatalf("packet %d: err=%v, want %v", packet, gotErr, wantErr)
					}
					if !bytes.Equal(got, want) || clean.FinalRange() != poisoned.FinalRange() {
						t.Fatalf("packet %d (%d samples): workspace contents reached the packet", packet, frameSize)
					}
				}
				if elements < 20000 {
					t.Fatalf("poisoned only %d elements", elements)
				}
			})
		}
	}
}
