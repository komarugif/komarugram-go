// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
	"sync"
	"syscall/js"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
	"komarugram/pkg/opus"
)

// browserPlayback feeds a dedicated worklet. Opus voice packets go straight
// from the decoder worker. Other sound goes through the stereo source first
// for resampling, tempo, fades and rhythm analysis.
type browserPlayback struct {
	mu     sync.Mutex
	voice  *opus.Reader
	source *audioSource
	*audio.Stretched
	out                    *audio.Worklet
	port                   js.Value
	report                 js.Func
	samples, pos           int64
	playing, closed, ended bool
	consumed               int64 // stereo output frames since the last seek, independent of tempo
	generation             int
	wake                   chan struct{}
	cancel                 context.CancelFunc
}

func prepareWorklet(ctx context.Context, kind model.MessageKind, reader audio.Source, src *audioSource, stretch *audio.Stretched, samples int64, fail func(error)) (audioPlayback, error) {
	var voice *opus.Reader
	if kind == model.MessageVoice {
		voice, _ = reader.(*opus.Reader)
	}
	if kind == model.MessageMusic {
		// A track can outlive its watch while fading into the next one.
		// Close cancels the feeder when the player releases the track.
		ctx = context.WithoutCancel(ctx)
	}
	out, err := audio.NewWorklet("komarugram-stereo")
	if err != nil || out == nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &browserPlayback{
		voice: voice, source: src, Stretched: stretch, out: out, port: out.Node.Get("port"),
		samples: samples, pos: reader.Position(),
		wake: make(chan struct{}, 1), cancel: cancel,
	}
	p.report = js.FuncOf(func(_ js.Value, args []js.Value) any {
		data := args[0].Get("data")
		p.mu.Lock()
		defer p.mu.Unlock()
		if !p.closed && data.Index(0).Int() == p.generation {
			p.pos = int64(data.Index(1).Float())
			p.consumed = int64(data.Index(2).Float())
			p.ended = data.Index(3).Bool()
			if p.ended {
				p.setPlaying(false)
			}
			p.signal()
		}
		return nil
	})
	p.port.Set("onmessage", p.report)
	go p.feed(ctx, fail)
	return p, nil
}

func (p *browserPlayback) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Keep about 250 ms on the audio thread, in blocks small enough to start
// playing before the next range has arrived. Read and seek off the UI
// goroutine. A seek can overtake either operation, even a failed one.
func (p *browserPlayback) feed(ctx context.Context, fail func(error)) {
	defer crash.Recover("stereo worklet", func(e *crash.Panic) { fail(e) })
	const block = 2048
	var frames [block]audio.Frame
	var raw [block * 4]byte
	var sent int64
	gen := -1
	var next int64
	var eof bool
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		}
		for {
			p.mu.Lock()
			playing, generation, pos, consumed, voice := p.playing, p.generation, p.pos, p.consumed, p.voice
			p.mu.Unlock()
			if ctx.Err() != nil || !playing {
				break
			}
			var err error
			var output js.Value
			if generation != gen {
				gen, sent, eof = generation, 0, false
				if voice != nil {
					next = pos
					channel := js.Global().Get("MessageChannel").New()
					input := channel.Get("port1")
					output = channel.Get("port2")
					p.port.Call("postMessage", map[string]any{
						"input": input, "position": pos, "generation": gen, "samples": p.samples,
					}, []any{input})
				} else if gen > 0 {
					// The initial source already starts at the requested position.
					err = p.source.SeekSample(pos)
				}
			}
			if eof || sent-consumed >= audio.Rate/4 {
				break
			}
			var n int
			var from, to int64
			if voice != nil {
				if next >= p.samples {
					break
				}
				start := next
				next, err = voice.SendVoice(ctx, output, start)
				sent += next - start
			} else if err == nil {
				from = p.source.Position()
				n, err = p.source.Read(frames[:])
				to = p.source.Position()
			}
			p.mu.Lock()
			stale := gen != p.generation
			p.mu.Unlock()
			if ctx.Err() != nil {
				return
			}
			if stale {
				continue
			}
			eof = errors.Is(err, io.EOF)
			if voice != nil && err == nil {
				continue
			}
			if !eof && (err != nil || n == 0) {
				if err == nil {
					err = io.ErrNoProgress
				}
				fail(err)
				return
			}
			if n > 0 {
				for i, frame := range frames[:n] {
					binary.LittleEndian.PutUint16(raw[4*i:], uint16(frame[0]))
					binary.LittleEndian.PutUint16(raw[4*i+2:], uint16(frame[1]))
				}
				data := js.Global().Get("Uint8Array").New(4 * n)
				js.CopyBytesToJS(data, raw[:4*n])
				buf := data.Get("buffer")
				p.port.Call("postMessage", map[string]any{"pcm": buf, "from": from, "to": to, "generation": gen}, []any{buf})
				sent += int64(n)
			}
			if eof {
				p.port.Call("postMessage", map[string]any{"eof": true, "generation": gen})
				break
			}
		}
	}
}

func (p *browserPlayback) setPlaying(play bool) {
	if p.playing == play {
		return
	}
	p.playing = play
	p.out.Hold(play)
	p.port.Call("postMessage", map[string]any{"playing": play})
	if play {
		p.signal()
	}
}

func (p *browserPlayback) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.setPlaying(false)
	}
}

func (p *browserPlayback) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.ended {
		p.seek(0)
	}
	p.setPlaying(true)
}

func (p *browserPlayback) Playing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.playing
}

func (p *browserPlayback) Ended() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ended
}

func (p *browserPlayback) Position() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.pos
}

func (p *browserPlayback) seek(pos int64) {
	p.generation++
	p.pos = min(p.samples, max(0, pos))
	p.consumed = 0
	p.ended = p.pos >= p.samples
	p.port.Call("postMessage", map[string]any{"clear": true, "generation": p.generation, "position": p.pos})
	if p.ended {
		p.setPlaying(false)
	}
	p.signal()
}

func (p *browserPlayback) SeekSample(pos int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.seek(pos)
	}
	return nil
}

func (p *browserPlayback) SetVolume(volume float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.closed {
		p.port.Call("postMessage", map[string]any{"volume": min(1, max(0, volume))})
	}
}

func (p *browserPlayback) SetTempo(speed float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Stretched.SetTempo(speed)
	if p.voice != nil && !p.closed && p.Tempo() != 1 {
		// The same feeder finishes any in-flight packet before it seeks the
		// decoder and reads through the time stretcher. Keep the worklet.
		p.voice = nil
		p.seek(p.pos)
	}
}

func (p *browserPlayback) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	p.cancel()
	p.setPlaying(false)
	p.port.Set("onmessage", js.Null())
	p.report.Release()
	p.port.Call("postMessage", map[string]any{"close": true})
	p.out.Node.Call("disconnect")
	p.port.Call("close")
}
