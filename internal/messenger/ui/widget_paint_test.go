// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"
	"time"

	"komarugram/pkg/litehtml"

	"gio-mw/defaults"

	"gioui.org/f32"
	"gioui.org/op"
)

// A display list is a renderer's, which a widget may have taken over: what
// pkg/litehtml lets through, at its bounds, is painted without a panic and
// with the painter's own bounds on what it makes.
func TestWidgetPainterHostileLists(t *testing.T) {
	// Pictures off the frame without a GPU: transparent.
	snapshot := widgetSnapshot
	widgetSnapshot = func(_ *op.Ops, size image.Point) (*image.RGBA, error) {
		return image.NewRGBA(image.Rectangle{Max: size}), nil
	}
	t.Cleanup(func() { widgetSnapshot = snapshot })

	b := newWidgetBackend(2)
	font, _ := b.CreateFont("system-ui", 15, 400, false, "")
	huge, _ := b.CreateFont("sans-serif", 1<<14, 900, true, "")
	shaper := defaults.NewShaper()
	const far = litehtml.MaxCoord
	box := litehtml.Rect{X: 10, Y: 10, W: 100, H: 50}
	red := litehtml.Color{R: 204, G: 51, B: 51, A: 128}
	group := func(m [6]float32, o float32) litehtml.Command {
		return litehtml.Command{Kind: litehtml.GroupPush, Matrix: m, Opacity: o}
	}
	nest := func(n int, push litehtml.Command, inner ...litehtml.Command) litehtml.DisplayList {
		var l litehtml.DisplayList
		for range n {
			l = append(l, push)
		}
		l = append(l, inner...)
		for range n {
			l = append(l, litehtml.Command{Kind: push.Kind + 1})
		}
		return l
	}
	stops := make([]litehtml.Stop, litehtml.MaxStops)
	for i := range stops {
		stops[i] = litehtml.Stop{Offset: float32(i%7) - 3, Color: litehtml.Color{R: uint8(i), A: uint8(i * 3)}}
	}
	var star litehtml.Geometry
	for i := range 2000 {
		star.Ops = append(star.Ops, litehtml.Line)
		star.Points = append(star.Points, float32(i%2)*far, float32(i*37%101)*far/101)
	}
	star.Ops[0] = litehtml.Move
	dashedPath := &litehtml.Path{
		Geometry: litehtml.Geometry{Ops: []litehtml.PathOp{litehtml.Move, litehtml.Cubic, litehtml.Close},
			Points: []float32{-far, -far, far, -far, -far, far, far, far}},
		Stroke: true, StrokeColor: red, StrokeWidth: far, LineCap: 1, LineJoin: 0, MiterLimit: 1e6,
		Dashes: []float32{1e-3}, DashOffset: -far,
	}
	blur := litehtml.Command{Kind: litehtml.FilterPush, Rect: box, Filters: []litehtml.Filter{
		{Kind: litehtml.Blur, Amount: far}, {Kind: litehtml.DropShadow, Amount: far, X: far, Y: -far, Color: red},
		{Kind: litehtml.HueRotate, Amount: far}, {Kind: litehtml.Brightness, Amount: -far}}}
	lists := map[string]litehtml.DisplayList{
		"nested groups that scale and fade": nest(litehtml.MaxNesting, group([6]float32{2, 0, 0, 2, 1, 1}, 0.99),
			litehtml.Command{Kind: litehtml.FillRect, Rect: box, Color: red}),
		"nested filters with shadows": nest(litehtml.MaxNesting, blur, litehtml.Command{Kind: litehtml.Text, Font: font, Text: "a", X: 1, Y: 20, Color: red}),
		"nested clips of paths": nest(litehtml.MaxNesting, litehtml.Command{Kind: litehtml.ClipPush, Rect: box,
			Path: &litehtml.Path{Geometry: star, EvenOdd: true}}, litehtml.Command{Kind: litehtml.FillRect, Rect: box, Color: red}),
		"a flattened group": nest(3, group([6]float32{0, 0, 0, 0, far, far}, 1), litehtml.Command{Kind: litehtml.FillRect, Rect: box, Color: red}),
		"backdrops": append(litehtml.DisplayList{{Kind: litehtml.FillRect, Rect: box, Color: red}}, repeat(1000, litehtml.Command{
			Kind: litehtml.Backdrop, Rect: litehtml.Rect{X: -far, Y: -far, W: 2 * far, H: 2 * far},
			Filters: []litehtml.Filter{{Kind: litehtml.Blur, Amount: 30}, {Kind: litehtml.Brightness, Amount: 2}}})...),
		"shadows and gradients far out": {
			{Kind: litehtml.Shadow, Rect: litehtml.Rect{X: -far, Y: -far, W: 2 * far, H: 2 * far}, Color: red, A: litehtml.Point{X: far, Y: far}, B: litehtml.Point{X: far, Y: -far}},
			{Kind: litehtml.Shadow, Rect: box, Radii: &litehtml.Radii{far, far, 0, 0, far, 1, 2, 3}, Color: red, B: litehtml.Point{X: 1e5, Y: far}, Inset: true},
			{Kind: litehtml.Radial, Rect: litehtml.Rect{W: far, H: far}, A: litehtml.Point{X: far, Y: -far}, B: litehtml.Point{}, Stops: stops},
			{Kind: litehtml.Conic, Rect: box, HasClip: true, Clip: litehtml.Rect{X: -far, W: 2 * far, H: 1}, A: litehtml.Point{X: 1, Y: 1}, B: litehtml.Point{X: far}, Stops: stops},
			{Kind: litehtml.Linear, Rect: box, A: litehtml.Point{X: -far}, B: litehtml.Point{X: far, Y: far}, Stops: stops},
			{Kind: litehtml.Linear, Rect: box, A: litehtml.Point{X: 5, Y: 5}, B: litehtml.Point{X: 5, Y: 5}, Stops: stops},
		},
		"paths at their bounds": {
			{Kind: litehtml.PathCmd, Path: dashedPath},
			{Kind: litehtml.PathCmd, Path: &litehtml.Path{Geometry: star, EvenOdd: true, Fill: true, FillColor: red,
				Stroke: true, StrokeColor: red, StrokeWidth: 3, LineJoin: 1, LineCap: 2, MiterLimit: 4, Dashes: []float32{0, 0, 5}}},
			{Kind: litehtml.StrokeRect, Rect: box, Radii: &litehtml.Radii{far, far, far, far, far, far, far, far}, Width: far, Color: red},
			{Kind: litehtml.StrokeEllipse, Rect: litehtml.Rect{W: far, H: 1}, Width: far, Color: red},
		},
		"text and pictures": {
			{Kind: litehtml.Text, Font: huge, Text: strings.Repeat("W", 4096), X: -far, Y: far, Color: red},
			{Kind: litehtml.Text, Font: font, Text: strings.Repeat("😀‍", 1000) + "\n\r\x00", Y: 20, Color: red},
			{Kind: litehtml.Text, Font: 999, Text: "no such font", Color: red},
			{Kind: litehtml.Image, Image: 999, Rect: box},
			{Kind: litehtml.Image, Canvas: 5, Rect: box},
		},
	}
	for name, list := range lists {
		p := newWidgetPainter(b)
		for round := range 2 {
			started := time.Now()
			ops := new(op.Ops)
			p.paint(ops, shaper, list, widgetPaint{Scale: 2, Size: f32.Pt(390, 600), Under: color.NRGBA{R: 255, G: 255, B: 255, A: 255}})
			for deadline := time.Now().Add(10 * time.Second); p.pending(); {
				if time.Now().After(deadline) {
					t.Fatalf("%s: what is drawn off the frame did not come", name)
				}
				time.Sleep(time.Millisecond)
			}
			if p.cache.pixels > maxCachedPixels+maxRasterPixels {
				t.Errorf("%s, paint %d: the rasters kept hold %d pixels", name, round, p.cache.pixels)
			}
			t.Logf("%s, paint %d: %v, %d rasters", name, round, time.Since(started).Round(time.Millisecond), len(p.cache.entries))
		}
	}
}

func repeat(n int, c litehtml.Command) litehtml.DisplayList {
	l := make(litehtml.DisplayList, n)
	for i := range l {
		l[i] = c
	}
	return l
}

// A widget's pictures are PNG, JPEG, GIF and WebP of at most 1024² in
// data: URLs; anything else is not one, and all of a widget's together are
// bounded.
func TestWidgetBackendImages(t *testing.T) {
	encode := func(w, h int) string {
		var buf bytes.Buffer
		if err := png.Encode(&buf, image.NewNRGBA(image.Rect(0, 0, w, h))); err != nil {
			t.Fatal(err)
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes())
	}
	b := newWidgetBackend(2)
	for _, u := range []string{
		"https://example.com/a.png",
		"data:image/png;base64,!!!",
		"data:text/plain,hello",
		"data:image/svg+xml,%3Csvg%20xmlns%3D%22http%3A%2F%2Fwww.w3.org%2F2000%2Fsvg%22%2F%3E",
		"data:image/bmp;base64,Qk1GAAAAAAAAADYAAAAoAAAAAgAAAAIAAAABABgAAAAAABAAAAATCwAAEwsAAAAAAAAAAAAAAAD/AAD/AAAAAP8AAP8AAA==",
		"data:image/png;base64," + base64.StdEncoding.EncodeToString([]byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x10\x00\x00\x00\x10\x00\x08\x06\x00\x00\x00")),
		encode(1025, 1),
	} {
		if w, h, ok := b.LoadImage(1, u); ok {
			t.Errorf("%.60s: shown, %v × %v", u, w, h)
		}
	}
	if w, h, ok := b.LoadImage(1, encode(3, 2)); !ok || w != 3 || h != 2 {
		t.Fatalf("a PNG of 3 × 2: %v × %v, %v", w, h, ok)
	}
	big := encode(1024, 1024)
	for id := 2; id < 6; id++ {
		if _, _, ok := b.LoadImage(id, big); !ok && id < 5 {
			t.Fatalf("image %d of 1024²: not shown", id)
		} else if ok && id == 5 {
			t.Fatalf("image %d of 1024²: shown past the widget's %d pixels", id, maxWidgetImagePixels)
		}
	}
}

// Fonts and widths come from the client's shaper whatever a widget names,
// at any size the renderer lets through, and a text's width is what the
// painter draws it at.
func TestWidgetBackendText(t *testing.T) {
	b := newWidgetBackend(2)
	for _, families := range []string{"", `"a\"b", 'c', \, ,,,`, strings.Repeat("x,", 3000), "monospace", "serif", "-apple-system, emoji"} {
		for _, size := range []float32{0.01, 15, 1 << 14} {
			id, m := b.CreateFont(families, size, 1000, true, "tnum=1")
			if id == 0 {
				t.Fatalf("%.20q at %v: no font", families, size)
			}
			if !(m.Ascent > 0 && m.Height >= m.Ascent && m.ZeroWidth > 0) {
				t.Errorf("%.20q at %v: metrics %+v", families, size, m)
			}
			if w := b.TextWidth(id, "Hello, world"); !(w > 0 && w < 100*size) {
				t.Errorf("%.20q at %v: a width of %v", families, size, w)
			}
		}
	}
	id, _ := b.CreateFont("sans-serif", 15, 400, false, "")
	long := strings.Repeat("слово word ", 20000)
	w := b.TextWidth(id, long)
	if parts := b.TextWidth(id, "слово word ") * 20000; !(w > parts*0.99 && w < parts*1.01) {
		t.Errorf("a long text is %v wide, its words %v", w, parts)
	}
	// Spaces keep their width: twidget measures words and spaces apart.
	if b.TextWidth(id, " ") <= 0 || b.TextWidth(id, "a ") <= b.TextWidth(id, "a") {
		t.Error("a space has no width")
	}
}
