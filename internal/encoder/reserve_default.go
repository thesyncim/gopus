//go:build !gopus_fixed_point

package encoder

func (e *Encoder) reserveFixedInput(_ int) {}

func (e *Encoder) reserveFixedCELT(_, _ int) {}
