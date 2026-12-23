// SPDX-License-Identifier: Unlicense OR MIT

package player

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"path"
	"sync"
	"sync/atomic"
	"syscall/js"
	"time"

	"komarugram/internal/crash"
)

// Stream gives the page a file it can seek in, for a <video> of its own. A
// service worker (web/stream.js) answers the element's requests with what is
// read here, so the bytes can come from a download still in progress.
type Stream struct {
	url      string
	kind     string
	content  io.ReaderAt
	size     int64
	requests atomic.Int64
}

// streams are the files served, by address.
var streams = struct {
	sync.Mutex
	open    map[string]*Stream
	listens bool
}{open: map[string]*Stream{}}

// workerTimeout is how long the service worker may take to start.
const workerTimeout = 10 * time.Second

// Serve publishes content to this page under an unguessable address. It
// waits for the service worker, so it is not for the UI's goroutine. It fails
// where there are none: outside HTTPS and localhost, say. The extension of
// name tells the type.
func Serve(name string, content io.ReaderAt, size int64) (*Stream, error) {
	if err := startWorker(); err != nil {
		return nil, err
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return nil, err
	}
	base := js.Global().Get("document").Get("baseURI")
	url := js.Global().Get("URL").New("stream/"+hex.EncodeToString(raw[:])+"/"+name, base).Get("href").String()
	kind := "video/mp4"
	if path.Ext(name) == ".webm" {
		kind = "video/webm"
	}
	s := &Stream{url: url, kind: kind, content: content, size: size}
	streams.Lock()
	streams.open[url] = s
	streams.Unlock()
	return s, nil
}

// URL is the address to give to the element.
func (s *Stream) URL() string { return s.url }

// Requests counts how many times data was asked for.
func (s *Stream) Requests() int64 { return s.requests.Load() }

// Idle is for the streams handed to other apps, which there are none of here.
func (s *Stream) Idle() time.Duration { return 0 }

// Close stops serving.
func (s *Stream) Close() error {
	streams.Lock()
	defer streams.Unlock()
	delete(streams.open, s.url)
	return nil
}

// startWorker registers the service worker, once for the browser, and waits
// until this page's requests go through it.
func startWorker() error {
	workers := js.Global().Get("navigator").Get("serviceWorker")
	if !workers.Truthy() {
		return errors.New("the browser has no service workers here")
	}
	if js.Global().Get("komarugramNoWorker").Truthy() {
		return errors.New("the page was opened without its service worker")
	}
	streams.Lock()
	if !streams.listens {
		streams.listens = true
		// For as long as the page lives.
		workers.Set("onmessage", js.FuncOf(answer))
	}
	streams.Unlock()
	if workers.Get("controller").Truthy() {
		return nil
	}
	// Registered before, by the page once the client ran (web/offline.js), it
	// is not again: that would wait for what the worker still does for a page
	// just left.
	registration, err := await(workers.Call("getRegistration"))
	if err != nil {
		return err
	}
	if !registration.Truthy() || !registration.Get("active").Truthy() {
		if _, err := await(workers.Call("register", "stream.js", map[string]any{"updateViaCache": "none"})); err != nil {
			return err
		}
		if registration, err = await(workers.Get("ready")); err != nil {
			return err
		}
	}
	// The worker serves pages of its own build only (web/stream.js).
	build := ""
	if list := js.Global().Get("komarugramBuild"); list.Truthy() {
		build = list.Get("id").String()
	}
	registration.Get("active").Call("postMessage", map[string]any{"claim": build})
	for wait := time.Now().Add(workerTimeout); !workers.Get("controller").Truthy(); {
		if time.Now().After(wait) {
			return errors.New("the service worker does not serve the page")
		}
		time.Sleep(10 * time.Millisecond)
	}
	return nil
}

// await waits for promise, for workerTimeout at most.
func await(promise js.Value) (js.Value, error) {
	type result struct {
		value js.Value
		err   error
	}
	done := make(chan result, 1)
	var then, fail js.Func
	release := func() {
		then.Release()
		fail.Release()
	}
	then = js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- result{value: args[0]}
		release()
		return nil
	})
	fail = js.FuncOf(func(_ js.Value, args []js.Value) any {
		done <- result{err: errors.New(args[0].Call("toString").String())}
		release()
		return nil
	})
	promise.Call("then", then, fail)
	timeout := time.NewTimer(workerTimeout)
	defer timeout.Stop()
	select {
	case r := <-done:
		return r.value, r.err
	case <-timeout.C:
		return js.Value{}, errors.New("the service worker does not start")
	}
}

// answer reads the range the service worker asks for, off the event's
// goroutine: it may have to be downloaded.
func answer(_ js.Value, args []js.Value) any {
	data, ports := args[0].Get("data"), args[0].Get("ports")
	if ports.Length() == 0 || data.Get("stream").Type() != js.TypeString {
		return nil
	}
	port := ports.Index(0)
	start, end := int64(data.Get("start").Float()), int64(data.Get("end").Float())
	streams.Lock()
	s := streams.open[data.Get("stream").String()]
	streams.Unlock()
	refuse := func(status int) { port.Call("postMessage", map[string]any{"status": status}) }
	switch {
	case s == nil:
		refuse(404)
		return nil
	case start < 0 || start >= s.size || end <= start:
		refuse(416)
		return nil
	}
	s.requests.Add(1)
	go func() {
		defer crash.Recover("page stream", func(*crash.Panic) { refuse(500) })
		buf := make([]byte, min(end, s.size)-start)
		n, _ := s.content.ReadAt(buf, start)
		if n == 0 {
			refuse(502)
			return
		}
		bytes := js.Global().Get("Uint8Array").New(n)
		js.CopyBytesToJS(bytes, buf[:n])
		port.Call("postMessage", map[string]any{"bytes": bytes, "size": s.size, "type": s.kind}, []any{bytes.Get("buffer")})
	}()
	return nil
}
