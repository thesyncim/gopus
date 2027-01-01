package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math/rand/v2"
	"strings"
	"sync"
	"time"

	"github.com/pion/interceptor"
	"github.com/pion/rtp"
	"github.com/pion/webrtc/v4"
	"github.com/thesyncim/gopus"
)

const (
	minOpusRTPPacketSamples = 120
	maxOpusRTPPacketSamples = 5760
	maxIncomingGapSamples   = sampleRate
	maxIncomingGapPackets   = 100
)

// pipeline manages the audio encode/decode loop for a single WebRTC session.
type pipeline struct {
	mu sync.Mutex

	enc           *gopus.Encoder
	dec           *gopus.Decoder
	decoderConfig gopus.DecoderConfig

	gen *signalGenerator

	track       *webrtc.TrackLocalStaticRTP
	dataChannel *webrtc.DataChannel

	// Current encoder params (protected by mu).
	channels    int
	frameSize   int
	application gopus.Application
	simLoss     int // simulated packet loss 0-50%

	// Loopback mode: decoded PCM from remote track is sent here.
	loopbackCh         chan []float32
	loopback           bool
	loopbackGeneration uint64

	// Stats from last encoded packet.
	lastPacketSize int
	lastTOC        gopus.TOC
	packetCount    uint64 // total packets sent since start

	stopCh chan struct{}
}

// pcmFIFO preserves decoded samples when input packet sizes and encoder frame
// sizes differ. The caller drains at most one decoded packet beyond each output
// frame, so its storage is bounded by one output frame plus one Opus packet.
type pcmFIFO struct {
	samples []float32
	offset  int
}

func (q *pcmFIFO) available() int {
	return len(q.samples) - q.offset
}

func (q *pcmFIFO) append(samples []float32) {
	if q.offset > 0 {
		q.samples = append(q.samples[:0], q.samples[q.offset:]...)
		q.offset = 0
	}
	q.samples = append(q.samples, samples...)
}

func (q *pcmFIFO) readFrame(dst []float32) bool {
	if q.available() < len(dst) {
		return false
	}
	copy(dst, q.samples[q.offset:q.offset+len(dst)])
	q.offset += len(dst)
	if q.offset == len(q.samples) {
		q.samples = q.samples[:0]
		q.offset = 0
	}
	return true
}

func (q *pcmFIFO) reset() {
	q.samples = q.samples[:0]
	q.offset = 0
}

type incomingRTPReader interface {
	ReadRTP() (*rtp.Packet, interceptor.Attributes, error)
}

type incomingRTPState struct {
	expectedSequence  uint16
	expectedTimestamp uint32
	initialized       bool
}

type outgoingRTPState struct {
	sequence  uint16
	timestamp uint32
}

// Each Opus packet consumes one sequence number and its own duration, even
// when simulated loss drops it just before transmission. Pion sets the
// negotiated payload type and SSRC on write.
func (s *outgoingRTPState) nextHeader(frameSize int) rtp.Header {
	header := rtp.Header{
		Version:        2,
		Marker:         true,
		SequenceNumber: s.sequence,
		Timestamp:      s.timestamp,
	}
	s.sequence++
	s.timestamp += uint32(frameSize)
	return header
}

func drainLoopbackQueue(ch <-chan []float32) {
	for {
		select {
		case <-ch:
		default:
			return
		}
	}
}

func newPipeline(track *webrtc.TrackLocalStaticRTP) (*pipeline, error) {
	channels := 2
	frameSize := 960
	app := gopus.ApplicationAudio

	enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: sampleRate, Channels: channels, Application: app})
	if err != nil {
		return nil, fmt.Errorf("create encoder: %w", err)
	}
	if err := enc.SetBitrate(64000); err != nil {
		return nil, err
	}
	if err := enc.SetComplexity(10); err != nil {
		return nil, err
	}

	decCfg := gopus.DefaultDecoderConfig(sampleRate, channels)
	dec, err := gopus.NewDecoder(decCfg)
	if err != nil {
		return nil, fmt.Errorf("create decoder: %w", err)
	}

	return &pipeline{
		enc:           enc,
		dec:           dec,
		decoderConfig: decCfg,
		gen:           newSignalGenerator("chord", channels),
		track:         track,
		channels:      channels,
		frameSize:     frameSize,
		application:   app,
		loopbackCh:    make(chan []float32, 50),
		stopCh:        make(chan struct{}),
	}, nil
}

// setDataChannel wires the browser-created DataChannel into the pipeline.
func (p *pipeline) setDataChannel(dc *webrtc.DataChannel) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.dataChannel = dc
}

// start launches the encode loop and stats pusher goroutines.
func (p *pipeline) start() {
	go p.encodeLoop()
	go p.statsPusher()
}

// stop signals all goroutines to exit. Safe to call multiple times.
func (p *pipeline) stop() {
	p.mu.Lock()
	defer p.mu.Unlock()
	select {
	case <-p.stopCh:
		// Already closed.
	default:
		close(p.stopCh)
	}
}

func (p *pipeline) encodeLoop() {
	p.mu.Lock()
	frameSize := p.frameSize
	channels := p.channels
	p.mu.Unlock()

	frameDuration := time.Duration(float64(frameSize) / float64(sampleRate) * float64(time.Second))
	ticker := time.NewTicker(frameDuration)
	defer ticker.Stop()

	pcm := make([]float32, frameSize*channels)
	packet := make([]byte, 4000)
	outgoing := outgoingRTPState{sequence: uint16(rand.Uint32()), timestamp: rand.Uint32()}
	frameNum := 0
	var loopbackPCM pcmFIFO
	var loopbackGeneration uint64

	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
		}
		frameNum++

		// Keep this frame's source, dimensions, and encoder configuration aligned
		// while controls are applied under the same mutex.
		p.mu.Lock()
		curFrameSize := p.frameSize
		curChannels := p.channels
		curSimLoss := p.simLoss
		isLoopback := p.loopback
		curLoopbackGeneration := p.loopbackGeneration
		if curLoopbackGeneration != loopbackGeneration {
			loopbackPCM.reset()
			loopbackGeneration = curLoopbackGeneration
		}

		// Handle frame size or channel changes.
		if curFrameSize != frameSize || curChannels != channels {
			frameSize = curFrameSize
			channels = curChannels
			pcm = make([]float32, frameSize*channels)
			frameDuration = time.Duration(float64(frameSize) / float64(sampleRate) * float64(time.Second))
			ticker.Reset(frameDuration)
		}

		if isLoopback {
			frameSamples := frameSize * channels
		gatherLoopback:
			for loopbackPCM.available() < frameSamples {
				select {
				case incoming := <-p.loopbackCh:
					loopbackPCM.append(incoming)
				default:
					break gatherLoopback
				}
			}
			if !loopbackPCM.readFrame(pcm) {
				// Keep partial input for the next frame and send silence meanwhile.
				clear(pcm)
			}
		} else {
			loopbackPCM.reset()
			p.gen.fillFrame(pcm, frameSize)
		}

		n, err := p.enc.Encode(pcm, packet)
		p.mu.Unlock()

		// Log PCM peak for first few frames to verify signal generation.
		if frameNum <= 3 {
			var peak float32
			for _, s := range pcm {
				if s > peak {
					peak = s
				}
				if -s > peak {
					peak = -s
				}
			}
			log.Printf("[frame %d] PCM samples=%d peak=%.4f", frameNum, len(pcm), peak)
		}

		if err != nil {
			log.Printf("encode error: %v", err)
			continue
		}
		if n == 0 {
			// The encoder produced no packet for this frame.
			continue
		}

		header := outgoing.nextHeader(frameSize)
		if curSimLoss > 0 && rand.IntN(100) < curSimLoss {
			continue
		}

		// Parse TOC for stats.
		toc := gopus.ParseTOC(packet[0])
		p.mu.Lock()
		p.lastPacketSize = n
		p.lastTOC = toc
		p.packetCount++
		p.mu.Unlock()

		if err := p.track.WriteRTP(&rtp.Packet{Header: header, Payload: packet[:n]}); err != nil {
			log.Printf("write RTP error: %v", err)
		}
	}
}

// handleIncomingTrack reads RTP from a remote audio track, decodes Opus, and
// pushes PCM into the loopback channel.
func (p *pipeline) handleIncomingTrack(remote *webrtc.TrackRemote) {
	codec := remote.Codec()
	if codec.ClockRate != sampleRate || codec.Channels > 2 {
		log.Printf("unsupported incoming Opus format: clock rate=%d channels=%d", codec.ClockRate, codec.Channels)
		return
	}
	p.handleIncomingRTP(remote, negotiatedInbandFEC(codec.SDPFmtpLine))
}

func (p *pipeline) handleIncomingRTP(remote incomingRTPReader, fecEnabled bool) {
	p.mu.Lock()
	channels := p.channels
	p.mu.Unlock()
	pcm := make([]float32, maxOpusRTPPacketSamples*channels)
	state := incomingRTPState{}

	for {
		select {
		case <-p.stopCh:
			return
		default:
		}

		// ReadRTP returns a parsed RTP packet; .Payload is the Opus frame.
		rtpPkt, _, err := remote.ReadRTP()
		if err != nil {
			return
		}
		p.decodeIncomingRTP(rtpPkt, &state, fecEnabled, pcm)
	}
}

func negotiatedInbandFEC(fmtp string) bool {
	for _, parameter := range strings.Split(fmtp, ";") {
		key, value, ok := strings.Cut(strings.TrimSpace(parameter), "=")
		if ok && strings.EqualFold(strings.TrimSpace(key), "useinbandfec") {
			return strings.TrimSpace(value) == "1"
		}
	}
	return false
}

func (p *pipeline) decodeIncomingRTP(packet *rtp.Packet, state *incomingRTPState, fecEnabled bool, pcm []float32) {
	if packet == nil || len(packet.Payload) == 0 {
		return
	}
	packetInfo, err := gopus.ParsePacket(packet.Payload)
	if err != nil {
		// Reject malformed framing before concealment can advance the decoder.
		// The next valid RTP packet then recovers the complete interval once.
		log.Printf("malformed incoming Opus packet: %v", err)
		return
	}
	decoderConfig := p.decoderConfig
	if len(packet.Payload) > decoderConfig.MaxPacketBytes {
		log.Printf("incoming Opus packet has %d bytes, decoder limit is %d", len(packet.Payload), decoderConfig.MaxPacketBytes)
		return
	}
	packetSamples := packetInfo.TOC.FrameSize * packetInfo.FrameCount
	if packetSamples > decoderConfig.MaxPacketSamples {
		log.Printf("incoming Opus packet has %d samples, decoder limit is %d", packetSamples, decoderConfig.MaxPacketSamples)
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	channels := p.channels
	if channels < 1 || len(pcm) < maxOpusRTPPacketSamples*channels {
		log.Printf("incoming PCM buffer does not hold one maximum Opus packet")
		return
	}

	if state.initialized {
		missingPackets := uint16(packet.SequenceNumber - state.expectedSequence)
		if missingPackets >= 0x8000 {
			// Modular sequence arithmetic classifies reordered and duplicate RTP
			// packets without confusing a normal sequence-number wrap for loss.
			return
		}

		gapSamples := packet.Timestamp - state.expectedTimestamp
		if gapSamples > 0 {
			plausibleGap := gapSamples <= maxIncomingGapSamples && gapSamples%minOpusRTPPacketSamples == 0
			if missingPackets > 0 {
				minGap := uint32(missingPackets) * minOpusRTPPacketSamples
				maxGap := uint32(missingPackets) * maxOpusRTPPacketSamples
				plausibleGap = plausibleGap && int(missingPackets) <= maxIncomingGapPackets && gapSamples >= minGap && gapSamples <= maxGap
			}
			if plausibleGap {
				p.recoverIncomingGap(packet.Payload, missingPackets, int(gapSamples), fecEnabled, channels, pcm)
			} else {
				log.Printf("skip implausible incoming RTP gap: packets=%d samples=%d", missingPackets, gapSamples)
			}
		}
	}

	samples, err := p.dec.Decode(packet.Payload, pcm)
	if err != nil {
		log.Printf("decode error: %v", err)
		return
	}
	state.expectedSequence = packet.SequenceNumber + 1
	state.expectedTimestamp = packet.Timestamp + uint32(samples)
	state.initialized = true
	p.enqueueLoopbackPCM(pcm, samples, channels)
}

func (p *pipeline) recoverIncomingGap(payload []byte, missingPackets uint16, gapSamples int, fecEnabled bool, channels int, pcm []float32) {
	if gapSamples <= 0 || gapSamples%minOpusRTPPacketSamples != 0 {
		return
	}
	if missingPackets == 1 && fecEnabled && gapSamples <= maxOpusRTPPacketSamples {
		n, err := p.dec.DecodeWithFEC(payload, pcm[:gapSamples*channels], true)
		if err == nil && n == gapSamples {
			p.enqueueLoopbackPCM(pcm, n, channels)
			return
		}
		if err != nil {
			log.Printf("FEC recovery error: %v; using PLC", err)
		} else {
			log.Printf("FEC recovery returned %d samples, want %d; using PLC", n, gapSamples)
		}
	}

	for remaining := gapSamples; remaining > 0; {
		chunkSamples := min(remaining, maxOpusRTPPacketSamples)
		// Empty-packet DecodeWithFEC treats the output length as an explicit PLC
		// duration, including a full MaxPacketSamples buffer.
		n, err := p.dec.DecodeWithFEC(nil, pcm[:chunkSamples*channels], true)
		if err != nil {
			log.Printf("PLC for incoming RTP gap error: %v", err)
			return
		}
		if n != chunkSamples {
			log.Printf("PLC returned %d samples for incoming RTP gap, want %d", n, chunkSamples)
			return
		}
		p.enqueueLoopbackPCM(pcm, n, channels)
		remaining -= n
	}
}

func (p *pipeline) enqueueLoopbackPCM(pcm []float32, samples, channels int) {
	if samples <= 0 || !p.loopback {
		return
	}
	frame := make([]float32, samples*channels)
	copy(frame, pcm[:samples*channels])
	select {
	case p.loopbackCh <- frame:
	default:
		// Drop if the loopback queue is full.
	}
}

func (p *pipeline) statsPusher() {
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-p.stopCh:
			return
		case <-ticker.C:
		}

		p.mu.Lock()
		dc := p.dataChannel
		p.mu.Unlock()
		if dc == nil || dc.ReadyState() != webrtc.DataChannelStateOpen {
			continue
		}

		p.mu.Lock()
		packetSize := p.lastPacketSize
		frameSize := p.frameSize
		stats := map[string]any{
			"type":             "stats",
			"packetSize":       packetSize,
			"packetCount":      p.packetCount,
			"frameSize":        frameSize,
			"channels":         p.channels,
			"bitrate":          p.enc.Bitrate(),
			"complexity":       p.enc.Complexity(),
			"fec":              p.enc.FECEnabled(),
			"dtx":              p.enc.DTXEnabled(),
			"packetLoss":       p.enc.PacketLoss(),
			"simLoss":          p.simLoss,
			"lsbDepth":         p.enc.LSBDepth(),
			"predDisabled":     p.enc.PredictionDisabled(),
			"phaseInvDisabled": p.enc.PhaseInversionDisabled(),
			"forceChannels":    p.enc.ForceChannels(),
			"loopback":         p.loopback,
		}
		toc := p.lastTOC
		p.mu.Unlock()

		var modeName string
		switch toc.Mode {
		case gopus.ModeSILK:
			modeName = "SILK"
		case gopus.ModeHybrid:
			modeName = "Hybrid"
		case gopus.ModeCELT:
			modeName = "CELT"
		}
		stats["lastMode"] = modeName

		var bandwidthName string
		switch toc.Bandwidth {
		case gopus.BandwidthNarrowband:
			bandwidthName = "NB"
		case gopus.BandwidthMediumband:
			bandwidthName = "MB"
		case gopus.BandwidthWideband:
			bandwidthName = "WB"
		case gopus.BandwidthSuperwideband:
			bandwidthName = "SWB"
		case gopus.BandwidthFullband:
			bandwidthName = "FB"
		}
		stats["lastBandwidth"] = bandwidthName
		stats["tocStereo"] = toc.Stereo
		stats["tocConfig"] = toc.Config

		if packetSize > 0 && frameSize > 0 {
			stats["bitrateKbps"] = float64(packetSize*8) / (float64(frameSize) / float64(sampleRate)) / 1000.0
		}

		data, _ := json.Marshal(stats)
		if err := dc.SendText(string(data)); err != nil {
			log.Printf("send stats error: %v", err)
		}
	}
}

type controlMessage struct {
	Type  string `json:"type"`
	Param string `json:"param"`
	Value any    `json:"value"`
}

func controlInteger(value any) (int, bool) {
	number, ok := value.(json.Number)
	if !ok {
		return 0, false
	}
	i64, err := number.Int64()
	if err != nil {
		return 0, false
	}
	i := int(i64)
	if int64(i) != i64 {
		return 0, false
	}
	return i, true
}

// handleControlMessage processes a JSON control message from the browser.
func (p *pipeline) handleControlMessage(data []byte) {
	var msg controlMessage
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	if err := decoder.Decode(&msg); err != nil {
		log.Printf("bad control message: %v", err)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		if err == nil {
			log.Printf("bad control message: multiple JSON values")
		} else {
			log.Printf("bad control message: %v", err)
		}
		return
	}
	if msg.Type != "set_param" {
		return
	}

	var intValue int
	var boolValue bool
	var stringValue string
	var application gopus.Application
	var bitrateMode gopus.BitrateMode
	var signal gopus.Signal
	var bandwidth gopus.Bandwidth
	valid := false
	switch msg.Param {
	case "bitrate", "complexity", "frameSize", "packetLoss", "forceChannels", "lsbDepth", "simLoss":
		intValue, valid = controlInteger(msg.Value)
	case "fec", "dtx", "predictionDisabled", "phaseInvDisabled":
		boolValue, valid = msg.Value.(bool)
	case "application", "bitrateMode", "signal", "maxBandwidth", "audioSource":
		stringValue, valid = msg.Value.(string)
		if !valid {
			return
		}
		switch msg.Param {
		case "application":
			switch stringValue {
			case "voip":
				application = gopus.ApplicationVoIP
			case "audio":
				application = gopus.ApplicationAudio
			case "lowdelay":
				application = gopus.ApplicationLowDelay
			default:
				return
			}
		case "bitrateMode":
			switch stringValue {
			case "vbr":
				bitrateMode = gopus.BitrateModeVBR
			case "cvbr":
				bitrateMode = gopus.BitrateModeCVBR
			case "cbr":
				bitrateMode = gopus.BitrateModeCBR
			default:
				return
			}
		case "signal":
			switch stringValue {
			case "auto":
				signal = gopus.SignalAuto
			case "voice":
				signal = gopus.SignalVoice
			case "music":
				signal = gopus.SignalMusic
			default:
				return
			}
		case "maxBandwidth":
			switch stringValue {
			case "nb":
				bandwidth = gopus.BandwidthNarrowband
			case "mb":
				bandwidth = gopus.BandwidthMediumband
			case "wb":
				bandwidth = gopus.BandwidthWideband
			case "swb":
				bandwidth = gopus.BandwidthSuperwideband
			case "fb":
				bandwidth = gopus.BandwidthFullband
			default:
				return
			}
		case "audioSource":
			switch stringValue {
			case "chord", "sine", "sweep", "noise", "speech", "loopback":
			default:
				return
			}
		}
	default:
		return
	}
	if !valid {
		return
	}
	if msg.Param == "simLoss" && (intValue < 0 || intValue > 50) {
		return
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	switch msg.Param {
	case "application":
		// Application can only be changed before first encode in gopus,
		// so we recreate the encoder.
		newEnc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: sampleRate, Channels: p.channels, Application: application})
		if err != nil {
			log.Printf("recreate encoder: %v", err)
			return
		}
		if err := copyEncoderControls(newEnc, p.enc, p.frameSize); err != nil {
			log.Printf("copy encoder controls: %v", err)
			return
		}
		p.enc = newEnc
		p.application = application

	case "bitrate":
		if err := p.enc.SetBitrate(intValue); err != nil {
			return
		}

	case "complexity":
		if err := p.enc.SetComplexity(intValue); err != nil {
			return
		}

	case "frameSize":
		if err := p.enc.SetFrameSize(intValue); err == nil {
			p.frameSize = intValue
		}

	case "bitrateMode":
		if err := p.enc.SetBitrateMode(bitrateMode); err != nil {
			return
		}

	case "fec":
		p.enc.SetFEC(boolValue)

	case "packetLoss":
		if err := p.enc.SetPacketLoss(intValue); err != nil {
			return
		}

	case "dtx":
		p.enc.SetDTX(boolValue)

	case "signal":
		if err := p.enc.SetSignal(signal); err != nil {
			return
		}

	case "maxBandwidth":
		if err := p.enc.SetMaxBandwidth(bandwidth); err != nil {
			return
		}

	case "forceChannels":
		if err := p.enc.SetForceChannels(intValue); err != nil {
			return
		}

	case "lsbDepth":
		if err := p.enc.SetLSBDepth(intValue); err != nil {
			return
		}

	case "predictionDisabled":
		p.enc.SetPredictionDisabled(boolValue)

	case "phaseInvDisabled":
		p.enc.SetPhaseInversionDisabled(boolValue)

	case "simLoss":
		p.simLoss = intValue

	case "audioSource":
		p.loopbackGeneration++
		drainLoopbackQueue(p.loopbackCh)
		if stringValue == "loopback" {
			p.loopback = true
		} else {
			p.loopback = false
			p.gen.setSignal(stringValue)
		}
	}
}

func copyEncoderControls(dst, src *gopus.Encoder, frameSize int) error {
	if err := dst.SetBitrate(src.Bitrate()); err != nil {
		return err
	}
	if err := dst.SetComplexity(src.Complexity()); err != nil {
		return err
	}
	if err := dst.SetFrameSize(frameSize); err != nil {
		return err
	}
	if err := dst.SetInBandFEC(src.InBandFEC()); err != nil {
		return err
	}
	if err := dst.SetPacketLoss(src.PacketLoss()); err != nil {
		return err
	}
	if err := dst.SetSignal(src.Signal()); err != nil {
		return err
	}
	if err := dst.SetMaxBandwidth(src.MaxBandwidth()); err != nil {
		return err
	}
	if err := dst.SetLSBDepth(src.LSBDepth()); err != nil {
		return err
	}
	if err := dst.SetForceChannels(src.ForceChannels()); err != nil {
		return err
	}
	if err := dst.SetBitrateMode(src.BitrateMode()); err != nil {
		return err
	}
	dst.SetDTX(src.DTXEnabled())
	dst.SetPredictionDisabled(src.PredictionDisabled())
	dst.SetPhaseInversionDisabled(src.PhaseInversionDisabled())
	return nil
}
