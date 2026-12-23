package multistream

import (
	"errors"
	"fmt"
	"math"

	"github.com/thesyncim/gopus/internal/arena"
	"github.com/thesyncim/gopus/internal/dnnblob"
	"github.com/thesyncim/gopus/internal/extsupport"
	"github.com/thesyncim/gopus/internal/streamdec"
	"github.com/thesyncim/gopus/types"
)

// Errors for multistream decoder creation and operation.
var (
	// ErrInvalidSampleRate indicates a rate outside the selected Opus API build.
	ErrInvalidSampleRate = errors.New("multistream: invalid sample rate")

	// ErrInvalidChannels indicates channels is not in the valid range (1-255).
	ErrInvalidChannels = errors.New("multistream: invalid channel count (must be 1-255)")

	// ErrInvalidStreams indicates streams is not in the valid range (1-255).
	ErrInvalidStreams = errors.New("multistream: invalid stream count (must be 1-255)")

	// ErrInvalidCoupledStreams indicates coupledStreams is invalid (must be 0 to streams).
	ErrInvalidCoupledStreams = errors.New("multistream: invalid coupled streams (must be 0 to streams)")

	// ErrTooManyChannels indicates the total channel count exceeds the maximum.
	ErrTooManyChannels = errors.New("multistream: too many channels (streams + coupled_streams must be <= 255)")

	// ErrInvalidMapping indicates the mapping table is malformed.
	ErrInvalidMapping = errors.New("multistream: invalid mapping table")

	// ErrInvalidProjectionMatrix indicates malformed projection demixing metadata.
	ErrInvalidProjectionMatrix = errors.New("multistream: invalid projection demixing matrix")

	// ErrInvalidStreamIndex indicates an out-of-range per-stream state lookup.
	ErrInvalidStreamIndex = errors.New("multistream: invalid stream index")

	// ErrInvalidGain indicates an invalid decoder gain value.
	ErrInvalidGain = errors.New("multistream: invalid gain (must be -32768 to 32767)")

	// ErrInvalidComplexity indicates an invalid decoder complexity value.
	ErrInvalidComplexity = errors.New("multistream: invalid complexity (must be 0-10)")

	// ErrBufferTooSmall indicates the requested decode frame is smaller than the packet duration.
	ErrBufferTooSmall = errors.New("multistream: output buffer too small")
)

// Decoder decodes multistream Opus packets and maps decoded stream channels to
// interleaved output channels. It retains decoding state and is not safe for
// concurrent use.
type Decoder struct {
	// Pointer-bearing fields are grouped first so Go's GC stops scanning at
	// ptrdata, leaving scalar configuration and flags in the noscan tail.
	mapping  []byte
	decoders []streamdec.Decoder // the coupled streams, then the mono streams
	dnnBlob  *dnnblob.Blob

	// Everything from here to the scalar fields is working storage for one
	// call, shared by all streams.
	scratch        streamdec.Scratch
	packetsScratch [][]byte
	packetParser   packetScratch
	reframeArena   arena.Bump[byte]

	projectionDemixing []int16
	decoderFixedFields

	// --- Pointer-free (noscan) tail ---
	sampleRate       int32
	outputChannels   int
	streams          int
	coupledStreams   int
	projectionCols   int
	ignoreExtensions bool

	// Samples of one stream on their way to the output.
	int16PCM [2 * routeSamples]int16
	int24PCM [2 * routeSamples]int32
}

// reservedStreamBytes is the packet size opus.h recommends for one stream
// (max_data_bytes of opus_encode). It holds the header, padding and 60 ms of the
// largest frames. Larger multi-frame packets grow the reframing buffer.
const reservedStreamBytes = 4000

// NewDecoder returns a multistream decoder for channels of interleaved PCM.
// sampleRate must be 8, 12, 16, 24, or 48 kHz; 96 kHz is available with
// gopus_qext. channels and streams must be in 1..255, coupledStreams in
// 0..streams, and streams+coupledStreams at most 255. mapping has one entry per
// output channel: 0..2*coupledStreams-1 selects a coupled stream channel,
// 2*coupledStreams..streams+coupledStreams-1 selects a mono stream, and 255
// produces silence. Entries may repeat or leave decoded channels unused. The
// mapping is copied.
func NewDecoder(sampleRate, channels, streams, coupledStreams int, mapping []byte) (*Decoder, error) {
	// Validate parameters
	if !validSampleRate(sampleRate) {
		return nil, ErrInvalidSampleRate
	}
	if channels < 1 || channels > 255 {
		return nil, ErrInvalidChannels
	}
	if streams < 1 || streams > 255 {
		return nil, ErrInvalidStreams
	}
	if coupledStreams < 0 || coupledStreams > streams {
		return nil, ErrInvalidCoupledStreams
	}
	if streams+coupledStreams > 255 {
		return nil, ErrTooManyChannels
	}
	if len(mapping) != channels {
		return nil, ErrInvalidMapping
	}

	// Validate each mapping entry
	maxMappingValue := streams + coupledStreams
	for i, m := range mapping {
		if m != 255 && int(m) >= maxMappingValue {
			return nil, fmt.Errorf("%w: mapping[%d]=%d exceeds maximum %d", ErrInvalidMapping, i, m, maxMappingValue-1)
		}
	}

	d := &Decoder{
		mapping:        append([]byte(nil), mapping...),
		decoders:       make([]streamdec.Decoder, streams),
		sampleRate:     int32(sampleRate),
		outputChannels: channels,
		streams:        streams,
		coupledStreams: coupledStreams,
		packetsScratch: make([][]byte, streams),
	}
	d.packetParser.reserve()
	d.reframeArena.Ensure((streams - 1) * reservedStreamBytes)
	maxSamples := sampleRate * 3 / 25 // 120 ms
	if err := d.scratch.Init(sampleRate, streamChannels(0, coupledStreams), maxSamples); err != nil {
		return nil, err
	}
	for i := range d.decoders {
		if err := d.decoders[i].Init(streamdec.Config{
			SampleRate:       sampleRate,
			Channels:         streamChannels(i, coupledStreams),
			MaxPacketSamples: maxSamples,
			MaxPacketBytes:   math.MaxInt,
		}, &d.scratch); err != nil {
			return nil, err
		}
	}
	return d, nil
}

func validSampleRate(rate int) bool {
	switch rate {
	case 8000, 12000, 16000, 24000, 48000:
		return true
	case 96000:
		return extsupport.QEXT
	default:
		return false
	}
}

// Reset clears codec, concealment, and extension-payload history for a new
// stream. It retains the channel layout, projection matrix, gain, and extension-
// handling setting.
func (d *Decoder) Reset() {
	for i := range d.decoders {
		d.decoders[i].Reset()
	}
}

// SetIgnoreExtensions toggles libopus-style opaque packet-extension handling for
// every elementary stream. When true, opaque in-band extensions (including any
// DRED side payloads) carried in packet padding are ignored rather than parsed.
func (d *Decoder) SetIgnoreExtensions(ignore bool) {
	d.ignoreExtensions = ignore
	for i := range d.decoders {
		d.decoders[i].SetIgnoreExtensions(ignore)
	}
}

// IgnoreExtensions reports whether opaque packet-extension handling is disabled.
func (d *Decoder) IgnoreExtensions() bool {
	return d.ignoreExtensions
}

// SetGain sets the decoder output gain in Q8 dB units, applied uniformly to every
// elementary stream (libopus OPUS_SET_GAIN semantics). Valid range is
// [-32768, 32767]; out-of-range values return ErrInvalidGain.
func (d *Decoder) SetGain(gainQ8 int) error {
	if gainQ8 < -32768 || gainQ8 > 32767 {
		return ErrInvalidGain
	}
	for i := range d.decoders {
		if err := d.decoders[i].SetGain(gainQ8); err != nil {
			return err
		}
	}
	return nil
}

// Gain returns the decoder output gain in Q8 dB units (OPUS_GET_GAIN).
func (d *Decoder) Gain() int {
	return d.decoders[0].Gain()
}

// SetPhaseInversionDisabled disables (or re-enables) stereo phase inversion for
// every coupled stream, mirroring OPUS_SET_PHASE_INVERSION_DISABLED. Disabling it
// trades stereo quality for better mono downmix behaviour.
func (d *Decoder) SetPhaseInversionDisabled(disabled bool) {
	for i := range d.decoders {
		d.decoders[i].SetPhaseInversionDisabled(disabled)
	}
}

// PhaseInversionDisabled reports whether stereo phase inversion is disabled.
func (d *Decoder) PhaseInversionDisabled() bool {
	return d.decoders[0].PhaseInversionDisabled()
}

// SetComplexity sets the decoder complexity (0-10) for every elementary stream,
// mirroring OPUS_SET_COMPLEXITY. Out-of-range values return ErrInvalidComplexity.
func (d *Decoder) SetComplexity(complexity int) error {
	if complexity < 0 || complexity > 10 {
		return ErrInvalidComplexity
	}
	for i := range d.decoders {
		if err := d.decoders[i].SetComplexity(complexity); err != nil {
			return err
		}
	}
	return nil
}

// Complexity returns the decoder complexity setting (OPUS_GET_COMPLEXITY).
func (d *Decoder) Complexity() int {
	return d.decoders[0].Complexity()
}

// Bandwidth returns the audio bandwidth of the last decoded packet, taken from
// the first stream (OPUS_GET_BANDWIDTH). It is zero before the first packet and
// after Reset.
func (d *Decoder) Bandwidth() types.Bandwidth {
	return d.decoders[0].Bandwidth()
}

// LastPacketDuration returns the duration in samples (at the decoder sample rate)
// of the last decoded packet, taken from the first stream
// (OPUS_GET_LAST_PACKET_DURATION).
func (d *Decoder) LastPacketDuration() int {
	return d.decoders[0].LastPacketDuration()
}

// GetFinalRange returns the XOR of every elementary stream's range-coder final
// state, mirroring libopus opus_multistream_decoder_ctl(OPUS_GET_FINAL_RANGE).
// It is used to verify bit-exact decode against another implementation.
func (d *Decoder) GetFinalRange() uint32 {
	var finalRange uint32
	for i := range d.decoders {
		finalRange ^= d.decoders[i].FinalRange()
	}
	return finalRange
}

// FinalRange returns the combined range-coder final state for the last decoded
// packet. It is an alias for GetFinalRange.
func (d *Decoder) FinalRange() uint32 {
	return d.GetFinalRange()
}

// Channels returns the total number of output channels.
func (d *Decoder) Channels() int {
	return d.outputChannels
}

// SampleRate returns the output sample rate in Hz.
func (d *Decoder) SampleRate() int {
	return int(d.sampleRate)
}

// Streams returns the total number of elementary streams.
func (d *Decoder) Streams() int {
	return d.streams
}

// CoupledStreams returns the number of coupled (stereo) streams.
func (d *Decoder) CoupledStreams() int {
	return d.coupledStreams
}

// NewDecoderDefault returns a decoder with the Vorbis mapping for 1–8 output
// channels. It returns an error for an unsupported sample rate or channel count.
func NewDecoderDefault(sampleRate, channels int) (*Decoder, error) {
	streams, coupledStreams, mapping, err := DefaultMapping(channels)
	if err != nil {
		return nil, err
	}
	return NewDecoder(sampleRate, channels, streams, coupledStreams, mapping)
}
