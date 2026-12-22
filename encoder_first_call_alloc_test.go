//go:build !gopus_fixed_point

package gopus_test

import (
	"cmp"
	"fmt"
	"math"
	"runtime"
	"testing"

	"github.com/thesyncim/gopus"
)

// firstCallEncoder is the encoder surface the first-call allocation test uses.
type firstCallEncoder interface {
	SetFrameSize(int) error
	SetMode(gopus.EncoderMode) error
	SetFEC(bool)
	SetPacketLoss(int) error
	SetDTX(bool)
	Encode([]float32, []byte) (int, error)
	EncodeInt16([]int16, []byte) (int, error)
	EncodeInt24([]int32, []byte) (int, error)
}

// mallocsDuring counts the heap allocations of f, including those of its first
// run. testing.AllocsPerRun discards a warm-up run, which is the one of
// interest here.
func mallocsDuring(f func()) uint64 {
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	f()
	runtime.ReadMemStats(&after)
	return after.Mallocs - before.Mallocs
}

// TestEncodeFirstCallsDoNotAllocate checks that construction and SetFrameSize
// size everything Encode needs: no packet allocates, not even the first one or
// the first one after a mode switch.
func TestEncodeFirstCallsDoNotAllocate(t *testing.T) {
	apps := []gopus.Application{gopus.ApplicationVoIP, gopus.ApplicationAudio, gopus.ApplicationLowDelay}
	for _, channels := range []int{1, 2, 6} {
		for _, app := range apps {
			for _, rate := range []int{16000, 48000} {
				for _, ms := range []int{20, 60, 120} {
					t.Run(fmt.Sprintf("ch%d_app%v_%dHz_%dms", channels, app, rate, ms), func(t *testing.T) {
						// The counter is process-wide, so the runtime's own
						// goroutines can add to it. Encoding is deterministic: a
						// buffer Encode grows shows up on every fresh encoder.
						var got string
						for range 3 {
							if got = firstCallAllocations(t, channels, app, rate, ms); got == "" {
								return
							}
						}
						t.Error(got)
					})
				}
			}
		}
	}
}

// firstCallAllocations encodes with a new encoder in every mode app allows and
// describes the first mode whose packets allocate, or returns "".
func firstCallAllocations(t *testing.T, channels int, app gopus.Application, rate, ms int) string {
	t.Helper()
	var enc firstCallEncoder
	var err error
	if channels <= 2 {
		enc, err = gopus.NewEncoder(gopus.EncoderConfig{SampleRate: rate, Channels: channels, Application: app})
	} else {
		enc, err = gopus.NewMultistreamEncoderDefault(rate, channels, app)
	}
	if err != nil {
		t.Fatal(err)
	}
	frame := rate * ms / 1000
	if err := enc.SetFrameSize(frame); err != nil {
		t.Fatal(err)
	}
	pcm := make([]float32, frame*channels)
	pcm16 := make([]int16, len(pcm))
	pcm24 := make([]int32, len(pcm))
	for i := range pcm {
		n := float64(i / channels)
		pcm[i] = float32(0.3*math.Sin(n*0.11) + 0.1*math.Sin(n*n*1e-4))
		pcm16[i] = int16(pcm[i] * 20000)
		pcm24[i] = int32(pcm[i] * 5e6)
	}
	packet := make([]byte, 4000*channels)
	modes := []gopus.EncoderMode{gopus.EncoderModeAuto}
	if app != gopus.ApplicationLowDelay {
		modes = append(modes, gopus.EncoderModeSILK, gopus.EncoderModeCELT, gopus.EncoderModeHybrid, gopus.EncoderModeSILK)
	}
	for i, mode := range modes {
		if err := enc.SetMode(mode); err != nil {
			t.Fatal(err)
		}
		enc.SetFEC(i%2 == 1)
		if err := enc.SetPacketLoss(10 * (i % 2)); err != nil {
			t.Fatal(err)
		}
		enc.SetDTX(i%2 == 1)
		var encodeErr error
		allocs := mallocsDuring(func() {
			for range 2 {
				_, err := enc.Encode(pcm, packet)
				_, err16 := enc.EncodeInt16(pcm16, packet)
				_, err24 := enc.EncodeInt24(pcm24, packet)
				if encodeErr == nil {
					encodeErr = cmp.Or(err, err16, err24)
				}
			}
		})
		if encodeErr != nil {
			t.Fatalf("mode %v: %v", mode, encodeErr)
		}
		if allocs != 0 {
			return fmt.Sprintf("mode %v (step %d): %d allocations", mode, i, allocs)
		}
	}
	return ""
}
