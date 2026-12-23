package streamdec

import (
	"github.com/thesyncim/gopus/internal/arena"
	"github.com/thesyncim/gopus/internal/celt"
	"github.com/thesyncim/gopus/internal/rangecoding"
	"github.com/thesyncim/gopus/internal/silk"
)

// Scratch holds the working buffers a Decoder needs only while one call runs.
// Nothing in it survives a call, so the streams of a multistream decoder, which
// decode one after another, share a single Scratch.
type Scratch struct {
	// PCM receives the decoded packet when the caller's buffer cannot take
	// float32 samples directly.
	PCM []float32

	transition []float32 // pcm_transition: 5 ms of the previous mode's concealment
	redundant  []float32 // redundant_audio: 5 ms CELT redundancy frame
	silkPLC    []float32 // 10 ms SILK concealment for shorter requests
	hybridSILK []float32 // 20 ms Hybrid lowband at the API rate

	silk         *silk.DecodeWorkspace
	celt         celt.DecodeWorkspace
	rangeDecoder rangecoding.Decoder
	scratchFixedFields
	scratchOSCEFields
	buf arena.Bump[float32]
}

// Init sizes the buffers for decoders of at most the given channel count at
// sampleRate, with room for pcmSamples samples per channel in PCM. It returns
// ErrInvalidMaxPacketSamples when the total length does not fit.
func (s *Scratch) Init(sampleRate, channels, pcmSamples int) error {
	transLen := max(48000, sampleRate) / 200 * channels // 5 ms in the largest configured CELT geometry.
	silkPLCLen := sampleRate / 100 * channels
	hybridLen := max(48000, sampleRate) / 50 * channels

	// Bound the element count by the largest length whose byte size fits in int.
	maxElements := int(^uint(0)>>1) / 4
	if pcmSamples > (maxElements-2*transLen-silkPLCLen-hybridLen)/channels {
		return ErrInvalidMaxPacketSamples
	}
	pcmLen := pcmSamples * channels
	s.buf.Ensure(pcmLen + 2*transLen + silkPLCLen + hybridLen)
	s.PCM = s.buf.AllocN(pcmLen)
	s.transition = s.buf.AllocN(transLen)
	s.redundant = s.buf.AllocN(transLen)
	s.silkPLC = s.buf.AllocN(silkPLCLen)
	s.hybridSILK = s.buf.AllocN(hybridLen)
	s.silk = silk.NewDecodeWorkspace(sampleRate)
	s.celt.Reserve(sampleRate, channels)
	s.initFixed(sampleRate, channels, pcmSamples)
	return nil
}

func (s *Scratch) ensurePCM(needed int) {
	if cap(s.PCM) < needed {
		s.PCM = make([]float32, needed)
		return
	}
	s.PCM = s.PCM[:needed]
}
