// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"strings"
	"testing"
	"time"

	"komarugram/pkg/litehtml"
)

// A canvas's steps come from a renderer a widget may have taken over:
// steps at pkg/litehtml's bounds draw what they draw, within the batch's
// work, and never panic.
func TestWidgetCanvasHostile(t *testing.T) {
	b := newWidgetBackend(2)
	font, _ := b.CreateFont("sans-serif", 1<<14, 400, false, "")
	const far = litehtml.MaxCoord
	id := [6]float32{1, 0, 0, 1, 0, 0}
	square := func(x0, y0, x1, y1 float32) litehtml.Geometry {
		return litehtml.Geometry{
			Ops:    []litehtml.PathOp{litehtml.Move, litehtml.Line, litehtml.Line, litehtml.Line, litehtml.Close},
			Points: []float32{x0, y0, x1, y0, x1, y1, x0, y1},
		}
	}
	var circles []litehtml.CanvasClip
	for i := range litehtml.MaxCanvasClips {
		r := float32(512 - i)
		circles = append(circles, litehtml.CanvasClip{Path: litehtml.Geometry{
			Ops:    []litehtml.PathOp{litehtml.Move, litehtml.Cubic, litehtml.Cubic, litehtml.Close},
			Points: []float32{512 - r, 512, 512 - r, 512 - r*1.3, 512 + r, 512 - r*1.3, 512 + r, 512, 512 + r, 512 + r*1.3, 512 - r, 512 + r*1.3, 512 - r, 512},
		}, EvenOdd: i%2 == 1})
	}
	solid := litehtml.CanvasPaint{Color: litehtml.Color{R: 200, A: 255}}
	stops := []litehtml.Stop{{Offset: 0, Color: litehtml.Color{B: 255, A: 255}}, {Offset: 1, Color: litehtml.Color{G: 255, A: 128}}}
	ops := []litehtml.CanvasOp{
		{Kind: litehtml.CanvasReset},
		{Kind: litehtml.CanvasFill, Path: square(-far, -far, far, far), Paint: solid, Matrix: id, Alpha: 1},
		{Kind: litehtml.CanvasFill, Path: square(0, 0, 1024, 1024), Matrix: id, Alpha: 1,
			Paint: litehtml.CanvasPaint{Kind: 2, Args: [6]float32{5, 5, far, 5, 5, far}, Stops: stops}},
		{Kind: litehtml.CanvasFill, Path: square(0, 0, 1024, 1024), Matrix: id, Alpha: 1,
			Paint: litehtml.CanvasPaint{Kind: 3, Args: [6]float32{far, -far, far}, Stops: stops}},
		{Kind: litehtml.CanvasFill, Path: square(0, 0, 1024, 1024), Matrix: [6]float32{0, 0, 0, 0, 1, 1}, Paint: solid, Alpha: 1},
		{Kind: litehtml.CanvasStroke, Path: square(-far, 3, far, 900), Paint: solid, Matrix: id, Alpha: 1,
			LineWidth: far, LineJoin: 0, MiterLimit: far, LineCap: 2},
		{Kind: litehtml.CanvasStroke, Path: square(10, 10, 1000, 1000), Paint: solid, Matrix: [6]float32{1e-3, 0, 0, 1e-3, 0, 0}, Alpha: 1,
			LineWidth: 1, LineJoin: 1, LineCap: 1, Dashes: []float32{1e-6, 1e-6, 3}, DashOffset: -far},
		{Kind: litehtml.CanvasText, Font: font, Text: strings.Repeat("W", litehtml.MaxText), Paint: solid, Matrix: id, Alpha: 1, ScaleX: 1, X: -100, Y: 900},
		{Kind: litehtml.CanvasText, Font: font, Text: "stroked", StrokeText: true, Paint: solid, Matrix: id, Alpha: 1, ScaleX: 0, LineWidth: 3},
		{Kind: litehtml.CanvasImage, Canvas: 1, Src: litehtml.Rect{X: -far, Y: -far, W: far, H: far}, Dst: litehtml.Rect{X: -far, Y: 0, W: 2 * far, H: 1}, Matrix: id, Alpha: 1},
		{Kind: litehtml.CanvasImage, Canvas: 1, Src: litehtml.Rect{W: -1}, Dst: litehtml.Rect{W: 1024, H: 1024}, Matrix: [6]float32{far, 0, 0, -1, 0, 0}, Alpha: 1},
		{Kind: litehtml.CanvasPutImage, Dst: litehtml.Rect{X: -2, Y: 1022}, W: 4, H: 4, RGBA: make([]byte, 64)},
		{Kind: litehtml.CanvasFill, Path: square(0, 0, 1024, 1024), Paint: solid, Matrix: id, Alpha: 0.5, Clips: circles},
		{Kind: litehtml.CanvasClear, Path: square(-far, -far, far, far), Clips: circles},
		{Kind: litehtml.CanvasFill, Path: square(100, 100, 200, 200), Paint: solid, Matrix: id, Alpha: 1,
			ShadowColor: litehtml.Color{A: 255}, ShadowBlur: far, ShadowX: far, ShadowY: -far},
		{Kind: litehtml.CanvasFill, Path: square(100, 100, 200, 200), Paint: solid, Matrix: id, Alpha: 1,
			ShadowColor: litehtml.Color{A: 255}, ShadowBlur: 40, ShadowX: 3, ShadowY: 3},
	}
	for mode := range litehtml.Composite(26) {
		ops = append(ops, litehtml.CanvasOp{Kind: litehtml.CanvasFill, Path: square(float32(mode)*30, 0, float32(mode)*30+60, 60),
			Paint: solid, Matrix: id, Alpha: 0.7, Composite: mode, Clips: circles[:1]})
	}
	started := time.Now()
	b.CanvasRun(1, 1024, 1024, ops)
	took := time.Since(started)
	// A canvas past the widget's pixels is not made, nor one of no size.
	b.CanvasRun(2, 4096, 4096, ops[:2])
	b.CanvasRun(3, 0, 10, ops[:2])
	b.mu.Lock()
	failed, n, pixels := b.canvasFailed, len(b.canvases), b.canvasPixels
	b.mu.Unlock()
	if failed != 0 {
		t.Fatalf("%d batches panicked", failed)
	}
	if n != 1 || pixels != 1024*1024 {
		t.Fatalf("%d canvases of %d pixels, want the first alone", n, pixels)
	}
	rgba := make([]byte, 16*16*4)
	if !b.CanvasRead(1, 1016, -8, 16, 16, rgba) {
		t.Fatal("the canvas is not there")
	}
	t.Logf("the batch took %v", took)
}
