// Package opuspacket parses Opus packet framing (RFC 6716 Section 3) and the
// packet-extension layer carried in code-3 padding.
package opuspacket

import (
	"errors"

	"github.com/thesyncim/gopus/types"
)

const (
	// MaxFrameBytes is the largest coded frame size RFC 6716 allows.
	MaxFrameBytes = 1275
	// MaxFrames is the largest frame count a code-3 packet can carry.
	MaxFrames = 48
	// MaxDuration48k is the 120 ms packet duration limit in 48 kHz samples.
	MaxDuration48k = 5760
)

// Errors returned by packet parsing. Package gopus exports them unchanged.
var (
	ErrTooShort          = errors.New("gopus: packet too short")
	ErrInvalidFrameCount = errors.New("gopus: invalid frame count (M > 48)")
	ErrInvalidPacket     = errors.New("gopus: invalid packet structure")
)

// TOC is a parsed Table of Contents byte.
type TOC struct {
	Config    uint8           // Configuration 0-31
	Mode      types.Mode      // Derived from config
	Bandwidth types.Bandwidth // Derived from config
	FrameSize int             // Frame size in samples at 48kHz
	Stereo    bool            // True if stereo
	FrameCode uint8           // Code 0-3
}

// configEntry holds the mode, bandwidth, and frame size for a configuration.
type configEntry struct {
	Mode      types.Mode
	Bandwidth types.Bandwidth
	FrameSize int // In samples at 48kHz
}

// configTable maps configuration indices 0-31 to their properties.
// Based on RFC 6716 Section 3.1 Table.
var configTable = [32]configEntry{
	// SILK-only NB: configs 0-3 (10/20/40/60ms)
	{types.ModeSILK, types.BandwidthNarrowband, 480},  // 0: 10ms
	{types.ModeSILK, types.BandwidthNarrowband, 960},  // 1: 20ms
	{types.ModeSILK, types.BandwidthNarrowband, 1920}, // 2: 40ms
	{types.ModeSILK, types.BandwidthNarrowband, 2880}, // 3: 60ms
	// SILK-only MB: configs 4-7
	{types.ModeSILK, types.BandwidthMediumband, 480},  // 4
	{types.ModeSILK, types.BandwidthMediumband, 960},  // 5
	{types.ModeSILK, types.BandwidthMediumband, 1920}, // 6
	{types.ModeSILK, types.BandwidthMediumband, 2880}, // 7
	// SILK-only WB: configs 8-11
	{types.ModeSILK, types.BandwidthWideband, 480},  // 8
	{types.ModeSILK, types.BandwidthWideband, 960},  // 9
	{types.ModeSILK, types.BandwidthWideband, 1920}, // 10
	{types.ModeSILK, types.BandwidthWideband, 2880}, // 11
	// Hybrid SWB: configs 12-13
	{types.ModeHybrid, types.BandwidthSuperwideband, 480}, // 12: 10ms
	{types.ModeHybrid, types.BandwidthSuperwideband, 960}, // 13: 20ms
	// Hybrid FB: configs 14-15
	{types.ModeHybrid, types.BandwidthFullband, 480}, // 14
	{types.ModeHybrid, types.BandwidthFullband, 960}, // 15
	// CELT NB: configs 16-19 (2.5/5/10/20ms)
	{types.ModeCELT, types.BandwidthNarrowband, 120}, // 16: 2.5ms
	{types.ModeCELT, types.BandwidthNarrowband, 240}, // 17: 5ms
	{types.ModeCELT, types.BandwidthNarrowband, 480}, // 18: 10ms
	{types.ModeCELT, types.BandwidthNarrowband, 960}, // 19: 20ms
	// CELT WB: configs 20-23
	{types.ModeCELT, types.BandwidthWideband, 120}, // 20
	{types.ModeCELT, types.BandwidthWideband, 240}, // 21
	{types.ModeCELT, types.BandwidthWideband, 480}, // 22
	{types.ModeCELT, types.BandwidthWideband, 960}, // 23
	// CELT SWB: configs 24-27
	{types.ModeCELT, types.BandwidthSuperwideband, 120}, // 24
	{types.ModeCELT, types.BandwidthSuperwideband, 240}, // 25
	{types.ModeCELT, types.BandwidthSuperwideband, 480}, // 26
	{types.ModeCELT, types.BandwidthSuperwideband, 960}, // 27
	// CELT FB: configs 28-31
	{types.ModeCELT, types.BandwidthFullband, 120}, // 28
	{types.ModeCELT, types.BandwidthFullband, 240}, // 29
	{types.ModeCELT, types.BandwidthFullband, 480}, // 30
	{types.ModeCELT, types.BandwidthFullband, 960}, // 31
}

var tocTable = func() [256]TOC {
	var table [256]TOC
	for b := range table {
		config := uint8(b) >> 3
		entry := configTable[config]
		table[b] = TOC{
			Config:    config,
			Mode:      entry.Mode,
			Bandwidth: entry.Bandwidth,
			FrameSize: entry.FrameSize,
			Stereo:    (uint8(b) & 0x04) != 0,
			FrameCode: uint8(b) & 0x03,
		}
	}
	return table
}()

// ParseTOC decodes the configuration, channel flag, and frame-count code in b.
func ParseTOC(b byte) TOC {
	return tocTable[b]
}

// ConfigFor returns the TOC configuration index for mode, bandwidth and a frame
// size in 48 kHz samples, or -1 when the combination is not in the table.
func ConfigFor(mode types.Mode, bandwidth types.Bandwidth, frameSize int) int {
	for i, entry := range configTable {
		if entry.Mode == mode && entry.Bandwidth == bandwidth && entry.FrameSize == frameSize {
			return i
		}
	}
	return -1
}

func FrameCount(data []byte) (TOC, int, error) {
	if len(data) < 1 {
		return TOC{}, 0, ErrTooShort
	}
	toc := ParseTOC(data[0])
	switch toc.FrameCode {
	case 0:
		return toc, 1, nil
	case 1, 2:
		return toc, 2, nil
	case 3:
		if len(data) < 2 {
			return TOC{}, 0, ErrTooShort
		}
		m := int(data[1] & 0x3F)
		if m == 0 || m > 48 {
			return TOC{}, 0, ErrInvalidFrameCount
		}
		if toc.FrameSize*m > MaxDuration48k {
			return TOC{}, 0, ErrInvalidPacket
		}
		return toc, m, nil
	default:
		return TOC{}, 0, ErrInvalidPacket
	}
}

// ParseCode3Padding parses RFC 6716 Section 3.2.5 code-3 padding length bytes.
func ParseCode3Padding(data []byte, offset int) (int, int, error) {
	padding := 0
	for {
		if offset >= len(data) {
			return 0, 0, ErrTooShort
		}
		padByte := int(data[offset])
		offset++
		if padByte == 255 {
			if offset >= len(data) {
				return 0, 0, ErrTooShort
			}
			padding += 254
			if offset+padding > len(data) {
				return 0, 0, ErrInvalidPacket
			}
		} else {
			padding += padByte
			if offset+padding > len(data) {
				return 0, 0, ErrInvalidPacket
			}
			return offset, padding, nil
		}
	}
}

// ParseFrameLength parses a frame length from the packet data at the given offset.
// Per RFC 6716 Section 3.2.1, lengths < 252 use one byte, lengths >= 252 use two bytes.
// Returns the length, number of bytes read, and any error.
func ParseFrameLength(data []byte, offset int) (int, int, error) {
	if offset >= len(data) {
		return 0, 0, ErrTooShort
	}

	firstByte := int(data[offset])
	if firstByte < 252 {
		return firstByte, 1, nil
	}

	// Two-byte encoding: length = 4*secondByte + firstByte
	if offset+1 >= len(data) {
		return 0, 0, ErrTooShort
	}
	secondByte := int(data[offset+1])
	return 4*secondByte + firstByte, 2, nil
}

// ValidateFraming checks the same packet-size constraints as ParsePacket
// without materializing a FrameSizes slice. DecodeWithFEC only needs to reject
// malformed framing before it changes decoder state.
func ValidateFraming(data []byte) error {
	toc, count, err := FrameCount(data)
	if err != nil {
		return err
	}
	switch toc.FrameCode {
	case 0:
		if len(data)-1 > MaxFrameBytes {
			return ErrInvalidPacket
		}
	case 1:
		frameDataLen := len(data) - 1
		if frameDataLen%2 != 0 || frameDataLen/2 > MaxFrameBytes {
			return ErrInvalidPacket
		}
	case 2:
		if len(data) < 2 {
			return ErrTooShort
		}
		first, headerBytes, err := ParseFrameLength(data, 1)
		if err != nil {
			return err
		}
		last := len(data) - 1 - headerBytes - first
		if last < 0 || last > MaxFrameBytes {
			return ErrInvalidPacket
		}
	case 3:
		vbr := data[1]&0x80 != 0
		hasPadding := data[1]&0x40 != 0
		offset := 2
		padding := 0
		if hasPadding {
			var err error
			offset, padding, err = ParseCode3Padding(data, offset)
			if err != nil {
				return err
			}
		}
		if vbr {
			total := 0
			for range count - 1 {
				n, bytesRead, err := ParseFrameLength(data, offset)
				if err != nil {
					return err
				}
				total += n
				offset += bytesRead
			}
			last := len(data) - offset - padding - total
			if last < 0 || last > MaxFrameBytes {
				return ErrInvalidPacket
			}
		} else {
			frameDataLen := len(data) - offset - padding
			if frameDataLen < 0 || frameDataLen%count != 0 || frameDataLen/count > MaxFrameBytes {
				return ErrInvalidPacket
			}
		}
	}
	return nil
}

func SamplesPerFrame(toc byte, sampleRate int) int {
	if toc&0x80 != 0 {
		audioSize := int((toc >> 3) & 0x3)
		return (sampleRate << audioSize) / 400
	}
	if toc&0x60 == 0x60 {
		if toc&0x08 != 0 {
			return sampleRate / 50
		}
		return sampleRate / 100
	}
	audioSize := int((toc >> 3) & 0x3)
	if audioSize == 3 {
		return sampleRate * 60 / 1000
	}
	return (sampleRate << audioSize) / 100
}

// FirstFrame extracts the first Opus frame payload bytes from
// a packet. This excludes packet-level TOC and framing headers.
func FirstFrame(data []byte, toc TOC) ([]byte, error) {
	if len(data) < 1 {
		return nil, ErrTooShort
	}
	// A 1-byte code-0 or code-1 packet is a valid empty (DTX/silence) frame:
	// its first frame payload is the empty byte slice, not an error. libopus
	// opus_packet_has_lbrr reports no LBRR for it, and decode_fec falls through
	// to PLC. Codes 2 and 3 need at least their frame-count / length bytes.
	if len(data) == 1 {
		if toc.FrameCode == 0 || toc.FrameCode == 1 {
			return data[1:], nil
		}
		return nil, ErrTooShort
	}

	switch toc.FrameCode {
	case 0:
		return data[1:], nil
	case 1:
		frameDataLen := len(data) - 1
		if frameDataLen%2 != 0 {
			return nil, ErrInvalidPacket
		}
		frameLen := frameDataLen / 2
		if frameLen < 0 || 1+frameLen > len(data) {
			return nil, ErrInvalidPacket
		}
		return data[1 : 1+frameLen], nil
	case 2:
		if len(data) < 2 {
			return nil, ErrTooShort
		}
		frame1Len, bytesRead, err := ParseFrameLength(data, 1)
		if err != nil {
			return nil, err
		}
		headerLen := 1 + bytesRead
		if frame1Len < 0 || headerLen+frame1Len > len(data) {
			return nil, ErrInvalidPacket
		}
		return data[headerLen : headerLen+frame1Len], nil
	case 3:
		if len(data) < 2 {
			return nil, ErrTooShort
		}
		frameCountByte := data[1]
		vbr := (frameCountByte & 0x80) != 0
		hasPadding := (frameCountByte & 0x40) != 0
		m := int(frameCountByte & 0x3F)
		if m == 0 || m > 48 {
			return nil, ErrInvalidFrameCount
		}

		offset := 2
		padding := 0
		if hasPadding {
			var err error
			offset, padding, err = ParseCode3Padding(data, offset)
			if err != nil {
				return nil, err
			}
		}

		if vbr {
			frameDataEnd := len(data) - padding
			if frameDataEnd < offset {
				return nil, ErrInvalidPacket
			}

			frameLen := frameDataEnd - offset
			if m > 1 {
				var bytesRead int
				parsedFrameLen, bytesRead, err := ParseFrameLength(data, offset)
				if err != nil {
					return nil, err
				}
				frameLen = parsedFrameLen
				offset += bytesRead
				for i := 1; i < m-1; i++ {
					_, readN, err := ParseFrameLength(data, offset)
					if err != nil {
						return nil, err
					}
					offset += readN
				}
			}
			if frameLen < 0 || offset+frameLen > frameDataEnd {
				return nil, ErrInvalidPacket
			}
			return data[offset : offset+frameLen], nil
		}

		frameDataLen := len(data) - offset - padding
		if frameDataLen < 0 || frameDataLen%m != 0 {
			return nil, ErrInvalidPacket
		}
		frameLen := frameDataLen / m
		if frameLen < 0 || offset+frameLen > len(data)-padding {
			return nil, ErrInvalidPacket
		}
		return data[offset : offset+frameLen], nil
	default:
		return nil, ErrInvalidPacket
	}
}

// HasLBRR mirrors libopus opus_packet_has_lbrr() semantics for Opus
// frame payload bytes (first frame only).
func HasLBRR(firstFrameData []byte, toc TOC) bool {
	if toc.Mode == types.ModeCELT || len(firstFrameData) == 0 {
		return false
	}

	nbFrames := 1
	if toc.FrameSize > 960 {
		nbFrames = toc.FrameSize / 960
	}

	monoBit := 7 - nbFrames
	if monoBit < 0 {
		return false
	}
	lbrr := (firstFrameData[0] >> uint(monoBit)) & 0x1

	if toc.Stereo {
		stereoBit := 6 - 2*nbFrames
		if stereoBit >= 0 {
			lbrr |= (firstFrameData[0] >> uint(stereoBit)) & 0x1
		}
	}

	return lbrr != 0
}
