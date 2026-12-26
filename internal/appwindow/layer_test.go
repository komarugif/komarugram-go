// SPDX-License-Identifier: Unlicense OR MIT

package appwindow

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/defaults"
	"gio-mw/defaults/schemes"
	"gio-mw/token"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/crash"
)

// plainContent is a content of one color, which takes the Escape while busy
// is set, and panics while broken is.
type plainContent struct {
	color        color.NRGBA
	theme        *token.Theme
	busy, broken bool
	closed       bool
	size         image.Point
}

func (c *plainContent) Theme(gtx layout.Context) *token.Theme {
	if c.theme == nil {
		c.theme = defaults.NewTheme(gtx, schemes.SchemeBaselineLight())
	}
	return c.theme
}

func (c *plainContent) Update(gtx layout.Context) {
	if c.broken {
		panic("broken content")
	}
	if !c.busy {
		return
	}
	for {
		e, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			return
		}
		if k, ok := e.(key.Event); ok && k.State == key.Press {
			c.busy = false
		}
	}
}

func (c *plainContent) Layout(gtx layout.Context) {
	c.size = gtx.Constraints.Max
	paint.FillShape(gtx.Ops, c.color, clip.Rect{Max: c.size}.Op())
}

func (c *plainContent) Close() { c.closed = true }

// layerHarness is a main window whose layers are drawn as its loop does.
type layerHarness struct {
	t      *testing.T
	host   *Host
	w      *Window
	router input.Router
	ops    op.Ops
	size   image.Point
}

func newLayerHarness(t *testing.T, size image.Point) *layerHarness {
	t.Helper()
	t.Setenv("XDG_CACHE_HOME", t.TempDir())
	t.Setenv("LOCALAPPDATA", t.TempDir())
	h := &layerHarness{t: t, size: size, host: &Host{Overlay: true, windows: map[*Window]struct{}{}}}
	h.w = &Window{host: h.host}
	h.host.main = h.w
	h.host.windows[h.w] = struct{}{}
	return h
}

func (h *layerHarness) frame() *layer {
	l := h.w.topLayer()
	h.ops.Reset()
	paint.Fill(&h.ops, color.NRGBA{R: 0x20, G: 0x60, B: 0xa0, A: 0xff})
	if l != nil {
		var over op.Ops
		gtx := layout.Context{Ops: &over, Now: time.Now(), Source: h.router.Source(), Constraints: layout.Exact(h.size), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		call := h.w.layoutLayer(gtx, l, h.size, app.Insets{})
		call.Add(&h.ops)
	}
	h.router.Frame(&h.ops)
	return l
}

func (h *layerHarness) queue(events ...event.Event) { h.router.Queue(events...) }

func (h *layerHarness) click(at image.Point) {
	p := f32.Pt(float32(at.X), float32(at.Y))
	h.queue(
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
	)
}

func (h *layerHarness) back() {
	h.queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
}

// open opens a content over the window, and returns what tells whether it
// was closed.
func (h *layerHarness) open(c *plainContent, opts Options) (closed *int) {
	closed = new(int)
	h.host.Open(Spec{Options: opts, Build: func(*Window) Content { return c }, Closed: func() { *closed++ }})
	return closed
}

func TestLayerFillsAPhoneAndIsACardOnATablet(t *testing.T) {
	c := &plainContent{}
	phone := newLayerHarness(t, image.Pt(400, 800))
	phone.open(c, Options{Title: "Музыка", Width: 420, Height: 760})
	if l := phone.frame(); l == nil || !l.fills || c.size != image.Pt(400, 800-int(layerHeader)) {
		t.Errorf("on a phone the content is %v", c.size)
	}
	tablet := newLayerHarness(t, image.Pt(1280, 800))
	tablet.open(c, Options{Title: "Музыка", Width: 420, Height: 600})
	if l := tablet.frame(); l == nil || l.fills || c.size != image.Pt(420, 600) {
		t.Errorf("on a tablet the content is %v", c.size)
	}
}

func TestLayerCloses(t *testing.T) {
	opts := Options{Title: "Музыка", Width: 420, Height: 600}
	card := image.Rect(430, 72, 850, 728)
	for _, c := range []struct {
		name   string
		opts   Options
		busy   bool
		act    func(h *layerHarness, l *layer)
		closed bool
	}{
		{"Back", opts, false, func(h *layerHarness, _ *layer) { h.back() }, true},
		{"Back taken by the content", opts, true, func(h *layerHarness, _ *layer) { h.back() }, false},
		{"the cross", opts, false, func(h *layerHarness, _ *layer) { h.click(image.Pt(card.Max.X-32, card.Min.Y+28)) }, true},
		{"a click beside it", opts, false, func(h *layerHarness, _ *layer) { h.click(image.Pt(20, 20)) }, true},
		{"a click in it", opts, false, func(h *layerHarness, _ *layer) { h.click(card.Min.Add(image.Pt(100, 300))) }, false},
		{"a click beside a question", Options{Width: 420, Height: 600, TopMost: true}, false, func(h *layerHarness, _ *layer) { h.click(image.Pt(20, 20)) }, false},
		{"its own close", opts, false, func(_ *layerHarness, l *layer) { l.w.Perform(system.ActionClose) }, true},
	} {
		h := newLayerHarness(t, image.Pt(1280, 800))
		content := &plainContent{busy: c.busy}
		closed := h.open(content, c.opts)
		l := h.frame()
		c.act(h, l)
		h.frame()
		h.frame()
		if got := *closed == 1; got != c.closed || content.closed != c.closed || h.w.covered() == c.closed {
			t.Errorf("%s: closed %v (%d times), want %v", c.name, got, *closed, c.closed)
		}
	}
}

func TestLayersShowTheLastRaised(t *testing.T) {
	h := newLayerHarness(t, image.Pt(1280, 800))
	first, second := &plainContent{}, &plainContent{}
	h.open(first, Options{Width: 300, Height: 300})
	one := h.frame()
	h.open(second, Options{Width: 300, Height: 300})
	two := h.frame()
	if two.content != second {
		t.Fatal("the last opened is not shown")
	}
	one.w.PerformLater(system.ActionRaise)
	for range 100 {
		if h.frame() == one {
			break
		}
		time.Sleep(time.Millisecond)
	}
	if h.frame() != one {
		t.Fatal("the one raised is not shown")
	}
	h.back()
	h.frame()
	if h.frame() != two {
		t.Fatal("the other is not shown once the one over it closed")
	}
}

// A content over the window that panics closes, and the window stays; the
// report of the panic then shows there.
func TestLayerThatPanicsClosesForTheReport(t *testing.T) {
	h := newLayerHarness(t, image.Pt(1280, 800))
	defer crash.Subscribe(h.host.showPanic)()
	closed := h.open(&plainContent{broken: true}, Options{Title: "Статья", Width: 300, Height: 300})
	h.frame()
	l := h.frame()
	if *closed != 1 || l == nil {
		t.Fatalf("closed %d times, something over the window: %v", *closed, l != nil)
	}
	if _, ok := l.content.(*panicDialog); !ok {
		t.Fatalf("over the window is %T", l.content)
	}
	h.back()
	h.frame()
	if h.frame() != nil {
		t.Fatal("Back left the report open")
	}
}

// A window replaced hands on what waits and what the system told of it, and
// has nothing to act on.
func TestReplacedWindowHandsOn(t *testing.T) {
	h := newLayerHarness(t, image.Pt(400, 800))
	old := h.w
	old.focused, old.fullscreen = true, true
	if old.Replaced() {
		t.Fatal("replaced before anything takes its place")
	}
	h.host.Replace(old, Spec{Options: Options{Title: "one"}})
	h.host.Replace(old, Spec{Options: Options{Title: "two"}})
	one, spec := h.host.succeed(old)
	if spec.Options.Title != "one" || !old.Replaced() || !one.Replaced() || !one.focused || !one.fullscreen {
		t.Fatalf("after the first: %q, focused %v", spec.Options.Title, one.focused)
	}
	two, spec := h.host.succeed(one)
	if spec.Options.Title != "two" || two.Replaced() || h.host.main != two || len(h.host.windows) != 1 {
		t.Fatalf("after the second: %q, %d windows", spec.Options.Title, len(h.host.windows))
	}
	// Neither closes the window of the system, which is two's.
	old.Perform(system.ActionClose)
	one.Perform(system.ActionClose)
	// Asked of the first, it comes after the last.
	h.host.Replace(old, Spec{})
	if !two.Replaced() {
		t.Fatal("what was asked of a window replaced is lost")
	}
}

// TestRenderLayers saves the contents over the window with PANIC_PNG_DIR,
// for looking at: the report of a panic and a card with a title, the
// pointer over its button, on a phone and on a tablet.
func TestRenderLayers(t *testing.T) {
	dir := os.Getenv("PANIC_PNG_DIR")
	if dir == "" {
		t.Skip("PANIC_PNG_DIR is not set")
	}
	for name, size := range map[string]image.Point{"phone": image.Pt(400, 800), "tablet": image.Pt(1280, 800)} {
		window, err := headless.NewWindow(size.X, size.Y)
		if err != nil {
			t.Fatal(err)
		}
		save := func(h *layerHarness, what string) {
			if err := window.Frame(&h.ops); err != nil {
				t.Fatal(err)
			}
			img := image.NewRGBA(image.Rectangle{Max: size})
			if err := window.Screenshot(img); err != nil {
				t.Fatal(err)
			}
			out, err := os.Create(filepath.Join(dir, "layer-"+what+"-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer out.Close()
			if err := png.Encode(out, img); err != nil {
				t.Fatal(err)
			}
		}
		h := newLayerHarness(t, size)
		h.host.showPanic(checkboxPanic(t))
		h.frame()
		save(h, "panic")
		h = newLayerHarness(t, size)
		h.open(&plainContent{color: color.NRGBA{R: 0xe8, G: 0xde, B: 0xf8, A: 0xff}}, Options{Title: "Музыка", Width: 420, Height: 600})
		l := h.frame()
		var at image.Rectangle
		wdkContext := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		at, _ = l.place(wdkContext, size)
		h.queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(at.Max.X-32), float32(at.Min.Y+28))})
		h.frame()
		time.Sleep(300 * time.Millisecond)
		h.frame()
		save(h, "card")
		window.Release()
	}
}

// placedContent is told its place in the window.
type placedContent struct {
	plainContent
	at image.Rectangle
}

func (c *placedContent) Placed(at image.Rectangle) { c.at = at }

// A content that is put away stays, out of sight, until it is raised, and
// what lies over its drawing is told so.
func TestLayerPutAway(t *testing.T) {
	h := newLayerHarness(t, image.Pt(1280, 800))
	c := &placedContent{}
	closed := h.open(&c.plainContent, Options{Width: 420, Height: 600, PutAway: true})
	_ = h.frame()
	// The harness opens plain contents: this one is told places.
	h.w.over.list[0].content = c
	draw := func() *layer {
		l := h.frame()
		h.w.tellPlaces(h.w.topLayer())
		return l
	}
	l := draw()
	shown := c.at
	if shown.Size() != c.size || shown.Empty() {
		t.Fatalf("shown, the content is told %v, its size %v", shown, c.size)
	}
	for name, away := range map[string]func(){
		"Back":              h.back,
		"a click beside it": func() { h.click(image.Pt(20, 20)) },
		"minimize":          func() { l.w.Perform(system.ActionMinimize) },
	} {
		away()
		draw()
		draw()
		if !l.w.Away() || h.w.covered() || *closed != 0 || !c.at.Empty() {
			t.Errorf("%s: away %v, covers %v, closed %d times, told %v", name, l.w.Away(), h.w.covered(), *closed, c.at)
		}
		l.w.Perform(system.ActionRaise)
		if draw() != l || l.w.Away() || c.at != shown {
			t.Errorf("%s: raised, it is not shown again; told %v", name, c.at)
		}
	}
	l.w.Perform(system.ActionClose)
	draw()
	if draw(); *closed != 1 {
		t.Errorf("closed %d times", *closed)
	}
}
