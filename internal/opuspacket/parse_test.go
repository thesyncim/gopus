package opuspacket

import (
	"bytes"
	"testing"
)

func TestPacketFrameBoundaries(t *testing.T) {
	// A 120 ms packet can contain 48 maximum-length 2.5 ms frames.
	// The relative offset of the last frame exceeds a signed 16-bit index.
	for _, vbr := range []bool{false, true} {
		data := []byte{0x83, MaxFrames}
		if vbr {
			data[1] |= 0x80
			for range MaxFrames - 1 {
				data = append(data, 255, 255)
			}
		}
		start := len(data)
		for i := range MaxFrames {
			data = append(data, bytes.Repeat([]byte{byte(i)}, MaxFrameBytes)...)
		}
		var packet Packet
		n, err := packet.Parse(data, false)
		if err != nil || n != len(data) || packet.FrameCount != MaxFrames {
			t.Fatalf("vbr=%t: Parse = %d, %v, frames = %d", vbr, n, err, packet.FrameCount)
		}
		for i := MaxFrames - 1; i >= 0; i-- {
			frame := packet.Frame(i)
			if len(frame) != MaxFrameBytes || cap(frame) != len(frame) || &frame[0] != &data[start+i*MaxFrameBytes] {
				t.Fatalf("vbr=%t: frame %d does not span exactly its input bytes", vbr, i)
			}
		}
	}
}

func TestPacketSelfDelimitedPaddingAndReuse(t *testing.T) {
	// Three VBR frames (2, 0, 252 bytes), two padding bytes, then a
	// separate code-0 packet. The last size takes two bytes on the wire.
	data := []byte{0x83, 0xc3, 2, 2, 0, 252, 0, 0xaa, 0xbb}
	data = append(data, make([]byte, 252)...)
	data = append(data, 0xcc, 0xdd, 0xf8, 0xee)
	var packet Packet
	n, err := packet.Parse(data, true)
	if err != nil || n != len(data)-2 || packet.Size != n-2 || packet.FrameCount != 3 {
		t.Fatalf("Parse = %d, %v, standard size = %d, frames = %d", n, err, packet.Size, packet.FrameCount)
	}
	if !bytes.Equal(packet.Frame(0), []byte{0xaa, 0xbb}) || len(packet.Frame(1)) != 0 ||
		len(packet.Frame(2)) != 252 || &packet.Frame(2)[0] != &data[9] {
		t.Fatal("incorrect VBR frame boundaries")
	}
	if !bytes.Equal(packet.Padding, []byte{0xcc, 0xdd}) || cap(packet.Padding) != 2 {
		t.Fatalf("padding = %x, cap = %d", packet.Padding, cap(packet.Padding))
	}
	if _, err := packet.Parse(data[:n-1], true); err == nil {
		t.Fatal("accepted truncated padding")
	}
	if _, err := packet.Parse(data[n:], false); err != nil || packet.FrameCount != 1 ||
		len(packet.Padding) != 0 || !bytes.Equal(packet.Frame(0), []byte{0xee}) {
		t.Fatalf("second packet after parser reuse: %v", err)
	}
}
