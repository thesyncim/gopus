//go:build !gopus_dred && !gopus_osce

package streamdec

import (
	"testing"
	"unsafe"
)

// The DRED and OSCE embeds carry no storage when neither gopus_dred nor
// gopus_osce is set.

func TestDefaultBuildDecoderDREDFieldsAreZeroSize(t *testing.T) {
	if got := unsafe.Sizeof(decoderDREDFields{}); got != 0 {
		t.Fatalf("decoderDREDFields size=%d want 0", got)
	}
}

func TestDefaultBuildDecoderOSCEFieldsAreZeroSize(t *testing.T) {
	if got := unsafe.Sizeof(decoderOSCEFields{}); got != 0 {
		t.Fatalf("decoderOSCEFields size = %d, want 0", got)
	}
	if got := unsafe.Sizeof(decoderOSCEBWEState{}); got != 0 {
		t.Fatalf("decoderOSCEBWEState size = %d, want 0", got)
	}
	if got := unsafe.Sizeof(decoderOSCELACEState{}); got != 0 {
		t.Fatalf("decoderOSCELACEState size = %d, want 0", got)
	}
}
