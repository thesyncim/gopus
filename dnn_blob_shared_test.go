//go:build (gopus_dred || gopus_osce) && !gopus_fixed_point

package gopus

import (
	"bytes"
	"errors"
	"math"
	"runtime"
	"sync"
	"testing"

	"github.com/thesyncim/gopus/internal/libopustest"
)

func loadCombinedSharedTestBlobs(t *testing.T) (decRaw, encRaw, dredDecRaw []byte) {
	t.Helper()
	libopustest.RequireOracle(t)
	decRaw = dredHistoryDecoderModelBlob(t)
	encRaw = requireLibopusEncoderNeuralModelBlob(t)
	var err error
	dredDecRaw, err = probeLibopusDREDModelBlob()
	if err != nil {
		libopustest.HelperUnavailable(t, "dred decoder model", err)
	}
	return decRaw, encRaw, dredDecRaw
}

func TestSharedDNNBlobValidationAndRoleIsolation(t *testing.T) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"nil", nil},
		{"empty", []byte{}},
		{"garbage", []byte("not-a-weights-blob")},
		{"truncated_header", make([]byte, 32)},
	} {
		t.Run("reject_"+tc.name, func(t *testing.T) {
			if got, err := LoadDNNBlob(tc.data); got != nil || !errors.Is(err, ErrInvalidArgument) {
				t.Fatalf("LoadDNNBlob(%s) = (%v, %v), want (nil, ErrInvalidArgument)", tc.name, got, err)
			}
		})
	}

	decRaw, encRaw, dredDecRaw := loadCombinedSharedTestBlobs(t)
	decOnly, err := LoadDNNBlob(decRaw)
	if err != nil {
		t.Fatalf("LoadDNNBlob(decoder): %v", err)
	}
	encOnly, err := LoadDNNBlob(encRaw)
	if err != nil {
		t.Fatalf("LoadDNNBlob(encoder): %v", err)
	}
	dredOnly, err := LoadDNNBlob(dredDecRaw)
	if err != nil {
		t.Fatalf("LoadDNNBlob(dred_decoder): %v", err)
	}

	// Decoder rejects nil, encoder-only, and dred-only while keeping its bound model.
	dec, err := NewDecoder(DefaultDecoderConfig(16000, 1))
	if err != nil {
		t.Fatal(err)
	}
	if err := dec.SetSharedDNNBlob(decOnly); err != nil {
		t.Fatalf("SetSharedDNNBlob(decOnly): %v", err)
	}
	for _, bad := range []*DNNBlob{nil, encOnly, dredOnly} {
		if err := dec.SetSharedDNNBlob(bad); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("Decoder.SetSharedDNNBlob(bad) = %v, want ErrInvalidArgument", err)
		}
		if !dec.dec.DREDNeuralModelsLoaded() {
			t.Fatal("Decoder lost its bound model after rejected SetSharedDNNBlob")
		}
	}

	// Encoder rejects nil, decoder-only, and dred-only while keeping its bound model.
	enc, err := NewEncoder(EncoderConfig{SampleRate: 16000, Channels: 1, Application: ApplicationVoIP})
	if err != nil {
		t.Fatal(err)
	}
	if err := enc.SetSharedDNNBlob(encOnly); err != nil {
		t.Fatalf("SetSharedDNNBlob(encOnly): %v", err)
	}
	for _, bad := range []*DNNBlob{nil, decOnly, dredOnly} {
		if err := enc.SetSharedDNNBlob(bad); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("Encoder.SetSharedDNNBlob(bad) = %v, want ErrInvalidArgument", err)
		}
		if enc.dnnBlob == nil {
			t.Fatal("Encoder lost its bound model after rejected SetSharedDNNBlob")
		}
	}

	// DREDDecoder rejects nil, decoder-only (without RDOVAE decoder), and encoder-only.
	dd := NewDREDDecoder()
	if err := dd.SetSharedDNNBlob(dredOnly); err != nil {
		t.Fatalf("DREDDecoder.SetSharedDNNBlob(dredOnly): %v", err)
	}
	for _, bad := range []*DNNBlob{nil, decOnly, encOnly} {
		if err := dd.SetSharedDNNBlob(bad); !errors.Is(err, ErrInvalidArgument) {
			t.Fatalf("DREDDecoder.SetSharedDNNBlob(bad) = %v, want ErrInvalidArgument", err)
		}
		if !dd.ModelLoaded() {
			t.Fatal("DREDDecoder lost its bound model after rejected SetSharedDNNBlob")
		}
	}

	// Multistream Decoder and Encoder reject nil and wrong-role blobs.
	msDec := mustNewDefaultMultistreamDecoder(t, 48000, 2)
	if err := msDec.SetSharedDNNBlob(decOnly); err != nil {
		t.Fatalf("MultistreamDecoder.SetSharedDNNBlob(decOnly): %v", err)
	}
	if err := msDec.SetSharedDNNBlob(encOnly); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("MultistreamDecoder wrong role = %v, want ErrInvalidArgument", err)
	}
	if err := msDec.SetSharedDNNBlob(nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("MultistreamDecoder nil = %v, want ErrInvalidArgument", err)
	}
	msEnc, err := NewMultistreamEncoder(48000, 2, 1, 1, []byte{0, 1}, ApplicationVoIP)
	if err != nil {
		t.Fatal(err)
	}
	if err := msEnc.SetSharedDNNBlob(encOnly); err != nil {
		t.Fatalf("MultistreamEncoder.SetSharedDNNBlob(encOnly): %v", err)
	}
	if err := msEnc.SetSharedDNNBlob(decOnly); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("MultistreamEncoder wrong role = %v, want ErrInvalidArgument", err)
	}
	if err := msEnc.SetSharedDNNBlob(nil); !errors.Is(err, ErrInvalidArgument) {
		t.Fatalf("MultistreamEncoder nil = %v, want ErrInvalidArgument", err)
	}
}

func TestSharedDNNBlobCallerMutationIsolationAndParity(t *testing.T) {
	decRaw, encRaw, dredDecRaw := loadCombinedSharedTestBlobs(t)

	decCopy := append([]byte(nil), decRaw...)
	sharedDec, err := LoadDNNBlob(decCopy)
	if err != nil {
		t.Fatalf("LoadDNNBlob(decoder): %v", err)
	}
	clear(decCopy)

	encCopy := append([]byte(nil), encRaw...)
	sharedEnc, err := LoadDNNBlob(encCopy)
	if err != nil {
		t.Fatalf("LoadDNNBlob(encoder): %v", err)
	}
	clear(encCopy)

	dredCopy := append([]byte(nil), dredDecRaw...)
	sharedDRED, err := LoadDNNBlob(dredCopy)
	if err != nil {
		t.Fatalf("LoadDNNBlob(dred): %v", err)
	}
	clear(dredCopy)

	// Decoder parity across SILK, Hybrid, and CELT with loss concealment.
	cases := []struct {
		name   string
		rate   int
		packet []byte
	}{
		{"silk_16k", 16000, makeValidMonoSILKPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthWideband)},
		{"hybrid_48k", 48000, makeValidMonoHybridPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthFullband)},
		{"celt_48k", 48000, makeValidMonoCELTPacketForFrameSizeForDREDTest(t, 960)},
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
			if err := d2.SetSharedDNNBlob(sharedDec); err != nil {
				t.Fatal(err)
			}
			fs := tc.rate / 50
			b1 := make([]float32, fs)
			b2 := make([]float32, fs)
			for step, pkt := range [][]byte{tc.packet, tc.packet, nil, nil, tc.packet} {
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

	// Encoder parity with DRED enabled.
	makeEnc := func(shared bool) *Encoder {
		e, err := NewEncoder(EncoderConfig{SampleRate: 16000, Channels: 1, Application: ApplicationVoIP})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.SetBitrate(32000); err != nil {
			t.Fatal(err)
		}
		if err := e.SetPacketLoss(10); err != nil {
			t.Fatal(err)
		}
		if shared {
			if err := e.SetSharedDNNBlob(sharedEnc); err != nil {
				t.Fatal(err)
			}
		} else {
			if err := e.SetDNNBlob(encRaw); err != nil {
				t.Fatal(err)
			}
		}
		if err := e.SetDREDDuration(10); err != nil {
			t.Fatal(err)
		}
		return e
	}
	e1, e2 := makeEnc(false), makeEnc(true)
	pcmIn := make([]int16, 320)
	for i := range pcmIn {
		pcmIn[i] = int16(math.Sin(float64(i)*0.09) * 12000)
	}
	p1, p2 := make([]byte, 1500), make([]byte, 1500)
	for f := range 8 {
		n1, err1 := e1.EncodeInt16(pcmIn, p1)
		n2, err2 := e2.EncodeInt16(pcmIn, p2)
		if err1 != nil || err2 != nil || n1 != n2 || !bytes.Equal(p1[:n1], p2[:n2]) {
			t.Fatalf("encoder frame %d mismatch: n=(%d,%d) err=(%v,%v)", f, n1, n2, err1, err2)
		}
	}

	// DREDDecoder parity on a DRED-bearing packet.
	dd1, dd2 := NewDREDDecoder(), NewDREDDecoder()
	if err := dd1.SetDNNBlob(dredDecRaw); err != nil {
		t.Fatal(err)
	}
	if err := dd2.SetSharedDNNBlob(sharedDRED); err != nil {
		t.Fatal(err)
	}
	s1, s2 := NewDRED(), NewDRED()
	pkt := p1[:0]
	for f := range 6 {
		n, err := e1.EncodeInt16(pcmIn, p1)
		if err != nil {
			t.Fatalf("encode frame %d: %v", f, err)
		}
		pkt = append(pkt[:0], p1[:n]...)
	}
	a1, end1, err1 := dd1.Parse(s1, pkt, 320*6, 16000, false)
	a2, end2, err2 := dd2.Parse(s2, pkt, 320*6, 16000, false)
	if err1 != nil || err2 != nil || a1 != a2 || end1 != end2 || s1.FeatureCount() != s2.FeatureCount() {
		t.Fatalf("DREDDecoder.Parse mismatch: avail=(%d,%d) end=(%d,%d) feat=(%d,%d) err=(%v,%v)",
			a1, a2, end1, end2, s1.FeatureCount(), s2.FeatureCount(), err1, err2)
	}
	f1 := make([]float32, s1.FeatureCount())
	f2 := make([]float32, s2.FeatureCount())
	s1.FillFeatures(f1)
	s2.FillFeatures(f2)
	for i := range f1 {
		if math.Float32bits(f1[i]) != math.Float32bits(f2[i]) {
			t.Fatalf("DRED feature[%d]: %08x != %08x", i, math.Float32bits(f1[i]), math.Float32bits(f2[i]))
		}
	}

	// Multistream Decoder parity.
	ms1 := mustNewDefaultMultistreamDecoder(t, 48000, 2)
	ms2 := mustNewDefaultMultistreamDecoder(t, 48000, 2)
	if err := ms1.SetDNNBlob(decRaw); err != nil {
		t.Fatal(err)
	}
	if err := ms2.SetSharedDNNBlob(sharedDec); err != nil {
		t.Fatal(err)
	}
	msPkt := makeValidStereoHybridPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthFullband)
	m1, m2 := make([]float32, 960*2), make([]float32, 960*2)
	for step, mp := range [][]byte{msPkt, nil, msPkt} {
		n1, err1 := ms1.Decode(mp, m1)
		n2, err2 := ms2.Decode(mp, m2)
		if err1 != nil || err2 != nil || n1 != n2 {
			t.Fatalf("multistream step %d mismatch: n=(%d,%d) err=(%v,%v)", step, n1, n2, err1, err2)
		}
		for i := range n1 * 2 {
			if math.Float32bits(m1[i]) != math.Float32bits(m2[i]) {
				t.Fatalf("multistream step %d sample[%d]: %08x != %08x", step, i, math.Float32bits(m1[i]), math.Float32bits(m2[i]))
			}
		}
	}
}

func TestSharedDNNBlobConcurrentRaceFreeAndZeroAllocBind(t *testing.T) {
	decRaw, encRaw, dredDecRaw := loadCombinedSharedTestBlobs(t)
	sharedDec, err := LoadDNNBlob(decRaw)
	if err != nil {
		t.Fatal(err)
	}
	sharedEnc, err := LoadDNNBlob(encRaw)
	if err != nil {
		t.Fatal(err)
	}
	sharedDRED, err := LoadDNNBlob(dredDecRaw)
	if err != nil {
		t.Fatal(err)
	}

	// DREDDecoder.SetSharedDNNBlob is allocation-free.
	dd := NewDREDDecoder()
	if allocs := testing.AllocsPerRun(20, func() {
		if err := dd.SetSharedDNNBlob(sharedDRED); err != nil {
			t.Error(err)
		}
	}); allocs != 0 {
		t.Fatalf("DREDDecoder.SetSharedDNNBlob allocs=%v want 0", allocs)
	}

	// First neural decode/loss calls after Decoder.SetSharedDNNBlob do not allocate.
	silkPkt := makeValidMonoSILKPacketForFrameSizeBandwidthForDREDTest(t, 960, BandwidthWideband)
	dec0, err := NewDecoder(DefaultDecoderConfig(16000, 1))
	if err != nil {
		t.Fatal(err)
	}
	if err := dec0.SetComplexity(5); err != nil {
		t.Fatal(err)
	}
	if err := dec0.SetSharedDNNBlob(sharedDec); err != nil {
		t.Fatal(err)
	}
	pcm0 := make([]float32, 320)
	var gotAlloc string
	for range 3 {
		prev := runtime.GOMAXPROCS(1)
		var b, a runtime.MemStats
		runtime.ReadMemStats(&b)
		for _, pkt := range [][]byte{silkPkt, nil, nil, silkPkt} {
			if _, err := dec0.Decode(pkt, pcm0); err != nil {
				t.Fatal(err)
			}
		}
		runtime.ReadMemStats(&a)
		runtime.GOMAXPROCS(prev)
		if a.Mallocs == b.Mallocs {
			gotAlloc = ""
			break
		}
		gotAlloc = "unexpected allocation after SetSharedDNNBlob"
		dec0.Reset()
	}
	if gotAlloc != "" {
		t.Fatal(gotAlloc)
	}

	// Reference output on a single decoder.
	ref := make([]float32, 320)
	refDec, err := NewDecoder(DefaultDecoderConfig(16000, 1))
	if err != nil {
		t.Fatal(err)
	}
	_ = refDec.SetComplexity(5)
	_ = refDec.SetSharedDNNBlob(sharedDec)
	_, _ = refDec.Decode(silkPkt, ref)
	_, _ = refDec.Decode(nil, ref)

	var wg sync.WaitGroup
	errs := make(chan error, 16)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			d, err := NewDecoder(DefaultDecoderConfig(16000, 1))
			if err != nil {
				errs <- err
				return
			}
			if err := d.SetComplexity(5); err != nil {
				errs <- err
				return
			}
			if err := d.SetSharedDNNBlob(sharedDec); err != nil {
				errs <- err
				return
			}
			out := make([]float32, 320)
			for range 4 {
				d.Reset()
				if _, err := d.Decode(silkPkt, out); err != nil {
					errs <- err
					return
				}
				if _, err := d.Decode(nil, out); err != nil {
					errs <- err
					return
				}
				for i := range out {
					if math.Float32bits(out[i]) != math.Float32bits(ref[i]) {
						errs <- errors.New("concurrent shared decode output mismatch")
						return
					}
				}
			}
		}()
	}
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			e, err := NewEncoder(EncoderConfig{SampleRate: 16000, Channels: 1, Application: ApplicationVoIP})
			if err != nil {
				errs <- err
				return
			}
			if err := e.SetSharedDNNBlob(sharedEnc); err != nil {
				errs <- err
				return
			}
			_ = e.SetDREDDuration(5)
			in := make([]int16, 320)
			pkt := make([]byte, 1500)
			localDD := NewDREDDecoder()
			if err := localDD.SetSharedDNNBlob(sharedDRED); err != nil {
				errs <- err
				return
			}
			st := NewDRED()
			for range 4 {
				n, err := e.EncodeInt16(in, pkt)
				if err != nil {
					errs <- err
					return
				}
				if _, _, err := localDD.Parse(st, pkt[:n], 320*4, 16000, false); err != nil {
					errs <- err
					return
				}
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
}

func TestSharedDNNBlobSharesMemoryAcrossInstances(t *testing.T) {
	decRaw, _, dredDecRaw := loadCombinedSharedTestBlobs(t)
	sharedDec, err := LoadDNNBlob(decRaw)
	if err != nil {
		t.Fatal(err)
	}
	sharedDRED, err := LoadDNNBlob(dredDecRaw)
	if err != nil {
		t.Fatal(err)
	}

	const count = 32
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	decs := make([]*Decoder, count)
	dds := make([]*DREDDecoder, count)
	for i := range count {
		d, err := NewDecoder(DefaultDecoderConfig(16000, 1))
		if err != nil {
			t.Fatal(err)
		}
		if err := d.SetComplexity(5); err != nil {
			t.Fatal(err)
		}
		if err := d.SetSharedDNNBlob(sharedDec); err != nil {
			t.Fatal(err)
		}
		decs[i] = d

		dd := NewDREDDecoder()
		if err := dd.SetSharedDNNBlob(sharedDRED); err != nil {
			t.Fatal(err)
		}
		dds[i] = dd
	}
	runtime.GC()
	runtime.ReadMemStats(&after)
	runtime.KeepAlive(decs)
	runtime.KeepAlive(dds)
	perPairBytes := float64(int64(after.HeapAlloc)-int64(before.HeapAlloc)) / float64(count)
	clonedBaseline := float64(len(decRaw) + len(dredDecRaw))
	t.Logf("shared heap per (Decoder+DREDDecoder) = %.1f KiB (vs %.1f KiB raw blob size alone)", perPairBytes/1024.0, clonedBaseline/1024.0)
	if perPairBytes >= clonedBaseline*0.5 {
		t.Fatalf("shared heap per pair %.1f KiB is too close to raw blob size %.1f KiB (weights appear duplicated)",
			perPairBytes/1024.0, clonedBaseline/1024.0)
	}
}
