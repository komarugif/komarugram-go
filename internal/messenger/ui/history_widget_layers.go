// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image/color"
	"math"
	"time"

	"komarugram/pkg/litehtml"

	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
)

// A live widget's animations of transform and opacity alone (CSS
// animations, transitions, Web Animations) are the compositor's: twidget
// lifts each such element out of the document's paint into a layer of its
// own, with its keyframes baked into linear keys (core/src/compositor.h).
// The view records a layer's content once, as it records the document,
// and moves the recording at each frame by the layer's key at that time:
// the renderer neither ticks nor paints for them, and the window records
// nothing anew. Script-driven animations (requestAnimationFrame) are the
// document's as before.

// widgetLayers are the layers above a shot's display list.
type widgetLayers struct {
	layers   []litehtml.Layer
	contents []litehtml.DisplayList
	// clock is the renderer's clock, in seconds, at the moment at: what
	// the tracks' starts are on.
	clock float64
	at    time.Time
}

// maxWidgetLayers bounds the layers a widget is composited with; a widget
// that makes more is drawn by the renderer's frames, compositing off.
const maxWidgetLayers = 64

var errTooManyLayers = errors.New("widgets: too many layers")

// composition takes the layers of the display list just painted. A
// layer's content is asked of the renderer only when it changed since prev.
func (l *widgetLive) composition(prev *widgetLayers) (*widgetLayers, error) {
	c, err := l.r.Composition(l.ctx)
	if err != nil || len(c.Layers) == 0 {
		return nil, err
	}
	if len(c.Layers) > maxWidgetLayers {
		return nil, errTooManyLayers
	}
	clock, err := l.r.Clock(l.ctx)
	if err != nil {
		return nil, err
	}
	out := &widgetLayers{layers: c.Layers, contents: make([]litehtml.DisplayList, len(c.Layers)), clock: clock, at: time.Now()}
	old := map[int64]int{}
	if prev != nil {
		for i, ly := range prev.layers {
			old[ly.ID] = i
		}
	}
	for i, ly := range c.Layers {
		if j, ok := old[ly.ID]; ok && prev.layers[j].ContentVersion == ly.ContentVersion {
			out.contents[i] = prev.contents[j]
			continue
		}
		list, ok, err := l.r.LayerContent(l.ctx, i)
		if err != nil {
			return nil, err
		}
		if ok {
			out.contents[i] = list
		}
	}
	return out, nil
}

// trackAt is a track's matrix and opacity at the renderer's time now, and
// whether it still moves after.
func trackAt(tr *litehtml.Track, now float64) (m [6]float32, opacity float32, moving bool) {
	keys := tr.Keys
	if len(keys) == 0 {
		return [6]float32{1, 0, 0, 1, 0, 0}, 1, false
	}
	t := 1.0
	if tr.Duration > 0 {
		t = (now - tr.Start) / tr.Duration
		switch {
		case tr.Repeat:
			moving = true
			t -= math.Floor(t)
		case t < 1:
			moving = true
		}
		t = min(max(t, 0), 1)
	}
	tf := float32(t)
	i := 0
	for i+1 < len(keys) && keys[i+1].T <= tf {
		i++
	}
	a := keys[i]
	if i+1 >= len(keys) || tf <= a.T {
		return a.Matrix, a.Opacity, moving
	}
	b := keys[i+1]
	f := (tf - a.T) / (b.T - a.T)
	if !(f >= 0 && f <= 1) {
		f = 0
	}
	for k := range m {
		m[k] = a.Matrix[k] + (b.Matrix[k]-a.Matrix[k])*f
	}
	return m, a.Opacity + (b.Opacity-a.Opacity)*f, moving
}

// layerPaint is a layer's content recorded, as the view records its shot.
type layerPaint struct {
	painter *widgetPainter
	ops     op.Ops
	call    op.CallOp
	content uint64
	scale   float32
	under   color.NRGBA
	seen    bool
}

// layerClip is a clip a layer is drawn in: a rectangle of the space m
// maps to the document's.
type layerClip struct {
	m     f32.Affine2D
	rect  litehtml.Rect
	radii *litehtml.Radii
}

// paintLayers draws the layers of shot over its document, each at its key
// of now, and reports whether any still moves.
func (p *chatPage) paintLayers(gtx layout.Context, v *widgetView, shot *widgetShot, under color.NRGBA, redo bool) bool {
	ls := shot.layers
	scale := gtx.Metric.PxPerDp
	dpr := shot.spec.dpr
	now := ls.clock + time.Since(ls.at).Seconds()
	if v.layerPaints == nil {
		v.layerPaints = map[int64]*layerPaint{}
	}
	for _, lp := range v.layerPaints {
		lp.seen = false
	}
	type placed struct {
		m       f32.Affine2D
		opacity float32
		clips   []layerClip
	}
	world := map[int64]placed{}
	moving := false
	// What is drawn is in CSS px under base; a recording is in device
	// pixels of the boot's dpr.
	base := f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))
	unDPR := f32.AffineId().Scale(f32.Point{}, f32.Pt(1/dpr, 1/dpr))
	for i := range ls.layers {
		ly := &ls.layers[i]
		lp := v.layerPaints[ly.ID]
		if lp == nil {
			lp = &layerPaint{painter: newWidgetPainter(shot.backend)}
			lp.painter.invalidate = v.painter.invalidate
			v.layerPaints[ly.ID] = lp
		}
		lp.seen = true
		if redo || lp.call == (op.CallOp{}) || lp.content != ly.ContentVersion || lp.scale != scale || lp.under != under {
			lp.ops.Reset()
			macro := op.Record(&lp.ops)
			lp.painter.paint(&lp.ops, wdk.GetMaterialTheme(gtx).TextShaper, ls.contents[i], widgetPaint{
				Scale: dpr, Size: f32.Pt(float32(shot.width), float32(shot.height)), Under: under,
			})
			lp.call = macro.Stop()
			lp.content, lp.scale, lp.under = ly.ContentVersion, scale, under
		}
		km, opacity, run := trackAt(&ly.Track, now)
		moving = moving || run
		own := f32.NewAffine2D(km[0], km[2], km[4], km[1], km[3], km[5])
		pl := placed{m: own, opacity: opacity}
		parentM := f32.AffineId()
		if par, ok := world[ly.Parent]; ok && ly.Parent != 0 {
			pl.m = par.m.Mul(own)
			pl.opacity *= par.opacity
			pl.clips = append(pl.clips, par.clips...)
			parentM = par.m
		}
		if ly.HasClip {
			pl.clips = append(pl.clips, layerClip{m: parentM, rect: ly.Clip, radii: ly.ClipRadii})
		}
		world[ly.ID] = pl
		if !(pl.opacity > 0) {
			continue
		}
		var stacks []clip.Stack
		for _, c := range pl.clips {
			t := op.Affine(base.Mul(c.m)).Push(gtx.Ops)
			var path clip.Path
			path.Begin(gtx.Ops)
			addRRect(&path, newRRect(c.rect, c.radii), false)
			stacks = append(stacks, clip.Outline{Path: path.End()}.Op().Push(gtx.Ops))
			t.Pop()
		}
		t := op.Affine(base.Mul(pl.m).Mul(unDPR)).Push(gtx.Ops)
		o := paint.PushOpacity(gtx.Ops, min(pl.opacity, 1))
		lp.call.Add(gtx.Ops)
		o.Pop()
		t.Pop()
		for i := len(stacks) - 1; i >= 0; i-- {
			stacks[i].Pop()
		}
	}
	for id, lp := range v.layerPaints {
		if !lp.seen {
			delete(v.layerPaints, id)
		}
	}
	return moving
}
