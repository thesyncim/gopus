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

	frames []byte           // the coded frames, back to back
	sizes  [MaxFrames]int16 // their sizes in bytes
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
	known := 0        // bytes of the frames before the last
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
		p.sizes[0] = int16(n)
		known = n
	case 3:
		offset = 2
		if data[1]&0x40 != 0 {
			if offset, padding, err = ParseCode3Padding(data, offset); err != nil {
				return 0, err
			}
		}
		if sameSize = data[1]&0x80 == 0; sameSize {
			break
		}
		for i := range count - 1 {
			n, bytesRead, err := ParseFrameLength(data, offset)
			if err != nil {
				return 0, err
			}
			offset += bytesRead
			p.sizes[i] = int16(n)
			known += n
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
		for i := range count - 1 {
			p.sizes[i] = int16(last)
		}
		known = last * (count - 1)
	}
	p.sizes[count-1] = int16(last)

	end := offset + known + last
	size := end + padding
	if size > len(data) {
		return 0, ErrInvalidPacket
	}
	p.TOC = toc
	p.FrameCount = count
	p.Size = size - sizeBytes
	p.Padding = data[end:size]
	p.frames = data[offset:end]
	return size, nil
}

// Frame returns the coded data of frame i.
func (p *Packet) Frame(i int) []byte {
	start := 0
	for _, size := range p.sizes[:i] {
		start += int(size)
	}
	return p.frames[start : start+int(p.sizes[i])]
}
