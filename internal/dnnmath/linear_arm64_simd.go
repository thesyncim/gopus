//go:build arm64 && goexperiment.simd && !nosimd && !purego

package dnnmath

import (
	"encoding/binary"
	"math"
	"simd/archsimd"

	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/opusmath"
)

// ARM64VectorKernels reports whether the build selects the NEON archsimd DNN
// linear and convolution kernels.
const ARM64VectorKernels = true

func loadBlobFloat32x4NEON(raw []byte, i int) archsimd.Float32x4 {
	return archsimd.LoadUint8x16Array((*[16]uint8)(raw[4*i : 4*i+16])).ReshapeToUint32s().BitsToFloat32()
}

// quantizeInputNEON mirrors libopus dnn/vec_neon.h input quantization: float32
// multiply by 127, round-to-nearest-even, and narrow to signed int8 bytes.
func quantizeInputNEON(q []byte, x []float32, cols int) {
	if cols <= 0 {
		return
	}
	_ = q[cols-1]
	_ = x[cols-1]
	c127 := archsimd.BroadcastFloat32x4(127)
	i := 0
	for ; i+4 <= cols; i += 4 {
		v := archsimd.LoadFloat32x4Array((*[4]float32)(x[i : i+4])).Mul(c127).Round().ConvertToInt32().TruncToInt16().TruncToInt8()
		binary.LittleEndian.PutUint32(q[i:i+4], v.ToBits().ReshapeToUint32s().GetElem(0))
	}
	for ; i < cols; i++ {
		q[i] = byte(int8(opusmath.RoundToEvenF32ToInt32(float32(127) * x[i])))
	}
}

// CGEMV8x4NEON computes an 8x4-blocked int8 matrix-vector product using 128-bit
// NEON widening multiplies into eight Int32x4 accumulators, reducing once per
// 8-row block. q is caller-owned scratch of at least cols bytes.
func CGEMV8x4NEON(out []float32, weights dnnblob.Int8View, scale dnnblob.Float32View, rows, cols int, x []float32, q []byte) {
	if rows <= 0 || cols <= 0 {
		return
	}
	quantizeInputNEON(q, x, cols)
	w, sc := weights.Bytes(), scale.Bytes()
	_ = out[rows-1]
	_ = w[rows*cols-1]
	_ = sc[4*rows-1]
	_ = q[cols-1]
	for row := 0; row < rows; row += 8 {
		var r0, r1, r2, r3, r4, r5, r6, r7 archsimd.Int32x4
		wRow := w[row*cols : (row+8)*cols]
		wOff := 0
		for col := 0; col < cols; col += 4 {
			packed := binary.LittleEndian.Uint32(q[col : col+4])
			vx := archsimd.BroadcastUint32x4(packed).ReshapeToUint8s().BitsToInt8()
			wb := wRow[wOff : wOff+32 : wOff+32]
			vw0 := archsimd.LoadUint8x16Array((*[16]uint8)(wb[0:16])).BitsToInt8()
			vw1 := archsimd.LoadUint8x16Array((*[16]uint8)(wb[16:32])).BitsToInt8()

			vxHi := vx.HiToLo()
			p01 := vw0.MulWidenLo(vx)
			p23 := vw0.HiToLo().MulWidenLo(vxHi)
			r0 = r0.Add(p01.ExtendLo4ToInt32())
			r1 = r1.Add(p01.HiToLo().ExtendLo4ToInt32())
			r2 = r2.Add(p23.ExtendLo4ToInt32())
			r3 = r3.Add(p23.HiToLo().ExtendLo4ToInt32())

			p45 := vw1.MulWidenLo(vx)
			p67 := vw1.HiToLo().MulWidenLo(vxHi)
			r4 = r4.Add(p45.ExtendLo4ToInt32())
			r5 = r5.Add(p45.HiToLo().ExtendLo4ToInt32())
			r6 = r6.Add(p67.ExtendLo4ToInt32())
			r7 = r7.Add(p67.HiToLo().ExtendLo4ToInt32())
			wOff += 32
		}
		acc0 := r0.ConcatAddPairs(r1).ConcatAddPairs(r2.ConcatAddPairs(r3))
		acc1 := r4.ConcatAddPairs(r5).ConcatAddPairs(r6.ConcatAddPairs(r7))
		acc0.ConvertToFloat32().Mul(loadBlobFloat32x4NEON(sc, row)).StoreArray((*[4]float32)(out[row : row+4]))
		acc1.ConvertToFloat32().Mul(loadBlobFloat32x4NEON(sc, row+4)).StoreArray((*[4]float32)(out[row+4 : row+8]))
	}
}

// SparseCGEMV8x4NEON mirrors SparseCGEMV8x4 using the same NEON widening
// dot-product block as CGEMV8x4NEON.
func SparseCGEMV8x4NEON(out []float32, weights dnnblob.Int8View, idx dnnblob.Int32View, scale dnnblob.Float32View, rows, cols int, x []float32, q []byte) {
	if rows <= 0 || cols <= 0 {
		return
	}
	quantizeInputNEON(q, x, cols)
	w, sc, idxRaw := weights.Bytes(), scale.Bytes(), idx.Bytes()
	_ = out[rows-1]
	_ = sc[4*rows-1]
	_ = q[cols-1]
	wOff := 0
	idxOff := 0
	for row := 0; row < rows; row += 8 {
		var r0, r1, r2, r3, r4, r5, r6, r7 archsimd.Int32x4
		colBlocks := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
		idxOff += 4
		for range colBlocks {
			pos := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
			idxOff += 4
			packed := binary.LittleEndian.Uint32(q[pos : pos+4])
			vx := archsimd.BroadcastUint32x4(packed).ReshapeToUint8s().BitsToInt8()
			wb := w[wOff : wOff+32 : wOff+32]
			vw0 := archsimd.LoadUint8x16Array((*[16]uint8)(wb[0:16])).BitsToInt8()
			vw1 := archsimd.LoadUint8x16Array((*[16]uint8)(wb[16:32])).BitsToInt8()

			vxHi := vx.HiToLo()
			p01 := vw0.MulWidenLo(vx)
			p23 := vw0.HiToLo().MulWidenLo(vxHi)
			r0 = r0.Add(p01.ExtendLo4ToInt32())
			r1 = r1.Add(p01.HiToLo().ExtendLo4ToInt32())
			r2 = r2.Add(p23.ExtendLo4ToInt32())
			r3 = r3.Add(p23.HiToLo().ExtendLo4ToInt32())

			p45 := vw1.MulWidenLo(vx)
			p67 := vw1.HiToLo().MulWidenLo(vxHi)
			r4 = r4.Add(p45.ExtendLo4ToInt32())
			r5 = r5.Add(p45.HiToLo().ExtendLo4ToInt32())
			r6 = r6.Add(p67.ExtendLo4ToInt32())
			r7 = r7.Add(p67.HiToLo().ExtendLo4ToInt32())
			wOff += 32
		}
		acc0 := r0.ConcatAddPairs(r1).ConcatAddPairs(r2.ConcatAddPairs(r3))
		acc1 := r4.ConcatAddPairs(r5).ConcatAddPairs(r6.ConcatAddPairs(r7))
		acc0.ConvertToFloat32().Mul(loadBlobFloat32x4NEON(sc, row)).StoreArray((*[4]float32)(out[row : row+4]))
		acc1.ConvertToFloat32().Mul(loadBlobFloat32x4NEON(sc, row+4)).StoreArray((*[4]float32)(out[row+4 : row+8]))
	}
}

// SGEMVFusedNEON mirrors dnn/vec_neon.h:sgemv with 16-, 8-, and 4-row
// Float32x4 FMA accumulators and an ascending-column scalar FMA tail.
func SGEMVFusedNEON(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32) {
	if rows <= 0 {
		return
	}
	if cols <= 0 {
		clear(out[:rows])
		return
	}
	raw := weights.Bytes()
	_ = out[rows-1]
	_ = x[cols-1]
	_ = raw[4*((cols-1)*colStride+rows)-1]

	row := 0
	for ; row+16 <= rows; row += 16 {
		var y0, y1, y2, y3 archsimd.Float32x4
		off := row
		for col := range cols {
			xj := archsimd.BroadcastFloat32x4(x[col])
			y0 = loadBlobFloat32x4NEON(raw, off).MulAdd(xj, y0)
			y1 = loadBlobFloat32x4NEON(raw, off+4).MulAdd(xj, y1)
			y2 = loadBlobFloat32x4NEON(raw, off+8).MulAdd(xj, y2)
			y3 = loadBlobFloat32x4NEON(raw, off+12).MulAdd(xj, y3)
			off += colStride
		}
		y0.StoreArray((*[4]float32)(out[row : row+4]))
		y1.StoreArray((*[4]float32)(out[row+4 : row+8]))
		y2.StoreArray((*[4]float32)(out[row+8 : row+12]))
		y3.StoreArray((*[4]float32)(out[row+12 : row+16]))
	}
	for ; row+8 <= rows; row += 8 {
		var y0, y1 archsimd.Float32x4
		off := row
		for col := range cols {
			xj := archsimd.BroadcastFloat32x4(x[col])
			y0 = loadBlobFloat32x4NEON(raw, off).MulAdd(xj, y0)
			y1 = loadBlobFloat32x4NEON(raw, off+4).MulAdd(xj, y1)
			off += colStride
		}
		y0.StoreArray((*[4]float32)(out[row : row+4]))
		y1.StoreArray((*[4]float32)(out[row+4 : row+8]))
	}
	for ; row+4 <= rows; row += 4 {
		var y0 archsimd.Float32x4
		off := row
		for col := range cols {
			y0 = loadBlobFloat32x4NEON(raw, off).MulAdd(archsimd.BroadcastFloat32x4(x[col]), y0)
			off += colStride
		}
		y0.StoreArray((*[4]float32)(out[row : row+4]))
	}
	for ; row < rows; row++ {
		var sum float32
		off := 4 * row
		step := 4 * colStride
		for col := range cols {
			w := math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
			sum = fma32(w, x[col], sum)
			off += step
		}
		out[row] = sum
	}
}

// SGEMVSplitNEON computes a column-major float32 matrix-vector product with
// separate multiply and add rounding per ascending column tap.
func SGEMVSplitNEON(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32) {
	if rows <= 0 {
		return
	}
	if cols <= 0 {
		clear(out[:rows])
		return
	}
	raw := weights.Bytes()
	_ = out[rows-1]
	_ = x[cols-1]
	_ = raw[4*((cols-1)*colStride+rows)-1]

	row := 0
	for ; row+16 <= rows; row += 16 {
		var y0, y1, y2, y3 archsimd.Float32x4
		off := row
		for col := range cols {
			xj := archsimd.BroadcastFloat32x4(x[col])
			y0 = y0.Add(loadBlobFloat32x4NEON(raw, off).Mul(xj))
			y1 = y1.Add(loadBlobFloat32x4NEON(raw, off+4).Mul(xj))
			y2 = y2.Add(loadBlobFloat32x4NEON(raw, off+8).Mul(xj))
			y3 = y3.Add(loadBlobFloat32x4NEON(raw, off+12).Mul(xj))
			off += colStride
		}
		y0.StoreArray((*[4]float32)(out[row : row+4]))
		y1.StoreArray((*[4]float32)(out[row+4 : row+8]))
		y2.StoreArray((*[4]float32)(out[row+8 : row+12]))
		y3.StoreArray((*[4]float32)(out[row+12 : row+16]))
	}
	for ; row+8 <= rows; row += 8 {
		var y0, y1 archsimd.Float32x4
		off := row
		for col := range cols {
			xj := archsimd.BroadcastFloat32x4(x[col])
			y0 = y0.Add(loadBlobFloat32x4NEON(raw, off).Mul(xj))
			y1 = y1.Add(loadBlobFloat32x4NEON(raw, off+4).Mul(xj))
			off += colStride
		}
		y0.StoreArray((*[4]float32)(out[row : row+4]))
		y1.StoreArray((*[4]float32)(out[row+4 : row+8]))
	}
	for ; row+4 <= rows; row += 4 {
		var y0 archsimd.Float32x4
		off := row
		for col := range cols {
			y0 = y0.Add(loadBlobFloat32x4NEON(raw, off).Mul(archsimd.BroadcastFloat32x4(x[col])))
			off += colStride
		}
		y0.StoreArray((*[4]float32)(out[row : row+4]))
	}
	for ; row < rows; row++ {
		var sum float32
		off := 4 * row
		step := 4 * colStride
		for col := range cols {
			w := math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
			sum = float32(sum + float32(w*x[col]))
			off += step
		}
		out[row] = sum
	}
}

// SparseSGEMV8x4NEON computes an 8x4 block-sparse float32 matrix-vector
// product with ascending-tap FMAs matching the scalar sparse SGEMV order.
func SparseSGEMV8x4NEON(out []float32, weights dnnblob.Float32View, idx dnnblob.Int32View, rows int, x []float32) {
	if rows <= 0 {
		return
	}
	raw, idxRaw := weights.Bytes(), idx.Bytes()
	_ = out[rows-1]
	wOff := 0
	idxOff := 0
	for row := 0; row < rows; row += 8 {
		var acc0, acc1 archsimd.Float32x4
		colBlocks := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
		idxOff += 4
		for range colBlocks {
			pos := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
			idxOff += 4
			xv := x[pos : pos+4 : pos+4]
			for tap := range 4 {
				vt := archsimd.BroadcastFloat32x4(xv[tap])
				base := wOff + 8*tap
				acc0 = loadBlobFloat32x4NEON(raw, base).MulAdd(vt, acc0)
				acc1 = loadBlobFloat32x4NEON(raw, base+4).MulAdd(vt, acc1)
			}
			wOff += 32
		}
		acc0.StoreArray((*[4]float32)(out[row : row+4]))
		acc1.StoreArray((*[4]float32)(out[row+4 : row+8]))
	}
}

// Conv2D3x3NEON mirrors lpcnetplc's conv3x3Acc9 rounding and accumulation order
// using 4-wide NEON Float32x4 vectors with a scalar tail.
func Conv2D3x3NEON(out []float32, weights dnnblob.Float32View, inChannels, outChannels int, in []float32, height, hstride int) {
	if outChannels <= 0 || height <= 0 {
		return
	}
	inStride := height + 2
	raw := weights.Bytes()
	for i := range outChannels {
		clear(out[i*hstride : i*hstride+height])
	}
	var wv [9]archsimd.Float32x4
	var ws [9]float32
	for i := range outChannels {
		o := out[i*hstride : i*hstride+height]
		for m := range inChannels {
			wBase := (i*inChannels + m) * 9
			for k := range 9 {
				val := math.Float32frombits(binary.LittleEndian.Uint32(raw[4*(wBase+k) : 4*(wBase+k)+4]))
				ws[k] = val
				wv[k] = archsimd.BroadcastFloat32x4(val)
			}
			r0 := in[m*inStride : m*inStride+height+2]
			r1 := in[(inChannels+m)*inStride : (inChannels+m)*inStride+height+2]
			r2 := in[(2*inChannels+m)*inStride : (2*inChannels+m)*inStride+height+2]
			j := 0
			for ; j+4 <= height; j += 4 {
				acc := wv[1].Mul(archsimd.LoadFloat32x4Array((*[4]float32)(r0[j+1 : j+5])))
				acc = wv[0].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r0[j : j+4])), acc)
				acc = wv[2].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r0[j+2 : j+6])), acc)
				acc = wv[3].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r1[j : j+4])), acc)
				acc = wv[4].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r1[j+1 : j+5])), acc)
				acc = wv[5].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r1[j+2 : j+6])), acc)
				acc = wv[6].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r2[j : j+4])), acc)
				acc = wv[7].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r2[j+1 : j+5])), acc)
				acc = wv[8].MulAdd(archsimd.LoadFloat32x4Array((*[4]float32)(r2[j+2 : j+6])), acc)
				acc.Add(archsimd.LoadFloat32x4Array((*[4]float32)(o[j : j+4]))).StoreArray((*[4]float32)(o[j : j+4]))
			}
			for ; j < height; j++ {
				acc := float32(ws[1] * r0[j+1])
				acc = fma32(ws[0], r0[j], acc)
				acc = fma32(ws[2], r0[j+2], acc)
				acc = fma32(ws[3], r1[j], acc)
				acc = fma32(ws[4], r1[j+1], acc)
				acc = fma32(ws[5], r1[j+2], acc)
				acc = fma32(ws[6], r2[j], acc)
				acc = fma32(ws[7], r2[j+1], acc)
				acc = fma32(ws[8], r2[j+2], acc)
				o[j] += acc
			}
		}
	}
}
