// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"strings"
	"syscall/js"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"
	"komarugram/pkg/player"
)

// pageVideoLeaves is how long the plates under a video closed stay, for the
// canvas to be drawn over them.
const pageVideoLeaves = 500 * time.Millisecond

// elementVideo is a pageVideo of a <video>.
type elementVideo struct {
	*pagevideo.Element
	// stage holds, from the bottom up, what the plates have under them
	// beside the video, the video, and the elements that blur it.
	stage  js.Value
	closed bool
	kept   image.Image
	bases  []pageDiv
	plates []pageDiv
}

// pageDiv is a <div> of the page, and the style it was last given.
type pageDiv struct {
	js.Value
	css string
}

func (d *pageDiv) style(css string) {
	if d.css != css {
		d.css = css
		d.Get("style").Set("cssText", css)
	}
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
	v := &elementVideo{stage: js.Global().Get("document").Call("createElement", "div")}
	v.stage.Set("className", "gio-under")
	v.Element = pagevideo.NewElement(stream.URL(), start, pagevideo.Options{Changed: changed, Failed: fail}, func() { _ = stream.Close() })
	v.PutIn(v.stage)
	if err := v.Open(ctx, m.Media.Duration, false); err != nil {
		return nil, err
	}
	return v, nil
}

func (v *elementVideo) length() time.Duration { return v.Length() }

func (v *elementVideo) buffering() bool { return v.Buffering() }

func (v *elementVideo) ready() bool { return v.Ready() }

func (v *elementVideo) still(size image.Point) image.Image {
	if v.kept == nil {
		if im := v.Still(size); im != nil {
			v.kept = im
		}
	}
	return v.kept
}

func (v *elementVideo) place(w *appwindow.Window, at videoPlace) {
	view := w.Page.Element()
	if v.closed || !view.Truthy() {
		return
	}
	if !v.stage.Get("parentNode").Equal(view) {
		// Under the canvas, over the other videos and one that leaves.
		view.Call("insertBefore", v.stage, view.Call("querySelector", "canvas"))
	}
	if at.hole {
		v.kept = nil
	}
	v.SetStyle(pagevideo.Box(at.picture) + ";z-index:1")
	for len(v.plates) < len(at.plates) {
		for _, list := range []*[]pageDiv{&v.bases, &v.plates} {
			div := js.Global().Get("document").Call("createElement", "div")
			v.stage.Call("append", div)
			*list = append(*list, pageDiv{Value: div})
		}
	}
	scale := js.Global().Get("devicePixelRatio").Float()
	for i := range v.plates {
		if i >= len(at.plates) || at.plates[i].shown <= 0 {
			v.bases[i].style("display:none")
			v.plates[i].style("display:none")
			continue
		}
		p := at.plates[i]
		css := fmt.Sprintf("%s;border-radius:%.2fpx;opacity:%.3f", pagevideo.Box(p.area), float64(at.radius)/scale, p.shown)
		v.bases[i].style(css + ";z-index:0;background:#08090c")
		// Gio's blur of a radius is about a Gaussian of half of it.
		blur := fmt.Sprintf("blur(%.2fpx)", float64(at.blurred)/2/scale)
		v.plates[i].style(fmt.Sprintf("%s;z-index:2;-webkit-backdrop-filter:%s;backdrop-filter:%s", css, blur, blur))
	}
}

func (v *elementVideo) Close() {
	if v.closed {
		return
	}
	v.closed, v.kept = true, nil
	v.Element.Close()
	time.AfterFunc(pageVideoLeaves, func() { v.stage.Call("remove") })
}
