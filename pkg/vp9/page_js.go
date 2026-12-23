// SPDX-License-Identifier: Unlicense OR MIT

package vp9

import (
	"context"
	"encoding/binary"
	"errors"
	"image"
	"sync"
	"syscall/js"
	"time"

	"komarugram/pkg/resample"
	"komarugram/pkg/webm"
)

const (
	// pageSilence is how long the worker may take over a frame.
	pageSilence = 10 * time.Second
	// pageIdle is how long the worker is kept with no sticker open.
	pageIdle = 30 * time.Second
)

// page is a sticker in the worker web/stickers.js, where the browser
// decodes it, and its frames are scaled and put together: what comes to
// this thread is the pictures to show.
type page struct{ id int }

// openPage hands file to the worker, or gives nil where the browser has no
// decoder to offer: it does over HTTPS and on localhost only. Whether it
// decodes this file, the first frame tells.
func openPage(file *webm.File, maxSide int) *page {
	if len(file.Frames) == 0 {
		return nil
	}
	size := 0
	for _, f := range file.Frames {
		size += len(f.Data) + len(f.Alpha)
	}
	packets := make([]byte, 0, size)
	sizes := make([]byte, 0, 8*len(file.Frames))
	for _, f := range file.Frames {
		packets = append(append(packets, f.Data...), f.Alpha...)
		sizes = binary.LittleEndian.AppendUint32(sizes, uint32(len(f.Data)))
		sizes = binary.LittleEndian.AppendUint32(sizes, uint32(len(f.Alpha)))
	}
	colors, _ := PacketColors(file.Frames[0].Data, file.Width, file.Height)
	// The alpha is luma as it is coded, whatever range its stream names, by
	// which a browser may convert it.
	alpha, _ := PacketColors(file.Frames[0].Alpha, file.Width, file.Height)
	c := (&resample.VideoScaler{Colors: colors}).Plan(1, 1, 1, 1)

	w := &stickerWorker
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.start() {
		return nil
	}
	if w.idle != nil {
		w.idle.Stop()
		w.idle = nil
	}
	w.next++
	w.open++
	bytes, lengths := typed(packets), typed(sizes)
	w.worker.Call("postMessage", map[string]any{
		"op": "open", "id": w.next, "maxSide": maxSide, "alphaLimited": alpha.Limited,
		"bytes": bytes, "sizes": js.Global().Get("Uint32Array").New(lengths.Get("buffer")),
		"colors": map[string]any{"gain": c.Gain, "black": c.Black, "rv": c.RV, "gu": c.GU, "gv": c.GV, "bu": c.BU},
	}, []any{bytes.Get("buffer"), lengths.Get("buffer")})
	return &page{id: w.next}
}

func typed(b []byte) js.Value {
	a := js.Global().Get("Uint8Array").New(len(b))
	js.CopyBytesToJS(a, b)
	return a
}

// frame puts frame index in dst, scaled to its size.
func (p *page) frame(ctx context.Context, index int, dst *image.RGBA) error {
	w := &stickerWorker
	serial, replies, err := w.ask(p.id, index, dst.Rect.Size())
	if err != nil {
		return err
	}
	defer w.forget(serial)
	timeout := time.NewTimer(pageSilence)
	defer timeout.Stop()
	var reply js.Value
	select {
	case reply = <-replies:
	case <-timeout.C:
		return errors.New("vp9: the stickers' worker is silent")
	case <-ctx.Done():
		return ctx.Err()
	}
	if reply.IsUndefined() {
		return errNoWorker
	}
	if reason := reply.Get("error"); reason.Truthy() {
		js.Global().Get("console").Call("warn", "stickers.js: "+reason.String()+"; the sticker plays in the decoder workers")
		return errors.New("vp9: " + reason.String())
	}
	if js.CopyBytesToGo(dst.Pix, reply.Get("pix")) != len(dst.Pix) {
		return errors.New("vp9: the worker's frame is of another size")
	}
	return nil
}

func (p *page) close() { stickerWorker.close(p.id) }

var (
	// stickerWorker is one for all: a second took the cores that draw the
	// window where the CPU draws it, and stickers played no better for it.
	stickerWorker worker
	errNoWorker   = errors.New("vp9: no worker for stickers")
)

// worker runs web/stickers.js while there are stickers open, and a while
// after.
type worker struct {
	mu     sync.Mutex
	worker js.Value
	funcs  []js.Func
	// missing is set when the browser has no decoder, or does not start the
	// worker.
	missing bool
	// next is the number of the sticker opened last, serial of the frame
	// asked for last; open is how many stickers are.
	next, serial, open int
	waiting            map[int]chan js.Value
	idle               *time.Timer
}

// start starts the worker, if it is not running; mu is held.
func (w *worker) start() bool {
	if w.missing || w.worker.Truthy() {
		return !w.missing
	}
	for _, name := range []string{"Worker", "VideoDecoder"} {
		if !js.Global().Get(name).Truthy() {
			w.missing = true
			return false
		}
	}
	w.waiting = map[int]chan js.Value{}
	onMessage := js.FuncOf(func(_ js.Value, args []js.Value) any {
		data := args[0].Get("data")
		w.mu.Lock()
		defer w.mu.Unlock()
		w.tell(data.Get("serial").Int(), data)
		return nil
	})
	// The worker answers for what fails in it: an error here is of the
	// script itself, which did not load.
	onError := js.FuncOf(func(js.Value, []js.Value) any {
		w.mu.Lock()
		defer w.mu.Unlock()
		w.missing = true
		for serial := range w.waiting {
			w.tell(serial, js.Undefined())
		}
		return nil
	})
	w.funcs = []js.Func{onMessage, onError}
	w.worker = js.Global().Get("Worker").New("stickers.js")
	w.worker.Set("onmessage", onMessage)
	w.worker.Set("onerror", onError)
	return true
}

// tell gives whoever waits for a frame its answer; mu is held.
func (w *worker) tell(serial int, answer js.Value) {
	select {
	case w.waiting[serial] <- answer:
	default: // Nobody waits, or it is told already.
	}
}

func (w *worker) ask(id, index int, size image.Point) (int, <-chan js.Value, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.missing {
		return 0, nil, errNoWorker
	}
	w.serial++
	replies := make(chan js.Value, 1)
	w.waiting[w.serial] = replies
	w.worker.Call("postMessage", map[string]any{
		"op": "frame", "id": id, "serial": w.serial, "index": index, "width": size.X, "height": size.Y,
	})
	return w.serial, replies, nil
}

func (w *worker) forget(serial int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.waiting, serial)
}

// close closes a sticker, and has the worker end a while after the last one.
func (w *worker) close(id int) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.worker.Call("postMessage", map[string]any{"op": "close", "id": id})
	if w.open--; w.open > 0 {
		return
	}
	var timer *time.Timer
	timer = time.AfterFunc(pageIdle, func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if w.idle == timer {
			w.stop()
		}
	})
	w.idle = timer
}

// stop ends the worker; mu is held.
func (w *worker) stop() {
	w.worker.Set("onmessage", nil)
	w.worker.Set("onerror", nil)
	w.worker.Call("terminate")
	for _, f := range w.funcs {
		f.Release()
	}
	w.worker, w.funcs, w.idle = js.Value{}, nil, nil
}
