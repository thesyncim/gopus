package gopus

import (
	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/internal/streamdec"
)

const (
	defaultMaxPacketSamples = streamdec.DefaultMaxPacketSamples
	defaultMaxPacketBytes   = 1500
)

// DecoderConfig sets the sample rate, channel count, and packet limits for a
// Decoder.
type DecoderConfig struct {
	// SampleRate must be 8000, 12000, 16000, 24000, or 48000 Hz.
	// Builds with gopus_qext also accept 96000 Hz.
	SampleRate int
	// Channels must be 1 (mono) or 2 (stereo).
	Channels int
	// MaxPacketSamples caps the maximum decoded samples per channel per packet.
	// Zero selects 5,760 samples, or 120 ms at 48 kHz. The limit must fit
	// the decoder work buffers; [NewDecoder] rejects overflowing sizes.
	MaxPacketSamples int
	// MaxPacketBytes caps the maximum Opus packet size in bytes.
	// Zero selects 1,500 bytes.
	MaxPacketBytes int
}

// DefaultDecoderConfig returns a DecoderConfig with default packet limits for
// the given stream format. It allows up to 5,760 decoded samples per channel
// and 1,500 packet bytes; set MaxPacketSamples or MaxPacketBytes to raise a
// limit.
func DefaultDecoderConfig(sampleRate, channels int) DecoderConfig {
	return DecoderConfig{
		SampleRate:       sampleRate,
		Channels:         channels,
		MaxPacketSamples: defaultMaxPacketSamples,
		MaxPacketBytes:   defaultMaxPacketBytes,
	}
}

// Decoder decodes Opus packets into PCM samples. It retains stream state and is
// not safe for concurrent use; use one Decoder per stream. Construct it with
// [NewDecoder]; the zero value is not ready for use.
type Decoder struct {
	// scratch precedes dec, whose tail is the part Go's GC does not scan.
	scratch streamdec.Scratch
	dec     streamdec.Decoder
}

// NewDecoder returns a Decoder configured by cfg. It returns an error if the
// sample rate, channel count, or packet limits are invalid.
func NewDecoder(cfg DecoderConfig) (*Decoder, error) {
	if !validSampleRate(cfg.SampleRate) {
		return nil, ErrInvalidSampleRate
	}
	if cfg.Channels < 1 || cfg.Channels > 2 {
		return nil, ErrInvalidChannels
	}

	maxPacketSamples := cfg.MaxPacketSamples
	if maxPacketSamples == 0 {
		maxPacketSamples = defaultMaxPacketSamples
	}
	if maxPacketSamples < 1 {
		return nil, ErrInvalidMaxPacketSamples
	}

	maxPacketBytes := cfg.MaxPacketBytes
	if maxPacketBytes == 0 {
		maxPacketBytes = defaultMaxPacketBytes
	}
	if maxPacketBytes < 1 {
		return nil, ErrInvalidMaxPacketBytes
	}

	d := &Decoder{}
	if err := d.scratch.Init(cfg.SampleRate, cfg.Channels, maxPacketSamples); err != nil {
		return nil, err
	}
	if err := d.dec.Init(streamdec.Config{
		SampleRate:       cfg.SampleRate,
		Channels:         cfg.Channels,
		MaxPacketSamples: maxPacketSamples,
		MaxPacketBytes:   maxPacketBytes,
	}, &d.scratch); err != nil {
		return nil, err
	}
	return d, nil
}

// Decode decodes data into interleaved float32 PCM in pcm. The buffer length is
// measured in samples across all channels; the returned sample count is per
// channel, and the first n*Channels elements contain the output.
//
// An empty data slice performs packet-loss concealment. Its requested duration
// comes from len(pcm)/Channels and must be a positive multiple of 2.5 ms. If pcm
// has exactly DecoderConfig.MaxPacketSamples*Channels elements and a packet has
// already been decoded or concealed, Decode uses the most recent output
// duration as the concealment request. Before the first decode, a valid
// full-buffer request returns zeroed PCM.
//
// Deliberately sized PLC requests larger than MaxPacketSamples are honored;
// MaxPacketSamples and MaxPacketBytes limit coded packets. Decode returns an
// error for malformed packets, packet-limit violations, invalid PLC durations,
// or a short output buffer.
func (d *Decoder) Decode(data []byte, pcm []float32) (int, error) {
	if len(data) == 0 {
		pcm = pcm[:d.lossLen(len(pcm))]
	}
	return d.dec.Decode(data, pcm)
}

// DecodeWithFEC decodes data into interleaved float32 PCM and returns samples
// per channel. When fec is false, it behaves like Decode. When fec is true,
// data is the packet received after a loss and len(pcm)/Channels requests the
// missing duration; the request must be a positive multiple of 2.5 ms. The
// decoder recovers in-band FEC when usable LBRR is present and otherwise
// performs packet-loss concealment. Empty data also performs concealment. This
// call does not decode the supplied packet's primary frame: call Decode with
// the same packet afterward.
func (d *Decoder) DecodeWithFEC(data []byte, pcm []float32, fec bool) (int, error) {
	if !fec {
		return d.Decode(data, pcm)
	}
	return d.dec.DecodeWithFEC(data, pcm, true)
}

// DecodeInt16 decodes data into interleaved signed 16-bit PCM in pcm. The
// returned sample count is per channel; pcm must hold n*Channels elements, and
// the first n*Channels elements contain the output. An empty data slice performs
// packet-loss concealment, with the requested duration derived from pcm's
// per-channel length.
func (d *Decoder) DecodeInt16(data []byte, pcm []int16) (int, error) {
	if len(data) == 0 {
		pcm = pcm[:d.lossLen(len(pcm))]
	}
	return d.dec.DecodeInt16(data, pcm)
}

// DecodeInt24 decodes data into interleaved 24-bit-scale PCM stored in pcm.
// Each int32 holds a right-justified signed value; the nominal 24-bit range is
// [-8388608, 8388607]. The libopus RES2INT24 conversion does not soft-clip or
// clamp to that range: a +1.0 sample maps to 8388608, and output gain can also
// produce values outside the nominal 24-bit interval. The returned sample count
// is per channel; pcm must hold n*Channels elements. An empty data slice
// performs packet-loss concealment.
func (d *Decoder) DecodeInt24(data []byte, pcm []int32) (int, error) {
	if len(data) == 0 {
		pcm = pcm[:d.lossLen(len(pcm))]
	}
	return d.dec.DecodeInt24(data, pcm)
}

// DecodeInt24Slice decodes data into a newly allocated, caller-owned
// interleaved PCM slice. Each int32 holds a right-justified signed 24-bit-scale
// value using the same unsaturated conversion as DecodeInt24. The slice contains
// n*Channels elements for n samples per channel. For empty data, it requests the
// most recent output duration, or MaxPacketSamples when LastPacketDuration is zero.
func (d *Decoder) DecodeInt24Slice(data []byte) ([]int32, error) {
	channels := d.dec.Channels()
	var frameSize int
	if len(data) == 0 {
		frameSize = d.dec.MaxPacketSamples()
		if last := d.dec.LastPacketDuration(); last > 0 {
			frameSize = last
		}
	} else {
		_, frameCount, err := opuspacket.FrameCount(data)
		if err != nil {
			return nil, err
		}
		frameSize = opuspacket.SamplesPerFrame(data[0], d.dec.SampleRate()) * frameCount
	}
	pcm := make([]int32, frameSize*channels)
	n, err := d.DecodeInt24(data, pcm)
	if err != nil {
		return nil, err
	}
	return pcm[:n*channels], nil
}

// lossLen returns the number of pcm elements a loss call conceals. A buffer of
// exactly the maximum packet size means "one packet, size unknown" rather than a
// request for the whole buffer, so it selects the last output duration, the
// frame_size libopus opus_demo.c passes (OPUS_GET_LAST_PACKET_DURATION) for a lost
// packet. Any other length is an explicit request.
func (d *Decoder) lossLen(pcmLen int) int {
	last := d.dec.LastPacketDuration()
	if last <= 0 || pcmLen != d.dec.MaxPacketSamples()*d.dec.Channels() {
		return pcmLen
	}
	if d.dec.MaxPacketSamples()%(d.dec.SampleRate()/400) != 0 {
		return pcmLen
	}
	return min(pcmLen, last*d.dec.Channels())
}

// Reset clears codec, packet, PLC, FEC, soft-clip, and optional recovery history
// and resets last-packet metadata. It preserves the decoder configuration and
// controls, including the sample rate, channels, packet limits, output gain,
// complexity, phase-inversion setting, extension policy, and loaded model blobs.
// Call it when starting a new audio stream on the same Decoder.
func (d *Decoder) Reset() {
	d.dec.Reset()
}

// Channels returns the number of audio channels (1 or 2).
func (d *Decoder) Channels() int {
	return d.dec.Channels()
}

// SampleRate returns the sample rate in Hz.
func (d *Decoder) SampleRate() int {
	return d.dec.SampleRate()
}

// SetGain sets output gain in Q8 dB units (libopus OPUS_SET_GAIN semantics).
//
// Valid range is [-32768, 32767], where 256 = +1 dB and -256 = -1 dB.
func (d *Decoder) SetGain(gainQ8 int) error {
	return d.dec.SetGain(gainQ8)
}

// Gain returns the current decoder output gain in Q8 dB units.
func (d *Decoder) Gain() int {
	return d.dec.Gain()
}

// SetPhaseInversionDisabled toggles CELT stereo phase inversion during decoding.
func (d *Decoder) SetPhaseInversionDisabled(disabled bool) {
	d.dec.SetPhaseInversionDisabled(disabled)
}

// PhaseInversionDisabled reports whether CELT stereo phase inversion is disabled.
func (d *Decoder) PhaseInversionDisabled() bool {
	return d.dec.PhaseInversionDisabled()
}

// SetComplexity sets decoder complexity (0-10).
func (d *Decoder) SetComplexity(complexity int) error {
	return d.dec.SetComplexity(complexity)
}

// Complexity returns the current decoder complexity setting.
func (d *Decoder) Complexity() int {
	return d.dec.Complexity()
}

// SetIgnoreExtensions controls whether packet-extension payloads supported by
// enabled optional features are used during decoding. Enabling it also clears
// any cached DRED payload. This mirrors libopus OPUS_SET_IGNORE_EXTENSIONS
// semantics.
func (d *Decoder) SetIgnoreExtensions(ignore bool) {
	d.dec.SetIgnoreExtensions(ignore)
}

// IgnoreExtensions reports whether supported packet-extension payloads are
// ignored during decoding.
func (d *Decoder) IgnoreExtensions() bool {
	return d.dec.IgnoreExtensions()
}

// Pitch returns the decoded pitch period in 48 kHz-equivalent samples, matching
// libopus OPUS_GET_PITCH. CELT reports its postfilter period; SILK reports a lag
// only for voiced audio. It returns zero when neither decoder has a usable pitch.
//
// The mode is that of the last decoded or concealed frame (st->prev_mode), which
// a DTX packet's TOC does not change.
func (d *Decoder) Pitch() int {
	return d.dec.Pitch()
}

// Bandwidth returns the bandwidth of the last successfully decoded packet.
//
// Returns 0 before any non-PLC packet has been decoded, matching libopus
// OPUS_GET_BANDWIDTH which returns st->bandwidth (zeroed by OPUS_CLEAR at init
// and after OPUS_RESET_STATE).
//
// C ref: opus_decoder.c OPUS_GET_BANDWIDTH_REQUEST → "*value = st->bandwidth"
func (d *Decoder) Bandwidth() Bandwidth {
	return d.dec.Bandwidth()
}

// LastPacketDuration returns the most recent decoded or concealed duration in
// samples per channel at the decoder API rate. It is zero before the first
// decode and after Reset.
func (d *Decoder) LastPacketDuration() int {
	return d.dec.LastPacketDuration()
}

// InDTX reports the libopus DTX indication from the recorded decode-data length.
// It is true for a recorded length of one or two bytes. Normal decoding records
// the packet length; FEC recovery records the recovered first-frame payload
// length. It is false before decoding and after packet-loss concealment.
func (d *Decoder) InDTX() bool {
	return d.dec.InDTX()
}

// FinalRange reports the decoder's captured range state, matching libopus
// OPUS_GET_FINAL_RANGE. It is useful for bitstream verification.
//
// The main decode range is XORed with any redundancy-frame range. The result is
// zero when the decoded frame is empty or has at most one payload byte, including
// an empty or one-byte final frame in a multi-frame packet.
func (d *Decoder) FinalRange() uint32 {
	return d.dec.FinalRange()
}
