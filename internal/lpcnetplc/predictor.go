package lpcnetplc

import (
	"runtime"

	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/dnnmath"
	"github.com/thesyncim/gopus/internal/opusmath"
)

// Match the DNN kernels of the instruction-paired libopus DRED build. The
// arm64 SIMD lane uses the NEON kernel arithmetic (nearest-even quantization
// and integer blocks); the arm64 scalar build quantizes with floor-half and
// accumulates float blocks. The amd64 Go SIMD lane uses the AVX2/FMA
// compute_linear and compute_conv2d that dnn/x86/x86_dnn_map.c selects; the
// other amd64 lanes use the generic C kernels.
const useArm64DNNVectorKernels = runtime.GOARCH == "arm64" && useNEONAnalysisKernels

var useX86DNNVectorKernels = dnnmath.X86VectorKernels

type predictorState struct {
	gru1 [GRU1Size]float32
	gru2 [GRU2Size]float32
}

type predictorScratch struct {
	tmp     [DenseInSize]float32
	zrh     [3 * GRU1Size]float32
	recur   [3 * GRU1Size]float32
	quant   [maxModelIn]int8
	quantSU [maxModelIn]uint8
}

// Predictor owns reusable PLC model state and scratch so callers can keep the
// post-DRED feature predictor on an explicit zero-allocation path.
type Predictor struct {
	model   *Model
	state   predictorState
	scratch predictorScratch
}

// BindModelPreservingState replaces the bound model without clearing predictor
// state. Passing nil clears the binding.
func (p *Predictor) BindModelPreservingState(model *Model) {
	if p == nil {
		return
	}
	p.model = model
}

// SetModel binds a libopus-style PLC model blob and resets predictor state.
func (p *Predictor) SetModel(blob *dnnblob.Blob) error {
	model, err := LoadModel(blob)
	if err != nil {
		p.model = nil
		p.Reset()
		return err
	}
	p.model = model
	p.Reset()
	return nil
}

// SetModelPreservingState replaces the bound model without clearing predictor
// state, matching libopus USE_WEIGHTS_FILE reloads.
func (p *Predictor) SetModelPreservingState(blob *dnnblob.Blob) error {
	model, err := LoadModel(blob)
	if err != nil {
		return err
	}
	p.BindModelPreservingState(model)
	return nil
}

// Loaded reports whether a PLC model is currently retained.
func (p *Predictor) Loaded() bool {
	return p != nil && p.model != nil
}

// Reset clears the recurrent predictor state but preserves the loaded model.
func (p *Predictor) Reset() {
	if p == nil {
		return
	}
	p.state = predictorState{}
}

func (p *Predictor) copyState(dst *predictorState) {
	if p == nil || dst == nil {
		return
	}
	*dst = p.state
}

func (p *Predictor) setState(src *predictorState) {
	if p == nil {
		return
	}
	if src == nil {
		p.state = predictorState{}
		return
	}
	p.state = *src
}

// Predict mirrors libopus compute_plc_pred(). It writes one feature vector into
// out and returns the number of floats written.
func (p *Predictor) Predict(out, in []float32) int {
	if p == nil || p.model == nil || len(out) < NumFeatures || len(in) < InputSize {
		return 0
	}
	computeGenericDense(&p.model.DenseIn, p.scratch.tmp[:], in[:InputSize], activationTanh, &p.scratch)
	computeGenericGRU(&p.model.GRU1In, &p.model.GRU1Rec, p.state.gru1[:], p.scratch.tmp[:], &p.scratch)
	computeGenericGRU(&p.model.GRU2In, &p.model.GRU2Rec, p.state.gru2[:], p.state.gru1[:], &p.scratch)
	computeGenericDense(&p.model.DenseOut, out[:NumFeatures], p.state.gru2[:], activationLinear, &p.scratch)
	return NumFeatures
}

// ConsumeFECOrPredict mirrors libopus get_fec_or_pred(). It consumes one queued
// concrete FEC feature vector when available, otherwise predicts one feature
// vector from the current recurrent state.
func (s *State) ConsumeFECOrPredict(p *Predictor, out []float32) bool {
	if s == nil || p == nil || !p.Loaded() || len(out) < NumFeatures {
		return false
	}
	if s.fecReadPos != s.fecFillPos && s.fecSkip == 0 {
		var discard [NumFeatures]float32
		var plcFeatures [InputSize]float32
		copy(out[:NumFeatures], s.fec[s.fecReadPos][:])
		s.fecReadPos++
		copy(plcFeatures[2*NumBands:], out[:NumFeatures])
		plcFeatures[2*NumBands+NumFeatures] = -1
		p.Predict(discard[:], plcFeatures[:])
		return true
	}
	var zeros [InputSize]float32
	p.Predict(out[:NumFeatures], zeros[:])
	if s.fecSkip > 0 {
		s.fecSkip--
	}
	return false
}

func computeGenericDense(layer *LinearLayer, output, input []float32, activation int, scratch *predictorScratch) {
	computeLinear(layer, output, input, scratch)
	computeActivation(output, output, layer.NbOutputs, activation)
}

func computeGenericGRU(inputWeights, recurrentWeights *LinearLayer, state, in []float32, scratch *predictorScratch) {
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
		// libopus compute_generic_gru() (dnn/nnet.c): "h[i] += recur[2*N+i]*r[i]"
		// is one C statement, fused by clang -ffp-contract=on into fma(recur, r, h).
		h[i] = fma32(recur[2*n+i], r[i], h[i])
	}
	computeActivation(h, h, n, activationTanh)
	for i := range n {
		// libopus dnn/nnet.c:compute_generic_gru rounds (1-z)*h before
		// fusing z*state into it. Keep that rounded product explicit so Go
		// does not select z*state as the non-fused product.
		h[i] = fma32(z[i], state[i], noFMA32Mul(1-z[i], h[i]))
		state[i] = h[i]
	}
}

func computeLinear(layer *LinearLayer, out, in []float32, scratch *predictorScratch) {
	computeLinearQuant(layer, out, in, scratch.quant[:], scratch.quantSU[:])
}

// computeLinearQuant mirrors libopus compute_linear() for the dense layers the
// PLC, FARGAN and PitchDNN models use. q and qSU are the caller's input
// quantization scratch for the generic/NEON and AVX2 integer kernels.
func computeLinearQuant(layer *LinearLayer, out, in []float32, q []int8, qSU []uint8) {
	bias := layer.Bias
	n := layer.NbOutputs
	m := layer.NbInputs

	if !layer.FloatWeights.Empty() {
		sgemv(out[:n], layer.FloatWeights, n, m, n, in[:m])
	} else if !layer.Weights.Empty() {
		if useX86DNNVectorKernels {
			// dnn/nnet_arch.h selects subias for integer matrices under
			// dnn/vec_avx.h's USE_SU_BIAS.
			dnnmath.CGEMV8x4X86(out[:n], layer.Weights, layer.Scale, n, m, in[:m], qSU[:m])
			bias = layer.Subias
		} else if dnnmath.ARM64VectorKernels {
			dnnmath.CGEMV8x4NEON(out[:n], layer.Weights, layer.Scale, n, m, in[:m], qSU[:m])
		} else {
			cgemv8x4(out[:n], layer.Weights, layer.Scale, n, m, in[:m], q[:m])
		}
	} else {
		clear(out[:n])
	}
	if !bias.Empty() {
		dnnmath.AddBias(out, bias, n)
	}
}

func sgemv(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32) {
	if useX86DNNVectorKernels {
		dnnmath.SGEMVX86(out, weights, rows, cols, colStride, x)
		return
	}
	if useFusedFloatDense() {
		// The selected NEON sgemv reduces its single-output gain layer with
		// rounded products. The scalar libopus compute_linear_c uses an ascending
		// FMADD chain for that layer, as it does for the other output counts.
		if rows == 1 && useNEONAnalysisKernels {
			sgemvSplit(out, weights, rows, cols, colStride, x)
		} else {
			sgemvFused(out, weights, rows, cols, colStride, x)
		}
		return
	}
	sgemvSplit(out, weights, rows, cols, colStride, x)
}

func sgemvFused(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32) {
	if dnnmath.ARM64VectorKernels {
		dnnmath.SGEMVFusedNEON(out, weights, rows, cols, colStride, x)
		return
	}
	dnnmath.SGEMVFusedScalar(out, weights, rows, cols, colStride, x)
}

func sgemvSplit(out []float32, weights dnnblob.Float32View, rows, cols, colStride int, x []float32) {
	dnnmath.SGEMVSplitScalar(out, weights, rows, cols, colStride, x)
}

func cgemv8x4(out []float32, weights dnnblob.Int8View, scale dnnblob.Float32View, rows, cols int, x []float32, q []int8) {
	if dnnmath.ARM64VectorKernels {
		var qBuf [maxModelIn]byte
		if cols <= len(qBuf) {
			dnnmath.CGEMV8x4NEON(out, weights, scale, rows, cols, x, qBuf[:cols])
			return
		}
		dnnmath.CGEMV8x4NEON(out, weights, scale, rows, cols, x, make([]byte, cols))
		return
	}
	for i := range cols {
		q[i] = int8(quantizeInput(x[i]))
	}
	dnnmath.CGEMV8x4FloatAccumScalar(out, weights, scale, rows, cols, q)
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

func quantizeInput(x float32) int16 {
	return quantizeInputWithOptions(x, useNearestEvenQuant())
}

func quantizeInputWithOptions(x float32, nearestEven bool) int16 {
	if nearestEven {
		// Match libopus NEON: multiply in float32, then round to nearest-even.
		scaled := float32(127 * x)
		q := int16(opusmath.RoundToEvenF32ToInt32(scaled))
		return int16(int8(q))
	}
	scaled := float32(127 * x)
	return int16(int8(opusmath.FloorHalfPlusF32ToInt32(scaled)))
}

func useNearestEvenQuant() bool {
	return useArm64DNNVectorKernels
}

func useFusedFloatDense() bool {
	// The ARM scalar compute_linear_c and selected NEON float dense kernels
	// both use an ascending FMA chain, independent of int8 quantization.
	return runtime.GOARCH == "arm64"
}
