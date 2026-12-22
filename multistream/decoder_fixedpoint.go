//go:build gopus_fixed_point

package multistream

type decoderFixedFields struct {
	fixedOutput []int32
}

// DecodeToResFixed decodes a packet to interleaved opus_res samples in
// gopus_fixed_point builds. The returned slice aliases decoder scratch and is
// overwritten by the next successful DecodeToResFixed or DecodePLCToResFixed
// call. handled is false when frameSize is not positive or a projection matrix
// is set.
func (d *Decoder) DecodeToResFixed(data []byte, frameSize int) ([]int32, bool, error) {
	if len(data) == 0 {
		return d.DecodePLCToResFixed(frameSize)
	}
	if frameSize <= 0 || d.projectionActive() {
		return nil, false, nil
	}
	return d.decodeRes(data, frameSize)
}

// DecodePLCToResFixed conceals a loss request in the fixed-point domain and
// returns interleaved opus_res samples. frameSize must be a positive multiple
// of 2.5 ms and at most 120 ms; otherwise handled is false. The returned slice
// aliases decoder scratch and is overwritten by the next successful call to
// DecodeToResFixed or DecodePLCToResFixed.
func (d *Decoder) DecodePLCToResFixed(frameSize int) ([]int32, bool, error) {
	if frameSize <= 0 || frameSize%(int(d.sampleRate)/400) != 0 || frameSize > d.maxFrameSize() || d.projectionActive() {
		return nil, false, nil
	}
	return d.decodeRes(nil, frameSize)
}

// decodeRes decodes one request as opus_res. ENABLE_RES24 defines RES2INT24 as
// the identity, so the 24-bit output of a stream is its opus_res output.
func (d *Decoder) decodeRes(data []byte, frameSize int) ([]int32, bool, error) {
	n, err := d.prepare(data, frameSize)
	if err != nil {
		return nil, false, err
	}
	needed := n * d.outputChannels
	d.resFixedBuffer(needed)
	if err := decodeStreams(d, len(data) == 0, n, d.int24Buffer(n), d.fixedOutput, &int24Format); err != nil {
		return nil, false, err
	}
	return d.fixedOutput, true, nil
}

func (d *Decoder) resFixedBuffer(n int) {
	if cap(d.fixedOutput) < n {
		d.fixedOutput = make([]int32, n)
	}
	d.fixedOutput = d.fixedOutput[:n]
}

// ReserveResFixed sizes the buffers of DecodeToResFixed and DecodePLCToResFixed
// for 120 ms, so that neither allocates.
func (d *Decoder) ReserveResFixed() {
	d.resFixedBuffer(d.maxFrameSize() * d.outputChannels)
	d.int24Buffer(d.maxFrameSize())
}
