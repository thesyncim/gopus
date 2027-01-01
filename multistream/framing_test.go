package multistream

import (
	"bytes"
	"encoding/hex"
	"testing"

	"github.com/thesyncim/gopus/internal/opuspacket"
)

func mustDecodeHex(t *testing.T, s string) []byte {
	t.Helper()
	data, err := hex.DecodeString(s)
	if err != nil {
		t.Fatalf("DecodeString(%q): %v", s, err)
	}
	return data
}

func buildCode2Packet(tocBase byte, frame0, frame1 []byte) []byte {
	packet := make([]byte, 1+frameLengthBytes(len(frame0))+len(frame0)+len(frame1))
	offset := 0
	packet[offset] = tocBase | 0x02
	offset++
	offset += writeFrameLength(packet[offset:], len(frame0))
	copy(packet[offset:], frame0)
	offset += len(frame0)
	copy(packet[offset:], frame1)
	return packet
}

func buildCode3VBRPacket(tocBase byte, frames ...[]byte) []byte {
	if len(frames) < 3 {
		panic("buildCode3VBRPacket needs at least 3 frames")
	}

	headerBytes := 2
	for i := 0; i < len(frames)-1; i++ {
		headerBytes += frameLengthBytes(len(frames[i]))
	}
	frameBytes := 0
	for _, frame := range frames {
		frameBytes += len(frame)
	}

	packet := make([]byte, headerBytes+frameBytes)
	offset := 0
	packet[offset] = tocBase | 0x03
	offset++
	packet[offset] = byte(len(frames)) | 0x80
	offset++
	for i := 0; i < len(frames)-1; i++ {
		offset += writeFrameLength(packet[offset:], len(frames[i]))
	}
	for _, frame := range frames {
		copy(packet[offset:], frame)
		offset += len(frame)
	}

	return packet
}

func TestSelfDelimitedPacketRoundTrip(t *testing.T) {
	tests := []struct {
		name   string
		packet []byte
	}{
		{
			name:   "code0",
			packet: append([]byte{0xF8}, []byte{1, 2, 3, 4}...),
		},
		{
			name:   "code1",
			packet: append([]byte{0xF9}, []byte{1, 2, 3, 4, 5, 6}...),
		},
		{
			name:   "code2",
			packet: buildCode2Packet(0xF8, []byte{1, 2, 3, 4, 5}, []byte{6, 7, 8}),
		},
		{
			name: "code3-vbr",
			packet: buildCode3VBRPacket(0xF8,
				[]byte{1, 2, 3},
				[]byte{4, 5, 6, 7},
				[]byte{8, 9},
			),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			parsed, err := parseOpusPacket(tc.packet, false)
			if err != nil {
				t.Fatalf("parseOpusPacket(false) error: %v", err)
			}
			if parsed.consumed != len(tc.packet) {
				t.Fatalf("parseOpusPacket(false) consumed=%d want=%d", parsed.consumed, len(tc.packet))
			}

			selfDelimited, err := makeSelfDelimitedPacket(tc.packet)
			if err != nil {
				t.Fatalf("makeSelfDelimitedPacket error: %v", err)
			}

			recovered, consumed, err := decodeSelfDelimitedPacket(selfDelimited)
			if err != nil {
				t.Fatalf("decodeSelfDelimitedPacket error: %v", err)
			}
			if consumed != len(selfDelimited) {
				t.Fatalf("decodeSelfDelimitedPacket consumed=%d want=%d", consumed, len(selfDelimited))
			}
			if !bytes.Equal(recovered, tc.packet) {
				t.Fatalf("packet mismatch after self-delimited round-trip: got=%v want=%v", recovered, tc.packet)
			}
		})
	}
}

func TestParseOpusPacketRejectsLibopusEnvelopeViolations(t *testing.T) {
	tests := []struct {
		name          string
		packet        []byte
		selfDelimited bool
	}{
		{
			name:   "code0_implicit_frame_too_large",
			packet: append([]byte{0x00}, make([]byte, opuspacket.MaxFrameBytes+1)...),
		},
		{
			name:   "code1_implicit_frame_too_large",
			packet: append([]byte{0x01}, make([]byte, (opuspacket.MaxFrameBytes+1)*2)...),
		},
		{
			name:   "code2_implicit_last_frame_too_large",
			packet: append([]byte{0x02, 1, 0xAA}, make([]byte, opuspacket.MaxFrameBytes+1)...),
		},
		{
			name:   "code3_duration_over_120ms",
			packet: []byte{0xFB, 0x07},
		},
		{
			name:          "self_delimited_code3_duration_over_120ms",
			packet:        []byte{0xFB, 0x07, 0x00},
			selfDelimited: true,
		},
		{
			name:   "code3_cbr_implicit_frame_too_large",
			packet: append([]byte{0x83, 0x02}, make([]byte, (opuspacket.MaxFrameBytes+1)*2)...),
		},
		{
			name:   "code3_vbr_implicit_last_frame_too_large",
			packet: append([]byte{0x83, 0x82, 1, 0xAA}, make([]byte, opuspacket.MaxFrameBytes+1)...),
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseOpusPacket(tc.packet, tc.selfDelimited); err != ErrInvalidPacket {
				t.Fatalf("parseOpusPacket error=%v want %v", err, ErrInvalidPacket)
			}
		})
	}
}

func TestParseOpusPacketSelfDelimitedRejectsInvalidLengthFraming(t *testing.T) {
	tests := []struct {
		name   string
		packet []byte
	}{
		{
			name:   "code0_declared_length_overrun",
			packet: []byte{0xF8, 10, 0xAA},
		},
		{
			name:   "code0_truncated_two_byte_length",
			packet: []byte{0xF8, 252},
		},
		{
			name:   "code1_declared_length_overrun",
			packet: []byte{0xF9, 2, 0xAA},
		},
		{
			name:   "code2_truncated_first_length",
			packet: []byte{0xFA, 252},
		},
		{
			name:   "code2_truncated_second_length",
			packet: []byte{0xFA, 1, 252},
		},
		{
			name:   "code3_missing_frame_count",
			packet: []byte{0xFB},
		},
		{
			name:   "code3_padding_overrun",
			packet: []byte{0xFB, 0x41, 255},
		},
		{
			name:   "code3_cbr_declared_length_overrun",
			packet: []byte{0xFB, 0x01, 10, 0xAA},
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := parseOpusPacket(tc.packet, true); err != ErrInvalidPacket {
				t.Fatalf("parseOpusPacket(self-delimited) error=%v want %v", err, ErrInvalidPacket)
			}
		})
	}
}

func TestPacketDurationRejectsLibopusEnvelopeViolation(t *testing.T) {
	if _, err := PacketDuration([]byte{0xFB, 0x07}, 1); err != ErrInvalidPacket {
		t.Fatalf("PacketDuration error=%v want %v", err, ErrInvalidPacket)
	}
}

func TestParseMultistreamPacketWithSelfDelimitedCode3(t *testing.T) {
	stream0 := buildCode3VBRPacket(0xF8,
		[]byte{1, 2, 3},
		[]byte{4, 5},
		[]byte{6, 7, 8, 9},
	)
	stream1 := append([]byte{0xF8}, []byte{10, 11, 12, 13}...)

	selfDelimited0, err := makeSelfDelimitedPacket(stream0)
	if err != nil {
		t.Fatalf("makeSelfDelimitedPacket(stream0): %v", err)
	}

	data := append(selfDelimited0, stream1...)
	packets, err := parseMultistreamPacket(data, 2)
	if err != nil {
		t.Fatalf("parseMultistreamPacket: %v", err)
	}
	if len(packets) != 2 {
		t.Fatalf("packet count=%d want=2", len(packets))
	}
	if !bytes.Equal(packets[0], stream0) {
		t.Fatalf("stream0 mismatch: got=%v want=%v", packets[0], stream0)
	}
	if !bytes.Equal(packets[1], stream1) {
		t.Fatalf("stream1 mismatch: got=%v want=%v", packets[1], stream1)
	}
}

func TestSelfDelimitedPacketDropsOrdinaryPadding(t *testing.T) {
	packet := mustDecodeHex(t, "034101aa00")
	wantSelfDelimited := mustDecodeHex(t, "0001aa")
	wantRecovered := mustDecodeHex(t, "00aa")

	selfDelimited, err := makeSelfDelimitedPacket(packet)
	if err != nil {
		t.Fatalf("makeSelfDelimitedPacket: %v", err)
	}
	if !bytes.Equal(selfDelimited, wantSelfDelimited) {
		t.Fatalf("selfDelimited=%x want=%x", selfDelimited, wantSelfDelimited)
	}

	recovered, consumed, err := decodeSelfDelimitedPacket(selfDelimited)
	if err != nil {
		t.Fatalf("decodeSelfDelimitedPacket: %v", err)
	}
	if consumed != len(selfDelimited) {
		t.Fatalf("decodeSelfDelimitedPacket consumed=%d want=%d", consumed, len(selfDelimited))
	}
	if !bytes.Equal(recovered, wantRecovered) {
		t.Fatalf("recovered=%x want=%x", recovered, wantRecovered)
	}
}

func TestSelfDelimitedPacketPreservesPacketExtensions(t *testing.T) {
	packet := mustDecodeHex(t, "4b41061122330baa50deadbe")
	wantSelfDelimited := mustDecodeHex(t, "4b4106031122330baa50deadbe")

	selfDelimited, err := makeSelfDelimitedPacket(packet)
	if err != nil {
		t.Fatalf("makeSelfDelimitedPacket: %v", err)
	}
	if !bytes.Equal(selfDelimited, wantSelfDelimited) {
		t.Fatalf("selfDelimited=%x want=%x", selfDelimited, wantSelfDelimited)
	}

	recovered, consumed, err := decodeSelfDelimitedPacket(selfDelimited)
	if err != nil {
		t.Fatalf("decodeSelfDelimitedPacket: %v", err)
	}
	if consumed != len(selfDelimited) {
		t.Fatalf("decodeSelfDelimitedPacket consumed=%d want=%d", consumed, len(selfDelimited))
	}
	if !bytes.Equal(recovered, packet) {
		t.Fatalf("recovered=%x want=%x", recovered, packet)
	}
}

func TestSelfDelimitedGrowingExtensionsZeroAllocAndByteExact(t *testing.T) {
	// A long-running DRED encoder can produce a slightly larger extension
	// after the first packet has warmed the reusable framing scratch.
	lengths := []int{120, 148, 150}
	raw := make([][]byte, len(lengths))
	want := make([][]byte, len(lengths))
	for i, length := range lengths {
		payload := make([]byte, length)
		for j := range payload {
			payload[j] = byte(j*7 + 3)
		}
		buf := make([]byte, 512)
		n, err := buildOpusPacketFromFramesAndExtensions(0x78, [][]byte{{1, 2, 3}}, []packetExtensionData{{ID: qextPacketExtensionID, Frame: 0, Data: payload}}, false, buf)
		if err != nil {
			t.Fatalf("build length=%d: %v", length, err)
		}
		raw[i] = buf[:n]
		want[i], err = makeSelfDelimitedPacket(raw[i])
		if err != nil {
			t.Fatalf("reference length=%d: %v", length, err)
		}
	}

	var scratch packetScratch
	dst := make([]byte, 512)
	if _, err := makeSelfDelimitedPacketInto(&scratch, dst, raw[0]); err != nil {
		t.Fatalf("warm short extension: %v", err)
	}
	for i := 1; i < len(raw); i++ {
		// AllocsPerRun calls its closure once for warmup. Skip that call so
		// the first larger extension is the measured operation.
		measured := false
		allocs := testing.AllocsPerRun(1, func() {
			if !measured {
				measured = true
				return
			}
			n, err := makeSelfDelimitedPacketInto(&scratch, dst, raw[i])
			if err != nil || !bytes.Equal(dst[:n], want[i]) {
				t.Fatalf("length=%d framed=%x want=%x error=%v", lengths[i], dst[:n], want[i], err)
			}
		})
		if allocs != 0 {
			t.Fatalf("extension growth %d->%d allocated %.0f objects", lengths[i-1], lengths[i], allocs)
		}
	}
}

func TestDecodeSelfDelimitedPacketPreservesOpaqueMalformedPadding(t *testing.T) {
	packet := mustDecodeHex(t, "4b4102112233ffff")
	selfDelimited := mustDecodeHex(t, "4b410203112233ffff")

	recovered, consumed, err := decodeSelfDelimitedPacket(selfDelimited)
	if err != nil {
		t.Fatalf("decodeSelfDelimitedPacket: %v", err)
	}
	if consumed != len(selfDelimited) {
		t.Fatalf("decodeSelfDelimitedPacket consumed=%d want=%d", consumed, len(selfDelimited))
	}
	if !bytes.Equal(recovered, packet) {
		t.Fatalf("recovered=%x want=%x", recovered, packet)
	}
}

func parsePacketExtensionList(padding []byte, nbFrames int) ([]packetExtensionData, error) {
	return parsePacketExtensionListInto(nil, padding, nbFrames)
}
