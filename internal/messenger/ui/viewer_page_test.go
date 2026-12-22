// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"image/draw"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/pkg/audio"
)

// fakePageVideo is a video a page would play, whose picture is red.
type fakePageVideo struct {
	silentPlayback
	shows  bool
	stills int
	placed videoPlace
}

func (*fakePageVideo) SetTempo(float64)      {}
func (*fakePageVideo) Position() int64       { return 0 }
func (*fakePageVideo) length() time.Duration { return time.Minute }
func (*fakePageVideo) buffering() bool       { return false }
func (f *fakePageVideo) ready() bool         { return f.shows }
func (f *fakePageVideo) still(size image.Point) image.Image {
	f.stills++
	im := image.NewRGBA(image.Rectangle{Max: size})
	draw.Draw(im, im.Rect, image.NewUniform(color.RGBA{R: 255, A: 255}), image.Point{}, draw.Src)
	return im
}
func (f *fakePageVideo) place(_ *appwindow.Window, at videoPlace) {
	f.placed = at
	f.placed.plates = append([]pagePlate(nil), at.plates...)
}

// Over a video the page plays, the window is clear where its picture is, once
// it has one; as the viewer closes and its picture fades, the window draws a
// still of it itself.
func TestViewerClearsTheWindowOverAPageVideo(t *testing.T) {
	skipFrames(t)
	h, m, _ := videoViewer(t, videoPage)
	page := &fakePageVideo{}
	page.playing = true
	h.viewer.window = &appwindow.Window{}
	h.viewer.overlays = func() overlayPrefs { return overlayPrefs{toasts: true} }
	h.viewer.Open(1, m, nil)
	vv := h.viewer.video
	vv.mu.Lock()
	vv.key, vv.engine, vv.playback, vv.page, vv.stretch, vv.samples = m.Key, videoPage, page, page, page, 60*audio.Rate
	vv.mu.Unlock()

	win, err := headless.NewWindow(800, 600)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	shot := func(animated bool) *image.RGBA {
		t.Helper()
		ops := new(op.Ops)
		gtx := layout.Context{Ops: ops, Source: h.router.Source(), Now: h.now, Constraints: layout.Exact(image.Pt(800, 600)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		fillRect(gtx, scheme(gtx).Surface.Color, image.Pt(800, 600))
		h.images.BeginFrame()
		h.viewer.Layout(gtx, localization.For("en"), animated)
		h.images.EndFrame()
		h.router.Frame(ops)
		h.now = h.now.Add(16 * time.Millisecond)
		if err := win.Frame(ops); err != nil {
			t.Fatal(err)
		}
		im := image.NewRGBA(image.Rect(0, 0, 800, 600))
		if err := win.Screenshot(im); err != nil {
			t.Fatal(err)
		}
		return im
	}
	for range 40 {
		h.frame()
	}
	if a := shot(false).RGBAAt(400, 200).A; a != 255 {
		t.Fatalf("before its first picture the window is clear: %d", a)
	}
	page.shows = true
	im := shot(false)
	middle := page.placed.picture.Min.Add(image.Pt(page.placed.picture.Dx()/2, 20))
	if !page.placed.hole || im.RGBAAt(middle.X, middle.Y).A != 0 {
		t.Fatalf("the window covers the video: %v at %v, %+v", im.RGBAAt(middle.X, middle.Y), middle, page.placed)
	}
	if a := im.RGBAAt(4, 300).A; a != 255 {
		t.Errorf("beside the video the window is clear: %d", a)
	}
	if len(page.placed.plates) == 0 {
		t.Fatal("the page has no plate to blur under the controls")
	}
	for _, p := range page.placed.plates {
		// Its dark fill alone, by its edge, where nothing else is.
		if a := im.RGBAAt(p.area.Min.X+p.area.Dx()/2, p.area.Min.Y+2).A; p.shown == 1 && (a < 60 || a > 120) {
			t.Errorf("the plate %v: %d", p, a)
		}
	}
	if page.stills != 0 {
		t.Error("a still was taken while the page shows the video")
	}

	shot(true)
	h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	// The controls go first, the picture after them.
	for range 60 {
		if im = shot(true); page.stills > 0 || !h.viewer.open {
			break
		}
	}
	if page.stills == 0 || page.placed.hole {
		t.Fatalf("closing, it is still under the window: %d stills, %+v", page.stills, page.placed)
	}
	if c := im.RGBAAt(400, 250); c.A != 255 || c.R < 100 {
		t.Errorf("closing, the picture is not drawn: %v", c)
	}
}
