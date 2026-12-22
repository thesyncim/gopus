package streamdec

import "errors"

// Errors returned by Decoder. Package gopus exports them unchanged.
var (
	ErrInvalidChannels              = errors.New("gopus: invalid channels")
	ErrInvalidMaxPacketSamples      = errors.New("gopus: invalid max packet samples (must be nonnegative and fit decoder scratch)")
	ErrPacketTooLarge               = errors.New("gopus: packet exceeds configured limits")
	ErrBufferTooSmall               = errors.New("gopus: output buffer too small")
	ErrInvalidFrameSize             = errors.New("gopus: invalid frame size")
	ErrInvalidComplexity            = errors.New("gopus: invalid complexity (must be 0-10)")
	ErrInvalidArgument              = errors.New("gopus: invalid argument")
	ErrInvalidGain                  = errors.New("gopus: invalid gain (must be -32768 to 32767)")
	ErrOptionalExtensionUnavailable = errors.New("gopus: optional extension unavailable in this build")
)

var errNoFECData = errors.New("gopus: no FEC data available for recovery")
