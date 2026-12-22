package gopus

import (
	"github.com/thesyncim/gopus/internal/opuspacket"
	"github.com/thesyncim/gopus/types"
)

type Mode = types.Mode

// Bandwidth is an alias for types.Bandwidth representing the audio bandwidth.
type Bandwidth = types.Bandwidth

// Opus coding modes, re-exported from the types package. Each TOC configuration
// (0-31) maps to exactly one mode per RFC 6716 Section 3.1.
const (
	// ModeSILK is the SILK-only mode, used for speech (TOC configs 0-11).
	ModeSILK = types.ModeSILK
	// ModeHybrid is the hybrid SILK+CELT mode, used for wideband speech and
	// music (TOC configs 12-15).
	ModeHybrid = types.ModeHybrid
	// ModeCELT is the CELT-only mode, used for music and low delay (TOC configs
	// 16-31).
	ModeCELT = types.ModeCELT
)

// Opus audio bandwidths, re-exported from the types package. The bandwidth sets
// the upper edge of the coded spectrum; each is paired with a nominal internal
// sample rate.
const (
	// BandwidthNarrowband covers audio up to 4 kHz (8 kHz internal rate).
	BandwidthNarrowband = types.BandwidthNarrowband
	// BandwidthMediumband covers audio up to 6 kHz (12 kHz internal rate).
	BandwidthMediumband = types.BandwidthMediumband
	// BandwidthWideband covers audio up to 8 kHz (16 kHz internal rate).
	BandwidthWideband = types.BandwidthWideband
	// BandwidthSuperwideband covers audio up to 12 kHz (24 kHz internal rate).
	BandwidthSuperwideband = types.BandwidthSuperwideband
	// BandwidthFullband covers audio up to 20 kHz (48 kHz internal rate).
	BandwidthFullband = types.BandwidthFullband
)

// TOC represents the parsed Table of Contents byte from an Opus packet.
type TOC struct {
	Config    uint8     // Configuration 0-31
	Mode      Mode      // Derived from config
	Bandwidth Bandwidth // Derived from config
	FrameSize int       // Frame size in samples at 48kHz
	Stereo    bool      // True if stereo
	FrameCode uint8     // Code 0-3
}

// GenerateTOC packs a configuration, channel flag, and frame-count code into
// a TOC byte.
// config contributes its low five bits, and frameCode contributes its low two bits:
//
//	0: 1 frame
//	1: 2 equal-sized frames
//	2: 2 different-sized frames
//	3: frame count is encoded in the packet
//
// The function masks these fields; it does not validate their values.
func GenerateTOC(config uint8, stereo bool, frameCode uint8) byte {
	toc := (config & 0x1F) << 3
	if stereo {
		toc |= 0x04
	}
	toc |= frameCode & 0x03
	return toc
}

// ConfigFromParams returns the TOC configuration index for mode, bandwidth,
// and frameSize.
// frameSize is measured in samples at 48 kHz. It returns -1 when the combination
// does not appear in the Opus configuration table.
func ConfigFromParams(mode Mode, bandwidth Bandwidth, frameSize int) int {
	return opuspacket.ConfigFor(mode, bandwidth, frameSize)
}

// ValidConfig returns true if the configuration index is valid.
func ValidConfig(config uint8) bool {
	return config < 32
}

// ParseTOC decodes the configuration, channel flag, and frame-count code in b.
// Every byte value has a TOC interpretation; the returned FrameSize is in
// samples at 48 kHz.
func ParseTOC(b byte) TOC {
	return TOC(opuspacket.ParseTOC(b))
}

func packetSamplesPerFrameAtRate(data []byte, sampleRate int) (int, error) {
	if len(data) < 1 {
		return 0, ErrPacketTooShort
	}
	return opuspacket.SamplesPerFrame(data[0], sampleRate), nil
}

func packetFrameCountLibopus(data []byte) (int, error) {
	if len(data) < 1 {
		return 0, ErrPacketTooShort
	}
	count := data[0] & 0x3
	if count == 0 {
		return 1, nil
	}
	if count != 3 {
		return 2, nil
	}
	if len(data) < 2 {
		return 0, ErrPacketTooShort
	}
	return int(data[1] & 0x3F), nil
}

func packetSamplesAtRate(data []byte, sampleRate int) (int, error) {
	count, err := packetFrameCountLibopus(data)
	if err != nil {
		return 0, err
	}
	frameSize, err := packetSamplesPerFrameAtRate(data, sampleRate)
	if err != nil {
		return 0, err
	}
	samples := count * frameSize
	if samples*25 > sampleRate*3 {
		return 0, ErrInvalidPacket
	}
	return samples, nil
}

const maxOpusFrameBytes = opuspacket.MaxFrameBytes

// Errors returned by packet parsing functions.
var (
	// ErrPacketTooShort indicates the packet is missing bytes required to parse
	// its TOC, frame-count, length, or padding fields.
	ErrPacketTooShort = opuspacket.ErrTooShort
	// ErrInvalidFrameCount indicates a code 3 packet declared a frame count
	// outside the valid 1-48 range (RFC 6716 Section 3.2.5).
	ErrInvalidFrameCount = opuspacket.ErrInvalidFrameCount
	// ErrInvalidPacket indicates the packet violates the RFC 6716 framing rules,
	// for example inconsistent frame lengths or a total duration above 120 ms.
	ErrInvalidPacket = opuspacket.ErrInvalidPacket
)

// PacketInfo describes an Opus packet's TOC and frame layout.
type PacketInfo struct {
	TOC        TOC   // Parsed TOC byte.
	FrameCount int   // Number of frames in the packet.
	FrameSizes []int // Frame payload sizes in bytes, excluding headers and padding.
	Padding    int   // Trailing padding bytes; nonzero only for code 3 packets.
	TotalSize  int   // Complete packet size in bytes, including headers and padding.
}

// ParsePacket parses a complete Opus packet and returns its frame layout.
// FrameSizes contains payload lengths in packet order; packet headers and
// trailing padding are reported separately. It returns an error for truncated,
// malformed, overlong, or over-duration packets.
func ParsePacket(data []byte) (PacketInfo, error) {
	return parsePacketInto(data, nil)
}

// parsePacketInto shares framing validation between ParsePacket and the
// repacketizer. A supplied scratch array receives frame lengths; with no
// scratch, it allocates FrameSizes at the same validated points as ParsePacket.
func parsePacketInto(data []byte, scratch *[maxRepacketizerFrames]int) (PacketInfo, error) {
	if len(data) < 1 {
		return PacketInfo{}, ErrPacketTooShort
	}

	toc := ParseTOC(data[0])
	info := PacketInfo{TOC: toc, TotalSize: len(data)}

	switch toc.FrameCode {
	case 0:
		// Code 0: One frame
		if len(data)-1 > maxOpusFrameBytes {
			return PacketInfo{}, ErrInvalidPacket
		}
		info.FrameCount = 1
		info.FrameSizes = packetFrameSizes(scratch, info.FrameCount)
		info.FrameSizes[0] = len(data) - 1

	case 1:
		// Code 1: Two equal-sized frames
		frameDataLen := len(data) - 1
		if frameDataLen%2 != 0 {
			return PacketInfo{}, ErrInvalidPacket
		}
		frameSize := frameDataLen / 2
		if frameSize > maxOpusFrameBytes {
			return PacketInfo{}, ErrInvalidPacket
		}
		info.FrameCount = 2
		info.FrameSizes = packetFrameSizes(scratch, info.FrameCount)
		info.FrameSizes[0], info.FrameSizes[1] = frameSize, frameSize

	case 2:
		// Code 2: Two frames with different sizes
		if len(data) < 2 {
			return PacketInfo{}, ErrPacketTooShort
		}
		frame1Len, bytesRead, err := opuspacket.ParseFrameLength(data, 1)
		if err != nil {
			return PacketInfo{}, err
		}
		headerLen := 1 + bytesRead
		frame2Len := len(data) - headerLen - frame1Len
		if frame2Len < 0 {
			return PacketInfo{}, ErrInvalidPacket
		}
		if frame2Len > maxOpusFrameBytes {
			return PacketInfo{}, ErrInvalidPacket
		}
		info.FrameCount = 2
		info.FrameSizes = packetFrameSizes(scratch, info.FrameCount)
		info.FrameSizes[0], info.FrameSizes[1] = frame1Len, frame2Len

	case 3:
		// Code 3: Arbitrary number of frames
		if len(data) < 2 {
			return PacketInfo{}, ErrPacketTooShort
		}
		frameCountByte := data[1]
		vbr := (frameCountByte & 0x80) != 0
		hasPadding := (frameCountByte & 0x40) != 0
		frameCount := int(frameCountByte & 0x3F)

		if frameCount == 0 || frameCount > maxRepacketizerFrames {
			return PacketInfo{}, ErrInvalidFrameCount
		}
		if toc.FrameSize*frameCount > maxRepacketizerDuration48k {
			return PacketInfo{}, ErrInvalidPacket
		}

		offset := 2
		padding := 0

		// Parse padding if present
		if hasPadding {
			var err error
			offset, padding, err = opuspacket.ParseCode3Padding(data, offset)
			if err != nil {
				return PacketInfo{}, err
			}
		}
		info.FrameCount = frameCount
		info.FrameSizes = packetFrameSizes(scratch, frameCount)
		info.Padding = padding

		if vbr {
			// VBR: Parse each frame length (except last)
			totalFrameLen := 0
			for i := 0; i < frameCount-1; i++ {
				frameLen, bytesRead, err := opuspacket.ParseFrameLength(data, offset)
				if err != nil {
					return PacketInfo{}, err
				}
				info.FrameSizes[i] = frameLen
				totalFrameLen += frameLen
				offset += bytesRead
			}
			// Last frame is remainder
			lastFrameLen := len(data) - offset - padding - totalFrameLen
			if lastFrameLen < 0 {
				return PacketInfo{}, ErrInvalidPacket
			}
			if lastFrameLen > maxOpusFrameBytes {
				return PacketInfo{}, ErrInvalidPacket
			}
			info.FrameSizes[frameCount-1] = lastFrameLen
		} else {
			// CBR: Parse single frame length, all frames are same size
			// For CBR, no frame lengths are encoded. All frames share the
			// remaining bytes (minus padding) equally.
			frameDataLen := len(data) - offset - padding
			if frameDataLen < 0 {
				return PacketInfo{}, ErrInvalidPacket
			}
			if frameDataLen%frameCount != 0 {
				return PacketInfo{}, ErrInvalidPacket
			}
			frameLen := frameDataLen / frameCount
			if frameLen > maxOpusFrameBytes {
				return PacketInfo{}, ErrInvalidPacket
			}
			for i := range frameCount {
				info.FrameSizes[i] = frameLen
			}
		}
	}

	return info, nil
}

func packetFrameSizes(scratch *[maxRepacketizerFrames]int, frameCount int) []int {
	if scratch == nil {
		return make([]int, frameCount)
	}
	return scratch[:frameCount]
}

func lastMultistreamPacketOffset(src []byte, length, numStreams int) (int, error) {
	offset := 0
	for s := 0; s < numStreams-1; s++ {
		_, _, consumed, err := parseSelfDelimitedPacket(src[offset:length])
		if err != nil {
			return 0, err
		}
		offset += consumed
	}
	if offset >= length {
		return 0, ErrInvalidPacket
	}
	return offset, nil
}

func decodeMultistreamPacket(src []byte, srcOffset, length int, selfDelimited bool) ([]byte, int, error) {
	if selfDelimited {
		return decodeSelfDelimitedPacket(src[srcOffset:length])
	}
	if srcOffset >= length {
		return nil, 0, ErrInvalidPacket
	}
	return src[srcOffset:length], length - srcOffset, nil
}

// MultistreamPacketPad pads the final stream packet in a multistream packet
// in place.
// length is the current packet length in bytes, newLen is the target length in
// bytes, and numStreams is the number of constituent Opus streams. The input
// slice must contain length bytes and have capacity for newLen bytes. If its
// original length is shorter, reslice the caller's slice to newLen after success.
func MultistreamPacketPad(data []byte, length, newLen, numStreams int) error {
	if numStreams < 1 || length < 1 || newLen < length {
		return ErrInvalidArgument
	}
	if length > len(data) {
		return ErrInvalidArgument
	}
	if newLen > cap(data) {
		return ErrBufferTooSmall
	}
	if newLen == length {
		return nil
	}

	offset, err := lastMultistreamPacketOffset(data, length, numStreams)
	if err != nil {
		return err
	}

	data = data[:newLen]
	lastOldLen := length - offset
	lastNewLen := lastOldLen + (newLen - length)
	return PacketPad(data[offset:], lastOldLen, lastNewLen)
}

// MultistreamPacketUnpad removes padding from every stream in a multistream packet
// in place and returns the new packet length in bytes. length is the number of
// input bytes and numStreams is the number of constituent Opus streams; all but
// the final stream packet must use self-delimited framing. data must contain
// length bytes. The function does not extend data, so len(data) must also be
// large enough for the rebuilt output.
func MultistreamPacketUnpad(data []byte, length, numStreams int) (int, error) {
	if numStreams < 1 || length < 1 || length > len(data) {
		return 0, ErrInvalidArgument
	}

	src := make([]byte, length)
	copy(src, data[:length])

	srcOffset := 0
	dstOffset := 0
	for s := range numStreams {
		selfDelimited := s < numStreams-1

		packet, consumed, err := decodeMultistreamPacket(src, srcOffset, length, selfDelimited)
		if err != nil {
			return 0, err
		}
		srcOffset += consumed

		newPacketLen, err := PacketUnpad(packet, len(packet))
		if err != nil {
			return 0, err
		}

		if selfDelimited {
			selfDelimitedPacket, err := makeSelfDelimitedPacket(packet[:newPacketLen])
			if err != nil {
				return 0, err
			}
			if dstOffset+len(selfDelimitedPacket) > len(data) {
				return 0, ErrBufferTooSmall
			}
			copy(data[dstOffset:], selfDelimitedPacket)
			dstOffset += len(selfDelimitedPacket)
			continue
		}

		if dstOffset+newPacketLen > len(data) {
			return 0, ErrBufferTooSmall
		}

		copy(data[dstOffset:], packet[:newPacketLen])
		dstOffset += newPacketLen
	}

	return dstOffset, nil
}

// PacketHasLBRR reports whether the first SILK or Hybrid frame in data carries
// the LBRR flag for in-band FEC. It returns false for CELT and when the first
// frame cannot be extracted. This is a payload probe, not full packet framing
// validation; use ParsePacket to validate the complete packet.
func PacketHasLBRR(data []byte) bool {
	if len(data) == 0 {
		return false
	}
	toc, _, err := opuspacket.FrameCount(data)
	if err != nil {
		return false
	}
	frame, err := opuspacket.FirstFrame(data, toc)
	return err == nil && opuspacket.HasLBRR(frame, toc)
}
