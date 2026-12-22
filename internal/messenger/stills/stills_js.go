// SPDX-License-Identifier: Unlicense OR MIT

package stills

import (
	"context"
	"errors"
	"image"
	"sync"
	"syscall/js"
	"time"
)

const (
	// smallPixels is how large a picture is decoded on this thread: it takes
	// about as long as the way to the worker and back.
	smallPixels = 64 * 64
	// silence is how long the worker may take over a picture.
	silence = 30 * time.Second
	// idle is how long the worker is kept with nothing to decode.
	idle = 30 * time.Second
)

// decode has the worker decode a picture of source pixels. What the worker
// cannot decode, and a browser without one, is left to this thread.
func decode(ctx context.Context, data []byte, source, want image.Point) (*image.RGBA, error) {
	if source.X*source.Y > smallPixels {
		im, err := shared.decode(ctx, data, want)
		if err == nil {
			return im, nil
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
	}
	return decodeHere(data, want)
}

var shared pool

// pool is the worker, started when there is something to decode and ended
// when there has been nothing for a while.
type pool struct {
	mu     sync.Mutex
	worker js.Value
	funcs  []js.Func
	// missing is set when the browser has no such workers, or does not start
	// this one.
	missing bool
	next    int
	waiting map[int]chan js.Value
	idle    *time.Timer
}

var errNoWorker = errors.New("no worker to decode pictures")

func (p *pool) decode(ctx context.Context, data []byte, want image.Point) (*image.RGBA, error) {
	id, replies, err := p.ask(data, want)
	if err != nil {
		return nil, err
	}
	defer p.forget(id)
	timeout := time.NewTimer(silence)
	defer timeout.Stop()
	var reply js.Value
	select {
	case reply = <-replies:
	case <-timeout.C:
		return nil, errors.New("the worker is silent")
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if reply.IsUndefined() {
		return nil, errNoWorker
	}
	if reason := reply.Get("error"); reason.Truthy() {
		return nil, errors.New(reason.String())
	}
	im := image.NewRGBA(image.Rectangle{Max: want})
	if pix := reply.Get("pix"); pix.Length() != len(im.Pix) {
		return nil, errors.New("the worker's picture is of another size")
	} else {
		js.CopyBytesToGo(im.Pix, pix)
	}
	return im, nil
}

// ask sends the worker a picture; its reply comes on the channel, undefined
// when the worker is gone.
func (p *pool) ask(data []byte, want image.Point) (int, <-chan js.Value, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if !p.start() {
		return 0, nil, errNoWorker
	}
	if p.idle != nil {
		p.idle.Stop()
		p.idle = nil
	}
	p.next++
	id, replies := p.next, make(chan js.Value, 1)
	p.waiting[id] = replies
	bytes := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(bytes, data)
	p.worker.Call("postMessage", map[string]any{
		"id": id, "bytes": bytes, "width": want.X, "height": want.Y,
	}, []any{bytes.Get("buffer")})
	return id, replies, nil
}

// forget drops a request, answered or not, and ends the worker a while after
// the last one.
func (p *pool) forget(id int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.waiting, id)
	if len(p.waiting) > 0 || !p.worker.Truthy() || p.idle != nil {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(idle, func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		if p.idle == timer {
			p.stop()
		}
	})
	p.idle = timer
}

// start starts the worker, if it is not running; mu is held.
func (p *pool) start() bool {
	if p.worker.Truthy() || p.missing {
		return !p.missing
	}
	for _, name := range []string{"Worker", "OffscreenCanvas", "createImageBitmap"} {
		if !js.Global().Get(name).Truthy() {
			p.missing = true
			return false
		}
	}
	p.waiting = map[int]chan js.Value{}
	onMessage := js.FuncOf(func(_ js.Value, args []js.Value) any {
		data := args[0].Get("data")
		p.mu.Lock()
		defer p.mu.Unlock()
		if replies := p.waiting[data.Get("id").Int()]; replies != nil {
			select {
			case replies <- data:
			default:
			}
		}
		return nil
	})
	// decode answers for what fails in it: an error here is of the script
	// itself, which did not load.
	onError := js.FuncOf(func(js.Value, []js.Value) any {
		p.mu.Lock()
		defer p.mu.Unlock()
		p.missing = true
		for _, replies := range p.waiting {
			select {
			case replies <- js.Undefined():
			default:
			}
		}
		return nil
	})
	p.funcs = []js.Func{onMessage, onError}
	p.worker = js.Global().Get("Worker").New("stills.js")
	p.worker.Set("onmessage", onMessage)
	p.worker.Set("onerror", onError)
	return true
}

// stop ends the worker; mu is held.
func (p *pool) stop() {
	p.worker.Set("onmessage", nil)
	p.worker.Set("onerror", nil)
	p.worker.Call("terminate")
	for _, f := range p.funcs {
		f.Release()
	}
	p.worker, p.funcs, p.idle = js.Value{}, nil, nil
}
