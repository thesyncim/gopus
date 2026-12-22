// Package streamdec implements the single-stream Opus decoder. It is the
// counterpart of libopus src/opus_decoder.c: package gopus wraps one Decoder as
// its public Decoder, and package multistream runs one per elementary stream,
// as opus_multistream_decoder.c does with opus_decode_native.
package streamdec

import (
	"github.com/thesyncim/gopus/internal/celt"
	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/hybrid"
	"github.com/thesyncim/gopus/internal/opusmath"
	"github.com/thesyncim/gopus/internal/silk"
	"github.com/thesyncim/gopus/types"
)

// DefaultMaxPacketSamples is 120 ms at 48 kHz.
const DefaultMaxPacketSamples = 5760

// Mode and Bandwidth name the public packet types.
type (
	Mode      = types.Mode
	Bandwidth = types.Bandwidth
)

const (
	ModeSILK   = types.ModeSILK
	ModeHybrid = types.ModeHybrid
	ModeCELT   = types.ModeCELT

	BandwidthNarrowband    = types.BandwidthNarrowband
	BandwidthMediumband    = types.BandwidthMediumband
	BandwidthWideband      = types.BandwidthWideband
	BandwidthSuperwideband = types.BandwidthSuperwideband
	BandwidthFullband      = types.BandwidthFullband
)

// Config selects the output format and packet limits of a Decoder. The caller
// validates SampleRate, Channels and MaxPacketBytes.
type Config struct {
	SampleRate       int
	Channels         int
	MaxPacketSamples int // samples per channel in one coded packet
	MaxPacketBytes   int

	// ScalarInt16 converts int16 output one sample at a time (FLOAT2INT16), as the
	// opus_multistream_decode copy callback does. Otherwise it is converted with
	// the celt_float2int16 kernel of opus_decode, whose NEON version rounds halves
	// away from zero instead of to even.
	ScalarInt16 bool
}

// State is the packet-to-packet state of a Decoder, outside its codec decoders.
// It holds no pointers.
type State struct {
	LastFrameSize      int32 // samples per channel in one frame of the last packet
	LastPacketDuration int32
	LastDataLen        int32
	PrevMode           Mode      // mode of the last decoded or concealed frame (st->prev_mode)
	LastPacketMode     Mode      // mode of the last packet (st->mode)
	LastBandwidth      Bandwidth // bandwidth of the last packet (st->bandwidth)
	PrevRedundancy     bool      // the last frame ended with SILK->CELT redundancy
	PrevPacketStereo   bool
	HaveDecoded        bool
	BandwidthKnown     bool       // a coded packet has set LastBandwidth
	MainRange          uint32     // final range of the main frame
	RedundantRange     uint32     // final range of the redundant frame, XORed into FinalRange
	SoftClipMem        [2]float32 // int16 output soft-clip history
}

// Decoder decodes one Opus stream. Init prepares it; it must not be copied
// afterwards.
type Decoder struct {
	// Pointer-bearing fields come first so Go's GC stops scanning at ptrdata.
	SILK    *silk.Decoder
	CELT    *celt.Decoder
	Hybrid  *hybrid.Decoder
	DNNBlob *dnnblob.Blob
	scratch *Scratch
	FEC     FECState
	decoderDREDFields
	decoderOSCEFields
	decoderHD96kFields
	decoderFixedFields
	fixedQEXT decoderFixedQEXTFields
	// silkDecVal sits last among the embedded decoders: its large pointer-free
	// tail then joins the scalar fields below, which the GC does not scan.
	hybridDecVal hybrid.Decoder
	celtDecVal   celt.Decoder
	silkDecVal   silk.Decoder

	// --- Pointer-free (noscan) tail ---
	State
	pitchLagBeforeReset int32 // DecControl.prevPitchLag, which OPUS_RESET_STATE keeps
	sampleRate          int32
	channels            int32
	maxPacketSamples    int
	maxPacketBytes      int
	decodeGainQ8        int32 // OPUS_SET_GAIN
	complexity          int32
	ignoreExtensions    bool // OPUS_SET_IGNORE_EXTENSIONS
	scalarInt16         bool // Config.ScalarInt16

	// Model families present in DNNBlob; optional paths require theirs.
	PitchDNNLoaded    bool
	PLCModelLoaded    bool
	FARGANModelLoaded bool
}

// Init prepares d for cfg. scratch must have been initialized for at least
// cfg's rate and channel count; it may be shared by decoders that never run
// concurrently.
func (d *Decoder) Init(cfg Config, scratch *Scratch) error {
	// A 96 kHz decoder (gopus_qext) starts from the 48 kHz configuration and
	// then selects the native HD mode, as opus_decoder_init does.
	rate := min(cfg.SampleRate, 48000)

	d.scratch = scratch
	d.sampleRate = int32(rate)
	d.channels = int32(cfg.Channels)
	d.maxPacketSamples = cfg.MaxPacketSamples
	d.maxPacketBytes = cfg.MaxPacketBytes
	d.scalarInt16 = cfg.ScalarInt16
	d.resetState()

	d.silkDecVal.Init(rate, scratch.silk)
	d.SILK = &d.silkDecVal
	d.celtDecVal.InitWithWorkspace(cfg.Channels, &scratch.celt)
	if err := d.celtDecVal.SetAPISampleRate(rate); err != nil {
		return err
	}
	d.CELT = &d.celtDecVal
	d.hybridDecVal.InitWithSharedDecoders(cfg.Channels, d.SILK, d.CELT, scratch.hybridSILK)
	d.hybridDecVal.SetAPISampleRate(rate)
	d.Hybrid = &d.hybridDecVal
	if cfg.SampleRate == 96000 {
		init96kDecoder(d)
	}
	d.initOSCELossHook()
	d.initDREDCaptureHooks()
	return d.initFixed(cfg.SampleRate)
}

func (d *Decoder) resetState() {
	d.State = State{
		LastFrameSize:  d.sampleRate / 50,
		PrevMode:       ModeHybrid,
		LastPacketMode: ModeHybrid,
		LastBandwidth:  BandwidthFullband,
	}
}

func DecodeGainLinear(gainQ8 int32) float32 {
	return opusmath.CeltExp2(float32(6.48814081e-4) * float32(gainQ8))
}

func (d *Decoder) applyOutputGain(samples []float32) {
	if d.decodeGainQ8 == 0 || len(samples) == 0 {
		return
	}
	g := DecodeGainLinear(d.decodeGainQ8)
	for i := range samples {
		samples[i] *= g
	}
}
