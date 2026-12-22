package encoder

import "github.com/thesyncim/gopus/internal/celt"

// maxPacketFrameCount is the most frames one Encode call repacketizes: 120 ms
// of 20 ms frames.
const maxPacketFrameCount = 6

// Reserve creates the SILK and CELT encoders the application can reach (only
// CELT if celtOnly is set, for a stream the caller never codes with SILK) and
// sizes every buffer for packets of frameSize samples per channel, so that
// encoding such packets never allocates. Reserving a smaller size than before
// changes nothing.
func (e *Encoder) Reserve(frameSize int, celtOnly bool) {
	if frameSize <= 0 {
		return
	}
	fs := int(e.sampleRate)
	channels := int(e.channels)
	maxPacketBytes := e.maxOutputPacketBytes()

	if n := fs / 100 * channels; len(e.delayBuffer) == 0 {
		e.delayBuffer = make([]opusRes, n)
	}
	e.reservePCM(frameSize*channels, fs/400*channels)
	e.ensureSilkPrefill(fs / 100 * channels)
	e.ensureCELTPrefill(fs / 400 * channels)
	e.ensureFramePayload(maxPacketBytes)
	e.analyzer.reserve()
	e.reserveFixedInput(frameSize)
	if frameSize > fs/50 {
		e.resetPacketFrameScratch()
		// A repacketized packet adds a code 3 header, the frame lengths and the
		// QEXT separators.
		const maxHeaderBytes = 2 + 5*2 + 6
		e.ensurePacketScratch(maxPacketBytes + maxHeaderBytes)
	}

	if !e.lowDelay && !celtOnly {
		e.ensureSILKEncoder()
		e.silk.Reserve(fs, frameSize, maxPacketBytes)
	}
	if !e.restrictedSilkApp {
		e.ensureCELTEncoder()
		// CELT codes blocks of at most 20 ms at its 48 kHz core rate; the
		// redundant frames of a mode switch are 5 ms blocks.
		e.celtEncoder.ReserveEncodeScratch(min(frameSize, fs/50) * e.celtUpsampleFactor())
		if n := celt.MaxBands * channels; cap(e.celtEnergyMask) < n {
			e.celtEnergyMask = append(make([]float32, 0, n), e.celtEnergyMask...)
		}
		e.reserveFixedCELT(min(frameSize, fs/50), maxPacketBytes/maxPacketFrameCount)
	}
}
