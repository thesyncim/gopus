package streamdec

import "github.com/thesyncim/gopus/internal/opusmath"

// The methods below decode into the shared Scratch, as opus_decode_native
// decodes into the buf of opus_multistream_decode_native, and hand out the
// samples in pieces. The samples are valid until the next decode of any decoder
// that shares the Scratch. selfDelimited says how data is framed: all packets of
// a multistream packet but the last are self-delimited.

// DecodeScratchFloat32 is Decode with the output left in the Scratch. frameSize
// is the packet duration, or the samples per channel to conceal.
func (d *Decoder) DecodeScratchFloat32(data []byte, selfDelimited bool, frameSize int) (int, error) {
	d.scratch.ensurePCM(frameSize * int(d.channels))
	return d.decodePublicFloat32(data, selfDelimited, d.scratch.PCM)
}

// ScratchFloat32 returns the interleaved samples [start, end) left by
// DecodeScratchFloat32. They need no conversion, so buf is not used.
func (d *Decoder) ScratchFloat32(_ []float32, start, end int) []float32 {
	return d.scratch.PCM[start:end]
}

// DecodeScratchInt16 is DecodeInt16 with the output left in the Scratch.
func (d *Decoder) DecodeScratchInt16(data []byte, selfDelimited bool, frameSize int) (int, error) {
	n, err := d.decodeScratchInteger(data, selfDelimited, frameSize, false)
	if err == nil && len(data) != 0 && !d.fixedScratchReady() {
		opusmath.PCMSoftClip(d.scratch.PCM, n, int(d.channels), d.SoftClipMem[:])
	}
	return n, err
}

// ScratchInt16 converts the interleaved samples [start, end) left by
// DecodeScratchInt16 into buf. It uses the scalar FLOAT2INT16 of the
// opus_multistream_decode copy callback, which rounds halves to even; the NEON
// kernel behind DecodeInt16 rounds them away from zero.
func (d *Decoder) ScratchInt16(buf []int16, start, end int) []int16 {
	buf = buf[:end-start]
	if !d.fixedScratchInt16(buf, start) {
		for i, sample := range d.scratch.PCM[start:end] {
			buf[i] = opusmath.Float32ToInt16(sample)
		}
	}
	return buf
}

// DecodeScratchInt24 is DecodeInt24 with the output left in the Scratch.
func (d *Decoder) DecodeScratchInt24(data []byte, selfDelimited bool, frameSize int) (int, error) {
	return d.decodeScratchInteger(data, selfDelimited, frameSize, true)
}

// ScratchInt24 converts the interleaved samples [start, end) left by
// DecodeScratchInt24 into buf.
func (d *Decoder) ScratchInt24(buf []int32, start, end int) []int32 {
	buf = buf[:end-start]
	if !d.fixedScratchInt24(buf, start) {
		float32ToInt24Slice(buf, d.scratch.PCM[start:end], len(buf), 1)
	}
	return buf
}

func (d *Decoder) decodeScratchInteger(data []byte, selfDelimited bool, frameSize int, clearSoftClip bool) (int, error) {
	d.beginFixedPacket()
	defer d.endFixedPacket()
	d.scratch.ensurePCM(frameSize * int(d.channels))
	n, err := d.decodeFramedFloat32(data, selfDelimited, d.scratch.PCM, clearSoftClip)
	if err != nil {
		return 0, err
	}
	d.fixedApplyDecodeGain(n * int(d.channels))
	d.keepFixedScratch(n * int(d.channels))
	return n, nil
}
