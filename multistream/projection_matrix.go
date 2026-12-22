package multistream

// The demix functions mirror mapping_matrix_multiply_channel_out_* in
// src/mapping_matrix.c: one input channel times its Q15 matrix column is added
// to every output channel.

func demixFloat32(out, in []float32, inStride int, column []int16) {
	for s := 0; len(out) >= len(column) && s < len(in); s += inStride {
		input := in[s]
		row := out[:len(column)]
		for i, coeff := range column {
			// The conversion keeps the product from fusing into the sum, which C
			// computes in a separate statement.
			row[i] += float32(float32(coeff) * (1.0 / 32768.0) * input)
		}
		out = out[len(column):]
	}
}

func demixInt16(out, in []int16, inStride int, column []int16) {
	for s := 0; len(out) >= len(column) && s < len(in); s += inStride {
		input := int32(in[s])
		row := out[:len(column)]
		for i, coeff := range column {
			row[i] = int16(int32(row[i]) + (int32(coeff)*input+16384)>>15)
		}
		out = out[len(column):]
	}
}

func demixInt24(out, in []int32, inStride int, column []int16) {
	for s := 0; len(out) >= len(column) && s < len(in); s += inStride {
		input := int64(in[s])
		row := out[:len(column)]
		for i, coeff := range column {
			row[i] = int32(int64(row[i]) + (int64(coeff)*input+16384)>>15)
		}
		out = out[len(column):]
	}
}
