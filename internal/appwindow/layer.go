// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"image"
	"image/color"
	"slices"
	"sync"
	"sync/atomic"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/button"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/motion"
	"komarugram/internal/pagevideo"
)

// Android gives the application one window (Gio one view), so what opens in
// a window of its own elsewhere, the music, an article, the report of a
// panic, is drawn over the main window there (Host.Overlay): over all of a
// phone, as a card with its own size on a wider screen. It is no window
// manager, as the page of a browser has: one content is over the window at a
// time, the last opened, and the others wait under it.

const (
	layerHeader = unit.Dp(56)
	layerMargin = unit.Dp(24)
	layerRadius = unit.Dp(16)
)

// layerScrim dims the window under a card.
var layerScrim = color.NRGBA{A: 0x80}

// layers are the contents over a window, the last one shown.
type layers struct {
	mu   sync.Mutex
	list []*layer
	// ops holds the frame of the layer, apart from the window's: a panic of
	// the content under it drops that one.
	ops op.Ops
}

// layer is a content over a window. All but closing, away, size and its place
// among the layers is of the window's goroutine.
type layer struct {
	w, parent *Window
	spec      Spec
	// content is nil until the window's next frame builds it.
	content Content
	closing atomic.Bool
	// away is whether the layer waits out of sight; see Options.PutAway.
	away atomic.Bool
	// size is the card's, in dp.
	size    image.Point
	entered bool
	leave   *button.Button
	outside gesture.Click
	keys    keynav.Nav
	// fills is whether the layer covered the window in the last frame.
	fills bool
	// at is where the content was in the window in the last frame, and told
	// what the content was told of it.
	at, told image.Rectangle
}

// openOver opens spec over window w.
func (h *Host) openOver(w *Window, spec Spec) {
	l := &layer{parent: w, spec: spec, leave: button.Text()}
	l.size = image.Pt(int(spec.Options.Width), int(spec.Options.Height))
	l.w = &Window{Window: w.Window, host: h, layer: l, title: spec.Options.Title}
	w.over.mu.Lock()
	w.over.list = append(w.over.list, l)
	w.over.mu.Unlock()
	w.Invalidate()
}

// perform closes the layer, puts it away, or brings it over the others.
func (l *layer) perform(actions system.Action) {
	if actions&system.ActionClose != 0 {
		l.closing.Store(true)
	} else if actions&system.ActionMinimize != 0 {
		l.away.Store(true)
	} else if actions&system.ActionRaise != 0 {
		l.away.Store(false)
		over := &l.parent.over
		over.mu.Lock()
		if i := slices.Index(over.list, l); i >= 0 {
			over.list = append(slices.Delete(over.list, i, i+1), l)
		}
		over.mu.Unlock()
	}
	l.parent.Invalidate()
}

// option takes the size of opts, in dp.
func (l *layer) option(opts []app.Option) {
	var cnf app.Config
	for _, o := range opts {
		o(unit.Metric{PxPerDp: 1, PxPerSp: 1}, &cnf)
	}
	if cnf.Size == (image.Point{}) {
		return
	}
	l.parent.over.mu.Lock()
	l.size = cnf.Size
	l.parent.over.mu.Unlock()
	l.parent.Invalidate()
}

// Resizable reports whether the window is one of the system's, which has a
// size the user changes; a content over another window has not.
func (w *Window) Resizable() bool { return w.layer == nil }

// top is the layer shown, nil when there is none; mu is held.
func (o *layers) top() *layer {
	for _, l := range slices.Backward(o.list) {
		if !l.away.Load() {
			return l
		}
	}
	return nil
}

// Away reports whether the content waits out of sight over another window:
// Perform with ActionRaise shows it again.
func (w *Window) Away() bool { return w.layer != nil && w.layer.away.Load() }

// Corner is the radius of the corners of the card the content over another
// window is in, 0 where it fills the window: what lies over the drawing is
// not clipped by them.
func (w *Window) Corner() unit.Dp {
	if w.layer == nil || w.layer.fills {
		return 0
	}
	return layerRadius
}

// tellPlaces tells the contents over the window that ask for it where they
// are in it: top is the one shown.
func (w *Window) tellPlaces(top *layer) {
	w.over.mu.Lock()
	list := slices.Clone(w.over.list)
	w.over.mu.Unlock()
	for _, l := range list {
		var at image.Rectangle
		if l == top && !l.closing.Load() {
			at = l.at
		} else {
			l.entered = false
		}
		if placed, ok := l.content.(interface{ Placed(image.Rectangle) }); ok && at != l.told {
			l.told = at
			crash.Guard(l.where(), func() { placed.Placed(at) })
		}
	}
}

// topLayer closes the layers that are to close, builds the one shown if it
// is new, and returns it; nil when there is none.
func (w *Window) topLayer() *layer {
	for {
		w.over.mu.Lock()
		var closed []*layer
		w.over.list = slices.DeleteFunc(w.over.list, func(l *layer) bool {
			if l.closing.Load() {
				closed = append(closed, l)
				return true
			}
			return false
		})
		top := w.over.top()
		w.over.mu.Unlock()
		for _, l := range closed {
			l.end()
		}
		if top == nil || top.content != nil || top.build() {
			return top
		}
	}
}

// covered reports whether a content is over that of w.
func (w *Window) covered() bool {
	w.over.mu.Lock()
	defer w.over.mu.Unlock()
	return w.over.top() != nil
}

// closeLayers closes every layer of w, with w.
func (w *Window) closeLayers() {
	w.over.mu.Lock()
	list := w.over.list
	w.over.list = nil
	w.over.mu.Unlock()
	for _, l := range list {
		l.end()
	}
}

// where names the layer in the report of a panic.
func (l *layer) where() string {
	if l.spec.Options.panicDialog {
		return panicDialogWhere
	}
	return "window " + l.spec.Options.Title
}

// build makes the content; one that panics closes.
func (l *layer) build() bool {
	w := l.w
	w.Page, w.Appearance = l.parent.Page, l.parent.Appearance
	w.Motion = motion.New(w.Invalidate)
	if crash.Guard(l.where(), func() { l.content = l.spec.Build(w) }) != nil || l.content == nil {
		l.closing.Store(true)
		return false
	}
	if l.spec.Activated != nil {
		crash.Guard(l.where(), l.spec.Activated)
	}
	return true
}

// end closes the content, as the loop of a window does.
func (l *layer) end() {
	crash.Guard(l.where(), func() {
		if closer, ok := l.content.(interface{ Close() }); ok {
			closer.Close()
		}
	})
	if l.w.Motion != nil {
		l.w.Motion.Close()
	}
	if l.spec.Closed != nil {
		crash.Guard(l.where(), l.spec.Closed)
	}
}

// tellLayers passes what happened to the window on to the contents over it.
func (w *Window) tellLayers(fn func(Content)) {
	w.over.mu.Lock()
	list := slices.Clone(w.over.list)
	w.over.mu.Unlock()
	for _, l := range list {
		if l.content != nil {
			crash.Guard(l.where(), func() { fn(l.content) })
		}
	}
}

// layoutLayer draws l, which is over the window, into gtx, whose operations
// are not the window's, for the caller to add over those. A layer that panics and cannot
// recover closes.
func (w *Window) layoutLayer(gtx layout.Context, l *layer, size image.Point, insets app.Insets) op.CallOp {
	ops := gtx.Ops
	gtx.Values = make(map[string]any)
	pagevideo.With(gtx, w.Page)
	macro := op.Record(ops)
	if crash.Guard(l.where(), func() { l.layout(gtx, size, insets) }) != nil {
		if !recoverContent(l.content) {
			l.closing.Store(true)
		}
		ops.Reset()
		w.Invalidate()
		return op.CallOp{}
	}
	return macro.Stop()
}

// place is where the layer is in a window of size, and whether that is all
// of the window: a card has room beside it.
func (l *layer) place(gtx layout.Context, window image.Point) (r image.Rectangle, fills bool) {
	l.parent.over.mu.Lock()
	size := l.size
	l.parent.over.mu.Unlock()
	margin := gtx.Dp(layerMargin)
	card := image.Pt(gtx.Dp(unit.Dp(size.X)), gtx.Dp(unit.Dp(size.Y))+l.header(gtx))
	if size.X <= 0 || size.Y <= 0 || window.X < card.X+2*margin {
		return image.Rectangle{Max: window}, true
	}
	card.Y = min(card.Y, max(window.Y-2*margin, 0))
	at := window.Sub(card).Div(2)
	return image.Rectangle{Min: at, Max: at.Add(card)}, false
}

// header is the height of the title over the content. The report of a panic
// has a title and a button to close of its own.
func (l *layer) header(gtx layout.Context) int {
	if l.spec.Options.panicDialog {
		return 0
	}
	return gtx.Dp(layerHeader)
}

func (l *layer) layout(gtx layout.Context, size image.Point, insets app.Insets) {
	gtx.Locale = l.spec.Options.Locale
	if provider, ok := l.content.(interface{ Locale() system.Locale }); ok {
		gtx.Locale = provider.Locale()
	}
	wdk.InitMaterialThemeInContext(gtx, l.content.Theme(gtx))
	l.w.Motion.Frame(gtx)
	if !l.entered {
		// What was typed in keeps neither the keys nor the on-screen
		// keyboard.
		l.entered = true
		gtx.Execute(key.FocusCmd{})
		gtx.Execute(key.SoftKeyboardCmd{Show: false})
	}
	if l.leave.Clicked(gtx) {
		l.closing.Store(true)
	}
	for {
		e, ok := l.outside.Update(gtx.Source)
		if !ok {
			break
		}
		// What asks the user something is not answered by a stray touch.
		if e.Kind == gesture.KindClick && !l.spec.Options.TopMost {
			l.leaveSight()
		}
	}

	place, fills := l.place(gtx, gtx.Constraints.Max)
	l.fills = fills
	if fills {
		l.w.paintUnderBars(gtx, size, insets)
	} else {
		corner := image.Pt(gtx.Dp(insets.Left), gtx.Dp(insets.Top))
		scrim := clip.Rect(image.Rectangle{Max: size}.Sub(corner)).Push(gtx.Ops)
		paint.Fill(gtx.Ops, layerScrim)
		l.outside.Add(gtx.Ops)
		scrim.Pop()
	}

	at := op.Offset(place.Min).Push(gtx.Ops)
	radius := gtx.Dp(layerRadius)
	if fills {
		radius = 0
	}
	card := clip.UniformRRect(image.Rectangle{Max: place.Size()}, radius).Push(gtx.Ops)
	sc := wdk.GetMaterialTheme(gtx).Scheme
	paint.Fill(gtx.Ops, sc.Surface.Color.AsNRGBA())
	// A touch the content does not take is not of what is under the card.
	event.Op(gtx.Ops, l)
	for {
		if _, ok := gtx.Event(pointer.Filter{Target: l, Kinds: pointer.Press | pointer.Release}); !ok {
			break
		}
	}
	header := min(l.header(gtx), place.Dy())
	if header > 0 {
		l.layoutHeader(gtx, image.Pt(place.Dx(), header))
	}
	l.at = image.Rectangle{Min: place.Min.Add(image.Pt(0, header)), Max: place.Max}.Add(image.Pt(gtx.Dp(insets.Left), gtx.Dp(insets.Top)))
	body := gtx
	body.Constraints = layout.Exact(image.Pt(place.Dx(), place.Dy()-header))
	below := op.Offset(image.Pt(0, header)).Push(gtx.Ops)
	area := clip.Rect{Max: body.Constraints.Max}.Push(gtx.Ops)
	keynav.Layout(body, &l.keys, func(gtx layout.Context) {
		l.content.Update(gtx)
		l.content.Layout(gtx)
	})
	area.Pop()
	below.Pop()
	card.Pop()
	at.Pop()

	// Back, which comes as an Escape, that nothing in the content asked for
	// closes the layer.
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			l.leaveSight()
		}
	}
	if l.closing.Load() || l.away.Load() {
		gtx.Execute(op.InvalidateCmd{})
	}
}

// leaveSight is what Back does: it closes the layer, or puts away one that is
// to wait.
func (l *layer) leaveSight() {
	if l.spec.Options.PutAway {
		l.away.Store(true)
		return
	}
	l.closing.Store(true)
}

// layoutHeader draws the title and the button that closes the layer.
func (l *layer) layoutHeader(gtx layout.Context, size image.Point) {
	gtx.Constraints = layout.Exact(size)
	if own, ok := l.content.(interface {
		LayoutTitle(gtx layout.Context, close func())
	}); ok {
		own.LayoutTitle(gtx, func() { l.closing.Store(true) })
		return
	}
	on := wdk.GetMaterialTheme(gtx).Scheme.Surface.OnColor
	l.w.titleMu.Lock()
	title := l.w.title
	l.w.titleMu.Unlock()
	layout.Inset{Left: unit.Dp(20), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return wdk.LayoutLabel(gtx, wdk.LabelStyle{Typestyle: token.TypestyleTitleMedium, Color: on, MaxLines: 1}, title)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return l.leave.LayoutIconOnly(gtx, texts().T("window.close"), layerCross)
			}),
		)
	})
}

// layerCross is the icon of the button that closes a layer.
func layerCross(gtx layout.Context, c token.MatColor) layout.Dimensions {
	side := gtx.Constraints.Max.X
	if side <= 0 || side > gtx.Dp(24) {
		side = gtx.Dp(24)
	}
	size := image.Pt(side, side)
	from, to := float32(side)*0.24, float32(side)*0.76
	for _, line := range [2][2]f32.Point{{f32.Pt(from, from), f32.Pt(to, to)}, {f32.Pt(to, from), f32.Pt(from, to)}} {
		var path clip.Path
		path.Begin(gtx.Ops)
		path.MoveTo(line[0])
		path.LineTo(line[1])
		paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Stroke{Path: path.End(), Width: float32(side) / 12}.Op())
	}
	return layout.Dimensions{Size: size}
}

// barsUnder is the color of the system's bars around a window of color c
// with l over it.
func (l *layer) barsUnder(c color.NRGBA) color.NRGBA {
	if l == nil {
		return c
	}
	if l.fills {
		l.w.titleMu.Lock()
		defer l.w.titleMu.Unlock()
		return l.w.frameColor
	}
	dim := func(v uint8) uint8 { return uint8(int(v) * (0xff - int(layerScrim.A)) / 0xff) }
	return color.NRGBA{R: dim(c.R), G: dim(c.G), B: dim(c.B), A: c.A}
}
