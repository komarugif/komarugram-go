// SPDX-License-Identifier: Unlicense OR MIT

// Package talk is the sound of a call: the microphone, encoded to Opus and
// sent in packets, and the other side's packets, played.
package talk

import (
	"context"
	"errors"
	"math/rand/v2"
	"sync"
	"time"

	"github.com/pion/rtp"

	"komarugram/pkg/audio"
	"komarugram/pkg/opus"
	"komarugram/pkg/voice"
)

// Bitrate is what a side sends, in bits a second, as tgcalls does at first.
const Bitrate = 32000

// Config is what the sound of a call needs.
type Config struct {
	// FFmpeg is the program that reads the microphone where nothing else can.
	FFmpeg string
	// Microphone is one of voice.Devices, "" for the system's choice.
	Microphone string
	// Send passes a packet on. It is called every 20 ms from one goroutine.
	Send func(*rtp.Packet) error

	// listen and play are a test's.
	listen func(ctx context.Context, device string, take func([]int16)) error
	play   func(fill func([]int16)) (interface{ Close() }, error)
}

// Session is the sound of one call.
type Session struct {
	cfg    Config
	codec  *codec
	jitter *jitter
	echo   *echo
	output interface{ Close() }
	cancel context.CancelFunc
	wg     sync.WaitGroup

	mu       sync.Mutex
	muted    bool
	deaf     error
	volume   float64
	own, his float64
	// other ends the microphone that is on, for another to be read.
	device string
	other  context.CancelFunc
	wakes  chan struct{}
	frames [][]int16
}

// codec lets both ways use the one instance of libopus.
type codec struct {
	mu   sync.Mutex
	call *opus.Call
}

func (c *codec) encode(pcm []int16) ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.call.Encode(context.Background(), pcm)
}

func (c *codec) decode(packet []byte) ([]int16, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pcm, err := c.call.Decode(context.Background(), packet)
	return append([]int16(nil), pcm...), err
}

func (c *codec) lost(next []byte, samples int) ([]int16, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	pcm, err := c.call.Lost(context.Background(), next, samples)
	return append([]int16(nil), pcm...), err
}

// Start opens the output and the microphone. A microphone that does not open
// ends nothing: Deaf tells, and the other side is heard.
func Start(cfg Config) (*Session, error) {
	if cfg.listen == nil {
		cfg.listen = func(ctx context.Context, device string, take func([]int16)) error {
			return voice.Listen(ctx, cfg.FFmpeg, device, take)
		}
	}
	if cfg.play == nil {
		cfg.play = playVoice
	}
	call, err := opus.NewCall(context.Background(), Bitrate)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Session{cfg: cfg, codec: &codec{call: call}, echo: newEcho(), cancel: cancel, wakes: make(chan struct{}, 1), volume: 1, device: cfg.Microphone}
	s.jitter = newJitter(s.codec)
	if s.output, err = cfg.play(s.fill); err != nil {
		cancel()
		_ = call.Close(context.Background())
		return nil, err
	}
	s.wg.Go(func() { s.send(ctx) })
	s.wg.Go(func() { s.listen(ctx) })
	return s, nil
}

// listen reads the microphone chosen, and the next one chosen, until ctx ends.
func (s *Session) listen(ctx context.Context) {
	take := s.framer()
	for ctx.Err() == nil {
		one, stop := context.WithCancel(ctx)
		s.mu.Lock()
		device := s.device
		s.other, s.deaf = stop, nil
		s.mu.Unlock()
		err := s.cfg.listen(one, device, take)
		if one.Err() == nil {
			if err == nil {
				err = errors.New("the microphone ended")
			}
			s.mu.Lock()
			s.deaf = err
			s.mu.Unlock()
			// Until another is chosen, or the call ends.
			<-one.Done()
		}
		stop()
	}
}

// SetMicrophone goes on with another microphone, one of voice.Devices.
func (s *Session) SetMicrophone(id string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if id == s.device {
		return
	}
	s.device = id
	if s.other != nil {
		s.other()
	}
}

// SetVolume sets how loud the other side is, 1 for as it comes.
func (s *Session) SetVolume(volume float64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.volume = max(0, volume)
}

// Weak reports whether a good part of the other side's sound was lost of late.
func (s *Session) Weak() bool { return s.jitter.weak() }

// voiceOutput is the output of a call.
type voiceOutput struct{ *audio.Live }

func playVoice(fill func([]int16)) (interface{ Close() }, error) {
	if err := audio.SetVoice(true); err != nil {
		return nil, err
	}
	l, err := audio.PlayLive(fill)
	if err != nil {
		_ = audio.SetVoice(false)
		return nil, err
	}
	return voiceOutput{l}, nil
}

func (o voiceOutput) Close() {
	o.Live.Close()
	_ = audio.SetVoice(false)
}

// fill is the output's: the other side's voice, and nothing else.
func (s *Session) fill(pcm []int16) {
	s.jitter.read(pcm)
	s.mu.Lock()
	volume := s.volume
	s.mu.Unlock()
	if volume != 1 {
		for i, v := range pcm {
			pcm[i] = int16(min(max(float64(v)*volume, -32768), 32767))
		}
	}
	// The levels are of whole frames, whatever the output asks for.
	for part := pcm; len(part) > 0; {
		n := min(len(part), opus.CallFrame)
		s.echo.play(part[:n])
		part = part[n:]
	}
	s.mu.Lock()
	s.his = smooth(s.his, level(pcm))
	s.mu.Unlock()
}

func smooth(was, now float64) float64 { return max(now, was*0.8) }

// maxQueued is how many frames of the microphone may wait to be sent: more
// come of a stall, and late sound is of no use.
const maxQueued = 5

// framer makes frames of what the microphone gives.
func (s *Session) framer() func([]int16) {
	var part []int16
	return func(pcm []int16) {
		part = append(part, pcm...)
		s.mu.Lock()
		for len(part) >= opus.CallFrame {
			s.frames = append(s.frames, append([]int16(nil), part[:opus.CallFrame]...))
			part = part[opus.CallFrame:]
		}
		s.frames = s.frames[max(0, len(s.frames)-maxQueued):]
		part = append([]int16(nil), part...)
		s.mu.Unlock()
		select {
		case s.wakes <- struct{}{}:
		default:
		}
	}
}

// send sends a frame every 20 ms: the microphone's, or silence where it is
// muted or gives none, for the other side to know the call lives.
func (s *Session) send(ctx context.Context) {
	header := rtp.Header{Version: 2, SequenceNumber: uint16(rand.Uint32()), Timestamp: rand.Uint32(), Marker: true}
	const frame = time.Second / 50
	silent := time.NewTimer(5 * frame)
	defer silent.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-s.wakes:
		case <-silent.C:
			s.mu.Lock()
			s.frames = append(s.frames, make([]int16, opus.CallFrame))
			s.mu.Unlock()
			silent.Reset(frame)
			s.sendFrames(&header)
			continue
		}
		silent.Reset(5 * frame)
		s.sendFrames(&header)
	}
}

func (s *Session) sendFrames(header *rtp.Header) {
	s.mu.Lock()
	frames, muted := s.frames, s.muted
	s.frames = nil
	s.mu.Unlock()
	for _, pcm := range frames {
		if muted {
			clear(pcm)
		} else {
			s.echo.clean(pcm)
		}
		s.mu.Lock()
		s.own = smooth(s.own, level(pcm))
		s.mu.Unlock()
		if packet, err := s.codec.encode(pcm); err == nil {
			_ = s.cfg.Send(&rtp.Packet{Header: *header, Payload: packet})
		}
		header.SequenceNumber++
		header.Timestamp += opus.CallFrame
		header.Marker = false
	}
}

// Receive takes a packet of the other side's.
func (s *Session) Receive(p *rtp.Packet) {
	s.jitter.put(p.SequenceNumber, append([]byte(nil), p.Payload...))
}

// SetMuted turns the microphone off, or on again.
func (s *Session) SetMuted(muted bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.muted = muted
}

// Levels are how loud this side and the other are, from 0 to 1.
func (s *Session) Levels() (own, other float32) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return float32(s.own / 32768), float32(s.his / 32768)
}

// Deaf is why the microphone gives nothing, or nil.
func (s *Session) Deaf() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.deaf
}

// Close ends the sound and lets go of the microphone.
func (s *Session) Close() {
	s.cancel()
	s.output.Close()
	s.wg.Wait()
	s.codec.mu.Lock()
	defer s.codec.mu.Unlock()
	_ = s.codec.call.Close(context.Background())
}
