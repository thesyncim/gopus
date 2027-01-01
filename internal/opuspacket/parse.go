package opuspacket

// Packet is the result of parsing one Opus packet (opus_packet_parse_impl). Its
// slices alias the packet.
type Packet struct {
	TOC TOC
	// FrameCount is the number of coded frames.
	FrameCount int
	// Size is the length in bytes of the packet in standard framing.
	Size int
	// Padding is the code-3 padding region, which carries the packet extensions.
	Padding []byte

	frames []byte // the coded frames, back to back
	// Offsets are relative to frames, excluding headers and padding. Even
	// 48 frames of 1275 bytes fit in uint16. The first offset is always zero.
	offsets [MaxFrames + 1]uint16
}

// Parse parses the packet at the start of data and returns the bytes it takes.
// A self-delimited packet (RFC 6716 Appendix B) codes the size of its last frame
// and may be followed by other data; a standard packet fills data.
func (p *Packet) Parse(data []byte, selfDelimited bool) (int, error) {
	toc, count, err := FrameCount(data)
	if err != nil {
		return 0, err
	}
	offset, padding := 1, 0
	known := 0        // cumulative bytes of coded frames
	sameSize := false // the frames share one size
	switch toc.FrameCode {
	case 1:
		sameSize = true
	case 2:
		n, bytesRead, err := ParseFrameLength(data, offset)
		if err != nil {
			return 0, err
		}
		offset += bytesRead
		known = n
		p.offsets[1] = uint16(known)
	case 3:
		offset = 2
		if data[1]&0x40 != 0 {
			if offset, padding, err = ParseCode3Padding(data, offset); err != nil {
				return 0, err
			}
		}
		sameSize = data[1]&0x80 == 0
		if sameSize {
			break
		}
		for i := range count - 1 {
			n, bytesRead, err := ParseFrameLength(data, offset)
			if err != nil {
				return 0, err
			}
			offset += bytesRead
			known += n
			p.offsets[i+1] = uint16(known)
		}
	}

	var last, sizeBytes int
	if selfDelimited {
		if last, sizeBytes, err = ParseFrameLength(data, offset); err != nil {
			return 0, err
		}
		offset += sizeBytes
	} else {
		last = len(data) - offset - padding - known
		if sameSize && last > 0 {
			if last%count != 0 {
				return 0, ErrInvalidPacket
			}
			last /= count
		}
		// The size is implicit, so it can exceed the largest coded size.
		if last < 0 || last > MaxFrameBytes {
			return 0, ErrInvalidPacket
		}
	}
	if sameSize {
		for i := 1; i < count; i++ {
			known += last
			p.offsets[i] = uint16(known)
		}
	}

	known += last
	p.offsets[count] = uint16(known)
	end := offset + known
	size := end + padding
	if size > len(data) {
		return 0, ErrInvalidPacket
	}
	p.TOC = toc
	p.FrameCount = count
	p.Size = size - sizeBytes
	p.Padding = data[end:size:size]
	p.frames = data[offset:end:end]
	return size, nil
}

// Frame returns the coded data of frame i.
func (p *Packet) Frame(i int) []byte {
	start, end := p.offsets[i], p.offsets[i+1]
	return p.frames[start:end:end]
}
