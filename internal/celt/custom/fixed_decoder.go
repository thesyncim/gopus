//go:build gopus_custom_modes && gopus_fixed_point && !gopus_qext

package custom

import "github.com/thesyncim/gopus/internal/fixedpoint"

type fixedCustomDecoderState struct {
	dec      *fixedpoint.CELTDecoder
	channels int
	res      []int32
	floatPCM []float32
	shortPCM []int16
}

func newFixedCustomDecoder(mode *CustomMode, channels int) (fixedCustomDecoder, error) {
	if !fixedCustomModeSupported(mode) {
		return nil, ErrFixedCustomModeUnsupported
	}
	dec := fixedpoint.NewCELTDecoder(channels)
	if !mode.isStandard {
		dec = fixedpoint.NewCELTDecoderCustom(channels, fixedCustomModeConfig(mode))
		if dec == nil {
			return nil, ErrFixedCustomModeUnsupported
		}
	}
	n := channels * mode.FrameSize
	return &fixedCustomDecoderState{
		dec: dec, channels: channels,
		res: make([]int32, n), floatPCM: make([]float32, n), shortPCM: make([]int16, n),
	}, nil
}

func (s *fixedCustomDecoderState) reset() { s.dec.Reset() }

func (s *fixedCustomDecoderState) setEndBand(end int) { s.dec.SetBandRange(0, end) }

func (s *fixedCustomDecoderState) setQEXTPayload([]byte) {}

func (s *fixedCustomDecoderState) finalRange() uint32 { return s.dec.FinalRange() }

func (s *fixedCustomDecoderState) decodeRes(data []byte, frameSize, codedChannels int) ([]int32, error) {
	res := s.res[:frameSize*s.channels]
	if got := s.dec.DecodeWithECChannels(data, frameSize, codedChannels, res); got != frameSize {
		return nil, ErrBadArg
	}
	return res, nil
}

func (s *fixedCustomDecoderState) decodeFloat(data []byte, frameSize, codedChannels int) ([]float32, error) {
	res, err := s.decodeRes(data, frameSize, codedChannels)
	if err != nil {
		return nil, err
	}
	pcm := s.floatPCM[:len(res)]
	for i, sample := range res {
		pcm[i] = float32(sample) * (1.0 / 32768.0 / 256.0)
	}
	return pcm, nil
}

func (s *fixedCustomDecoderState) decodeShort(data []byte, frameSize, codedChannels int) ([]int16, error) {
	res, err := s.decodeRes(data, frameSize, codedChannels)
	if err != nil {
		return nil, err
	}
	pcm := s.shortPCM[:len(res)]
	for i, sample := range res {
		pcm[i] = fixedpoint.Res2Int16(sample)
	}
	return pcm, nil
}
