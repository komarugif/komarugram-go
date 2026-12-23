// SPDX-License-Identifier: Unlicense OR MIT

package pagevideo

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"
	"syscall/js"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"

	"komarugram/pkg/audio"
)

// Supported is set where windows are in a page.
const Supported = true

const (
	// leaves is how long an element closed stays under the canvas, paused,
	// for the canvas to be drawn over its hole.
	leaves = 500 * time.Millisecond
	// firstPicture is how long the first picture of a file already here may
	// take.
	firstPicture = 5 * time.Second
)

// hostPage is the window's place in the page.
type hostPage struct {
	view, layer js.Value
}

// Attach takes the window's place in the page from its events.
func (h *hostPage) Attach(e event.Event) {
	if view, ok := e.(app.JSViewEvent); ok {
		h.view, h.layer = view.Element, js.Value{}
	}
}

// Element is the element of the page the window's canvas is in; it is falsy
// once the window is gone.
func (h *hostPage) Element() js.Value { return h.view }

// under is what holds the videos, below all else of the window.
func (h *hostPage) under() js.Value {
	if !h.layer.Truthy() && h.view.Truthy() {
		h.layer = js.Global().Get("document").Call("createElement", "div")
		h.layer.Set("className", "gio-under")
		h.layer.Call("setAttribute", "aria-hidden", "true")
		h.view.Call("prepend", h.layer)
	}
	return h.layer
}

// Options are how an Element plays.
type Options struct {
	// Loop plays it over and over, Muted without its sound.
	Loop, Muted bool
	// Stream, a MediaStream, is what it shows in place of a file, and Mirror
	// shows it as in a mirror.
	Stream js.Value
	Mirror bool
	// Changed is called as it starts, stops, waits or has its first picture;
	// Seeked as it shows the place it was moved to; Failed on an error after
	// it opened.
	Changed, Seeked func()
	Failed          func(error)
}

// Element is a <video> of the page. Its positions are in samples of
// audio.Rate, as those of the other playbacks.
type Element struct {
	video   js.Value
	release func()
	options Options
	funcs   []js.Func
	long    time.Duration
	tempo   float64
	shown   bool // A picture was presented since it was put in the page.
	closed  bool
	first   js.Func
	waiting bool
	css     string
}

// NewElement makes an element that plays url from at. release is called once
// it is closed.
func NewElement(url string, at time.Duration, o Options, release func()) *Element {
	v := &Element{video: js.Global().Get("document").Call("createElement", "video"), release: release, options: o, tempo: 1}
	for name, value := range map[string]any{"playsInline": true, "preload": "auto", "loop": o.Loop, "muted": o.Muted, "disablePictureInPicture": true, "disableRemotePlayback": true} {
		v.video.Set(name, value)
	}
	if o.Changed != nil {
		for _, name := range []string{"play", "playing", "pause", "waiting", "seeked", "ended"} {
			v.on(name, o.Changed)
		}
	}
	if o.Seeked != nil {
		v.on("seeked", o.Seeked)
	}
	v.first = v.fn(func() {
		v.waiting, v.shown = false, true
		if o.Changed != nil {
			o.Changed()
		}
	})
	if o.Stream.Truthy() {
		v.video.Set("srcObject", o.Stream)
	} else {
		v.video.Set("src", url)
	}
	if at > 0 {
		v.SeekTime(at)
	}
	return v
}

// Open waits until the video is known, or ctx is done, and for its first
// picture if asked; an error closes it. length is what it is taken for when
// the file does not tell.
func (v *Element) Open(ctx context.Context, length time.Duration, picture bool) error {
	opened, loaded := make(chan error, 1), make(chan struct{}, 1)
	settle := func(err error) bool {
		select {
		case opened <- err:
			return true
		default:
			return false
		}
	}
	v.on("loadedmetadata", func() { settle(nil) })
	v.on("loadeddata", func() {
		select {
		case loaded <- struct{}{}:
		default:
		}
	})
	v.on("error", func() {
		reason := "it does not play"
		if e := v.video.Get("error"); e.Truthy() {
			reason = fmt.Sprintf("error %d %s", e.Get("code").Int(), e.Get("message").String())
		}
		err := fmt.Errorf("%w: %s", ErrFormat, reason)
		if !settle(err) && v.options.Failed != nil && !v.closed {
			v.options.Failed(err)
		}
	})
	var err error
	select {
	case err = <-opened:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err == nil && v.video.Get("videoWidth").Int() == 0 {
		// Of the two, the browser plays the sound alone.
		err = fmt.Errorf("%w: it does not decode the picture", ErrFormat)
	}
	if err == nil {
		v.long = length
		if long := v.video.Get("duration").Float(); !math.IsNaN(long) && !math.IsInf(long, 0) {
			v.long = time.Duration(long * float64(time.Second))
		}
		if v.long <= 0 {
			err = fmt.Errorf("%w: no length", ErrFormat)
		}
	}
	if err == nil && picture {
		timeout := time.NewTimer(firstPicture)
		select {
		case <-loaded:
		case <-timeout.C:
		case <-ctx.Done():
			err = ctx.Err()
		}
		timeout.Stop()
	}
	if err != nil {
		v.Close()
		return err
	}
	// From here on an error is of the playback: opened stays full.
	settle(nil)
	return nil
}

// fn is do as a function of the page's, released with the video.
func (v *Element) fn(do func()) js.Func {
	f := js.FuncOf(func(js.Value, []js.Value) any {
		do()
		return nil
	})
	v.funcs = append(v.funcs, f)
	return f
}

func (v *Element) on(event string, do func()) {
	v.video.Call("addEventListener", event, v.fn(do))
}

// Size is how large the video is, in its own pixels.
func (v *Element) Size() image.Point {
	return image.Pt(v.video.Get("videoWidth").Int(), v.video.Get("videoHeight").Int())
}

// Length is how long it plays.
func (v *Element) Length() time.Duration { return v.long }

func (v *Element) Pause() { v.video.Call("pause") }

func (v *Element) Resume() {
	// A browser that wants a click first refuses: it stays paused then, which
	// the play button shows.
	v.video.Call("play").Call("catch", js.Global().Get("Function").Get("prototype"))
}

func (v *Element) Ended() bool { return v.video.Get("ended").Bool() }

func (v *Element) Playing() bool { return !v.video.Get("paused").Bool() }

// Time is where in the video it is.
func (v *Element) Time() time.Duration {
	return time.Duration(v.video.Get("currentTime").Float() * float64(time.Second))
}

// SeekTime moves it to at.
func (v *Element) SeekTime(at time.Duration) { v.video.Set("currentTime", at.Seconds()) }

func (v *Element) Position() int64 {
	return int64(v.video.Get("currentTime").Float() * audio.Rate)
}

func (v *Element) SeekSample(pos int64) error {
	v.video.Set("currentTime", float64(pos)/audio.Rate)
	return nil
}

func (v *Element) SetVolume(volume float64) { v.video.Set("volume", min(1, max(0, volume))) }

func (v *Element) SetTempo(speed float64) {
	v.tempo = speed
	v.video.Set("playbackRate", speed)
}

func (v *Element) Tempo() float64 { return v.tempo }

// Buffering tells whether it waits for the file.
func (v *Element) Buffering() bool {
	const haveFutureData = 3
	return v.video.Get("readyState").Int() < haveFutureData
}

// Ready tells whether the page shows its picture.
func (v *Element) Ready() bool { return v.shown && !v.closed }

// Still is the picture shown now, scaled to size; nil without one.
func (v *Element) Still(size image.Point) image.Image {
	const haveCurrentData = 2
	if size.X <= 0 || size.Y <= 0 || v.closed || v.video.Get("readyState").Int() < haveCurrentData {
		return nil
	}
	canvas := js.Global().Get("document").Call("createElement", "canvas")
	canvas.Set("width", size.X)
	canvas.Set("height", size.Y)
	context := canvas.Call("getContext", "2d", map[string]any{"willReadFrequently": true})
	if !context.Truthy() {
		return nil
	}
	if v.options.Mirror {
		context.Call("setTransform", -1, 0, 0, 1, size.X, 0)
	}
	context.Call("drawImage", v.video, 0, 0, size.X, size.Y)
	im := image.NewRGBA(image.Rectangle{Max: size})
	js.CopyBytesToGo(im.Pix, js.Global().Get("Uint8Array").New(context.Call("getImageData", 0, 0, size.X, size.Y).Get("data").Get("buffer")))
	return im
}

// PutIn puts the video in parent, unless it is there. Its picture is then
// waited for: the page has to draw it before a window is opened over it.
func (v *Element) PutIn(parent js.Value) {
	if v.closed || !parent.Truthy() || v.video.Get("parentNode").Equal(parent) {
		return
	}
	parent.Call("append", v.video)
	v.shown = false
	if v.waiting {
		return
	}
	v.waiting = true
	if v.video.Get("requestVideoFrameCallback").Type() == js.TypeFunction {
		v.video.Call("requestVideoFrameCallback", v.first)
	} else {
		v.video.Call("addEventListener", "timeupdate", v.first, map[string]any{"once": true})
	}
}

// SetStyle gives it the CSS css.
func (v *Element) SetStyle(css string) {
	if v.css != css {
		v.css = css
		v.video.Get("style").Set("cssText", css)
	}
}

// Box is the CSS that puts an element at r, in pixels of the window.
func Box(r image.Rectangle) string {
	// The window is measured in pixels of the screen, the page in its own.
	scale := js.Global().Get("devicePixelRatio").Float()
	return fmt.Sprintf("left:%.3fpx;top:%.3fpx;width:%.3fpx;height:%.3fpx", float64(r.Min.X)/scale, float64(r.Min.Y)/scale, float64(r.Dx())/scale, float64(r.Dy())/scale)
}

func (v *Element) show(h *Host, at placing) {
	v.PutIn(h.under())
	order := 1
	if at.above {
		order = 2
	}
	css := fmt.Sprintf("%s;object-fit:cover;z-index:%d", Box(at.rect), order)
	if at.radius > 0 {
		css += fmt.Sprintf(";border-radius:%.2fpx", float64(at.radius)/js.Global().Get("devicePixelRatio").Float())
	}
	if v.options.Mirror {
		css += ";transform:scaleX(-1)"
	}
	v.SetStyle(css)
}

// hide leaves it where it is, below the others: the canvas is drawn over it.
func (v *Element) hide() {
	if v.css != "" {
		v.SetStyle(strings.NewReplacer("z-index:1", "z-index:0", "z-index:2", "z-index:0").Replace(v.css))
	}
}

// Close stops it and gives back its decoder and file.
func (v *Element) Close() {
	if v.closed {
		return
	}
	v.closed = true
	v.Pause()
	if v.release != nil {
		v.release()
	}
	time.AfterFunc(leaves, func() {
		v.video.Call("remove")
		v.video.Set("srcObject", nil)
		v.video.Call("removeAttribute", "src")
		v.video.Call("load")
		for _, f := range v.funcs {
			f.Release()
		}
		v.funcs = nil
	})
}

// blob is data as a file of the page's, of type mime, and what drops it.
func blob(data []byte, mime string) (string, func()) {
	bytes := js.Global().Get("Uint8Array").New(len(data))
	js.CopyBytesToJS(bytes, data)
	if mime == "" || mime == "video/quicktime" {
		mime = "video/mp4"
	}
	file := js.Global().Get("Blob").New([]any{bytes}, map[string]any{"type": mime})
	url := js.Global().Get("URL")
	address := url.Call("createObjectURL", file)
	return address.String(), func() { url.Call("revokeObjectURL", address) }
}

// Open opens the video of data, of type mime, to play without its sound, over
// and over. kept is given its stills, the first of them, within box, before
// Open returns; changed draws the window again.
func Open(ctx context.Context, data []byte, mime string, box image.Point, kept func(image.Image), changed func()) (*Clip, error) {
	url, drop := blob(data, mime)
	c := &Clip{bytes: int64(len(data)), changed: changed, kept: kept}
	c.make = func(at time.Duration) element {
		var el *Element
		el = NewElement(url, at, Options{Loop: true, Muted: true, Changed: changed, Seeked: func() { c.seeked(el) }}, nil)
		return el
	}
	el := c.make(0).(*Element)
	c.spare = el
	if err := el.Open(ctx, time.Second, true); err != nil {
		drop()
		return nil, err
	}
	c.size = el.Size()
	if im := el.Still(cover(c.size, box)); im != nil {
		kept(im)
	}
	c.drop = drop
	return c, nil
}

// OpenSound opens the video of data, of type mime, to play with its sound, as
// its owner asks of the element returned. The clip shows it.
func OpenSound(ctx context.Context, data []byte, mime string, box image.Point, length time.Duration, kept func(image.Image), changed func(), failed func(error)) (*Clip, Sound, error) {
	url, drop := blob(data, mime)
	c := &Clip{bytes: int64(len(data)), changed: changed, kept: kept}
	el := NewElement(url, 0, Options{Changed: changed, Seeked: func() { c.seeked(c.own) }, Failed: failed}, drop)
	if err := el.Open(ctx, length, true); err != nil {
		return nil, nil, err
	}
	c.own, c.size = el, el.Size()
	if im := el.Still(cover(c.size, box)); im != nil {
		kept(im)
	}
	return c, el, nil
}

// OpenStream shows stream, a MediaStream of a camera, without its sound, until
// the clip is closed; the camera is its owner's. kept is given its stills, the
// first of them, within box, before OpenStream returns.
func OpenStream(ctx context.Context, stream js.Value, mirror bool, box image.Point, kept func(image.Image), changed func()) (*Clip, error) {
	c := &Clip{changed: changed, kept: kept}
	el := NewElement("", 0, Options{Muted: true, Stream: stream, Mirror: mirror, Changed: changed}, nil)
	el.Resume()
	// A camera has no length.
	if err := el.Open(ctx, time.Second, true); err != nil {
		return nil, err
	}
	c.own, c.size = el, el.Size()
	c.drop = el.Close
	c.Keep(box)
	return c, nil
}
