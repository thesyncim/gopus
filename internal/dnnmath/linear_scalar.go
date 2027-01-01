package dnnmath

import (
	"encoding/binary"
	"math"

	"github.com/thesyncim/gopus/internal/dnnblob"
)

// CGEMV8x4IntAccumScalar computes an 8x4-blocked int8 matrix-vector product
// using eight int32 accumulators with hoisted bounds checks over raw bytes.
func CGEMV8x4IntAccumScalar(out []float32, weights dnnblob.Int8View, scale dnnblob.Float32View, rows, cols int, q []int8) {
	if rows <= 0 || cols <= 0 {
		return
	}
	w, sc := weights.Bytes(), scale.Bytes()
	_ = out[rows-1]
	_ = w[rows*cols-1]
	_ = sc[4*rows-1]
	_ = q[cols-1]
	for row := 0; row < rows; row += 8 {
		var acc0, acc1, acc2, acc3, acc4, acc5, acc6, acc7 int32
		wRow := w[row*cols : (row+8)*cols]
		wOff := 0
		for col := 0; col < cols; col += 4 {
			x0 := int32(q[col])
			x1 := int32(q[col+1])
			x2 := int32(q[col+2])
			x3 := int32(q[col+3])
			wb := wRow[wOff : wOff+32 : wOff+32]
			acc0 += int32(int8(wb[0]))*x0 + int32(int8(wb[1]))*x1 + int32(int8(wb[2]))*x2 + int32(int8(wb[3]))*x3
			acc1 += int32(int8(wb[4]))*x0 + int32(int8(wb[5]))*x1 + int32(int8(wb[6]))*x2 + int32(int8(wb[7]))*x3
			acc2 += int32(int8(wb[8]))*x0 + int32(int8(wb[9]))*x1 + int32(int8(wb[10]))*x2 + int32(int8(wb[11]))*x3
			acc3 += int32(int8(wb[12]))*x0 + int32(int8(wb[13]))*x1 + int32(int8(wb[14]))*x2 + int32(int8(wb[15]))*x3
			acc4 += int32(int8(wb[16]))*x0 + int32(int8(wb[17]))*x1 + int32(int8(wb[18]))*x2 + int32(int8(wb[19]))*x3
			acc5 += int32(int8(wb[20]))*x0 + int32(int8(wb[21]))*x1 + int32(int8(wb[22]))*x2 + int32(int8(wb[23]))*x3
			acc6 += int32(int8(wb[24]))*x0 + int32(int8(wb[25]))*x1 + int32(int8(wb[26]))*x2 + int32(int8(wb[27]))*x3
			acc7 += int32(int8(wb[28]))*x0 + int32(int8(wb[29]))*x1 + int32(int8(wb[30]))*x2 + int32(int8(wb[31]))*x3
			wOff += 32
		}
		sb := sc[4*row : 4*(row+8) : 4*(row+8)]
		ob := out[row : row+8 : row+8]
		ob[0] = float32(acc0) * math.Float32frombits(binary.LittleEndian.Uint32(sb[0:4]))
		ob[1] = float32(acc1) * math.Float32frombits(binary.LittleEndian.Uint32(sb[4:8]))
		ob[2] = float32(acc2) * math.Float32frombits(binary.LittleEndian.Uint32(sb[8:12]))
		ob[3] = float32(acc3) * math.Float32frombits(binary.LittleEndian.Uint32(sb[12:16]))
		ob[4] = float32(acc4) * math.Float32frombits(binary.LittleEndian.Uint32(sb[16:20]))
		ob[5] = float32(acc5) * math.Float32frombits(binary.LittleEndian.Uint32(sb[20:24]))
		ob[6] = float32(acc6) * math.Float32frombits(binary.LittleEndian.Uint32(sb[24:28]))
		ob[7] = float32(acc7) * math.Float32frombits(binary.LittleEndian.Uint32(sb[28:32]))
	}
}

// CGEMV8x4FloatAccumScalar computes an 8x4-blocked int8 matrix-vector product
// accumulating each 4-tap int32 block sum into float32 registers, matching the
// generic libopus scalar cgemv8x4 rounding order.
func CGEMV8x4FloatAccumScalar(out []float32, weights dnnblob.Int8View, scale dnnblob.Float32View, rows, cols int, q []int8) {
	if rows <= 0 || cols <= 0 {
		return
	}
	w, sc := weights.Bytes(), scale.Bytes()
	_ = out[rows-1]
	_ = w[rows*cols-1]
	_ = sc[4*rows-1]
	_ = q[cols-1]
	for row := 0; row < rows; row += 8 {
		var y0, y1, y2, y3, y4, y5, y6, y7 float32
		wRow := w[row*cols : (row+8)*cols]
		wOff := 0
		for col := 0; col < cols; col += 4 {
			x0 := int32(q[col])
			x1 := int32(q[col+1])
			x2 := int32(q[col+2])
			x3 := int32(q[col+3])
			wb := wRow[wOff : wOff+32 : wOff+32]
			y0 += float32(int32(int8(wb[0]))*x0 + int32(int8(wb[1]))*x1 + int32(int8(wb[2]))*x2 + int32(int8(wb[3]))*x3)
			y1 += float32(int32(int8(wb[4]))*x0 + int32(int8(wb[5]))*x1 + int32(int8(wb[6]))*x2 + int32(int8(wb[7]))*x3)
			y2 += float32(int32(int8(wb[8]))*x0 + int32(int8(wb[9]))*x1 + int32(int8(wb[10]))*x2 + int32(int8(wb[11]))*x3)
			y3 += float32(int32(int8(wb[12]))*x0 + int32(int8(wb[13]))*x1 + int32(int8(wb[14]))*x2 + int32(int8(wb[15]))*x3)
			y4 += float32(int32(int8(wb[16]))*x0 + int32(int8(wb[17]))*x1 + int32(int8(wb[18]))*x2 + int32(int8(wb[19]))*x3)
			y5 += float32(int32(int8(wb[20]))*x0 + int32(int8(wb[21]))*x1 + int32(int8(wb[22]))*x2 + int32(int8(wb[23]))*x3)
			y6 += float32(int32(int8(wb[24]))*x0 + int32(int8(wb[25]))*x1 + int32(int8(wb[26]))*x2 + int32(int8(wb[27]))*x3)
			y7 += float32(int32(int8(wb[28]))*x0 + int32(int8(wb[29]))*x1 + int32(int8(wb[30]))*x2 + int32(int8(wb[31]))*x3)
			wOff += 32
		}
		sb := sc[4*row : 4*(row+8) : 4*(row+8)]
		ob := out[row : row+8 : row+8]
		ob[0] = y0 * math.Float32frombits(binary.LittleEndian.Uint32(sb[0:4]))
		ob[1] = y1 * math.Float32frombits(binary.LittleEndian.Uint32(sb[4:8]))
		ob[2] = y2 * math.Float32frombits(binary.LittleEndian.Uint32(sb[8:12]))
		ob[3] = y3 * math.Float32frombits(binary.LittleEndian.Uint32(sb[12:16]))
		ob[4] = y4 * math.Float32frombits(binary.LittleEndian.Uint32(sb[16:20]))
		ob[5] = y5 * math.Float32frombits(binary.LittleEndian.Uint32(sb[20:24]))
		ob[6] = y6 * math.Float32frombits(binary.LittleEndian.Uint32(sb[24:28]))
		ob[7] = y7 * math.Float32frombits(binary.LittleEndian.Uint32(sb[28:32]))
	}
}

// SparseCGEMV8x4FloatAccumScalar computes a sparse 8x4-blocked int8
// matrix-vector product with register accumulators and hoisted bounds checks.
func SparseCGEMV8x4FloatAccumScalar(out []float32, weights dnnblob.Int8View, idx dnnblob.Int32View, scale dnnblob.Float32View, rows, cols int, q []int8) {
	if rows <= 0 || cols <= 0 {
		return
	}
	w, sc, idxRaw := weights.Bytes(), scale.Bytes(), idx.Bytes()
	_ = out[rows-1]
	_ = sc[4*rows-1]
	_ = q[cols-1]
	wOff := 0
	idxOff := 0
	for row := 0; row < rows; row += 8 {
		var y0, y1, y2, y3, y4, y5, y6, y7 float32
		colBlocks := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
		idxOff += 4
		for range colBlocks {
			pos := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
			idxOff += 4
			qb := q[pos : pos+4 : pos+4]
			x0 := int32(qb[0])
			x1 := int32(qb[1])
			x2 := int32(qb[2])
			x3 := int32(qb[3])
			wb := w[wOff : wOff+32 : wOff+32]
			y0 += float32(int32(int8(wb[0]))*x0 + int32(int8(wb[1]))*x1 + int32(int8(wb[2]))*x2 + int32(int8(wb[3]))*x3)
			y1 += float32(int32(int8(wb[4]))*x0 + int32(int8(wb[5]))*x1 + int32(int8(wb[6]))*x2 + int32(int8(wb[7]))*x3)
			y2 += float32(int32(int8(wb[8]))*x0 + int32(int8(wb[9]))*x1 + int32(int8(wb[10]))*x2 + int32(int8(wb[11]))*x3)
			y3 += float32(int32(int8(wb[12]))*x0 + int32(int8(wb[13]))*x1 + int32(int8(wb[14]))*x2 + int32(int8(wb[15]))*x3)
			y4 += float32(int32(int8(wb[16]))*x0 + int32(int8(wb[17]))*x1 + int32(int8(wb[18]))*x2 + int32(int8(wb[19]))*x3)
			y5 += float32(int32(int8(wb[20]))*x0 + int32(int8(wb[21]))*x1 + int32(int8(wb[22]))*x2 + int32(int8(wb[23]))*x3)
			y6 += float32(int32(int8(wb[24]))*x0 + int32(int8(wb[25]))*x1 + int32(int8(wb[26]))*x2 + int32(int8(wb[27]))*x3)
			y7 += float32(int32(int8(wb[28]))*x0 + int32(int8(wb[29]))*x1 + int32(int8(wb[30]))*x2 + int32(int8(wb[31]))*x3)
			wOff += 32
		}
		sb := sc[4*row : 4*(row+8) : 4*(row+8)]
		ob := out[row : row+8 : row+8]
		ob[0] = y0 * math.Float32frombits(binary.LittleEndian.Uint32(sb[0:4]))
		ob[1] = y1 * math.Float32frombits(binary.LittleEndian.Uint32(sb[4:8]))
		ob[2] = y2 * math.Float32frombits(binary.LittleEndian.Uint32(sb[8:12]))
		ob[3] = y3 * math.Float32frombits(binary.LittleEndian.Uint32(sb[12:16]))
		ob[4] = y4 * math.Float32frombits(binary.LittleEndian.Uint32(sb[16:20]))
		ob[5] = y5 * math.Float32frombits(binary.LittleEndian.Uint32(sb[20:24]))
		ob[6] = y6 * math.Float32frombits(binary.LittleEndian.Uint32(sb[24:28]))
		ob[7] = y7 * math.Float32frombits(binary.LittleEndian.Uint32(sb[28:32]))
	}
}

// SparseSGEMV8x4Scalar computes an 8x4 block-sparse float32 matrix-vector
// product with ascending-tap FMAs and hoisted bounds checks.
func SparseSGEMV8x4Scalar(out []float32, weights dnnblob.Float32View, idx dnnblob.Int32View, rows int, x []float32) {
	if rows <= 0 {
		return
	}
	raw, idxRaw := weights.Bytes(), idx.Bytes()
	_ = out[rows-1]
	wOff := 0
	idxOff := 0
	for row := 0; row < rows; row += 8 {
		var y0, y1, y2, y3, y4, y5, y6, y7 float32
		colBlocks := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
		idxOff += 4
		for range colBlocks {
			pos := int(int32(binary.LittleEndian.Uint32(idxRaw[idxOff : idxOff+4])))
			idxOff += 4
			xv := x[pos : pos+4 : pos+4]
			wb := raw[4*wOff : 4*(wOff+32) : 4*(wOff+32)]
			for tap := range 4 {
				vt := xv[tap]
				tb := wb[32*tap : 32*(tap+1) : 32*(tap+1)]
				y0 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[0:4])), vt, y0)
				y1 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[4:8])), vt, y1)
				y2 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[8:12])), vt, y2)
				y3 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[12:16])), vt, y3)
				y4 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[16:20])), vt, y4)
				y5 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[20:24])), vt, y5)
				y6 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[24:28])), vt, y6)
				y7 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(tb[28:32])), vt, y7)
			}
			wOff += 32
		}
		ob := out[row : row+8 : row+8]
		ob[0], ob[1], ob[2], ob[3] = y0, y1, y2, y3
		ob[4], ob[5], ob[6], ob[7] = y4, y5, y6, y7
	}
}

// SGEMVFusedScalar computes a column-major float32 matrix-vector product tiled
// four rows at a time over ascending columns, reusing each input sample and
// keeping bounds checks out of the inner loop.
func SGEMVFusedScalar(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32) {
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
	step := 4 * colStride

	row := 0
	for ; row+4 <= rows; row += 4 {
		var s0, s1, s2, s3 float32
		off := 4 * row
		for col := range cols {
			xj := x[col]
			wb := raw[off : off+16 : off+16]
			s0 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(wb[0:4])), xj, s0)
			s1 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(wb[4:8])), xj, s1)
			s2 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(wb[8:12])), xj, s2)
			s3 = fma32(math.Float32frombits(binary.LittleEndian.Uint32(wb[12:16])), xj, s3)
			off += step
		}
		ob := out[row : row+4 : row+4]
		ob[0], ob[1], ob[2], ob[3] = s0, s1, s2, s3
	}
	for ; row < rows; row++ {
		var sum float32
		off := 4 * row
		for col := range cols {
			sum = fma32(math.Float32frombits(binary.LittleEndian.Uint32(raw[off:off+4])), x[col], sum)
			off += step
		}
		out[row] = sum
	}
}

// SGEMVSplitScalar computes a column-major float32 matrix-vector product tiled
// four rows at a time with separate multiply and add rounding per column.
func SGEMVSplitScalar(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32) {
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
	step := 4 * colStride

	row := 0
	for ; row+4 <= rows; row += 4 {
		var s0, s1, s2, s3 float32
		off := 4 * row
		for col := range cols {
			xj := x[col]
			wb := raw[off : off+16 : off+16]
			s0 = float32(s0 + float32(math.Float32frombits(binary.LittleEndian.Uint32(wb[0:4]))*xj))
			s1 = float32(s1 + float32(math.Float32frombits(binary.LittleEndian.Uint32(wb[4:8]))*xj))
			s2 = float32(s2 + float32(math.Float32frombits(binary.LittleEndian.Uint32(wb[8:12]))*xj))
			s3 = float32(s3 + float32(math.Float32frombits(binary.LittleEndian.Uint32(wb[12:16]))*xj))
			off += step
		}
		ob := out[row : row+4 : row+4]
		ob[0], ob[1], ob[2], ob[3] = s0, s1, s2, s3
	}
	for ; row < rows; row++ {
		var sum float32
		off := 4 * row
		for col := range cols {
			w := math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
			sum = float32(sum + float32(w*x[col]))
			off += step
		}
		out[row] = sum
	}
}

// AddBias adds n little-endian float32 bias values from bias into out.
func AddBias(out []float32, bias dnnblob.Float32View, n int) {
	if n <= 0 {
		return
	}
	raw := bias.Bytes()
	_ = out[n-1]
	_ = raw[4*n-1]
	for i := range n {
		off := 4 * i
		out[i] += math.Float32frombits(binary.LittleEndian.Uint32(raw[off : off+4]))
	}
}
