package gopus

import "testing"

// TestNoiseConcealmentReportsMinimumPostfilterPeriod covers a loss burst after a
// CELT packet without a postfilter. Five 20 ms losses use pitch concealment and
// keep the period at zero. From the sixth, libopus celt_decode_lost conceals with
// noise and raises the stored period to COMBFILTER_MINPERIOD (15), which
// OPUS_GET_PITCH reports.
func TestNoiseConcealmentReportsMinimumPostfilterPeriod(t *testing.T) {
	for _, channels := range []int{1, 2} {
		dec, err := NewDecoder(DefaultDecoderConfig(48000, channels))
		if err != nil {
			t.Fatal(err)
		}
		pcm := make([]float32, 960*channels)
		if _, err := dec.Decode([]byte{31<<3 | byte(channels-1)<<2, 0xff, 0xff}, pcm); err != nil {
			t.Fatal(err)
		}
		for loss, want := range []int{0, 0, 0, 0, 0, 15, 15, 15} {
			if _, err := dec.Decode(nil, pcm); err != nil {
				t.Fatal(err)
			}
			if got := dec.Pitch(); got != want {
				t.Fatalf("channels=%d loss %d: Pitch()=%d, want %d", channels, loss+1, got, want)
			}
		}
	}
}
