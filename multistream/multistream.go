// Multistream decode implementation for Opus surround sound.
// This file contains the Decode methods that parse multistream packets,
// decode each elementary stream, and apply channel mapping to produce
// the final interleaved output.

package multistream

import (
	"errors"

	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/internal/streamdec"
)

// pcmSample is an output sample type of the Decode methods.
type pcmSample interface{ float32 | int16 | int32 }

// pcmFormat describes how one output format is decoded and demixed.
type pcmFormat[T pcmSample] struct {
	// decode runs one stream through opus_decode_native and its output
	// conversion. Empty data conceals the whole buffer.
	decode func(*streamdec.Decoder, []byte, []T) (int, error)
	// demix adds one stream channel, scaled by its matrix column, to every
	// output channel.
	demix func(out, in []T, inStride int, column []int16)
}

var (
	float32Format = pcmFormat[float32]{(*streamdec.Decoder).Decode, demixFloat32}
	int16Format   = pcmFormat[int16]{(*streamdec.Decoder).DecodeInt16, demixInt16}
	int24Format   = pcmFormat[int32]{(*streamdec.Decoder).DecodeInt24, demixInt24}
)

// maxFrameSize returns 120 ms at the decoder rate.
func (d *Decoder) maxFrameSize() int {
	return int(d.sampleRate) * 3 / 25
}

// prepare validates one decode request and returns the samples per channel it
// produces. For a packet it also splits data into d.packetsScratch. It runs
// before any stream state advances.
func (d *Decoder) prepare(data []byte, frameSize int) (int, error) {
	if frameSize <= 0 {
		return 0, ErrInvalidPacket
	}
	frameSize = min(frameSize, d.maxFrameSize())

	// A nil OR zero-length packet is packet loss: libopus opus_multistream_decode
	// sets do_plc=1 for len==0 (opus_multistream_decoder.c:213), concealing the
	// requested frame size exactly as for a NULL packet.
	if len(data) == 0 {
		// opus_decode_native rejects PLC sizes that are not a multiple of 2.5 ms
		// before advancing decoder state (opus_decoder.c:733).
		if frameSize%(int(d.sampleRate)/400) != 0 {
			return 0, ErrInvalidPacket
		}
		return frameSize, nil
	}

	packets, duration, err := parseAndValidateMultistreamPacketScratch(d.packetsScratch, &d.packetParser, &d.reframeArena, data, d.streams, int(d.sampleRate))
	if err != nil {
		return 0, err
	}
	d.packetsScratch = packets
	if duration > frameSize {
		return 0, ErrBufferTooSmall
	}
	return duration, nil
}

// decodeStreams decodes the prepared request into out, which holds frameSize
// interleaved samples per output channel. Like opus_multistream_decode_native,
// it copies each stream's channels to the output before decoding the next
// stream, so buf is shared by all of them. Errors are returned unwrapped, so
// that rejecting a corrupt packet does not allocate.
func decodeStreams[T pcmSample](d *Decoder, lost bool, frameSize int, buf, out []T, format *pcmFormat[T]) error {
	clear(out)
	for i := range d.decoders {
		var packet []byte
		if !lost {
			packet = d.packetsScratch[i]
		}
		channels := streamChannels(i, d.coupledStreams)
		pcm := buf[:frameSize*channels]
		n, err := format.decode(&d.decoders[i], packet, pcm)
		if err == nil && n != frameSize {
			err = ErrInvalidPacket
		}
		if err != nil {
			return streamError(err)
		}
		routeStream(d, i, pcm, out, format)
	}
	return nil
}

// routeStream copies the channels of stream i from pcm to out.
func routeStream[T pcmSample](d *Decoder, i int, pcm, out []T, format *pcmFormat[T]) {
	channels := streamChannels(i, d.coupledStreams)
	firstIndex := i + min(i, d.coupledStreams) // mapping index of the stream's first channel
	for c := range channels {
		copyStreamChannel(d, pcm[c:], channels, firstIndex+c, out, format)
	}
}

// copyStreamChannel routes the stream channel with the given mapping index to
// every output channel that selects it.
func copyStreamChannel[T pcmSample](d *Decoder, in []T, inStride, index int, out []T, format *pcmFormat[T]) {
	stride := d.outputChannels
	for outCh, m := range d.mapping {
		if int(m) != index {
			continue
		}
		if d.projectionActive() {
			// Projection layouts use identity mapping, so the output channel is
			// the matrix column. The C projection decoder makes no callback for
			// columns beyond the output channel count.
			format.demix(out, in, inStride, d.projectionDemixing[outCh*stride:(outCh+1)*stride])
			continue
		}
		dst := out[outCh:]
		for s, o := 0, 0; o < len(dst) && s < len(in); s, o = s+inStride, o+stride {
			dst[o] = in[s]
		}
	}
}

// streamError maps the stream decoder's packet and buffer errors to this
// package's.
func streamError(err error) error {
	switch {
	case errors.Is(err, streamdec.ErrBufferTooSmall):
		return ErrBufferTooSmall
	case errors.Is(err, opuspacket.ErrTooShort), errors.Is(err, opuspacket.ErrInvalidFrameCount), errors.Is(err, opuspacket.ErrInvalidPacket):
		return ErrInvalidPacket
	}
	return err
}

func (d *Decoder) int16Buffer(frameSize int) []int16 {
	n := frameSize * streamChannels(0, d.coupledStreams)
	if cap(d.int16PCM) < n {
		d.int16PCM = make([]int16, n)
	}
	return d.int16PCM[:n]
}

func (d *Decoder) int24Buffer(frameSize int) []int32 {
	n := frameSize * streamChannels(0, d.coupledStreams)
	if cap(d.int24PCM) < n {
		d.int24PCM = make([]int32, n)
	}
	return d.int24PCM[:n]
}

// Decode returns a newly allocated interleaved float32 PCM slice. frameSize is
// the maximum number of samples per channel at SampleRate; requests above 120 ms
// are capped. A packet returns its actual duration, which must not exceed
// frameSize. A nil or empty data slice requests PLC for the capped frameSize.
// All elementary streams in a packet must have the same duration.
func (d *Decoder) Decode(data []byte, frameSize int) ([]float32, error) {
	return d.DecodeToFloat32(data, frameSize)
}

// DecodeToFloat32 returns newly allocated interleaved float32 PCM with values
// approximately in [-1, 1]. frameSize is the maximum number of samples per
// channel at SampleRate; requests above 120 ms are capped. A packet returns its
// actual duration, and nil or empty data requests PLC for the capped frameSize.
func (d *Decoder) DecodeToFloat32(data []byte, frameSize int) ([]float32, error) {
	n, err := d.prepare(data, frameSize)
	if err != nil {
		return nil, err
	}
	output := make([]float32, n*d.outputChannels)
	if err := decodeStreams(d, len(data) == 0, n, d.scratch.PCM, output, &float32Format); err != nil {
		return nil, err
	}
	return output, nil
}

// DecodeIntoFloat32 decodes into output and returns the number of samples per
// channel written. frameSize is the maximum number of samples per channel at
// SampleRate; requests above 120 ms are capped. Only the interleaved prefix for
// the decoded duration is written. It returns ErrBufferTooSmall when the packet
// exceeds frameSize or output is too short.
func (d *Decoder) DecodeIntoFloat32(data []byte, output []float32, frameSize int) (int, error) {
	n, err := d.prepare(data, frameSize)
	if err != nil {
		return 0, err
	}
	needed := n * d.outputChannels
	if len(output) < needed {
		return 0, ErrBufferTooSmall
	}
	if err := decodeStreams(d, len(data) == 0, n, d.scratch.PCM, output[:needed], &float32Format); err != nil {
		return 0, err
	}
	return n, nil
}

// DecodeToInt16 returns newly allocated interleaved signed 16-bit PCM.
// frameSize is the maximum number of samples per channel at SampleRate; requests
// above 120 ms are capped. A packet returns its actual duration, and nil or empty
// data requests PLC for the capped frameSize.
func (d *Decoder) DecodeToInt16(data []byte, frameSize int) ([]int16, error) {
	n, err := d.prepare(data, frameSize)
	if err != nil {
		return nil, err
	}
	output := make([]int16, n*d.outputChannels)
	if err := decodeStreams(d, len(data) == 0, n, d.int16Buffer(n), output, &int16Format); err != nil {
		return nil, err
	}
	return output, nil
}

// DecodeToInt24 returns newly allocated interleaved signed 24-bit PCM stored
// right-justified in int32 values. frameSize is the maximum number of samples
// per channel at SampleRate; requests above 120 ms are capped. A packet returns
// its actual duration, and nil or empty data requests PLC for the capped
// frameSize.
func (d *Decoder) DecodeToInt24(data []byte, frameSize int) ([]int32, error) {
	n, err := d.prepare(data, frameSize)
	if err != nil {
		return nil, err
	}
	output := make([]int32, n*d.outputChannels)
	if err := decodeStreams(d, len(data) == 0, n, d.int24Buffer(n), output, &int24Format); err != nil {
		return nil, err
	}
	return output, nil
}
