// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"sync"
	"syscall/js"

	"komarugram/internal/crash"
	"komarugram/pkg/audio"
	"komarugram/pkg/opus"
)

// browserVoice uses a direct decoder-to-worklet channel while the sound
// needs no processing. A speed change hands the same source to the normal
// time stretcher at the last position reported by the audio thread.
type browserVoice struct {
	mu     sync.Mutex
	reader *opus.Reader
	source *audioSource
	*audio.Stretched
	mixed           *audio.Playback
	out             *audio.Worklet
	port            js.Value
	report          js.Func
	samples, pos    int64
	volume          float64
	playing, closed bool
	generation      int
	wake            chan struct{}
	cancel          context.CancelFunc
}

func prepareVoice(ctx context.Context, r *opus.Reader, src *audioSource, stretch *audio.Stretched, samples int64, fail func(error)) (audioPlayback, error) {
	out, err := audio.NewWorklet("komarugram-voice")
	if err != nil || out == nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	p := &browserVoice{
		reader: r, source: src, Stretched: stretch, out: out, port: out.Node.Get("port"),
		samples: samples, pos: r.Position(), volume: 1,
		wake: make(chan struct{}, 1), cancel: cancel,
	}
	p.report = js.FuncOf(func(_ js.Value, args []js.Value) any {
		data := args[0].Get("data")
		p.mu.Lock()
		defer p.mu.Unlock()
		if data.Index(0).Int() == p.generation {
			p.pos = int64(data.Index(1).Float())
			if p.pos >= p.samples {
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

func (p *browserVoice) signal() {
	select {
	case p.wake <- struct{}{}:
	default:
	}
}

// Keep at most a few batches queued. The sandbox still accounts memory
// and enforces a deadline on each batch, including after a seek.
func (p *browserVoice) feed(ctx context.Context, fail func(error)) {
	defer crash.Recover("voice worklet", func(e *crash.Panic) { fail(e) })
	gen, next := -1, int64(0)
	for {
		select {
		case <-ctx.Done():
			return
		case <-p.wake:
		}
		for {
			p.mu.Lock()
			playing, generation, pos := p.playing, p.generation, p.pos
			p.mu.Unlock()
			if ctx.Err() != nil || !playing {
				break
			}
			var output js.Value
			if gen != generation {
				gen, next = generation, pos
				channel := js.Global().Get("MessageChannel").New()
				input := channel.Get("port1")
				output = channel.Get("port2")
				p.port.Call("postMessage", map[string]any{"input": input, "position": next, "generation": gen}, []any{input})
			}
			if next >= p.samples || next-pos >= audio.Rate/4 {
				break
			}
			var err error
			next, err = p.reader.SendVoice(ctx, output, next)
			if err != nil {
				if ctx.Err() == nil {
					fail(err)
				}
				return
			}
		}
	}
}

func (p *browserVoice) setPlaying(play bool) {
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

func (p *browserVoice) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mixed != nil {
		p.mixed.Pause()
	} else if !p.closed {
		p.setPlaying(false)
	}
}

func (p *browserVoice) Resume() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	if p.mixed != nil {
		p.mixed.Resume()
		return
	}
	if p.pos >= p.samples {
		p.seek(0)
	}
	p.setPlaying(true)
}

func (p *browserVoice) Playing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mixed != nil {
		return p.mixed.Playing()
	}
	return p.playing
}

func (p *browserVoice) Ended() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mixed != nil {
		return p.mixed.Ended()
	}
	return p.pos >= p.samples
}

func (p *browserVoice) Position() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mixed != nil {
		return p.mixed.Position()
	}
	return p.pos
}

func (p *browserVoice) seek(pos int64) {
	p.generation++
	p.pos = min(p.samples, max(0, pos))
	p.port.Call("postMessage", map[string]any{"clear": true})
	if p.pos >= p.samples {
		p.setPlaying(false)
	}
	p.signal()
}

func (p *browserVoice) SeekSample(pos int64) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mixed != nil {
		return p.mixed.SeekSample(pos)
	}
	if !p.closed {
		p.seek(pos)
	}
	return nil
}

func (p *browserVoice) SetVolume(volume float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.mixed != nil {
		p.mixed.SetVolume(volume)
		return
	}
	if !p.closed {
		p.volume = min(1, max(0, volume))
		p.port.Call("postMessage", map[string]any{"volume": p.volume})
	}
}

func (p *browserVoice) detach() {
	p.cancel()
	p.setPlaying(false)
	p.port.Set("onmessage", js.Null())
	p.report.Release()
	p.port.Call("postMessage", map[string]any{"close": true})
	p.out.Node.Call("disconnect")
	p.port.Call("close")
}

func (p *browserVoice) SetTempo(speed float64) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.Stretched.SetTempo(speed)
	if p.closed || p.mixed != nil || p.Tempo() == 1 {
		return
	}
	playing := p.playing
	p.detach()
	p.mixed = p.out.Prepare(p.source)
	p.mixed.SetVolume(p.volume)
	_ = p.mixed.SeekSample(p.pos)
	if playing {
		p.mixed.Resume()
	}
}

func (p *browserVoice) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed {
		return
	}
	p.closed = true
	if p.mixed != nil {
		p.mixed.Close()
	} else {
		p.detach()
	}
}
