package multistream

import "testing"

// TestDecoderStreamsAreIndependent checks that decoding streams through shared
// working storage gives each stream the output of a decoder of its own.
func TestDecoderStreamsAreIndependent(t *testing.T) {
	mapping := []byte{2, 0, 255, 1, 0}
	dec, err := NewDecoder(48000, len(mapping), 2, 1, mapping)
	if err != nil {
		t.Fatal(err)
	}
	alone := []*singleStream{newSingleStream(t, 48000, 2), newSingleStream(t, 48000, 1)}
	for i, s := range allocTestSteps(t) {
		if s.rejected {
			if _, err := dec.Decode(s.data, s.frameSize); err == nil {
				t.Fatalf("step %d accepted a bad packet", i)
			}
			continue
		}
		got, err := dec.Decode(s.data, s.frameSize)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		packets := [][]byte{nil, nil}
		if len(s.data) != 0 {
			if packets, err = parseMultistreamPacket(s.data, 2); err != nil {
				t.Fatalf("step %d: %v", i, err)
			}
		}
		var streams [2][]float32
		finalRange := uint32(0)
		for j := range alone {
			if streams[j], err = alone[j].decode(packets[j], s.frameSize); err != nil {
				t.Fatalf("step %d stream %d: %v", i, j, err)
			}
			finalRange ^= alone[j].FinalRange()
		}
		if dec.FinalRange() != finalRange {
			t.Fatalf("step %d final range=%08x want %08x", i, dec.FinalRange(), finalRange)
		}
		want := make([]float32, len(got))
		for n := range len(got) / len(mapping) {
			copy(want[n*len(mapping):], []float32{streams[1][n], streams[0][2*n], 0, streams[0][2*n+1], streams[0][2*n]})
		}
		assertTransitionStagePCMExact(t, got, want, "multistream output")
	}
}
