package multistream

import "github.com/thesyncim/gopus/internal/opuspacket"

// parseMultistreamPacket returns the packets of the streams in standard framing.
func parseMultistreamPacket(data []byte, numStreams int) ([][]byte, error) {
	if numStreams < 1 || numStreams > 255 {
		return nil, ErrInvalidStreamCount
	}
	packets := make([][]byte, numStreams)
	for i := range packets {
		if len(data) == 0 {
			return nil, ErrPacketTooShort
		}
		if i == numStreams-1 {
			if _, err := parseOpusPacket(data, false); err != nil {
				return nil, err
			}
			packets[i] = data
			break
		}
		packet, consumed, err := decodeSelfDelimitedPacket(data)
		if err != nil {
			return nil, err
		}
		packets[i] = packet
		data = data[consumed:]
	}
	return packets, nil
}

// decodeSelfDelimitedPacket reframes the self-delimited packet at the start of
// data into standard form and returns it with the number of bytes consumed.
func decodeSelfDelimitedPacket(data []byte) ([]byte, int, error) {
	parsed, err := parseOpusPacket(data, true)
	if err != nil {
		return nil, 0, err
	}

	dst := make([]byte, parsed.consumed)
	n, err := buildOpusPacketFromFramesAndPadding(parsed.tocBase, parsed.frames, parsed.padding, false, dst)
	if err != nil {
		return nil, 0, err
	}
	return dst[:n], parsed.consumed, nil
}

// parseOpusPacket parses one Opus packet from data.
// If selfDelimited is true, data may contain trailing bytes for subsequent
// packets and this function consumes exactly one self-delimited packet.
func parseOpusPacket(data []byte, selfDelimited bool) (parsedOpusPacket, error) {
	return parseOpusPacketInto(nil, data, selfDelimited)
}

func buildOpusPacketFromFramesAndPadding(tocBase byte, frames [][]byte, padding []byte, selfDelimited bool, dst []byte) (int, error) {
	return buildOpusPacketFromFramesAndPaddingInto(nil, tocBase, frames, padding, selfDelimited, dst)
}

// getFrameDuration returns the packet duration in samples at 48 kHz, or 0 if the
// packet is malformed.
func getFrameDuration(packet []byte) int {
	parsed, err := parseOpusPacket(packet, false)
	if err != nil {
		return 0
	}
	return opuspacket.ParseTOC(packet[0]).FrameSize * len(parsed.frames)
}
