//go:build gopus_osce && !gopus_fixed_point

package gopus

import (
	"math"
	"runtime"
	"testing"

	"github.com/thesyncim/gopus/internal/libopustest"
)

func TestSharedDNNBlobOSCEParityAndMemorySharing(t *testing.T) {
	libopustest.RequireOracle(t)
	decRaw := dredHistoryDecoderModelBlob(t)
	shared, err := LoadDNNBlob(decRaw)
	if err != nil {
		t.Fatalf("LoadDNNBlob(osce): %v", err)
	}

	cases := []struct {
		name   string
		rate   int
		packet []byte
	}{
		{"silk_16k_lace", 16000, makeValidMonoSILKPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthWideband)},
		{"silk_48k_bwe", 48000, makeValidMonoSILKPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthWideband)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d1, err := NewDecoder(DefaultDecoderConfig(tc.rate, 1))
			if err != nil {
				t.Fatal(err)
			}
			d2, err := NewDecoder(DefaultDecoderConfig(tc.rate, 1))
			if err != nil {
				t.Fatal(err)
			}
			if err := d1.SetComplexity(10); err != nil {
				t.Fatal(err)
			}
			if err := d2.SetComplexity(10); err != nil {
				t.Fatal(err)
			}
			if err := d1.SetDNNBlob(decRaw); err != nil {
				t.Fatal(err)
			}
			if err := d2.SetSharedDNNBlob(shared); err != nil {
				t.Fatal(err)
			}
			fs := tc.rate / 50
			b1 := make([]float32, fs)
			b2 := make([]float32, fs)
			for step, pkt := range [][]byte{tc.packet, tc.packet, nil, tc.packet} {
				n1, err1 := d1.Decode(pkt, b1)
				n2, err2 := d2.Decode(pkt, b2)
				if err1 != nil || err2 != nil || n1 != n2 || d1.FinalRange() != d2.FinalRange() {
					t.Fatalf("step %d mismatch: n=(%d,%d) range=(%08x,%08x) err=(%v,%v)",
						step, n1, n2, d1.FinalRange(), d2.FinalRange(), err1, err2)
				}
				for i := range n1 {
					if math.Float32bits(b1[i]) != math.Float32bits(b2[i]) {
						t.Fatalf("step %d sample[%d]: %08x != %08x", step, i, math.Float32bits(b1[i]), math.Float32bits(b2[i]))
					}
				}
			}
		})
	}

	const count = 16
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	decs := make([]*Decoder, count)
	for i := range count {
		d, err := NewDecoder(DefaultDecoderConfig(48000, 1))
		if err != nil {
			t.Fatal(err)
		}
		if err := d.SetComplexity(10); err != nil {
			t.Fatal(err)
		}
		if err := d.SetSharedDNNBlob(shared); err != nil {
			t.Fatal(err)
		}
		decs[i] = d
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(decs)
	perDec := float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)) / float64(count)
	if perDec >= float64(len(decRaw))*0.5 {
		t.Fatalf("shared OSCE heap per decoder %.1f KiB >= half raw blob %.1f KiB", perDec/1024.0, float64(len(decRaw))/1024.0)
	}
}
