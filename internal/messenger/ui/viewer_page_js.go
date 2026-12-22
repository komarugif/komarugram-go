// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"math"
	"strings"
	"sync"
	"syscall/js"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
	"komarugram/pkg/player"
)

// pageVideos is set where a page plays the videos of the viewer.
const pageVideos = true

// pageVideoLeaves is how long a video closed stays under the canvas, paused,
// for the canvas to be drawn over its hole.
const pageVideoLeaves = 500 * time.Millisecond

// elementVideo is a pageVideo of a <video>.
type elementVideo struct {
	// stage holds the video and the elements of the plates over it.
	stage, video js.Value
	stream       *player.Stream
	funcs        []js.Func
	long         time.Duration
	changed      func()

	mu     sync.Mutex
	shown  bool // Its first picture was drawn.
	closed bool
	kept   image.Image
	plates []js.Value
	styles map[int]string // The styles last given: 0 the video's, from 1 the plates'.
}

func openPageVideo(ctx context.Context, m model.Message, f *audioFile, start time.Duration, changed func(), fail func(error)) (pageVideo, error) {
	name := "video.mp4"
	if strings.Contains(m.Media.MIMEType, "webm") || strings.Contains(m.Media.MIMEType, "matroska") {
		name = "video.webm"
	}
	stream, err := player.Serve(name, f.r, f.size)
	if err != nil {
		return nil, err
	}
	doc := js.Global().Get("document")
	v := &elementVideo{stage: doc.Call("createElement", "div"), video: doc.Call("createElement", "video"), stream: stream, changed: changed, styles: map[int]string{}}
	v.stage.Set("className", "gio-under")
	v.stage.Call("append", v.video)
	v.video.Set("playsInline", true)
	v.video.Set("preload", "auto")

	opened := make(chan error, 1)
	settle := func(err error) bool {
		select {
		case opened <- err:
			return true
		default:
			return false
		}
	}
	v.on("loadedmetadata", func() { settle(nil) })
	v.on("error", func() {
		reason := "it does not play"
		if e := v.video.Get("error"); e.Truthy() {
			reason = fmt.Sprintf("error %d %s", e.Get("code").Int(), e.Get("message").String())
		}
		err := fmt.Errorf("%w: the page's video: %s", errFormat, reason)
		if !settle(err) {
			fail(err)
		}
	})
	for _, name := range []string{"play", "playing", "pause", "waiting", "seeked", "ended"} {
		v.on(name, changed)
	}
	first := func() {
		v.mu.Lock()
		v.shown = true
		v.mu.Unlock()
		changed()
	}
	if v.video.Get("requestVideoFrameCallback").Type() == js.TypeFunction {
		v.video.Call("requestVideoFrameCallback", v.fn(first))
	} else {
		v.on("loadeddata", first)
	}
	v.video.Set("src", stream.URL())

	select {
	case err = <-opened:
	case <-ctx.Done():
		err = ctx.Err()
	}
	if err == nil && v.video.Get("videoWidth").Int() == 0 {
		// Of the two, the browser plays the sound alone.
		err = fmt.Errorf("%w: the page does not decode the picture", errFormat)
	}
	if err == nil {
		v.long = m.Media.Duration
		if long := v.video.Get("duration").Float(); !math.IsNaN(long) && !math.IsInf(long, 0) {
			v.long = time.Duration(long * float64(time.Second))
		}
		if v.long <= 0 {
			err = fmt.Errorf("%w: no length", errFormat)
		}
	}
	if err != nil {
		v.Close()
		return nil, err
	}
	// From here on an error is of the playback: opened stays full.
	settle(nil)
	if start > 0 {
		v.video.Set("currentTime", start.Seconds())
	}
	return v, nil
}

// fn is do as a function of the page's, released with the video.
func (v *elementVideo) fn(do func()) js.Func {
	f := js.FuncOf(func(js.Value, []js.Value) any {
		do()
		return nil
	})
	v.funcs = append(v.funcs, f)
	return f
}

func (v *elementVideo) on(event string, do func()) {
	v.video.Call("addEventListener", event, v.fn(do))
}

func (v *elementVideo) length() time.Duration { return v.long }

func (v *elementVideo) Pause() { v.video.Call("pause") }

func (v *elementVideo) Resume() {
	// A browser that wants a click first refuses: it stays paused then, which
	// the play button shows.
	v.video.Call("play").Call("catch", js.Global().Get("Function").Get("prototype"))
}

func (v *elementVideo) Ended() bool { return v.video.Get("ended").Bool() }

func (v *elementVideo) Playing() bool { return !v.video.Get("paused").Bool() }

func (v *elementVideo) Position() int64 {
	return int64(v.video.Get("currentTime").Float() * audio.Rate)
}

func (v *elementVideo) SeekSample(pos int64) error {
	v.video.Set("currentTime", float64(pos)/audio.Rate)
	return nil
}

func (v *elementVideo) SetVolume(volume float64) { v.video.Set("volume", min(1, max(0, volume))) }

func (v *elementVideo) SetTempo(speed float64) { v.video.Set("playbackRate", speed) }

func (v *elementVideo) buffering() bool {
	const haveFutureData = 3
	return v.video.Get("readyState").Int() < haveFutureData
}

func (v *elementVideo) ready() bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.shown && !v.closed
}

func (v *elementVideo) still(size image.Point) image.Image {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.kept != nil || size.X <= 0 || size.Y <= 0 {
		return v.kept
	}
	canvas := js.Global().Get("document").Call("createElement", "canvas")
	canvas.Set("width", size.X)
	canvas.Set("height", size.Y)
	context := canvas.Call("getContext", "2d")
	if !context.Truthy() {
		return nil
	}
	context.Call("drawImage", v.video, 0, 0, size.X, size.Y)
	im := image.NewRGBA(image.Rectangle{Max: size})
	js.CopyBytesToGo(im.Pix, js.Global().Get("Uint8Array").New(context.Call("getImageData", 0, 0, size.X, size.Y).Get("data").Get("buffer")))
	v.kept = im
	return im
}

func (v *elementVideo) place(w *appwindow.Window, at videoPlace) {
	v.mu.Lock()
	defer v.mu.Unlock()
	view := w.PageElement()
	if v.closed || !view.Truthy() {
		return
	}
	if !v.stage.Get("parentNode").Equal(view) {
		// Under the canvas, over a video that leaves.
		view.Call("insertBefore", v.stage, view.Call("querySelector", "canvas"))
	}
	if at.hole {
		v.kept = nil
	}
	// The window is measured in pixels of the screen, the page in its own.
	scale := js.Global().Get("devicePixelRatio").Float()
	box := func(r image.Rectangle) string {
		return fmt.Sprintf("left:%.3fpx;top:%.3fpx;width:%.3fpx;height:%.3fpx", float64(r.Min.X)/scale, float64(r.Min.Y)/scale, float64(r.Dx())/scale, float64(r.Dy())/scale)
	}
	style := func(i int, element js.Value, css string) {
		if v.styles[i] != css {
			v.styles[i] = css
			element.Get("style").Set("cssText", css)
		}
	}
	style(0, v.video, box(at.picture))
	for len(v.plates) < len(at.plates) {
		plate := js.Global().Get("document").Call("createElement", "div")
		v.stage.Call("append", plate)
		v.plates = append(v.plates, plate)
	}
	for i, plate := range v.plates {
		if i >= len(at.plates) || at.plates[i].shown <= 0 {
			style(i+1, plate, "display:none")
			continue
		}
		p := at.plates[i]
		// Gio's blur of a radius is about a Gaussian of half of it.
		blur := fmt.Sprintf("blur(%.2fpx)", float64(at.blurred)/2/scale)
		style(i+1, plate, fmt.Sprintf("%s;border-radius:%.2fpx;opacity:%.3f;-webkit-backdrop-filter:%s;backdrop-filter:%s", box(p.area), float64(at.radius)/scale, p.shown, blur, blur))
	}
}

func (v *elementVideo) Close() {
	v.mu.Lock()
	closed := v.closed
	v.closed, v.kept = true, nil
	v.mu.Unlock()
	if closed {
		return
	}
	v.Pause()
	_ = v.stream.Close()
	time.AfterFunc(pageVideoLeaves, func() {
		// Without a source, it gives back its decoder and what it loaded.
		v.stage.Call("remove")
		v.video.Call("removeAttribute", "src")
		v.video.Call("load")
		for _, f := range v.funcs {
			f.Release()
		}
		v.funcs = nil
	})
}
