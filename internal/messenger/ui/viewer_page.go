// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"image/color"
	"math"
	"time"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
)

// In a browser the page's own <video> plays the videos of the viewer: the
// decoders here have the page's one thread, and fall behind. The element lies
// under the canvas, which the viewer clears where the picture is, and the
// controls, the caption and all else is drawn over the hole as over any
// picture. What Gio cannot blur, being under it, the page does: the plates are
// cleared too, and an element with a blurred backdrop lies under each.

// pageVideo is a video the page plays, its position in samples of
// audio.Rate as those of the other playbacks.
type pageVideo interface {
	audioPlayback
	SetTempo(speed float64)
	length() time.Duration
	// buffering tells whether it waits for the file.
	buffering() bool
	// ready tells whether the page shows its picture.
	ready() bool
	// still is the picture shown now, scaled to size, for when the canvas
	// has to cover the video: kept until it plays under the canvas again.
	still(size image.Point) image.Image
	// place puts the video under the canvas of w.
	place(w *appwindow.Window, at videoPlace)
}

// videoPlace is where a video of the page and the plates over it are, in
// pixels of the window.
type videoPlace struct {
	picture image.Rectangle
	plates  []pagePlate
	hole    bool
	// radius and blurred are those of the plates.
	radius, blurred int
}

// pagePlate is a plate over a video, and how much of it is seen.
type pagePlate struct {
	area  image.Rectangle
	shown float32
}

// plateRadius is the radius of the corners of the viewer's plates.
const plateRadius = unit.Dp(8)

// videoUnder is what the viewer clears of a frame for a video of the page to
// show, gathered as the frame is laid out.
type videoUnder struct {
	videoPlace
	// covered is set while the picture is not drawn into the window itself,
	// but fades or lies under the editor: it cannot be a hole then.
	covered bool
	// blur is set when the plates blur what is under them, and chrome is how
	// much of the controls is seen.
	blur   bool
	chrome float32
}

func (u *videoUnder) begin(covered bool) {
	*u = videoUnder{videoPlace: videoPlace{picture: u.picture, plates: u.plates[:0]}, covered: covered}
}

// clearPlates clears the plates found, before they are drawn.
func (u *videoUnder) clearPlates(gtx layout.Context) {
	u.radius, u.blurred = gtx.Dp(plateRadius), gtx.Dp(composerBlurRadius)
	for _, p := range u.plates {
		clearWindow(gtx, clip.UniformRRect(p.area, u.radius).Op(gtx.Ops), p.shown)
	}
}

// clearWindow clears shape of what the window drew so far, by amount, for
// what is under the window to show.
func clearWindow(gtx layout.Context, shape clip.Op, amount float32) {
	mask := paint.PushWindowMask(gtx.Ops)
	paint.FillShape(gtx.Ops, color.NRGBA{A: uint8(255*(1-amount) + .5)}, shape)
	mask.Pop()
}

// pageShade is how opaque black has to be over the page to darken it as alpha
// darkens what the window drew: Gio mixes light, the page mixes sRGB values.
func pageShade(alpha uint8) uint8 {
	return uint8(255*(1-math.Pow(1-float64(alpha)/255, 1/2.2)) + .5)
}

// loadPage has the page play m from f.
func (v *viewerVideo) loadPage(ctx context.Context, m model.Message, f *audioFile, start time.Duration, timescale uint32) error {
	page, err := openPageVideo(ctx, m, f, start, v.changed, func(err error) { v.fail(m, err) })
	if err != nil {
		f.close()
		return err
	}
	v.mu.Lock()
	defer v.mu.Unlock()
	if err := ctx.Err(); err != nil {
		page.Close()
		f.close()
		return err
	}
	v.loading, v.playback, v.page, v.stretch, v.release = false, page, page, page, f.close
	v.timescale = timescale
	v.samples = int64(page.length()) * audio.Rate / int64(time.Second)
	page.SetVolume(v.volume)
	page.SetTempo(v.speed)
	page.Resume()
	return nil
}

// onPage is m as the page plays it, nil when it does not.
func (v *viewerVideo) onPage(m model.Message) pageVideo {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.key != m.Key {
		return nil
	}
	return v.page
}

// place puts the video the page plays, if it does, under the frame just laid
// out.
func (v *viewerVideo) place(w *appwindow.Window, at videoPlace) {
	v.mu.Lock()
	page := v.page
	v.mu.Unlock()
	if page != nil && w != nil && !at.picture.Empty() {
		page.place(w, at)
	}
}
