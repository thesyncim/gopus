package multistream

import (
	"math/rand"
	"testing"

	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/types"
)

// allocTestStep is one decode request: nil data conceals frameSize samples.
type allocTestStep struct {
	data      []byte
	frameSize int
	rejected  bool
}

// allocTestSteps moves a two-stream layout through every ordered pair of
// modes, directly and with losses between them, and mixes in short losses, DTX
// and rejected packets. The payloads are arbitrary, so Hybrid frames with and
// without redundancy occur.
func allocTestSteps(t *testing.T) []allocTestStep {
	t.Helper()
	const frameSize = 960
	rng := rand.New(rand.NewSource(1))
	packet := func(config byte, stereo bool) []byte {
		toc := config << 3
		if stereo {
			toc |= 4
		}
		const size = 90
		data := append([]byte{toc}, size)
		for range size {
			data = append(data, byte(rng.Intn(256)))
		}
		data = append(data, toc&^4)
		for range size {
			data = append(data, byte(rng.Intn(256)))
		}
		return data
	}
	modes := []struct {
		config byte
		mode   types.Mode
	}{{1, types.ModeSILK}, {9, types.ModeSILK}, {15, types.ModeHybrid}, {31, types.ModeCELT}}
	var steps []allocTestStep
	for _, from := range modes {
		if got := opuspacket.ParseTOC(from.config << 3).Mode; got != from.mode {
			t.Fatalf("config %d has mode %d, want %d", from.config, got, from.mode)
		}
		for _, to := range modes {
			for losses := range 3 {
				steps = append(steps, allocTestStep{data: packet(from.config, losses != 1), frameSize: frameSize})
				for range losses {
					steps = append(steps, allocTestStep{frameSize: frameSize})
				}
				steps = append(steps, allocTestStep{data: packet(to.config, true), frameSize: frameSize})
			}
			steps = append(steps,
				allocTestStep{frameSize: 120}, allocTestStep{frameSize: 360},
				allocTestStep{data: []byte{to.config << 3, 0, to.config << 3}, frameSize: frameSize},
				allocTestStep{data: []byte{to.config << 3, 200, 1}, frameSize: frameSize, rejected: true},
				allocTestStep{data: packet(to.config, false), frameSize: 120, rejected: true},
				allocTestStep{frameSize: 5760})
		}
	}
	return steps
}

func requireZeroAllocDecode[T pcmSample](t *testing.T, buf []T, format *pcmFormat[T]) {
	dec, err := NewDecoder(48000, 3, 2, 1, []byte{0, 1, 2})
	if err != nil {
		t.Fatal(err)
	}
	if err := dec.SetGain(-300); err != nil {
		t.Fatal(err)
	}
	steps := allocTestSteps(t)
	out := make([]T, 5760*3)
	cycle := func() {
		for i, s := range steps {
			n, err := dec.prepare(s.data, s.frameSize)
			if err == nil {
				err = decodeStreams(dec, len(s.data) == 0, n, buf, out[:n*3], format)
			}
			if (err != nil) != s.rejected {
				t.Fatalf("step %d (%d bytes, frame size %d): %v", i, len(s.data), s.frameSize, err)
			}
		}
	}
	cycle()
	cycle()
	if allocs := testing.AllocsPerRun(3, cycle); allocs != 0 {
		t.Fatalf("%d warm calls allocate %g times, want 0", len(steps), allocs)
	}
}

func TestDecoderLossAndModeTransitionsWarmZeroAllocs(t *testing.T) {
	t.Run("float32", func(t *testing.T) { requireZeroAllocDecode(t, make([]float32, 5760*2), &float32Format) })
	t.Run("int16", func(t *testing.T) { requireZeroAllocDecode(t, make([]int16, 5760*2), &int16Format) })
	t.Run("int24", func(t *testing.T) { requireZeroAllocDecode(t, make([]int32, 5760*2), &int24Format) })
}
