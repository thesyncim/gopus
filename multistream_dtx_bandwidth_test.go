package gopus

import "testing"

// TestMultistreamBandwidthFollowsDTXPacketTOC checks that a one-byte packet
// updates the reported bandwidth, as opus_decode_native does before it conceals
// the empty frame.
func TestMultistreamBandwidthFollowsDTXPacketTOC(t *testing.T) {
	dec, err := NewMultistreamDecoder(48000, 1, 1, 0, []byte{0})
	if err != nil {
		t.Fatal(err)
	}
	pcm := make([]float32, 960)
	for _, step := range []struct {
		name   string
		packet []byte
		want   Bandwidth
	}{
		{"coded fullband CELT", []byte{31 << 3, 0xff, 0xff}, BandwidthFullband},
		{"DTX superwideband CELT", []byte{27 << 3}, BandwidthSuperwideband},
		{"loss", nil, BandwidthSuperwideband},
		{"DTX narrowband SILK", []byte{1 << 3}, BandwidthNarrowband},
		{"coded fullband CELT again", []byte{31 << 3, 0xff, 0xff}, BandwidthFullband},
	} {
		if _, err := dec.Decode(step.packet, pcm); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := dec.Bandwidth(); got != step.want {
			t.Fatalf("%s: Bandwidth()=%v, want %v", step.name, got, step.want)
		}
	}
}
