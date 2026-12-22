package streamdec

// PLCDecodeState describes the stream a loss call conceals. UseDecoderState
// follows the live decoder state (libopus opus_decode_frame with data == NULL)
// instead of Mode, Bandwidth and PacketStereo.
type PLCDecodeState struct {
	PacketFrameSize int
	Mode            Mode
	Bandwidth       Bandwidth
	PacketStereo    bool
	UseDecoderState bool
}

// plcOutputFrameSize returns the per-channel frame size requested for PLC/FEC
// concealment, derived from the output buffer length (libopus frame_size arg).
func (d *Decoder) plcOutputFrameSize(pcmSampleCount int) (int, error) {
	return d.requestedOutputFrameSize(pcmSampleCount)
}

func (d *Decoder) requestedOutputFrameSize(sampleCount int) (int, error) {
	if d.channels <= 0 {
		return 0, ErrInvalidChannels
	}
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	if sampleCount < channels {
		return 0, ErrBufferTooSmall
	}
	if sampleCount%channels != 0 {
		return 0, ErrInvalidFrameSize
	}
	frameSize := sampleCount / channels
	if frameSize <= 0 {
		return 0, ErrBufferTooSmall
	}
	quantum := sampleRate / 400
	if quantum <= 0 || frameSize%quantum != 0 {
		return 0, ErrInvalidFrameSize
	}
	return frameSize, nil
}

func nextPLCChunkSamples(sampleRate int, mode Mode, remaining int) int {
	if sampleRate <= 0 || remaining <= 0 {
		return 0
	}
	f20 := sampleRate / 50
	f10 := f20 / 2
	f5 := f10 / 2
	if remaining >= f20 {
		return f20
	}
	if remaining > f10 {
		return f10
	}
	if mode != ModeSILK && remaining > f5 && remaining < f10 {
		return f5
	}
	return remaining
}

func (d *Decoder) decodePLCChunksInto(out []float32, frameSize int, state PLCDecodeState) (int, error) {
	channels := int(d.channels)
	sampleRate := int(d.sampleRate)
	if frameSize <= 0 {
		frameSize = state.PacketFrameSize
	}
	if frameSize <= 0 {
		frameSize = sampleRate / 50
	}
	needed := frameSize * channels
	if len(out) < needed {
		return 0, ErrBufferTooSmall
	}

	remaining := frameSize
	offset := 0
	chunkRate := 48000
	if state.Mode == ModeSILK || state.Mode == ModeCELT || state.Mode == ModeHybrid {
		chunkRate = sampleRate
	}
	for remaining > 0 {
		chunk := nextPLCChunkSamples(chunkRate, state.Mode, remaining)
		if chunk <= 0 {
			break
		}
		n, err := d.decodeOpusFrameIntoWithStatePolicy(
			out[offset*channels:],
			nil,
			chunk,
			state.PacketFrameSize,
			state.Mode,
			state.Bandwidth,
			state.PacketStereo,
			state.UseDecoderState,
		)
		if err != nil {
			return 0, err
		}
		if n == 0 {
			break
		}
		offset += n
		remaining -= n
	}

	return frameSize, nil
}
