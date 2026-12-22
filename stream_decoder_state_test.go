package gopus_test

import (
	"fmt"
	"slices"
	"testing"

	"github.com/thesyncim/gopus"
)

// TestDecoderSequencesDoNotAllocate repeats one program that holds every coded
// mode, every mode transition, both coded channel counts, losses, DTX, all
// output formats and, for Decoder, FEC recovery. The accepted calls are
// also measured alone, so that a rejected call cannot hide them. The test is not
// parallel because AllocsPerRun counts allocations of the whole process.
func TestDecoderSequencesDoNotAllocate(t *testing.T) {
	const steps = 400
	for _, layout := range []seqLayout{seqPlainMono, seqPlainStereo, seqMSMono, seqMSCoupled, seqMS51} {
		for _, seed := range []int64{70001, 70004} { // 12 and 48 kHz
			p, counts := newSeqProgram(t, layout, seqProfile{fec: layout.plain, uneven: true}, seed, steps)
			t.Run(p.name, func(t *testing.T) {
				p.maxPacketSamples = 0 // The default limit.
				for i := range p.steps {
					if p.steps[i].op == seqDecode {
						p.steps[i].format = seqFormat(i % int(seqFormats))
					}
				}
				required := []string{
					"packet SILK", "packet Hybrid", "packet CELT", "DTX packet", "duration 2.5ms", "duration 120ms",
					"mode SILK to Hybrid", "mode SILK to CELT", "mode Hybrid to SILK", "mode Hybrid to CELT", "mode CELT to SILK", "mode CELT to Hybrid",
					"coded stereo false to true", "coded stereo true to false", "bandwidth change",
					"conceal", "conceal over 20ms", "loss run over 100ms", "reset",
				}
				if layout.plain {
					required = append(required, "FEC SILK", "FEC Hybrid", "FEC CELT", "FEC with LBRR")
				}
				for _, k := range required {
					if counts[k] == 0 {
						t.Errorf("program has no %q", k)
					}
				}

				accepted := p
				accepted.steps = slices.DeleteFunc(slices.Clone(p.steps), func(s seqStep) bool { return s.kind == "rejected" })
				t.Run("accepted calls", func(t *testing.T) { requireNoSequenceAllocs(t, &accepted) })
				t.Run("accepted and rejected calls", func(t *testing.T) { requireNoSequenceAllocs(t, &p) })
			})
		}
	}
}

func requireNoSequenceAllocs(t *testing.T, p *seqProgram) {
	t.Helper()
	dec, out := p.newDecoder(t), p.newOutput()
	failed := -1
	cycle := func() {
		for i := range p.steps {
			s := &p.steps[i]
			if _, err := s.run(dec, p.layout.channels, out); (err != nil) != (s.kind == "rejected") {
				failed = i
			}
			dec.FinalRange()
			dec.LastPacketDuration()
			dec.Bandwidth()
		}
	}
	cycle()
	cycle()
	if allocs := testing.AllocsPerRun(3, cycle); allocs != 0 {
		t.Errorf("%d calls allocate %g times, want 0", len(p.steps), allocs)
	}
	if failed >= 0 {
		t.Errorf("step %d: %s has an unexpected result", failed, p.steps[failed].describe())
	}
}

// TestDecoderResetMatchesFreshDecoder feeds one program to a new decoder and to
// a decoder that is Reset after unrelated traffic. Every result, getter and PCM
// bit must match.
func TestDecoderResetMatchesFreshDecoder(t *testing.T) {
	for _, layout := range []seqLayout{seqPlainMono, seqPlainStereo, seqMSMono, seqMSCoupled, seqMS51, seqMSRouted} {
		for seed := int64(80000); seed < 80010; seed++ {
			profile := seqProfile{fec: layout.plain, uneven: true}
			t.Run(fmt.Sprintf("%s/seed=%d", layout.name, seed), func(t *testing.T) {
				t.Parallel()
				p, _ := newSeqProgram(t, layout, profile, seed, 40)
				// The same residue modulo five selects the same rate.
				unrelated, _ := newSeqProgram(t, layout, profile, seed+1000, 40)
				fresh, used := p.newDecoder(t), unrelated.newDecoder(t)
				wantOut, gotOut := p.newOutput(), unrelated.newOutput()
				for i := range unrelated.steps {
					unrelated.steps[i].run(used, layout.channels, gotOut)
				}
				used.Reset()
				if err := used.SetGain(p.gain); err != nil {
					t.Fatal(err)
				}
				gotOut = p.newOutput()
				coded := false
				for i := range p.steps {
					s := &p.steps[i]
					want, wantErr := s.run(fresh, layout.channels, wantOut)
					got, gotErr := s.run(used, layout.channels, gotOut)
					if got != want || fmt.Sprint(gotErr) != fmt.Sprint(wantErr) {
						t.Fatalf("step %d %s: got %d, %v; fresh decoder %d, %v", i, s.describe(), got, gotErr, want, wantErr)
					}
					if used.FinalRange() != fresh.FinalRange() || used.LastPacketDuration() != fresh.LastPacketDuration() || used.Bandwidth() != fresh.Bandwidth() {
						t.Fatalf("step %d %s: range %08x duration %d bandwidth %v; fresh decoder %08x %d %v", i, s.describe(),
							used.FinalRange(), used.LastPacketDuration(), used.Bandwidth(), fresh.FinalRange(), fresh.LastPacketDuration(), fresh.Bandwidth())
					}
					// OPUS_RESET_STATE keeps DecControl.prevPitchLag, so the pitch
					// is history until a frame with coded data is decoded.
					coded = coded || fresh.FinalRange() != 0
					if plain, ok := used.(*gopus.Decoder); ok && coded {
						if want := fresh.(*gopus.Decoder).Pitch(); plain.Pitch() != want {
							t.Fatalf("step %d %s: Pitch %d, fresh decoder %d", i, s.describe(), plain.Pitch(), want)
						}
					}
					for k := range got * layout.channels {
						if gotOut.bits(s, k) != wantOut.bits(s, k) {
							t.Fatalf("step %d %s: sample %d is %08x, fresh decoder %08x", i, s.describe(), k, gotOut.bits(s, k), wantOut.bits(s, k))
						}
					}
				}
			})
		}
	}
}
