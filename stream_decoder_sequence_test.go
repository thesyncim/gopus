package gopus_test

import (
	"fmt"
	"math"
	"math/rand"
	"sync"
	"testing"

	"github.com/thesyncim/gopus"
)

// This file builds seeded random decoder call sequences and drives the public
// decoders through them. The libopus comparison, allocation and determinism
// tests in stream_decoder_parity_test.go share it.

type seqOp uint32

const (
	seqDecode seqOp = iota
	seqFEC
	seqReset
)

type seqFormat uint32

const (
	seqFloat32 seqFormat = iota
	seqInt16
	seqInt24
	seqFormats
)

// seqStep is one public decoder call. An empty packet conceals frameSize samples
// per channel; otherwise frameSize is the output capacity.
type seqStep struct {
	op        seqOp
	format    seqFormat
	frameSize int
	packet    []byte
	kind      string
	reset     bool // Reset precedes the call
}

// seqLayout selects the decoder under test. A plain layout uses Decoder; the
// others use MultistreamDecoder.
type seqLayout struct {
	name     string
	plain    bool
	channels int
	streams  int
	coupled  int
	mapping  []byte
}

var (
	seqPlainMono   = seqLayout{"plain-mono", true, 1, 1, 0, []byte{0}}
	seqPlainStereo = seqLayout{"plain-stereo", true, 2, 1, 1, []byte{0, 1}}
	seqMSMono      = seqLayout{"ms-mono", false, 1, 1, 0, []byte{0}}
	seqMSCoupled   = seqLayout{"ms-coupled", false, 2, 1, 1, []byte{0, 1}}
	seqMS51        = seqLayout{"ms-5.1", false, 6, 4, 2, []byte{0, 4, 1, 2, 3, 5}}
	// seqMSRouted repeats a decoded channel and mutes an output channel.
	seqMSRouted = seqLayout{"ms-routed", false, 5, 2, 1, []byte{1, 255, 2, 0, 2}}
)

// seqProgram is one decoder lifetime.
type seqProgram struct {
	name             string
	layout           seqLayout
	rate             int
	gain             int
	maxPacketSamples int // DecoderConfig.MaxPacketSamples; plain layouts only
	steps            []seqStep
}

// seqDecoder is the behavior shared by the two public decoders.
type seqDecoder interface {
	Decode([]byte, []float32) (int, error)
	DecodeInt16([]byte, []int16) (int, error)
	DecodeInt24([]byte, []int32) (int, error)
	Reset()
	SetGain(int) error
	FinalRange() uint32
	LastPacketDuration() int
	Bandwidth() gopus.Bandwidth
}

func (p *seqProgram) newDecoder(tb testing.TB) seqDecoder {
	tb.Helper()
	var dec seqDecoder
	var err error
	if p.layout.plain {
		cfg := gopus.DefaultDecoderConfig(p.rate, p.layout.channels)
		if p.maxPacketSamples != 0 {
			cfg.MaxPacketSamples = p.maxPacketSamples
		}
		dec, err = gopus.NewDecoder(cfg)
	} else {
		dec, err = gopus.NewMultistreamDecoder(p.rate, p.layout.channels, p.layout.streams, p.layout.coupled, p.layout.mapping)
	}
	if err != nil {
		tb.Fatalf("%s: new decoder: %v", p.name, err)
	}
	if err := dec.SetGain(p.gain); err != nil {
		tb.Fatalf("%s: SetGain(%d): %v", p.name, p.gain, err)
	}
	return dec
}

// seqOutput holds caller-owned PCM for one decoder.
type seqOutput struct {
	f32 []float32
	i16 []int16
	i24 []int32
}

func (p *seqProgram) newOutput() *seqOutput {
	n := 0
	for i := range p.steps {
		n = max(n, p.steps[i].frameSize*p.layout.channels)
	}
	return &seqOutput{make([]float32, n), make([]int16, n), make([]int32, n)}
}

// run performs one step and leaves the PCM in out. It does not allocate.
func (s *seqStep) run(dec seqDecoder, channels int, out *seqOutput) (int, error) {
	n := s.frameSize * channels
	if s.reset {
		dec.Reset()
	}
	switch {
	case s.op == seqReset:
		dec.Reset()
		return 0, nil
	case s.op == seqFEC:
		return dec.(*gopus.Decoder).DecodeWithFEC(s.packet, out.f32[:n], true)
	case s.format == seqInt16:
		return dec.DecodeInt16(s.packet, out.i16[:n])
	case s.format == seqInt24:
		return dec.DecodeInt24(s.packet, out.i24[:n])
	default:
		return dec.Decode(s.packet, out.f32[:n])
	}
}

// bits returns PCM sample i as raw bits in the format of step s.
func (o *seqOutput) bits(s *seqStep, i int) uint32 {
	switch s.format {
	case seqInt16:
		return uint32(uint16(o.i16[i]))
	case seqInt24:
		return uint32(o.i24[i])
	default:
		return math.Float32bits(o.f32[i])
	}
}

const seqSignalRate, seqSignalSamples = 48000, 4 * 48000

// seqSignal is four seconds of stereo test audio: voiced harmonics with a moving
// pitch, a chirp, tone bursts and noise, with different content per channel.
var seqSignal = sync.OnceValue(func() []float32 {
	rng := rand.New(rand.NewSource(1))
	pcm := make([]float32, 2*seqSignalSamples)
	phase := 0.0
	for i := range seqSignalSamples {
		t := float64(i) / seqSignalRate
		phase += 2 * math.Pi * (140 + 50*math.Sin(2*math.Pi*0.7*t)) / seqSignalRate
		voiced := 0.0
		for h := 1; h <= 16; h++ {
			voiced += math.Sin(float64(h)*phase) / float64(h)
		}
		voiced *= 0.5 + 0.5*math.Sin(2*math.Pi*2.3*t)
		chirp := math.Sin(2 * math.Pi * (300*t + 1100*t*t))
		burst := 0.0
		if i%9600 < 480 {
			burst = math.Sin(2 * math.Pi * 6100 * t)
		}
		noise := rng.Float64()*2 - 1
		pcm[2*i] = float32(0.25*voiced + 0.08*chirp + 0.2*burst + 0.02*noise)
		pcm[2*i+1] = float32(0.18*voiced - 0.12*chirp + 0.1*burst + 0.03*(rng.Float64()*2-1))
	}
	return pcm
})

var seqModeNames = map[gopus.Mode]string{gopus.ModeSILK: "SILK", gopus.ModeHybrid: "Hybrid", gopus.ModeCELT: "CELT"}

var seqBandwidthNames = map[gopus.Bandwidth]string{
	gopus.BandwidthNarrowband: "NB", gopus.BandwidthMediumband: "MB", gopus.BandwidthWideband: "WB",
	gopus.BandwidthSuperwideband: "SWB", gopus.BandwidthFullband: "FB",
}

// seqCoverage counts what a set of programs exercises.
type seqCoverage struct {
	mu     sync.Mutex
	counts map[string]int
}

func (c *seqCoverage) add(other map[string]int) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.counts == nil {
		c.counts = make(map[string]int)
	}
	for k, v := range other {
		c.counts[k] += v
	}
}

var seqPacketDurations = []int{120, 240, 480, 960, 960, 960, 1920, 2880, 3840, 4800, 5760}

// seqSource produces the packets of one elementary stream. It owns a mono and a
// stereo encoder; switching between them changes mode or channel count without
// the redundancy a single encoder adds, and SetMode changes it with redundancy.
type seqSource struct {
	tb       testing.TB
	rng      *rand.Rand
	counts   map[string]int
	encoders [2]*gopus.Encoder
	active   int
	pos      int
	gain     float32
	silence  int // packets of digital silence left
	pcm      []float32
	buf      [1500]byte
	previous gopus.TOC
	started  bool
}

func newSeqSource(tb testing.TB, rng *rand.Rand, counts map[string]int) *seqSource {
	tb.Helper()
	s := &seqSource{tb: tb, rng: rng, counts: counts, active: rng.Intn(2), pos: rng.Intn(seqSignalSamples), gain: 1}
	// A quarter of the streams clip, which drives the int16 soft clipper.
	if rng.Intn(4) == 0 {
		s.gain = 3
	}
	for i := range s.encoders {
		app := gopus.ApplicationAudio
		if rng.Intn(2) == 0 {
			app = gopus.ApplicationVoIP
		}
		enc, err := gopus.NewEncoder(gopus.EncoderConfig{SampleRate: seqSignalRate, Channels: i + 1, Application: app})
		if err != nil {
			tb.Fatal(err)
		}
		enc.SetDTX(rng.Intn(2) == 0)
		enc.SetFEC(true)
		s.must(enc.SetPacketLoss(30))
		s.must(enc.SetComplexity([]int{0, 2, 5, 8}[rng.Intn(4)]))
		s.encoders[i] = enc
		s.configure(enc)
	}
	return s
}

func (s *seqSource) must(err error) {
	s.tb.Helper()
	if err != nil {
		s.tb.Fatal(err)
	}
}

func (s *seqSource) configure(enc *gopus.Encoder) {
	modes := []gopus.EncoderMode{gopus.EncoderModeAuto, gopus.EncoderModeSILK, gopus.EncoderModeHybrid, gopus.EncoderModeCELT}
	s.must(enc.SetMode(modes[s.rng.Intn(len(modes))]))
	s.must(enc.SetBitrate(8000 + s.rng.Intn(88000)))
	if s.rng.Intn(3) == 0 {
		s.must(enc.SetBandwidthAuto())
	} else {
		s.must(enc.SetBandwidth(gopus.BandwidthNarrowband + gopus.Bandwidth(s.rng.Intn(5))))
	}
	if enc.Channels() == 2 {
		s.must(enc.SetForceChannels([]int{-1, 1, 2}[s.rng.Intn(3)]))
	}
}

// next returns a packet lasting duration samples at 48 kHz. The slice is owned
// by the caller.
func (s *seqSource) next(duration int) []byte {
	s.tb.Helper()
	if s.rng.Intn(4) == 0 {
		s.configure(s.encoders[s.active])
	}
	if s.rng.Intn(12) == 0 {
		s.active ^= 1
	}
	if s.silence == 0 && s.rng.Intn(15) == 0 {
		s.silence = 6 + s.rng.Intn(20)
	}
	enc := s.encoders[s.active]
	s.must(enc.SetFrameSize(duration))
	channels := enc.Channels()
	s.pcm = s.pcm[:0]
	for i := range duration * channels {
		at := (s.pos + i/channels) % seqSignalSamples
		s.pcm = append(s.pcm, s.gain*seqSignal()[2*at+i%channels])
	}
	if s.silence > 0 {
		s.silence--
		clear(s.pcm)
	}
	s.pos = (s.pos + duration) % seqSignalSamples
	n, err := enc.Encode(s.pcm, s.buf[:])
	if err != nil || n == 0 {
		s.tb.Fatalf("encode %d samples in mode %v: n=%d err=%v", duration, enc.Mode(), n, err)
	}
	packet := append([]byte(nil), s.buf[:n]...)
	if s.rng.Intn(14) == 0 {
		packet = s.tocOnly(duration)
	}
	return packet
}

// tocOnly returns a packet of empty frames with a random configuration.
func (s *seqSource) tocOnly(duration int) []byte {
	for {
		toc := byte(s.rng.Intn(64)) << 2
		frame := gopus.ParseTOC(toc).FrameSize
		if duration%frame != 0 {
			continue
		}
		switch count := duration / frame; count {
		case 1:
			return []byte{toc}
		case 2:
			return []byte{toc | 1}
		default:
			return []byte{toc | 3, byte(count)}
		}
	}
}

// observe counts a packet that reaches the decoder.
func (s *seqSource) observe(packet []byte) {
	s.tb.Helper()
	info, err := gopus.ParsePacket(packet)
	if err != nil {
		s.tb.Fatalf("source packet %x: %v", packet, err)
	}
	toc := info.TOC
	s.counts["packet"]++
	s.counts["packet "+seqModeNames[toc.Mode]]++
	s.counts["bandwidth "+seqBandwidthNames[toc.Bandwidth]]++
	s.counts[fmt.Sprintf("duration %gms", float64(toc.FrameSize*info.FrameCount)/48)]++
	s.counts[fmt.Sprintf("framing code %d", packet[0]&3)]++
	empty := 0
	for _, size := range info.FrameSizes {
		if size <= 1 {
			empty++
		}
	}
	if empty == info.FrameCount {
		s.counts["DTX packet"]++
	} else if empty > 0 {
		s.counts["partly empty packet"]++
	}
	if s.started {
		if toc.Mode != s.previous.Mode {
			s.counts["mode "+seqModeNames[s.previous.Mode]+" to "+seqModeNames[toc.Mode]]++
		}
		if toc.Bandwidth != s.previous.Bandwidth {
			s.counts["bandwidth change"]++
		}
		if toc.Stereo != s.previous.Stereo {
			s.counts[fmt.Sprintf("coded stereo %t to %t", s.previous.Stereo, toc.Stereo)]++
		}
	}
	s.previous, s.started = toc, true
}

// seqHasLBRR reports the in-band FEC flag of the first frame, which follows one
// voice-activity bit per 20 ms (RFC 6716 section 4.2.3).
func seqHasLBRR(packet []byte) bool {
	info, err := gopus.ParsePacket(packet)
	if err != nil || info.TOC.Mode == gopus.ModeCELT || info.FrameSizes[0] < 2 {
		return false
	}
	header := len(packet) - info.Padding
	for _, size := range info.FrameSizes {
		header -= size
	}
	return packet[header]>>(7-max(1, info.TOC.FrameSize/960))&1 != 0
}

// seqSelfDelimit inserts the length of the last frame ahead of the payload
// (RFC 6716 appendix B).
func seqSelfDelimit(tb testing.TB, dst, packet []byte) []byte {
	tb.Helper()
	info, err := gopus.ParsePacket(packet)
	if err != nil {
		tb.Fatal(err)
	}
	header := len(packet) - info.Padding
	for _, size := range info.FrameSizes {
		header -= size
	}
	dst = append(dst, packet[:header]...)
	if last := info.FrameSizes[len(info.FrameSizes)-1]; last < 252 {
		dst = append(dst, byte(last))
	} else {
		dst = append(dst, byte(252+last&3), byte((last-252)>>2))
	}
	return append(dst, packet[header:]...)
}

// seqProfile adds situations to the packets, losses, rejected calls and resets
// that every program contains.
type seqProfile struct {
	// fec recovers lost packets from the in-band FEC of the next one.
	fec bool
	// idle uses a decoder that holds no packet: it conceals, rejects packets and
	// reads the getters before the first packet and after Reset. Other programs
	// decode a packet first and immediately after every Reset.
	idle bool
	// uneven conceals 7.5, 12.5 and 22.5 ms, which are multiples of 2.5 ms that
	// no Opus frame lasts.
	uneven bool
}

// seqGenerator builds one program.
type seqGenerator struct {
	profile seqProfile
	tb      testing.TB
	rng     *rand.Rand
	program seqProgram
	sources []*seqSource
	counts  map[string]int
	mixed   bool // the output format varies by step
	format  seqFormat
	limit   int
	idle    bool // no packet since creation or Reset
	reset   bool // the next packet follows a Reset
}

// newSeqProgram returns the program for seed with about count steps. The sample
// rate follows from the seed so that consecutive seeds cover all rates.
func newSeqProgram(tb testing.TB, layout seqLayout, profile seqProfile, seed int64, count int) (seqProgram, map[string]int) {
	tb.Helper()
	rng := rand.New(rand.NewSource(seed))
	g := &seqGenerator{profile: profile, idle: true, tb: tb, rng: rng, counts: make(map[string]int), limit: count}
	g.program = seqProgram{
		name:   fmt.Sprintf("%s/seed=%d", layout.name, seed),
		layout: layout,
		rate:   []int{8000, 12000, 16000, 24000, 48000}[seed%5],
	}
	if layout.plain {
		// A request of exactly MaxPacketSamples conceals the last packet
		// duration, so a larger limit lets 120 ms requests mean 120 ms.
		g.program.maxPacketSamples = 2 * 5760
	}
	if rng.Intn(4) == 0 {
		g.program.gain = rng.Intn(2400) - 1200
		g.counts["gain"]++
	}
	switch rng.Intn(6) {
	case 0:
		g.format = seqInt16
	case 1:
		g.format = seqInt24
	case 2:
		g.mixed = true
	}
	for range layout.streams {
		g.sources = append(g.sources, newSeqSource(tb, rng, g.counts))
	}
	g.counts[fmt.Sprintf("rate %d", g.program.rate)]++
	g.build()
	g.counts["steps"] = len(g.program.steps)
	return g.program, g.counts
}

func (g *seqGenerator) add(step seqStep) {
	if step.op == seqDecode {
		step.format = g.format
		if g.mixed {
			step.format = seqFormat(g.rng.Intn(int(seqFormats)))
		}
		g.counts[[]string{"float32 step", "int16 step", "int24 step"}[step.format]]++
	}
	g.counts[step.kind]++
	g.program.steps = append(g.program.steps, step)
}

// samples converts a 48 kHz sample count to the output rate.
func (g *seqGenerator) samples(at48k int) int { return at48k * g.program.rate / 48000 }

// packets returns one packet per elementary stream, all with the same duration.
func (g *seqGenerator) packets() ([][]byte, int) {
	duration := seqPacketDurations[g.rng.Intn(len(seqPacketDurations))]
	packets := make([][]byte, len(g.sources))
	for i, source := range g.sources {
		packets[i] = source.next(duration)
	}
	return packets, duration
}

func (g *seqGenerator) join(packets [][]byte) []byte {
	var joined []byte
	for i, packet := range packets {
		if i == len(packets)-1 {
			return append(joined, packet...)
		}
		joined = seqSelfDelimit(g.tb, joined, packet)
	}
	return joined
}

func (g *seqGenerator) decode(packets [][]byte, duration int) {
	for i, source := range g.sources {
		source.observe(packets[i])
	}
	capacity := g.samples(duration)
	if g.rng.Intn(4) == 0 {
		capacity = g.samples(5760)
	}
	g.add(seqStep{frameSize: capacity, packet: g.join(packets), kind: "decode", reset: g.reset})
	g.idle, g.reset = false, false
}

func (g *seqGenerator) conceal(duration int) {
	g.counts[fmt.Sprintf("conceal %gms", float64(duration)/48)]++
	if duration > 960 {
		g.counts["conceal over 20ms"]++
	}
	g.add(seqStep{frameSize: g.samples(duration), kind: "conceal"})
}

func (g *seqGenerator) build() {
	concealDurations := []int{120, 240, 480, 960, 1920, 2880, 4800, 5760}
	if g.profile.uneven {
		concealDurations = append(concealDurations, 360, 600, 1080)
	}
	for len(g.program.steps) < g.limit {
		if g.idle && (!g.profile.idle || g.rng.Intn(3) == 0) {
			g.decode(g.packets())
			continue
		}
		if g.idle {
			g.counts["call without a packet"]++
		}
		switch pick := g.rng.Intn(100); {
		case pick < 9:
			g.packets() // The encoder advances past a lost packet.
			g.conceal(concealDurations[g.rng.Intn(len(concealDurations))])
		case pick < 12:
			// A burst longer than the 100 ms after which CELT conceals with noise.
			unit := []int{240, 480, 960, 960, 1920, 2880}[g.rng.Intn(6)]
			for total := 0; total <= 4800+960*g.rng.Intn(5); total += unit {
				g.packets()
				g.conceal(unit)
			}
			g.counts["loss run over 100ms"]++
		case pick < 27 && g.profile.fec:
			g.recover()
		case pick < 30:
			g.fail()
		case pick < 32 && g.profile.idle:
			g.add(seqStep{op: seqReset, kind: "reset"})
			g.idle = true
		case pick < 32:
			g.counts["reset"]++
			g.idle, g.reset = true, true
		default:
			g.decode(g.packets())
		}
	}
}

// recover drops a packet, recovers it from the next one, then decodes that one.
func (g *seqGenerator) recover() {
	_, lost := g.packets()
	packets, duration := g.packets()
	packet := packets[0]
	info, err := gopus.ParsePacket(packet)
	if err != nil {
		g.tb.Fatal(err)
	}
	request := lost
	if g.rng.Intn(2) == 0 {
		request = info.TOC.FrameSize
	}
	switch {
	case request < info.TOC.FrameSize:
		g.counts["FEC request below frame"]++
	case request == info.TOC.FrameSize:
		g.counts["FEC request equals frame"]++
	default:
		g.counts["FEC request above frame"]++
	}
	g.counts["FEC "+seqModeNames[info.TOC.Mode]]++
	if seqHasLBRR(packet) {
		g.counts["FEC with LBRR"]++
	}
	if info.FrameCount > 1 {
		g.counts["FEC multi-frame"]++
	}
	g.add(seqStep{op: seqFEC, frameSize: g.samples(request), packet: packet, kind: "FEC"})
	g.decode(packets, duration)
}

// fail makes a call that libopus rejects. The next steps check that decoder
// state survives it.
func (g *seqGenerator) fail() {
	packets, duration := g.packets()
	step := seqStep{frameSize: g.samples(duration), packet: g.join(packets), kind: "rejected"}
	switch g.rng.Intn(4) {
	case 0:
		step.frameSize -= g.samples(120)
		if step.frameSize == 0 {
			step.frameSize = 1
		}
	case 1:
		step.packet, step.frameSize = nil, step.frameSize-1
	case 2:
		step.packet = []byte{0xfb, 0} // Code 3 with no frames.
	case 3:
		step.packet = []byte{0xf9, 1, 2, 3} // Code 1 with an odd payload.
	}
	g.add(step)
}
