//go:build arm64 && goexperiment.simd && !nosimd && !purego

package dnnmath

import (
	"math"
	"simd/archsimd"
)

// The kernels below mirror dnn/vec_neon.h's sigmoid4_approx, tanh4_approx, and
// exp4_approx using 128-bit NEON Float32x4 vectors, keeping the scalar tail
// functions for trailing elements when n is not a multiple of four.

func reciprocalEstimate4NEON(den archsimd.Float32x4) archsimd.Float32x4 {
	var bits [4]uint32
	den.ToBits().StoreArray(&bits)
	for k := range bits {
		b := bits[k]
		exp := (b >> 23) & 0xFF
		if exp >= 1 && exp <= 252 {
			bits[k] = (b & 0x8000_0000) | ((253 - exp) << 23) | recipEstimateFracTable[(b>>15)&0xFF]
		} else {
			bits[k] = math.Float32bits(reciprocalEstimate32(math.Float32frombits(b)))
		}
	}
	return archsimd.LoadUint32x4Array(&bits).BitsToFloat32()
}

func sigmoidVectorNEON(out, in []float32, n int) {
	if n <= 0 {
		return
	}
	_ = out[n-1]
	_ = in[n-1]
	n0v := archsimd.BroadcastFloat32x4(238.13200378)
	n1v := archsimd.BroadcastFloat32x4(6.02452230)
	n2v := archsimd.BroadcastFloat32x4(0.00950985)
	d0v := archsimd.BroadcastFloat32x4(952.72399902)
	d1v := archsimd.BroadcastFloat32x4(103.34200287)
	d2v := archsimd.BroadcastFloat32x4(0.74287558)
	half := archsimd.BroadcastFloat32x4(0.5)
	zero := archsimd.BroadcastFloat32x4(0)
	one := archsimd.BroadcastFloat32x4(1)

	i := 0
	for ; i < n-3; i += 4 {
		vx := archsimd.LoadFloat32x4Array((*[4]float32)(in[i : i+4]))
		x2 := vx.Mul(vx)
		num := n2v.MulAdd(x2, n1v).MulAdd(x2, n0v)
		den := d2v.MulAdd(x2, d1v).MulAdd(x2, d0v)
		numx := num.Mul(vx)
		rcp := reciprocalEstimate4NEON(den)
		y := numx.MulAdd(rcp, half).Min(one).Max(zero)
		y.StoreArray((*[4]float32)(out[i : i+4]))
	}
	for ; i < n; i++ {
		out[i] = sigmoidTailNEON(in[i])
	}
}

func tanhVectorNEON(out, in []float32, n int) {
	if n <= 0 {
		return
	}
	_ = out[n-1]
	_ = in[n-1]
	n0v := archsimd.BroadcastFloat32x4(952.52801514)
	n1v := archsimd.BroadcastFloat32x4(96.39235687)
	n2v := archsimd.BroadcastFloat32x4(0.60863042)
	d0v := archsimd.BroadcastFloat32x4(952.72399902)
	d1v := archsimd.BroadcastFloat32x4(413.36801147)
	d2v := archsimd.BroadcastFloat32x4(11.88600922)
	negOne := archsimd.BroadcastFloat32x4(-1)
	one := archsimd.BroadcastFloat32x4(1)

	i := 0
	for ; i < n-3; i += 4 {
		vx := archsimd.LoadFloat32x4Array((*[4]float32)(in[i : i+4]))
		x2 := vx.Mul(vx)
		num := n2v.MulAdd(x2, n1v).MulAdd(x2, n0v)
		den := d2v.MulAdd(x2, d1v).MulAdd(x2, d0v)
		numx := num.Mul(vx)
		rcp := reciprocalEstimate4NEON(den)
		y := numx.Mul(rcp).Min(one).Max(negOne)
		y.StoreArray((*[4]float32)(out[i : i+4]))
	}
	for ; i < n; i++ {
		out[i] = tanhTailNEON(in[i])
	}
}

func expVectorNEON(out, in []float32, n int) {
	if n <= 0 {
		return
	}
	_ = out[n-1]
	_ = in[n-1]
	c88 := archsimd.BroadcastFloat32x4(88)
	cNeg88 := archsimd.BroadcastFloat32x4(-88)
	cLog2E := archsimd.BroadcastFloat32x4(1.44269504)
	c127 := archsimd.BroadcastFloat32x4(127)
	k0 := archsimd.BroadcastFloat32x4(0.99992522)
	k1 := archsimd.BroadcastFloat32x4(0.69583354)
	k2 := archsimd.BroadcastFloat32x4(0.22606716)
	k3 := archsimd.BroadcastFloat32x4(0.078024523)

	i := 0
	for ; i < n-3; i += 4 {
		x := archsimd.LoadFloat32x4Array((*[4]float32)(in[i : i+4]))
		x = x.Min(c88).Max(cNeg88)
		x = x.MulAdd(cLog2E, c127)
		iv := x.ConvertToInt32()
		frac := x.Sub(iv.ConvertToFloat32())
		y := k3.MulAdd(frac, k2).MulAdd(frac, k1).MulAdd(frac, k0)
		exp := iv.ShiftAllLeft(23).ToBits().BitsToFloat32()
		y.Mul(exp).StoreArray((*[4]float32)(out[i : i+4]))
	}
	for ; i < n; i++ {
		out[i] = expApproxNEON(in[i])
	}
}
