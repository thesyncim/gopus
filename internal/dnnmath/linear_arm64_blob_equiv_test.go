//go:build arm64 && goexperiment.simd && !nosimd && !purego

package dnnmath

import (
	"encoding/binary"
	"math"
	"math/rand/v2"
	"testing"

	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/opusmath"
)

func refSGEMVARM64(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32, fused bool) {
	for row := range rows {
		var sum float32
		for col := range cols {
			w := weights.At(col*colStride + row)
			if fused {
				sum = fma32(w, x[col], sum)
			} else {
				sum = float32(sum + float32(w*x[col]))
			}
		}
		out[row] = sum
	}
}

func refSparseSGEMVARM64(out []float32, weights dnnblob.Float32View, idx dnnblob.Int32View, rows int, x []float32) {
	clear(out[:rows])
	wOff, idxPos := 0, 0
	for row := 0; row < rows; row += 8 {
		colBlocks := int(idx.At(idxPos))
		idxPos++
		y := out[row : row+8]
		for range colBlocks {
			pos := int(idx.At(idxPos))
			idxPos++
			for tap := range 4 {
				vt := x[pos+tap]
				for k := range 8 {
					y[k] = fma32(weights.At(wOff+8*tap+k), vt, y[k])
				}
			}
			wOff += 32
		}
	}
}

func refCGEMV8x4ARM64(out []float32, weights dnnblob.Int8View, idx dnnblob.Int32View, sparse bool, scale dnnblob.Float32View, rows, cols int, x []float32) {
	q := make([]int8, cols)
	for i := range cols {
		q[i] = int8(opusmath.RoundToEvenF32ToInt32(float32(127) * x[i]))
	}
	wOff, idxPos := 0, 0
	for row := 0; row < rows; row += 8 {
		var acc [8]int32
		if sparse {
			colBlocks := int(idx.At(idxPos))
			idxPos++
			for range colBlocks {
				pos := int(idx.At(idxPos))
				idxPos++
				for k := range 8 {
					base := wOff + 4*k
					for t := range 4 {
						acc[k] += int32(weights.At(base+t)) * int32(q[pos+t])
					}
				}
				wOff += 32
			}
		} else {
			for col := 0; col < cols; col += 4 {
				for k := range 8 {
					base := wOff + 4*k
					for t := range 4 {
						acc[k] += int32(weights.At(base+t)) * int32(q[col+t])
					}
				}
				wOff += 32
			}
		}
		for k := range 8 {
			out[row+k] = float32(acc[k]) * scale.At(row+k)
		}
	}
}

func refConv2D3x3ARM64(out []float32, weights dnnblob.Float32View, inChannels, outChannels int, in []float32, height, hstride int) {
	inStride := height + 2
	for i := range outChannels {
		o := out[i*hstride : i*hstride+height]
		clear(o)
		for m := range inChannels {
			wBase := (i*inChannels + m) * 9
			var w [9]float32
			for k := range 9 {
				w[k] = weights.At(wBase + k)
			}
			r0 := in[m*inStride:]
			r1 := in[(inChannels+m)*inStride:]
			r2 := in[(2*inChannels+m)*inStride:]
			for j := range height {
				acc := float32(w[1] * r0[j+1])
				acc = fma32(w[0], r0[j], acc)
				acc = fma32(w[2], r0[j+2], acc)
				acc = fma32(w[3], r1[j], acc)
				acc = fma32(w[4], r1[j+1], acc)
				acc = fma32(w[5], r1[j+2], acc)
				acc = fma32(w[6], r2[j], acc)
				acc = fma32(w[7], r2[j+1], acc)
				acc = fma32(w[8], r2[j+2], acc)
				o[j] += acc
			}
		}
	}
}

func refSigmoidNEON(x float32) float32 {
	const (
		n0 = float32(238.13200378)
		n1 = float32(6.02452230)
		n2 = float32(0.00950985)
		d0 = float32(952.72399902)
		d1 = float32(103.34200287)
		d2 = float32(0.74287558)
	)
	x2 := x * x
	num := fma32(x2, fma32(n2, x2, n1), n0)
	den := fma32(x2, fma32(d2, x2, d1), d0)
	y := fma32(num*x, reciprocalEstimate32(den), 0.5)
	if y < 0 {
		return 0
	}
	if y > 1 {
		return 1
	}
	return y
}

func arm64EquivFloat(r *rand.Rand) float32 {
	switch r.IntN(24) {
	case 0:
		return float32(math.Copysign(0, -1))
	case 1:
		return 0
	case 2:
		return float32(math.NaN())
	case 3:
		return float32(math.Inf(1 - 2*r.IntN(2)))
	case 4:
		return math.Float32frombits(r.Uint32() & 0x807fffff)
	}
	return float32(r.NormFloat64())
}

func arm64EquivFloatBlob(t *testing.T, r *rand.Rand, n int) dnnblob.Float32View {
	t.Helper()
	b := make([]byte, 4*n)
	for i := range n {
		binary.LittleEndian.PutUint32(b[4*i:], math.Float32bits(arm64EquivFloat(r)))
	}
	v, err := dnnblob.Float32ViewFromBytes(b, int32(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func arm64EqualBits(t *testing.T, name string, got, want []float32) {
	t.Helper()
	for i := range want {
		if math.Float32bits(got[i]) != math.Float32bits(want[i]) {
			t.Fatalf("%s[%d] = 0x%08x want 0x%08x", name, i, math.Float32bits(got[i]), math.Float32bits(want[i]))
		}
	}
}

func TestARM64DNNBlobKernelsMatchReference(t *testing.T) {
	r := rand.New(rand.NewPCG(42, 7))
	for iter := range 200 {
		rows := 1 + r.IntN(70)
		cols := 1 + r.IntN(40)
		colStride := rows + r.IntN(5)
		w := arm64EquivFloatBlob(t, r, cols*colStride+4)
		x := make([]float32, cols)
		for i := range x {
			x[i] = arm64EquivFloat(r)
		}
		got := make([]float32, rows)
		want := make([]float32, rows)

		SGEMVFusedNEON(got, w, rows, cols, colStride, x)
		refSGEMVARM64(want, w, rows, cols, colStride, x, true)
		arm64EqualBits(t, "SGEMVFusedNEON", got, want)

		SGEMVFusedScalar(got, w, rows, cols, colStride, x)
		arm64EqualBits(t, "SGEMVFusedScalar", got, want)

		SGEMVSplitNEON(got, w, rows, cols, colStride, x)
		refSGEMVARM64(want, w, rows, cols, colStride, x, false)
		arm64EqualBits(t, "SGEMVSplitNEON", got, want)

		SGEMVSplitScalar(got, w, rows, cols, colStride, x)
		arm64EqualBits(t, "SGEMVSplitScalar", got, want)

		rows8 := 8 * (1 + r.IntN(6))
		cols4 := 4 * (1 + r.IntN(10))
		var idx []int32
		blocks := 0
		for range rows8 / 8 {
			n := r.IntN(cols4/4 + 1)
			idx = append(idx, int32(n))
			for range n {
				idx = append(idx, int32(4*r.IntN(cols4/4)))
			}
			blocks += n
		}
		ib := make([]byte, 4*len(idx))
		for i, v := range idx {
			binary.LittleEndian.PutUint32(ib[4*i:], uint32(v))
		}
		iv, err := dnnblob.Int32ViewFromBytes(ib, int32(len(ib)))
		if err != nil {
			t.Fatal(err)
		}
		sw := arm64EquivFloatBlob(t, r, 32*blocks)
		xs := make([]float32, cols4)
		for i := range xs {
			xs[i] = arm64EquivFloat(r)
		}
		got = make([]float32, rows8)
		want = make([]float32, rows8)
		SparseSGEMV8x4NEON(got, sw, iv, rows8, xs)
		refSparseSGEMVARM64(want, sw, iv, rows8, xs)
		arm64EqualBits(t, "SparseSGEMV8x4NEON", got, want)

		SparseSGEMV8x4Scalar(got, sw, iv, rows8, xs)
		arm64EqualBits(t, "SparseSGEMV8x4Scalar", got, want)

		scale := arm64EquivFloatBlob(t, r, rows8)
		for i := range xs {
			xs[i] = float32(r.Float64()*2.4 - 1.2)
		}
		dense := make([]byte, rows8*cols4)
		sparse := make([]byte, 32*blocks)
		for _, b := range [][]byte{dense, sparse} {
			for i := range b {
				b[i] = byte(r.Uint32())
			}
		}
		// Force worst-case -128 weights to verify int16 widening never overflows.
		if len(dense) >= 32 {
			for i := range 32 {
				dense[i] = 0x80
			}
			xs[0], xs[1], xs[2], xs[3] = -1, -1, -1, -1
		}
		dv, _ := dnnblob.Int8ViewFromBytes(dense, int32(len(dense)))
		spv, _ := dnnblob.Int8ViewFromBytes(sparse, int32(len(sparse)))
		q := make([]byte, cols4)
		CGEMV8x4NEON(got, dv, scale, rows8, cols4, xs, q)
		refCGEMV8x4ARM64(want, dv, dnnblob.Int32View{}, false, scale, rows8, cols4, xs)
		arm64EqualBits(t, "CGEMV8x4NEON", got, want)

		q8 := make([]int8, cols4)
		for i := range q {
			q8[i] = int8(q[i])
		}
		CGEMV8x4IntAccumScalar(got, dv, scale, rows8, cols4, q8)
		arm64EqualBits(t, "CGEMV8x4IntAccumScalar", got, want)

		SparseCGEMV8x4NEON(got, spv, iv, scale, rows8, cols4, xs, q)
		refCGEMV8x4ARM64(want, spv, iv, true, scale, rows8, cols4, xs)
		arm64EqualBits(t, "SparseCGEMV8x4NEON", got, want)

		if iter%3 == 0 {
			inCh, outCh := 1+r.IntN(3), 1+r.IntN(3)
			height := 1 + r.IntN(20)
			hstride := height + r.IntN(4)
			cw := arm64EquivFloatBlob(t, r, 9*inCh*outCh)
			in := make([]float32, 3*inCh*(height+2))
			for i := range in {
				in[i] = arm64EquivFloat(r)
			}
			got = make([]float32, outCh*hstride)
			want = make([]float32, outCh*hstride)
			Conv2D3x3NEON(got, cw, inCh, outCh, in, height, hstride)
			refConv2D3x3ARM64(want, cw, inCh, outCh, in, height, hstride)
			arm64EqualBits(t, "Conv2D3x3NEON", got, want)
		}
	}
}

func TestARM64DNNKernelsZeroAllocAndMisaligned(t *testing.T) {
	const rows, cols, colStride = 32, 16, 35
	r := rand.New(rand.NewPCG(99, 1))
	backing := make([]byte, 1+4*cols*colStride)
	raw := backing[1:]
	for i := range cols * colStride {
		binary.LittleEndian.PutUint32(raw[4*i:], math.Float32bits(arm64EquivFloat(r)))
	}
	w, err := dnnblob.Float32ViewFromBytes(raw, int32(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	x := make([]float32, cols)
	for i := range x {
		x[i] = float32(r.Float64()*2 - 1)
	}
	got, want := make([]float32, rows), make([]float32, rows)
	SGEMVFusedNEON(got, w, rows, cols, colStride, x)
	refSGEMVARM64(want, w, rows, cols, colStride, x, true)
	arm64EqualBits(t, "SGEMVFusedNEON misaligned", got, want)
	if allocs := testing.AllocsPerRun(100, func() {
		SGEMVFusedNEON(got, w, rows, cols, colStride, x)
	}); allocs != 0 {
		t.Fatalf("SGEMVFusedNEON allocs=%g want 0", allocs)
	}

	iwBacking := make([]byte, 1+rows*cols)
	iwRaw := iwBacking[1:]
	for i := range iwRaw {
		iwRaw[i] = byte(r.Uint32())
	}
	iw, _ := dnnblob.Int8ViewFromBytes(iwRaw, int32(len(iwRaw)))
	sc := arm64EquivFloatBlob(t, r, rows)
	q := make([]byte, cols)
	CGEMV8x4NEON(got, iw, sc, rows, cols, x, q)
	refCGEMV8x4ARM64(want, iw, dnnblob.Int32View{}, false, sc, rows, cols, x)
	arm64EqualBits(t, "CGEMV8x4NEON misaligned", got, want)
	if allocs := testing.AllocsPerRun(100, func() {
		CGEMV8x4NEON(got, iw, sc, rows, cols, x, q)
	}); allocs != 0 {
		t.Fatalf("CGEMV8x4NEON allocs=%g want 0", allocs)
	}
}

func TestARM64ActivationsMatchScalarNEONFormula(t *testing.T) {
	r := rand.New(rand.NewPCG(77, 3))
	in := make([]float32, 35)
	got := make([]float32, len(in))
	want := make([]float32, len(in))
	for range 200 {
		for i := range in {
			in[i] = float32(r.NormFloat64() * 8)
		}
		sigmoidVectorNEON(got, in, len(in))
		for i := 0; i < len(in)-3; i += 4 {
			want[i] = refSigmoidNEON(in[i])
			want[i+1] = refSigmoidNEON(in[i+1])
			want[i+2] = refSigmoidNEON(in[i+2])
			want[i+3] = refSigmoidNEON(in[i+3])
		}
		for i := (len(in) / 4) * 4; i < len(in); i++ {
			want[i] = sigmoidTailNEON(in[i])
		}
		arm64EqualBits(t, "sigmoidVectorNEON", got, want)

		tanhVectorNEON(got, in, len(in))
		for i := 0; i < len(in)-3; i += 4 {
			want[i] = tanhApproxNEON(in[i])
			want[i+1] = tanhApproxNEON(in[i+1])
			want[i+2] = tanhApproxNEON(in[i+2])
			want[i+3] = tanhApproxNEON(in[i+3])
		}
		for i := (len(in) / 4) * 4; i < len(in); i++ {
			want[i] = tanhTailNEON(in[i])
		}
		arm64EqualBits(t, "tanhVectorNEON", got, want)

		expVectorNEON(got, in, len(in))
		for i := range in {
			want[i] = expApproxNEON(in[i])
		}
		arm64EqualBits(t, "expVectorNEON", got, want)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		sigmoidVectorNEON(got, in, len(in))
		tanhVectorNEON(got, in, len(in))
		expVectorNEON(got, in, len(in))
	}); allocs != 0 {
		t.Fatalf("NEON activations allocs=%g want 0", allocs)
	}
}
