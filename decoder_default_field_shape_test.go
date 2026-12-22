//go:build !gopus_dred && !gopus_osce

package gopus

import "testing"

// assertDecoderDREDRuntimeLoadedForTest is the default-build twin of the
// gopus_dred helper: with DRED compiled out there is no neural runtime to
// assert, so it is a no-op that lets shared tests stay tag-agnostic.
func assertDecoderDREDRuntimeLoadedForTest(t testing.TB, _ *Decoder, _ string) {
	t.Helper()
}
