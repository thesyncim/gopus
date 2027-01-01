//go:build !gopus_dred && !gopus_osce

package gopus

import (
	"errors"
	"testing"
)

func TestDefaultBuildLoadAndSetSharedDNNBlobUnavailable(t *testing.T) {
	if blob, err := LoadDNNBlob([]byte("ignored")); blob != nil || !errors.Is(err, ErrOptionalExtensionUnavailable) {
		t.Fatalf("LoadDNNBlob() = (%v, %v), want (nil, ErrOptionalExtensionUnavailable)", blob, err)
	}
	dec, err := NewDecoder(DefaultDecoderConfig(16000, 1))
	if err != nil {
		t.Fatalf("NewDecoder: %v", err)
	}
	if err := dec.SetSharedDNNBlob(nil); !errors.Is(err, ErrOptionalExtensionUnavailable) {
		t.Fatalf("Decoder.SetSharedDNNBlob = %v, want ErrOptionalExtensionUnavailable", err)
	}
	enc, err := NewEncoder(EncoderConfig{SampleRate: 16000, Channels: 1, Application: ApplicationVoIP})
	if err != nil {
		t.Fatalf("NewEncoder: %v", err)
	}
	if err := enc.SetSharedDNNBlob(nil); !errors.Is(err, ErrOptionalExtensionUnavailable) {
		t.Fatalf("Encoder.SetSharedDNNBlob = %v, want ErrOptionalExtensionUnavailable", err)
	}
	msDec, err := NewMultistreamDecoder(16000, 2, 1, 1, []byte{0, 1})
	if err != nil {
		t.Fatalf("NewMultistreamDecoder: %v", err)
	}
	if err := msDec.SetSharedDNNBlob(nil); !errors.Is(err, ErrOptionalExtensionUnavailable) {
		t.Fatalf("MultistreamDecoder.SetSharedDNNBlob = %v, want ErrOptionalExtensionUnavailable", err)
	}
	msEnc, err := NewMultistreamEncoder(16000, 2, 1, 1, []byte{0, 1}, ApplicationVoIP)
	if err != nil {
		t.Fatalf("NewMultistreamEncoder: %v", err)
	}
	if err := msEnc.SetSharedDNNBlob(nil); !errors.Is(err, ErrOptionalExtensionUnavailable) {
		t.Fatalf("MultistreamEncoder.SetSharedDNNBlob = %v, want ErrOptionalExtensionUnavailable", err)
	}
}
