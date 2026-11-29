// SPDX-License-Identifier: Unlicense OR MIT

package litehtml

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"komarugram/internal/crash"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/api"
)

// instantiateHost makes the module's imports of the host (twlshim.cpp):
// the Backend's calls, each bounded here before the Backend gets it.
func instantiateHost(ctx context.Context, rt wazero.Runtime) error {
	_, err := rt.NewHostModuleBuilder("host").
		NewFunctionBuilder().WithFunc(hostCreateFont).Export("create_font").
		NewFunctionBuilder().WithFunc(hostDeleteFont).Export("delete_font").
		NewFunctionBuilder().WithFunc(hostTextWidth).Export("text_width").
		NewFunctionBuilder().WithFunc(hostLoadImage).Export("load_image").
		NewFunctionBuilder().WithFunc(hostCanvasRun).Export("canvas_run").
		NewFunctionBuilder().WithFunc(hostCanvasRead).Export("canvas_read").
		NewFunctionBuilder().WithFunc(hostCanvasRelease).Export("canvas_release").
		Instantiate(ctx)
	return err
}

// current is the Renderer whose call the module is in.
func current(ctx context.Context) *Renderer {
	r, _ := ctx.Value(rendererKey{}).(*Renderer)
	return r
}

// backend runs fn, a call of the Backend's, counting its time apart from
// the renderer's, and keeps a panic of it for the call to end with. It
// reports whether fn ran to its end.
func (r *Renderer) backendCall(fn func()) bool {
	if r.panicked != nil || r.broken != nil {
		// The renderer ends with this call: the Backend is asked nothing more.
		return false
	}
	started := time.Now()
	p := crash.Guard("litehtml: backend", fn)
	r.hostTime += time.Since(started)
	if p != nil {
		r.panicked = p
		return false
	}
	return true
}

// bytes reads n bytes of the module's memory at p as a string, when they
// are there and at most limit.
func bytesAt(m api.Module, p, n uint32, limit int) (string, bool) {
	if uint64(n) > uint64(limit) {
		return "", false
	}
	data, ok := m.Memory().Read(p, n)
	return string(data), ok
}

func hostCreateFont(ctx context.Context, m api.Module, families, familiesLen uint32, size float32, weight, italic int32, features, featuresLen, metrics uint32) int32 {
	r := current(ctx)
	if r == nil {
		return 0
	}
	fam, ok1 := bytesAt(m, families, familiesLen, maxFamilies)
	feat, ok2 := bytesAt(m, features, featuresLen, maxFeatures)
	if _, ok3 := m.Memory().Read(metrics, 7*4); !ok1 || !ok2 || !ok3 || !(size > 0 && size <= maxFontSize) {
		return 0
	}
	var (
		font int
		fm   FontMetrics
	)
	if !r.backendCall(func() { font, fm = r.backend.CreateFont(fam, size, int(min(max(weight, 1), 1000)), italic != 0, feat) }) {
		return 0
	}
	if font <= 0 || font > math.MaxInt32 {
		return 0
	}
	v := [7]float32{fm.Ascent, fm.Descent, fm.Height, fm.XHeight, fm.ZeroWidth, fm.EmAscent, fm.EmDescent}
	var buf [7 * 4]byte
	for i, x := range v {
		if !(x >= 0 && x <= maxFontSize*4) {
			x = 0
		}
		binary.LittleEndian.PutUint32(buf[4*i:], math.Float32bits(x))
	}
	m.Memory().Write(metrics, buf[:])
	r.fonts[font] = true
	return int32(font)
}

func hostDeleteFont(ctx context.Context, font int32) {
	r := current(ctx)
	if r == nil || !r.fonts[int(font)] {
		return
	}
	delete(r.fonts, int(font))
	r.backendCall(func() { r.backend.DeleteFont(int(font)) })
}

func hostTextWidth(ctx context.Context, m api.Module, font int32, text, n uint32) float32 {
	r := current(ctx)
	if r == nil || !r.fonts[int(font)] {
		return 0
	}
	s, ok := bytesAt(m, text, n, maxTextRun)
	if !ok {
		return 0
	}
	var w float32
	if !r.backendCall(func() { w = r.backend.TextWidth(int(font), s) }) || !(w >= 0 && w <= MaxCoord) {
		return 0
	}
	return w
}

func hostLoadImage(ctx context.Context, m api.Module, id int32, url, n, size uint32) int32 {
	r := current(ctx)
	if r == nil || id <= 0 {
		return 0
	}
	s, ok := bytesAt(m, url, n, maxImageURL)
	if _, ok2 := m.Memory().Read(size, 2*4); !ok || !ok2 {
		return 0
	}
	var (
		w, h  float32
		known bool
	)
	if !r.backendCall(func() { w, h, known = r.backend.LoadImage(int(id), s) }) || !known ||
		!(w >= 0 && w <= MaxCoord && h >= 0 && h <= MaxCoord) {
		return 0
	}
	var buf [8]byte
	binary.LittleEndian.PutUint32(buf[:], math.Float32bits(w))
	binary.LittleEndian.PutUint32(buf[4:], math.Float32bits(h))
	m.Memory().Write(size, buf[:])
	r.images[int(id)] = true
	return 1
}

// canvasSize reports whether w × h is a canvas twidget would make.
func canvasSize(w, h int32) bool {
	return w > 0 && h > 0 && w <= MaxCanvasSide && h <= MaxCanvasSide && int64(w)*int64(h) <= MaxCanvasPixels
}

func hostCanvasRun(ctx context.Context, m api.Module, id, w, h int32, ops, n uint32) {
	r := current(ctx)
	if r == nil {
		return
	}
	if id <= 0 || !canvasSize(w, h) {
		r.broken = fmt.Errorf("a canvas %d of %d × %d", id, w, h)
		return
	}
	data, ok := m.Memory().Read(ops, n)
	if !ok || uint64(n) > uint64(r.runtime.limits.Output) {
		r.broken = fmt.Errorf("a canvas batch of %d bytes", n)
		return
	}
	// A canvas may draw itself into itself: it is known from its first batch.
	r.canvases[int(id)] = true
	list, err := decodeCanvasOps(data, r)
	if err != nil {
		r.broken = err
		return
	}
	r.backendCall(func() { r.backend.CanvasRun(int(id), int(w), int(h), list) })
}

func hostCanvasRead(ctx context.Context, m api.Module, id, x, y, w, h int32, rgba uint32) int32 {
	r := current(ctx)
	if r == nil || !r.canvases[int(id)] || !canvasSize(w, h) || !finite(float64(x), float64(y)) {
		return 0
	}
	n := uint32(w) * uint32(h) * 4
	if _, ok := m.Memory().Read(rgba, n); !ok {
		r.broken = errors.New("a canvas read out of the module's memory")
		return 0
	}
	buf := make([]byte, n)
	var known bool
	if !r.backendCall(func() { known = r.backend.CanvasRead(int(id), int(x), int(y), int(w), int(h), buf) }) || !known {
		return 0
	}
	m.Memory().Write(rgba, buf)
	return 1
}

func hostCanvasRelease(ctx context.Context, id int32) {
	r := current(ctx)
	if r == nil || !r.canvases[int(id)] {
		return
	}
	delete(r.canvases, int(id))
	r.backendCall(func() { r.backend.CanvasRelease(int(id)) })
}
