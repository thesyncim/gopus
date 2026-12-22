//go:build !gopus_qext

package streamdec

import (
	"testing"
	"unsafe"
)

func TestDefaultBuildHD96kFieldsAreZeroSize(t *testing.T) {
	if got := unsafe.Sizeof(decoderHD96kFields{}); got != 0 {
		t.Fatalf("decoderHD96kFields size = %d, want 0", got)
	}
}

func TestDefaultBuildQEXTPayloadsAreZeroSize(t *testing.T) {
	if got := unsafe.Sizeof(decoderQEXTPayloads{}); got != 0 {
		t.Fatalf("decoderQEXTPayloads size=%d want 0", got)
	}
}
