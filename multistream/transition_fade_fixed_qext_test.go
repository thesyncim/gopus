//go:build gopus_fixed_point && gopus_qext

package multistream

import "github.com/thesyncim/gopus/internal/fixedpoint"

var fixedSmoothFade = fixedpoint.SmoothFadeResQEXT
