package rdovae

import (
	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/dnnmath"
)

const (
	activationLinear = iota
	activationSigmoid
	activationTanh
)

const maxInputs = 2048

// useX86DNNVectorKernels selects libopus's AVX2/FMA compute_linear, whose
// dnn/vec_avx.h kernels quantize integer-matrix inputs to unsigned bytes and
// pair them with the USE_SU_BIAS biases.
var useX86DNNVectorKernels = dnnmath.X86VectorKernels

type decoderState struct {
	initialized bool
	gru         [5][GRUStateSize]float32
	conv        [5][ConvStateSize]float32
}

type runtimeScratch struct {
	hidden    [HiddenInitOutSize]float32
	stateInit [GRUInitOutSize]float32
	buffer    [ProcessBufferSize]float32
	convTmp   [MaxConvInputs]float32
	convInput [MaxConvInputs]float32
	zrh       [3 * MaxRNNNeurons]float32
	recur     [3 * MaxRNNNeurons]float32
	act       [MaxRNNNeurons]float32
	quant     [maxInputs]int8
	quantSU   [maxInputs]uint8
}

// Processor owns reusable DRED decoder runtime state and scratch so callers
// can keep DecodeAll on an explicit zero-allocation path across packets.
type Processor struct {
	state   decoderState
	scratch runtimeScratch
}

func (p *Processor) reset() {
	if p == nil {
		return
	}
	p.state = decoderState{}
}

// DecodeAll mirrors libopus DRED_rdovae_decode_all() and writes the retained
// feature frames into dst. It returns the number of floats written.
func (m *Decoder) DecodeAll(dst, state, latents []float32, nbLatents int) int {
	return m.DecodeAllWithProcessor(nil, dst, state, latents, nbLatents)
}

// DecodeAllWithProcessor mirrors libopus DRED_rdovae_decode_all() and reuses
// the caller-owned processor state/scratch when provided.
func (m *Decoder) DecodeAllWithProcessor(processor *Processor, dst, state, latents []float32, nbLatents int) int {
	if m == nil || nbLatents <= 0 {
		return 0
	}

	var local Processor
	if processor == nil {
		processor = &local
	}
	processor.reset()
	m.initStates(&processor.state, state, &processor.scratch)

	written := 0
	for i := range nbLatents {
		out := dst[written : written+OutputOutSize]
		in := latents[i*latentStride : (i+1)*latentStride]
		m.decodeQFrame(&processor.state, &processor.scratch, out, in)
		written += OutputOutSize
	}
	return written
}

func (m *Decoder) initStates(dec *decoderState, initialState []float32, scratch *runtimeScratch) {
	computeGenericDense(&m.HiddenInit, scratch.hidden[:], initialState[:StateDim], activationTanh, scratch)
	computeGenericDense(&m.GRUInit, scratch.stateInit[:], scratch.hidden[:], activationTanh, scratch)

	offset := 0
	for i := range dec.gru {
		copy(dec.gru[i][:], scratch.stateInit[offset:offset+GRUStateSize])
		offset += GRUStateSize
	}
	dec.initialized = false
}

func (m *Decoder) decodeQFrame(dec *decoderState, scratch *runtimeScratch, qframe, input []float32) {
	buffer := scratch.buffer[:]
	convTmp := scratch.convTmp[:]
	outputIndex := 0

	computeGenericDense(&m.Dense1, buffer[outputIndex:outputIndex+Dense1OutSize], input[:LatentDim+1], activationTanh, scratch)
	outputIndex += Dense1OutSize

	computeGenericGRU(&m.GRUInput[0], &m.GRURecur[0], dec.gru[0][:], buffer[:outputIndex], scratch)
	computeGLU(&m.GLU[0], buffer[outputIndex:outputIndex+GRUOutSize], dec.gru[0][:], scratch)
	outputIndex += GRUOutSize
	conv1CondInit(dec.conv[0][:], &dec.initialized)
	computeGenericDense(&m.ConvDense[0], convTmp[:ConvDenseOutSize], buffer[:outputIndex], activationTanh, scratch)
	computeGenericConv1D(&m.Conv[0], buffer[outputIndex:outputIndex+ConvOutSize], dec.conv[0][:], convTmp[:ConvDenseOutSize], ConvOutSize, activationTanh, scratch)
	outputIndex += ConvOutSize

	computeGenericGRU(&m.GRUInput[1], &m.GRURecur[1], dec.gru[1][:], buffer[:outputIndex], scratch)
	computeGLU(&m.GLU[1], buffer[outputIndex:outputIndex+GRUOutSize], dec.gru[1][:], scratch)
	outputIndex += GRUOutSize
	computeGenericDense(&m.ConvDense[1], convTmp[:ConvDenseOutSize], buffer[:outputIndex], activationTanh, scratch)
	computeGenericConv1D(&m.Conv[1], buffer[outputIndex:outputIndex+ConvOutSize], dec.conv[1][:], convTmp[:ConvDenseOutSize], ConvOutSize, activationTanh, scratch)
	outputIndex += ConvOutSize

	computeGenericGRU(&m.GRUInput[2], &m.GRURecur[2], dec.gru[2][:], buffer[:outputIndex], scratch)
	computeGLU(&m.GLU[2], buffer[outputIndex:outputIndex+GRUOutSize], dec.gru[2][:], scratch)
	outputIndex += GRUOutSize
	computeGenericDense(&m.ConvDense[2], convTmp[:ConvDenseOutSize], buffer[:outputIndex], activationTanh, scratch)
	computeGenericConv1D(&m.Conv[2], buffer[outputIndex:outputIndex+ConvOutSize], dec.conv[2][:], convTmp[:ConvDenseOutSize], ConvOutSize, activationTanh, scratch)
	outputIndex += ConvOutSize

	computeGenericGRU(&m.GRUInput[3], &m.GRURecur[3], dec.gru[3][:], buffer[:outputIndex], scratch)
	computeGLU(&m.GLU[3], buffer[outputIndex:outputIndex+GRUOutSize], dec.gru[3][:], scratch)
	outputIndex += GRUOutSize
	computeGenericDense(&m.ConvDense[3], convTmp[:ConvDenseOutSize], buffer[:outputIndex], activationTanh, scratch)
	computeGenericConv1D(&m.Conv[3], buffer[outputIndex:outputIndex+ConvOutSize], dec.conv[3][:], convTmp[:ConvDenseOutSize], ConvOutSize, activationTanh, scratch)
	outputIndex += ConvOutSize

	computeGenericGRU(&m.GRUInput[4], &m.GRURecur[4], dec.gru[4][:], buffer[:outputIndex], scratch)
	computeGLU(&m.GLU[4], buffer[outputIndex:outputIndex+GRUOutSize], dec.gru[4][:], scratch)
	outputIndex += GRUOutSize
	computeGenericDense(&m.ConvDense[4], convTmp[:ConvDenseOutSize], buffer[:outputIndex], activationTanh, scratch)
	computeGenericConv1D(&m.Conv[4], buffer[outputIndex:outputIndex+ConvOutSize], dec.conv[4][:], convTmp[:ConvDenseOutSize], ConvOutSize, activationTanh, scratch)
	outputIndex += ConvOutSize

	computeGenericDense(&m.Output, qframe[:OutputOutSize], buffer[:outputIndex], activationLinear, scratch)
}

func conv1CondInit(mem []float32, initialized *bool) {
	if *initialized {
		return
	}
	clear(mem)
	*initialized = true
}

func computeGenericDense(layer *LinearLayer, output, input []float32, activation int, scratch *runtimeScratch) {
	computeLinear(layer, output, input, scratch)
	computeActivation(output, output, layer.NbOutputs, activation)
}

func computeGenericGRU(inputWeights, recurrentWeights *LinearLayer, state, in []float32, scratch *runtimeScratch) {
	n := recurrentWeights.NbInputs
	zrh := scratch.zrh[:3*n]
	recur := scratch.recur[:3*n]
	z := zrh[:n]
	r := zrh[n : 2*n]
	h := zrh[2*n : 3*n]

	computeLinear(inputWeights, zrh[:3*n], in[:inputWeights.NbInputs], scratch)
	computeLinear(recurrentWeights, recur[:3*n], state[:n], scratch)
	for i := 0; i < 2*n; i++ {
		zrh[i] += recur[i]
	}
	computeActivation(zrh[:2*n], zrh[:2*n], 2*n, activationSigmoid)
	for i := range n {
		h[i] += recur[2*n+i] * r[i]
	}
	computeActivation(h, h, n, activationTanh)
	for i := range n {
		h[i] = z[i]*state[i] + (1-z[i])*h[i]
		state[i] = h[i]
	}
}

func computeGLU(layer *LinearLayer, output, input []float32, scratch *runtimeScratch) {
	n := layer.NbOutputs
	act := scratch.act[:n]
	computeLinear(layer, act[:n], input[:layer.NbInputs], scratch)
	computeActivation(act[:n], act[:n], n, activationSigmoid)
	for i := range n {
		output[i] = input[i] * act[i]
	}
}

func computeGenericConv1D(layer *LinearLayer, output, mem, input []float32, inputSize, activation int, scratch *runtimeScratch) {
	tmp := scratch.convInput[:layer.NbInputs]
	if layer.NbInputs != inputSize {
		copy(tmp[:layer.NbInputs-inputSize], mem[:layer.NbInputs-inputSize])
	}
	copy(tmp[layer.NbInputs-inputSize:layer.NbInputs], input[:inputSize])
	computeLinear(layer, output[:layer.NbOutputs], tmp[:layer.NbInputs], scratch)
	computeActivation(output, output, layer.NbOutputs, activation)
	if layer.NbInputs != inputSize {
		copy(mem[:layer.NbInputs-inputSize], tmp[inputSize:layer.NbInputs])
	}
}

func computeGenericConv1DDilation(layer *LinearLayer, output, mem, input []float32, inputSize, dilation, activation int, scratch *runtimeScratch) {
	tmp := scratch.convInput[:layer.NbInputs]
	kernelSize := layer.NbInputs / inputSize
	if dilation == 1 {
		if layer.NbInputs != inputSize {
			copy(tmp[:layer.NbInputs-inputSize], mem[:layer.NbInputs-inputSize])
		}
	} else {
		for i := 0; i < kernelSize-1; i++ {
			src := i * inputSize * dilation
			copy(tmp[i*inputSize:(i+1)*inputSize], mem[src:src+inputSize])
		}
	}
	copy(tmp[layer.NbInputs-inputSize:layer.NbInputs], input[:inputSize])
	computeLinear(layer, output[:layer.NbOutputs], tmp[:layer.NbInputs], scratch)
	computeActivation(output, output, layer.NbOutputs, activation)
	if dilation == 1 {
		if layer.NbInputs != inputSize {
			copy(mem[:layer.NbInputs-inputSize], tmp[inputSize:layer.NbInputs])
		}
		return
	}
	shift := inputSize*dilation*(kernelSize-1) - inputSize
	copy(mem[:shift], mem[inputSize:inputSize+shift])
	copy(mem[shift:shift+inputSize], input[:inputSize])
}

func computeLinear(layer *LinearLayer, out, in []float32, scratch *runtimeScratch) {
	bias := layer.Bias
	n := layer.NbOutputs
	m := layer.NbInputs

	if !layer.FloatWeights.Empty() {
		if !layer.WeightsIdx.Empty() {
			sparseSGEMV(out[:n], layer.FloatWeights, layer.WeightsIdx, in[:m])
		} else {
			sgemv(out[:n], layer.FloatWeights, n, m, n, in[:m])
		}
	} else if !layer.Weights.Empty() {
		// dnn/nnet_arch.h selects subias for integer matrices on x86's
		// USE_SU_BIAS path. Float matrices retain the ordinary bias.
		if useX86DNNVectorKernels {
			bias = layer.Subias
		}
		if !layer.WeightsIdx.Empty() {
			sparseCGEMV8x4(out[:n], layer.Weights, layer.WeightsIdx, layer.Scale, n, m, in[:m], scratch)
		} else {
			cgemv8x4(out[:n], layer.Weights, layer.Scale, n, m, in[:m], scratch)
		}
	} else {
		clear(out[:n])
	}

	if !bias.Empty() {
		dnnmath.AddBias(out, bias, n)
	}
}

func sgemv(out []float32, weights FloatTensor, rows, cols, colStride int, x []float32) {
	if useX86DNNVectorKernels {
		dnnmath.SGEMVX86(out, weights, rows, cols, colStride, x)
		return
	}
	if dnnmath.ARM64VectorKernels {
		dnnmath.SGEMVFusedNEON(out, weights, rows, cols, colStride, x)
		return
	}
	dnnmath.SGEMVFusedScalar(out, weights, rows, cols, colStride, x)
}

func sparseSGEMV(out []float32, weights FloatTensor, idx IntTensor, x []float32) {
	rows := len(out)
	if useX86DNNVectorKernels {
		dnnmath.SparseSGEMV8x4X86(out, weights, idx, rows, x)
		return
	}
	if dnnmath.ARM64VectorKernels {
		dnnmath.SparseSGEMV8x4NEON(out, weights, idx, rows, x)
		return
	}
	dnnmath.SparseSGEMV8x4Scalar(out, weights, idx, rows, x)
}

func cgemv8x4(out []float32, weights Int8Tensor, scale FloatTensor, rows, cols int, x []float32, scratch *runtimeScratch) {
	if useX86DNNVectorKernels {
		dnnmath.CGEMV8x4X86(out, weights, scale, rows, cols, x, scratch.quantSU[:cols])
		return
	}
	if dnnmath.ARM64VectorKernels {
		dnnmath.CGEMV8x4NEON(out, weights, scale, rows, cols, x, scratch.quantSU[:cols])
		return
	}
	q := scratch.quant[:cols]
	for i := range cols {
		q[i] = quantizeInput(x[i])
	}
	dnnmath.CGEMV8x4FloatAccumScalar(out, weights, scale, rows, cols, q)
}

func sparseCGEMV8x4(out []float32, weights Int8Tensor, idx IntTensor, scale FloatTensor, rows, cols int, x []float32, scratch *runtimeScratch) {
	if useX86DNNVectorKernels {
		dnnmath.SparseCGEMV8x4X86(out, weights, idx, scale, rows, cols, x, scratch.quantSU[:cols])
		return
	}
	if dnnmath.ARM64VectorKernels {
		dnnmath.SparseCGEMV8x4NEON(out, weights, idx, scale, rows, cols, x, scratch.quantSU[:cols])
		return
	}
	q := scratch.quant[:cols]
	for i := range x {
		q[i] = quantizeInput(x[i])
	}
	dnnmath.SparseCGEMV8x4FloatAccumScalar(out, weights, idx, scale, rows, cols, q)
}

func computeActivation(output, input []float32, n, activation int) {
	switch activation {
	case activationSigmoid:
		dnnmath.SigmoidVectorApprox(output, input, n)
	case activationTanh:
		dnnmath.TanhVectorApprox(output, input, n)
	default:
		if len(output) == 0 || len(input) == 0 || &output[0] == &input[0] {
			return
		}
		copy(output[:n], input[:n])
	}
}

func quantizeInput(x float32) int8 {
	return dnnmath.Cgemv8x4QuantizeInputScalar(x)
}

// FloatTensor, IntTensor and Int8Tensor are convenience aliases for the
// dnnblob views over the float32, int32 and int8 weight records the RDOVAE
// runtime reads.
type (
	FloatTensor = dnnblob.Float32View
	IntTensor   = dnnblob.Int32View
	Int8Tensor  = dnnblob.Int8View
)
