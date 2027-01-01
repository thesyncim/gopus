package multistream

import (
	"errors"

	"github.com/thesyncim/gopus/internal/opuspacket"
)

// Errors for multistream packet parsing.
var (
	// ErrPacketTooShort indicates insufficient data in the multistream packet.
	ErrPacketTooShort = errors.New("multistream: packet too short")

	// ErrInvalidPacket indicates malformed Opus packet framing.
	ErrInvalidPacket = errors.New("multistream: invalid packet framing")

	// ErrDurationMismatch indicates streams have different frame durations.
	ErrDurationMismatch = errors.New("multistream: streams have different frame durations")

	// ErrInvalidStreamCount indicates a stream count outside 1..255.
	ErrInvalidStreamCount = errors.New("multistream: invalid stream count (must be 1-255)")
)

// splitMultistreamPacket validates the packets of all streams, checks that they
// share one legal duration (at most 120 ms), and returns that duration in samples
// per channel at sampleRate. When supplied, offsets holds numStreams+1 slice
// indexes so the decoder can locate each packet without saving the input.
func splitMultistreamPacket(offsets []int, data []byte, numStreams, sampleRate int) (int, error) {
	if numStreams < 1 || numStreams > 255 {
		return 0, ErrInvalidStreamCount
	}
	offset, duration := 0, 0
	var packet opuspacket.Packet
	for i := range numStreams {
		if offset == len(data) {
			return 0, ErrPacketTooShort
		}
		selfDelimited := i < numStreams-1
		size, err := packet.Parse(data[offset:], selfDelimited)
		if err != nil {
			return 0, framingError(err, selfDelimited)
		}
		streamDuration := opuspacket.SamplesPerFrame(data[offset], sampleRate) * packet.FrameCount
		if i == 0 {
			duration = streamDuration
		} else if streamDuration != duration {
			return 0, ErrDurationMismatch
		}
		if offsets != nil {
			offsets[i] = offset
		}
		offset += size
	}
	if duration*25 > sampleRate*3 {
		return 0, ErrInvalidPacket
	}
	if offsets != nil {
		offsets[numStreams] = offset
	}
	return duration, nil
}

// PacketDuration returns the common packet duration for a multistream packet in
// 48 kHz samples per channel. numStreams must be in 1..255.
func PacketDuration(data []byte, numStreams int) (int, error) {
	return splitMultistreamPacket(nil, data, numStreams, 48000)
}

// PacketDurationAtRate returns the common packet duration in samples per
// channel at sampleRate, matching opus_packet_get_nb_samples(). numStreams
// must be in 1..255.
func PacketDurationAtRate(data []byte, numStreams, sampleRate int) (int, error) {
	return splitMultistreamPacket(nil, data, numStreams, sampleRate)
}

// PacketDurationAtRate returns the duration of a packet for this decoder in
// samples per channel at its sample rate.
func (d *Decoder) PacketDurationAtRate(data []byte) (int, error) {
	return splitMultistreamPacket(nil, data, d.streams, int(d.sampleRate))
}
