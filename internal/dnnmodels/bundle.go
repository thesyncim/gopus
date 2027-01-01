//go:build gopus_dred || gopus_osce

// Package dnnmodels validates a USE_WEIGHTS_FILE blob and binds its immutable,
// read-only model views once so multiple codec instances can share one parsed
// copy across goroutines.
package dnnmodels

import (
	"errors"

	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/dred/rdovae"
	"github.com/thesyncim/gopus/internal/lpcnetplc"
)

// ErrInvalidBundle reports a nil, malformed, or incompatible DNN weights blob.
var ErrInvalidBundle = errors.New("dnnmodels: invalid model bundle")

// Bundle holds a framing-validated copy of a weights blob alongside its parsed,
// read-only model structs. After construction, every field is immutable and
// safe to share across concurrent encoders and decoders.
type Bundle struct {
	Blob          *dnnblob.Blob
	DecoderModels dnnblob.DecoderModelState
	PitchDNN      *lpcnetplc.PitchDNNModel
	PLC           *lpcnetplc.Model
	FARGAN        *lpcnetplc.FARGANModel
	DREDDecoder   *rdovae.Decoder
	DREDEncoder   *rdovae.EncoderModel
	osceModels

	decoderCoreValid bool
	encoderValid     bool
	dredDecoderValid bool
}

// Load copies and validates data and eagerly loads every compatible model
// family present in the blob (decoder PLC/FARGAN/PitchDNN, OSCE when enabled,
// standalone DRED decoder, and DRED encoder). It returns ErrInvalidBundle when
// data is malformed, any present model family fails validation, or no usable
// role is present.
func Load(data []byte) (*Bundle, error) {
	if data == nil {
		return nil, ErrInvalidBundle
	}
	blob, err := dnnblob.Clone(data)
	if err != nil {
		return nil, ErrInvalidBundle
	}
	models := blob.DecoderModels()
	b := &Bundle{
		Blob:          blob,
		DecoderModels: models,
	}

	if models.PitchDNN {
		m, err := lpcnetplc.LoadPitchDNNModel(blob)
		if err != nil {
			return nil, ErrInvalidBundle
		}
		b.PitchDNN = m
	}
	if models.PLC {
		m, err := lpcnetplc.LoadModel(blob)
		if err != nil {
			return nil, ErrInvalidBundle
		}
		b.PLC = m
	}
	if models.FARGAN {
		m, err := lpcnetplc.LoadFARGANModel(blob)
		if err != nil {
			return nil, ErrInvalidBundle
		}
		b.FARGAN = m
	}
	if err := b.loadOSCE(blob, models); err != nil {
		return nil, ErrInvalidBundle
	}
	if models.PLC && models.PitchDNN && models.FARGAN && b.PitchDNN != nil && b.PLC != nil && b.FARGAN != nil {
		b.decoderCoreValid = true
	}
	if models.DRED {
		m, err := rdovae.LoadDecoder(blob)
		if err != nil {
			return nil, ErrInvalidBundle
		}
		b.DREDDecoder = m
		b.dredDecoderValid = true
	}
	if models.PitchDNN && blob.SupportsDREDEncoder() {
		if b.PitchDNN == nil {
			return nil, ErrInvalidBundle
		}
		m, err := rdovae.LoadEncoder(blob)
		if err != nil {
			return nil, ErrInvalidBundle
		}
		b.DREDEncoder = m
		b.encoderValid = true
	}
	if !b.decoderCoreValid && !b.encoderValid && !b.dredDecoderValid {
		return nil, ErrInvalidBundle
	}
	return b, nil
}

// LoadDecoder copies data, validates the decoder model contract, and parses
// every decoder-side model family once.
func LoadDecoder(data []byte) (*Bundle, error) {
	if data == nil {
		return nil, ErrInvalidBundle
	}
	blob, err := dnnblob.Clone(data)
	if err != nil {
		return nil, ErrInvalidBundle
	}
	if err := blob.ValidateDecoderControl(false); err != nil {
		return nil, ErrInvalidBundle
	}
	return BindDecoderBlob(blob)
}

// BindDecoderBlob wraps an already-cloned blob and parses its decoder-side
// model families once without copying the underlying bytes.
func BindDecoderBlob(blob *dnnblob.Blob) (*Bundle, error) {
	if blob == nil {
		return nil, nil
	}
	models := blob.DecoderModels()
	b := &Bundle{
		Blob:          blob,
		DecoderModels: models,
	}
	if models.PitchDNN {
		m, err := lpcnetplc.LoadPitchDNNModel(blob)
		if err != nil {
			return nil, err
		}
		b.PitchDNN = m
	}
	if models.PLC {
		m, err := lpcnetplc.LoadModel(blob)
		if err != nil {
			return nil, err
		}
		b.PLC = m
	}
	if models.FARGAN {
		m, err := lpcnetplc.LoadFARGANModel(blob)
		if err != nil {
			return nil, err
		}
		b.FARGAN = m
	}
	if err := b.loadOSCE(blob, models); err != nil {
		return nil, err
	}
	b.decoderCoreValid = b.PitchDNN != nil && b.PLC != nil && b.FARGAN != nil
	return b, nil
}

// LoadEncoder copies data, validates the encoder model contract, and parses
// the DRED encoder and shared pitch models once.
func LoadEncoder(data []byte) (*Bundle, error) {
	if data == nil {
		return nil, ErrInvalidBundle
	}
	blob, err := dnnblob.Clone(data)
	if err != nil {
		return nil, ErrInvalidBundle
	}
	if err := blob.ValidateEncoderControl(); err != nil {
		return nil, ErrInvalidBundle
	}
	enc, err := rdovae.LoadEncoder(blob)
	if err != nil {
		return nil, ErrInvalidBundle
	}
	pitch, err := lpcnetplc.LoadPitchDNNModel(blob)
	if err != nil {
		return nil, ErrInvalidBundle
	}
	return &Bundle{
		Blob:         blob,
		PitchDNN:     pitch,
		DREDEncoder:  enc,
		encoderValid: true,
	}, nil
}

// LoadDREDDecoder copies data, validates the standalone DRED decoder contract,
// and parses the RDOVAE decoder model once.
func LoadDREDDecoder(data []byte) (*Bundle, error) {
	if data == nil {
		return nil, ErrInvalidBundle
	}
	blob, err := dnnblob.Clone(data)
	if err != nil {
		return nil, ErrInvalidBundle
	}
	if err := blob.ValidateDREDDecoderControl(); err != nil {
		return nil, ErrInvalidBundle
	}
	dec, err := rdovae.LoadDecoder(blob)
	if err != nil {
		return nil, ErrInvalidBundle
	}
	return &Bundle{
		Blob:             blob,
		DREDDecoder:      dec,
		dredDecoderValid: true,
	}, nil
}

// ValidateDecoder reports whether b holds the model families required by a
// Decoder or MultistreamDecoder.
func (b *Bundle) ValidateDecoder() error {
	if b == nil || !b.decoderCoreValid {
		return ErrInvalidBundle
	}
	return nil
}

// ValidateEncoder reports whether b holds the model families required by an
// Encoder or MultistreamEncoder.
func (b *Bundle) ValidateEncoder() error {
	if b == nil || !b.encoderValid {
		return ErrInvalidBundle
	}
	return nil
}

// ValidateDREDDecoder reports whether b holds the model family required by a
// standalone DREDDecoder.
func (b *Bundle) ValidateDREDDecoder() error {
	if b == nil || !b.dredDecoderValid {
		return ErrInvalidBundle
	}
	return nil
}
