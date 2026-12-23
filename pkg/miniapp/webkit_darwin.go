// SPDX-License-Identifier: Unlicense OR MIT

//go:build darwin && !ios && cgo

package miniapp

/*
#cgo darwin CFLAGS: -fblocks -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework AppKit -framework WebKit
#include <stdlib.h>
#include "webkit_darwin.h"
*/
import "C"

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"net/url"
	"runtime/cgo"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"unsafe"
)

const embeddedOK = true

func embeddedRuntime() (bool, bool) { return true, true }

func embeddedRuntimeSearch() {}

func webKitAvailable() bool { return C.kgHasProfiles() != 0 }

// WebKit owns the stores. Derive a stable identifier from the same
// account and app directory the other backends use. Never use Safari's
// shared default store, even for the news panel.
func webKitProfile(dir string) string {
	sum := sha256.Sum256([]byte(dir))
	sum[6] = sum[6]&15 | 0x50
	sum[8] = sum[8]&63 | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

type wkResult struct {
	text          string
	width, height int
	err           error
}

// All native calls are queued on AppKit's main thread. In particular,
// a Gio frame must never wait for AppKit while it is serving that frame.
type wkView struct {
	key          C.uintptr_t
	bridge       *Bridge
	notify       func(EmbedState)
	started      chan struct{}
	exited       chan struct{}
	closing      atomic.Bool
	serial       atomic.Uint64
	pending      sync.Map
	mu           sync.Mutex
	page         EmbedState
	committedURL string
	err          error
	frames       map[uint64]string
}

type wkEmbed struct{ *wkView }

func wkURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != ""
}

func (v *wkView) open(parent uintptr, raw, profile, script string, page Page) {
	v.started = make(chan struct{})
	v.exited = make(chan struct{})
	v.frames = make(map[uint64]string)
	v.page.URL = raw
	v.key = C.uintptr_t(cgo.NewHandle(v))
	if v.bridge != nil {
		v.bridge.exited = v.exited
	}
	address, store, source := C.CString(raw), C.CString(profile), C.CString(script)
	defer C.free(unsafe.Pointer(address))
	defer C.free(unsafe.Pointer(store))
	defer C.free(unsafe.Pointer(source))
	C.kgOpen(v.key, C.uintptr_t(parent), address, store, source, C.int(page.Width), C.int(page.Height))
}

func openEmbedded(ctx context.Context, _, raw string, parent uintptr, bounds image.Rectangle, notify func(EmbedState)) (embedDriver, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !wkURL(raw) {
		return nil, errors.New("invalid site URL")
	}
	e := &wkEmbed{&wkView{notify: notify}}
	e.open(parent, raw, webKitProfile("komarugram/news-sites"), "", Page{})
	e.setBounds(bounds)
	return e, nil
}

func launchWebKit(ctx context.Context, raw, dir string, ephemeral bool, page Page, transport bool) (*Bridge, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !wkURL(raw) {
		return nil, errors.New("invalid WebKit URL")
	}
	var profile, script string
	if !ephemeral {
		profile = webKitProfile(dir)
	}
	if transport {
		script = strings.ReplaceAll(proxy, "SEND", "window.webkit.messageHandlers.telegram.postMessage")
	}
	if page.Width <= 0 {
		page.Width = 420
	}
	if page.Height <= 0 {
		page.Height = 720
	}
	b := &Bridge{profile: dir, ephemeral: ephemeral, mainThread: true}
	v := &wkView{bridge: b}
	b.proto = v
	b.cancel = v.close
	v.open(0, raw, profile, script, page)
	select {
	case <-ctx.Done():
		v.close()
		return nil, ctx.Err()
	case <-v.started:
		if err := v.failure(); err != nil {
			return nil, err
		}
		return b, nil
	}
}

func wkViewFor(key C.uintptr_t) *wkView { return cgo.Handle(key).Value().(*wkView) }

//export kgStarted
func kgStarted(key C.uintptr_t, failure *C.char) {
	v := wkViewFor(key)
	if failure != nil {
		v.mu.Lock()
		v.err = errors.New(C.GoString(failure))
		v.mu.Unlock()
	}
	close(v.started)
	if v.notify != nil {
		v.notify(v.state())
	}
}

//export kgFailed
func kgFailed(key C.uintptr_t, failure *C.char) {
	v := wkViewFor(key)
	err := errors.New(C.GoString(failure))
	v.mu.Lock()
	v.err = err
	v.mu.Unlock()
	if v.bridge != nil {
		v.bridge.mu.Lock()
		v.bridge.err = err
		v.bridge.mu.Unlock()
	}
	if v.notify != nil {
		v.notify(v.state())
	}
}

//export kgStopped
func kgStopped(key C.uintptr_t) {
	v := wkViewFor(key)
	v.closing.Store(true)
	close(v.exited)
	cgo.Handle(key).Delete()
}

//export kgPage
func kgPage(key C.uintptr_t, address *C.char, back, forward, committed C.int) {
	v := wkViewFor(key)
	page := EmbedState{URL: C.GoString(address), CanBack: back != 0, CanForward: forward != 0}
	v.mu.Lock()
	// Do not attribute a provisional navigation to the loaded document.
	changed := v.committedURL != page.URL
	if committed != 0 || originOf(page.URL) == originOf(v.committedURL) {
		v.committedURL = page.URL
	} else {
		changed = false
	}
	v.page = page
	if committed != 0 {
		clear(v.frames)
	}
	v.mu.Unlock()
	if v.bridge != nil && changed {
		v.bridge.navigated(page.URL)
	}
	if v.notify != nil {
		v.notify(page)
	}
}

//export kgAsk
func kgAsk(key C.uintptr_t, address *C.char) {
	if b := wkViewFor(key).bridge; b != nil {
		b.windowAsk(C.GoString(address))
	}
}

//export kgMessage
func kgMessage(key C.uintptr_t, frame C.uint64_t, source, payload *C.char) {
	v := wkViewFor(key)
	id := uint64(frame)
	origin := originOf(C.GoString(source))
	v.mu.Lock()
	v.frames[id] = origin
	delete(v.frames, id-128)
	v.mu.Unlock()
	v.bridge.message(C.GoString(payload), strconv.FormatUint(id, 10), origin)
}

//export kgReply
func kgReply(key C.uintptr_t, req C.uint64_t, text, failure *C.char, width, height C.int) {
	v := wkViewFor(key)
	if ch, ok := v.pending.LoadAndDelete(uint64(req)); ok {
		r := wkResult{text: C.GoString(text), width: int(width), height: int(height)}
		if failure != nil {
			r.err = errors.New(C.GoString(failure))
		}
		ch.(chan wkResult) <- r
	}
}

func (v *wkView) post(op C.int, text string, req, frame uint64, rect image.Rectangle) {
	s := C.CString(text)
	defer C.free(unsafe.Pointer(s))
	C.kgCommand(v.key, op, s, C.uint64_t(req), C.uint64_t(frame), C.int(rect.Min.X), C.int(rect.Min.Y), C.int(rect.Dx()), C.int(rect.Dy()))
}

func (v *wkView) command(op C.int) { v.post(op, "", 0, 0, image.Rectangle{}) }

func (v *wkView) close() {
	if v.closing.CompareAndSwap(false, true) {
		v.command(C.KGClose)
	}
}

func (v *wkView) shutdown(context.Context) error { v.close(); return nil }

func (v *wkView) done() <-chan struct{} { return v.exited }

func (v *wkView) ready() bool {
	select {
	case <-v.started:
		return !v.closing.Load() && v.failure() == nil
	default:
		return false
	}
}

func (v *wkView) failure() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.err
}

func (v *wkView) state() EmbedState {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.page
}

func (v *wkView) setBounds(rect image.Rectangle) { v.post(C.KGPlace, "", 0, 0, rect) }

func (v *wkView) setVisible(on bool) {
	if on {
		v.command(C.KGShow)
	} else {
		v.command(C.KGHide)
	}
}

func (v *wkView) back() { v.command(C.KGBack) }

func (v *wkView) forward() { v.command(C.KGForward) }

func (v *wkView) reload() { v.command(C.KGReload) }

func (e *wkEmbed) navigate(raw string) { _ = e.wkView.navigate(context.Background(), raw) }

func (v *wkView) navigate(ctx context.Context, raw string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if !wkURL(raw) {
		return errors.New("invalid WebKit URL")
	}
	v.post(C.KGLoad, raw, 0, 0, image.Rectangle{})
	return nil
}

func (v *wkView) request(ctx context.Context, op C.int, text string, frame uint64, rect image.Rectangle) wkResult {
	if err := ctx.Err(); err != nil {
		return wkResult{err: err}
	}
	req := v.serial.Add(1)
	ch := make(chan wkResult, 1)
	v.pending.Store(req, ch)
	defer v.pending.Delete(req)
	v.post(op, text, req, frame, rect)
	select {
	case r := <-ch:
		return r
	case <-ctx.Done():
		return wkResult{err: ctx.Err()}
	case <-v.exited:
		return wkResult{err: errors.New("WebKit window closed")}
	}
}

func (v *wkView) windowSize(ctx context.Context) (int, int, error) {
	r := v.request(ctx, C.KGWindowSize, "", 0, image.Rectangle{})
	return r.width, r.height, r.err
}

func (v *wkView) setWindowBounds(ctx context.Context, x, y, width, height int) error {
	return v.request(ctx, C.KGWindowBounds, "", 0, image.Rect(x, y, x+width, y+height)).err
}

func (v *wkView) pageOrigin() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return originOf(v.committedURL)
}

func (v *wkView) frameOrigin(frame string) (string, bool) {
	id, err := strconv.ParseUint(frame, 10, 64)
	if err != nil {
		return "", false
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	origin, ok := v.frames[id]
	return origin, ok && origin != ""
}

func (v *wkView) evalIn(ctx context.Context, frame, expression string) error {
	origin, ok := v.frameOrigin(frame)
	if !ok {
		return errors.New("the page that asked is gone")
	}
	id, _ := strconv.ParseUint(frame, 10, 64)
	// Check again inside the target frame, after any queued navigation.
	encoded, _ := json.Marshal(origin)
	script := "if (location.origin !== " + string(encoded) + ") throw new Error('origin changed');\n" + expression
	return v.request(ctx, C.KGEval, script, id, image.Rectangle{}).err
}

func (v *wkView) eval(ctx context.Context, expression string, value bool) (string, error) {
	if value {
		expression = "return (" + expression + "\n)"
	}
	r := v.request(ctx, C.KGEval, expression, 0, image.Rectangle{})
	return r.text, r.err
}
