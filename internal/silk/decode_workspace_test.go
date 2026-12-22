package silk

import (
	"math"
	"runtime"
	"slices"
	"testing"
	"unsafe"

	"github.com/thesyncim/gopus/internal/rangecoding"
)

// workspaceCall is one call on a decoder under test. A nil packet is a loss.
type workspaceCall struct {
	bandwidth Bandwidth
	stereo    bool
	packet    []byte
	fec       bool
	ms        int
}

// workspaceCalls covers every bandwidth, packet duration and channel layout,
// with losses and FEC, from separate encoders. It asserts that FEC packets
// carry LBRR data.
func workspaceCalls(tb testing.TB) []workspaceCall {
	tb.Helper()
	var calls []workspaceCall
	for _, bw := range []Bandwidth{BandwidthWideband, BandwidthNarrowband, BandwidthMediumband} {
		for _, stereo := range []bool{true, false} {
			for _, ms := range []int{20, 10, 60, 40} {
				channels := 1
				if stereo {
					channels = 2
				}
				p := newTestPacketEncoder(bw, channels)
				p.ctl.LBRRCoded = true
				p.ctl.PacketLossPercentage = 20
				rate := GetBandwidthConfig(bw).SampleRate
				frame := rate * ms / 1000 * channels
				pcm := speechLikeSignal(rate, 4*frame/channels, channels)
				var packets [4][]byte
				for i := range packets {
					packets[i] = append([]byte(nil), p.encodeInto(tb, pcm[i*frame:(i+1)*frame], 1)...)
				}
				if vadBits := max(1, ms/20); packets[3][0]>>(7-vadBits)&1 == 0 {
					tb.Fatalf("%v %d ms packet has no LBRR data", bw, ms)
				}
				calls = append(calls,
					workspaceCall{bw, stereo, packets[0], false, ms},
					workspaceCall{bw, stereo, packets[1], false, ms},
					workspaceCall{bw, stereo, nil, false, ms},
					workspaceCall{bw, stereo, packets[3], true, ms},
					workspaceCall{bw, stereo, packets[3], false, ms})
			}
		}
	}
	return calls
}

// run performs the call with channels output channels and returns the samples
// written to out.
func (c *workspaceCall) run(d *Decoder, rd *rangecoding.Decoder, channels int, out []float32) (int, error) {
	n := d.apiSampleRate * c.ms / 1000
	out = out[:n*channels]
	defer d.SetInternalStereo(c.stereo)
	transition := d.InternalStereo() != c.stereo
	if c.packet == nil {
		switch {
		case c.stereo && channels == 2:
			return d.DecodePLCStereoInto(c.bandwidth, n, out)
		case c.stereo:
			return d.DecodePLCStereoToMonoInto(c.bandwidth, n, out)
		case channels == 2:
			return d.DecodeMonoToStereoPLCInto(c.bandwidth, n, transition, out)
		default:
			return d.DecodePLCInto(c.bandwidth, n, out)
		}
	}
	if c.fec {
		return d.DecodeFECInto(c.packet, c.bandwidth, n, c.stereo, transition && !c.stereo, channels, out)
	}
	rd.Init(c.packet)
	switch {
	case c.stereo && transition:
		d.ResetSideChannel()
		fallthrough
	case c.stereo:
		if channels == 2 {
			return d.DecodeStereoWithDecoderInto(rd, c.bandwidth, n, true, out)
		}
		return d.DecodeStereoToMonoWithDecoderInto(rd, c.bandwidth, n, true, out)
	case channels == 2:
		return d.DecodeMonoToStereoWithDecoderInto(rd, c.bandwidth, n, true, transition, out)
	default:
		return d.DecodeWithDecoderInto(rd, c.bandwidth, n, true, out)
	}
}

// poison fills ws with values no decode leaves behind.
func (ws *DecodeWorkspace) poison(v int16) {
	fill16 := func(bufs ...[]int16) {
		for _, b := range bufs {
			for i := range b {
				b[i] = v
			}
		}
	}
	fill16(ws.resampler[0], ws.resampler[1], ws.pulses[:], ws.packet[:], ws.resamplerIn[:],
		ws.midFrame[:], ws.sideFrame[:], ws.concealedQ0[:])
	if ws.native != nil {
		fill16(ws.native.mono[:], ws.native.left[:], ws.native.right[:], ws.native.mid[:])
	}
	for i := range ws.resamplerFIR {
		ws.resamplerFIR[i] = int32(v) << 16
	}
	for i := range ws.cngSigQ14 {
		ws.cngSigQ14[i] = int32(v) << 12
	}
	nan := float32(math.NaN())
	for i := range ws.mid {
		ws.mid[i], ws.side[i] = nan, nan
	}
	plcWords := unsafe.Slice((*int32)(unsafe.Pointer(&ws.plc)), unsafe.Sizeof(ws.plc)/4)
	for i := range plcWords {
		plcWords[i] = int32(v) << 8
	}
}

// TestDecodeWorkspaceCarriesNothingBetweenCalls interleaves two decoders on one
// workspace, overwriting it before every call, and expects the output of
// decoders that own theirs.
func TestDecodeWorkspaceCarriesNothingBetweenCalls(t *testing.T) {
	calls := workspaceCalls(t)
	for _, rate := range []int{8000, 12000, 16000, 24000, 48000, 96000} {
		ws := NewDecodeWorkspace(rate)
		type stream struct {
			shared, own Decoder
			channels    int
			calls       []workspaceCall
		}
		reversed := slices.Clone(calls)
		slices.Reverse(reversed)
		streams := []*stream{{channels: 1, calls: calls}, {channels: 2, calls: reversed}}
		for _, s := range streams {
			s.shared.Init(rate, ws)
			s.own.Init(rate, nil)
		}
		got := make([]float32, rate*60/1000*2)
		want := make([]float32, len(got))
		var rd rangecoding.Decoder
		loud := false
		for i := range calls {
			for _, s := range streams {
				ws.poison(int16(0x5a5a - i))
				n, err := s.shared.runCopy(&s.calls[i], &rd, s.channels, got)
				wantN, wantErr := s.own.runCopy(&s.calls[i], &rd, s.channels, want)
				if err != nil || wantErr != nil || n != wantN {
					t.Fatalf("%d Hz, %d channels, call %d: %d, %v, want %d, %v", rate, s.channels, i, n, err, wantN, wantErr)
				}
				for j := range want {
					if math.Float32bits(got[j]) != math.Float32bits(want[j]) {
						t.Fatalf("%d Hz, %d channels, call %d: sample %d = %v, want %v", rate, s.channels, i, j, got[j], want[j])
					}
					loud = loud || want[j] > 0.05
				}
			}
		}
		if !loud {
			t.Fatalf("%d Hz: output is silent", rate)
		}
	}
}

func (d *Decoder) runCopy(c *workspaceCall, rd *rangecoding.Decoder, channels int, out []float32) (int, error) {
	clear(out)
	return c.run(d, rd, channels, out)
}

// TestFreshDecoderDoesNotAllocate runs every call as the first one of a new
// decoder, followed by the transitions after it.
func TestFreshDecoderDoesNotAllocate(t *testing.T) {
	calls := workspaceCalls(t)
	defer runtime.GOMAXPROCS(runtime.GOMAXPROCS(1))
	var rd rangecoding.Decoder
	for _, rate := range []int{8000, 12000, 16000, 24000, 48000, 96000} {
		out := make([]float32, rate*60/1000*2)
		ws := NewDecodeWorkspace(rate)
		for _, channels := range []int{1, 2} {
			for first := range calls {
				// The counter is process-wide, so the runtime's own goroutines
				// can add to it; a buffer the decoder grows shows up every time.
				var allocs uint64
				var failed error
				for range 3 {
					d := new(Decoder)
					d.Init(rate, ws)
					var before, after runtime.MemStats
					runtime.ReadMemStats(&before)
					for i := first; i < min(first+12, len(calls)); i++ {
						if _, err := calls[i].run(d, &rd, channels, out); err != nil {
							failed = err
						}
					}
					runtime.ReadMemStats(&after)
					if allocs = after.Mallocs - before.Mallocs; allocs == 0 || failed != nil {
						break
					}
				}
				if failed != nil {
					t.Fatal(failed)
				}
				if allocs != 0 {
					t.Fatalf("%d Hz, %d channels, calls from %d: %d allocations", rate, channels, first, allocs)
				}
			}
		}
	}
}
