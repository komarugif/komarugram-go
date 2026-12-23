// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"math"
	"slices"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"

	"komarugram/internal/messenger/model"
)

// finger is a finger on the window of a harness: router takes its events,
// now is the harness's clock and frame draws a frame.
type finger struct {
	id     pointer.ID
	router *input.Router
	now    *time.Time
	frame  func()
}

func (f finger) send(kind pointer.Kind, at f32.Point) {
	f.router.Queue(pointer.Event{Kind: kind, Source: pointer.Touch, PointerID: f.id, Position: at, Time: time.Duration(f.now.UnixNano())})
	f.frame()
}

func (f finger) down(at f32.Point) { f.send(pointer.Press, at) }
func (f finger) up(at f32.Point)   { f.send(pointer.Release, at) }

func (f finger) tap(at f32.Point) {
	f.down(at)
	f.up(at)
}

// move takes the finger from one point to another, a frame a step.
func (f finger) move(from, to f32.Point) {
	const steps = 8
	for i := 1; i <= steps; i++ {
		f.send(pointer.Move, from.Add(to.Sub(from).Mul(float32(i)/steps)))
	}
}

// wait draws the frames of d.
func (f finger) wait(d time.Duration) {
	for end := f.now.Add(d); f.now.Before(end); {
		f.frame()
	}
}

// hold presses the finger at a point until it is held there.
func (f finger) hold(at f32.Point) {
	f.down(at)
	f.wait(touchHold + 50*time.Millisecond)
}

func (h *menuHarness) finger() finger {
	return finger{id: 1, router: &h.router, now: &h.now, frame: h.frame}
}

func (h *listHarness) finger() finger {
	return finger{id: 1, router: &h.router, now: &h.now, frame: func() { h.frames(1) }}
}

func (h *viewerHarness) finger(id pointer.ID) finger {
	return finger{id: id, router: &h.router, now: &h.now, frame: h.frame}
}

// A finger held on a message opens its menu, and is the menu's until it is
// lifted: it neither scrolls the history nor chooses anything. Lifted
// sooner, or moved, it opens none.
func TestHeldFingerOpensMessageMenu(t *testing.T) {
	h := newMenuHarness(t, nil)
	f := h.finger()
	h.frame()
	at := h.messageAt(3)
	f.tap(at)
	f.wait(touchHold * 2)
	if h.page.messageMenu.open {
		t.Fatal("a tap opened the menu")
	}
	f.down(at)
	f.move(at, at.Sub(f32.Pt(0, 60)))
	f.wait(touchHold * 2)
	f.up(at.Sub(f32.Pt(0, 60)))
	if h.page.messageMenu.open {
		t.Fatal("a finger that scrolled opened the menu")
	}
	if h.page.list.Position.First == 0 && h.page.list.Position.Offset == 0 {
		t.Fatal("the finger did not scroll the history")
	}

	f.wait(time.Second)
	at = h.messageAt(8)
	position := h.page.list.Position
	f.hold(at)
	if !h.page.messageMenu.open || h.page.messageMenu.id != 8 {
		t.Fatalf("held: open %v, message %d", h.page.messageMenu.open, h.page.messageMenu.id)
	}
	f.move(at, at.Add(f32.Pt(0, 60)))
	f.up(at.Add(f32.Pt(0, 60)))
	f.wait(300 * time.Millisecond)
	if !h.page.messageMenu.open {
		t.Fatal("lifting the finger closed the menu")
	}
	if h.page.list.Position.First != position.First || h.page.list.Position.Offset != position.Offset {
		t.Fatal("the finger scrolled the history under the menu")
	}
}

// With messages selected, a tap beside one selects it, and a finger that
// moves scrolls the history.
func TestFingerSelectsAndScrolls(t *testing.T) {
	h := newMenuHarness(t, nil)
	f := h.finger()
	h.openMenu(3)
	h.choose(actionSelect)
	h.frames(30)
	beside := func(id model.MessageID) f32.Point { return f32.Pt(480, h.messageAt(id).Y) }
	f.tap(beside(5))
	if got := h.page.selection.selected; !got[3] || !got[5] || len(got) != 2 {
		t.Fatalf("selected %v after a tap", got)
	}
	at := beside(9)
	f.down(at)
	f.move(at, at.Sub(f32.Pt(0, 90)))
	f.up(at.Sub(f32.Pt(0, 90)))
	if got := h.page.selection.selected; len(got) != 2 {
		t.Fatalf("selected %v after a scroll", got)
	}
	if p := h.page.list.Position; p.First == 0 && p.Offset == 0 {
		t.Fatal("the finger did not scroll")
	}
}

// A finger held on a chat opens its menu, and opens no chat when lifted. On
// a pinned one, moved on from there, it closes the menu and drags the row.
func TestHeldFingerOnChatRow(t *testing.T) {
	h := newReorderHarness(t, 3)
	f := h.finger()
	f.hold(rowAt(5))
	if !h.list.menu.open || h.list.menu.id != 6 {
		t.Fatalf("held: open %v, chat %d", h.list.menu.open, h.list.menu.id)
	}
	f.up(rowAt(5))
	f.wait(300 * time.Millisecond)
	if !h.list.menu.open || len(h.picks) != 0 {
		t.Fatalf("lifted: open %v, picked %v", h.list.menu.open, h.picks)
	}
	h.list.menu.open = false
	f.wait(500 * time.Millisecond)

	f.hold(rowAt(0))
	if !h.list.menu.open || h.list.menu.id != 1 || h.list.reorder.dragging {
		t.Fatalf("held on a pinned chat: open %v, chat %d, dragging %v", h.list.menu.open, h.list.menu.id, h.list.reorder.dragging)
	}
	f.up(rowAt(0))
	f.wait(100 * time.Millisecond)
	if !h.list.menu.open || len(h.store.savedOrders()) != 0 {
		t.Fatal("lifting the finger closed the menu or moved the chat")
	}
	h.list.menu.open = false
	f.wait(500 * time.Millisecond)

	f.hold(rowAt(0))
	f.move(rowAt(0), rowAt(2))
	if h.list.menu.open || !h.list.reorder.dragging {
		t.Fatalf("moved on: open %v, dragging %v", h.list.menu.open, h.list.reorder.dragging)
	}
	f.up(rowAt(2))
	if got := h.waitSaved(1); len(got) != 1 || !slices.Equal(got[0], []int64{2, 3, 1}) {
		t.Fatalf("saved %v", got)
	}
	if len(h.picks) != 0 {
		t.Fatalf("picked %v", h.picks)
	}
}

// A sticker held by a finger shows large, whatever it moves over, and lifted
// asks for its menu; the finger that scrolls the grid shows none.
func TestHoldPreviewByFinger(t *testing.T) {
	g := &holdGrid{now: time.Unix(1000, 0)}
	f := finger{id: 1, router: &g.router, now: &g.now, frame: g.frame}
	g.frame()
	f.down(f32.Pt(75, 60))
	f.move(f32.Pt(75, 60), f32.Pt(75, 30))
	f.wait(2 * holdPreviewDelay)
	if g.preview.Shown() || g.list.Position.Offset == 0 {
		t.Fatalf("scrolling: shown %v, offset %d", g.preview.Shown(), g.list.Position.Offset)
	}
	f.up(f32.Pt(75, 30))
	f.wait(time.Second)
	offset := g.list.Position.Offset
	f.hold(f32.Pt(75, 10))
	if !g.preview.Shown() {
		t.Fatal("held: nothing shown")
	}
	f.move(f32.Pt(75, 10), f32.Pt(125, 80))
	want := g.preview.under()
	f.up(f32.Pt(125, 80))
	if tile, _, ok := g.preview.Menu(); !ok || want < 0 || tile.item.ID != g.preview.item.ID {
		t.Fatalf("lifted: menu %v of %q, shown last %q", ok, tile.item.ID, g.preview.item.ID)
	}
	if g.preview.Shown() || len(g.chosen) != 0 || g.list.Position.Offset != offset {
		t.Fatalf("lifted: shown %v, chosen %v, scrolled to %d", g.preview.Shown(), g.chosen, g.list.Position.Offset)
	}
}

// Fingers on the viewer: a swipe goes to the neighbour, a pinch zooms the
// photo with the fingers, one moves it then, a double tap fits it again, and
// a swipe down closes the viewer.
func TestMediaViewerFingers(t *testing.T) {
	h := newViewerHarness(t)
	s, v := h.store, h.viewer
	v.Open(1, s.photos[14], s.photos)
	h.until("the opening", func() bool { return v.opening.start.IsZero() })
	h.frame()
	a, b := h.finger(1), h.finger(2)
	middle := f32.Pt(400, 286)

	a.down(middle)
	a.move(middle, middle.Sub(f32.Pt(40, 0)))
	if v.touch.shift.X != -40 {
		t.Fatalf("the photo is at %v with the finger 40 px left", v.touch.shift)
	}
	a.wait(viewerFlickTime * 2)
	a.up(middle.Sub(f32.Pt(40, 0)))
	a.wait(500 * time.Millisecond)
	if v.current != 150 || v.touch.shift != (f32.Point{}) {
		t.Fatalf("a short swipe: at %d, shifted by %v", v.current, v.touch.shift)
	}
	swipe := func(d f32.Point) {
		a.down(middle)
		a.move(middle, middle.Add(d))
		a.up(middle.Add(d))
		a.wait(500 * time.Millisecond)
	}
	if swipe(f32.Pt(-150, 0)); v.current != 160 {
		t.Fatalf("swiped left: %d", v.current)
	}
	if swipe(f32.Pt(150, 0)); v.current != 150 {
		t.Fatalf("swiped right: %d", v.current)
	}

	fit := fitScale(image.Pt(1600, 1200), image.Pt(656, 460))
	a.down(middle.Sub(f32.Pt(50, 0)))
	b.down(middle.Add(f32.Pt(50, 0)))
	a.send(pointer.Move, middle.Sub(f32.Pt(100, 0)))
	b.send(pointer.Move, middle.Add(f32.Pt(100, 0)))
	if got := v.zoom.scale; math.Abs(float64(got/fit)-2) > .01 {
		t.Fatalf("fingers twice as far apart: scale %v, fitted %v", got, fit)
	}
	b.up(middle.Add(f32.Pt(100, 0)))
	offset := v.zoom.offset
	a.move(middle.Sub(f32.Pt(100, 0)), middle.Sub(f32.Pt(60, 0)))
	if got := v.zoom.offset.Sub(offset); math.Abs(float64(got.X)-40) > .5 {
		t.Fatalf("the finger left moved the photo by %v", got)
	}
	a.up(middle.Sub(f32.Pt(60, 0)))
	if swipe(f32.Pt(-150, 0)); v.current != 150 || !v.zoom.active() {
		t.Fatalf("moving the enlarged photo went to %d", v.current)
	}
	a.tap(middle)
	a.tap(middle)
	a.wait(time.Second)
	if v.zoom.active() {
		t.Fatal("a double tap left the photo enlarged")
	}
	a.tap(middle)
	a.tap(middle)
	a.wait(time.Second)
	if v.zoom.scale < fit*viewerDoubleTapZoom*.99 {
		t.Fatalf("a double tap: scale %v, fitted %v", v.zoom.scale, fit)
	}
	a.tap(middle)
	a.tap(middle)
	a.wait(time.Second)
	if swipe(f32.Pt(0, 200)); v.open {
		t.Fatal("a swipe down left the viewer open")
	}
}

// The field's menu, opened by a finger held on it, does what has no keys
// there: it selects all of the text, copies and cuts it.
func TestHeldFingerOpensFieldMenu(t *testing.T) {
	h := newComposerHarness(t)
	f := finger{id: 1, router: &h.router, now: &h.now, frame: func() { h.frame() }}
	c := h.p.composer
	d := c.draft(h.chat)
	d.editor.SetText("Komaru")
	f.wait(500 * time.Millisecond)
	at := f32.Pt(300, 690)
	f.hold(at)
	f.up(at)
	if m := &c.fieldMenu; !m.open || !m.touch {
		t.Fatalf("held: %v, by touch %v", m.open, m.touch)
	}
	if edits, formats := c.fieldMenu.shown(d); !slices.Equal(edits, []fieldEdit{fieldPaste, fieldSelectAll}) || formats {
		t.Fatalf("with nothing selected: %v, formats %v", edits, formats)
	}
	c.fieldMenu.edits[fieldSelectAll].click.Click()
	f.wait(100 * time.Millisecond)
	if got := d.editor.SelectedText(); got != "Komaru" || !c.fieldMenu.open {
		t.Fatalf("selected %q, the menu open %v", got, c.fieldMenu.open)
	}
	c.fieldMenu.edits[fieldCut].click.Click()
	f.wait(100 * time.Millisecond)
	if _, text, ok := h.router.WriteClipboard(); !ok || string(text) != "Komaru" || d.editor.Text() != "" {
		t.Fatalf("cut %q, left %q", text, d.editor.Text())
	}
}

// The keyboard is on the screen where fingers are used: a chat opened with
// one leaves it down until the field is tapped.
func TestFingerKeepsTheKeyboardDown(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	f := finger{id: 1, router: &h.router, now: &h.now, frame: func() { h.frame() }}
	focused := func() bool { return h.router.Source().Focused(&c.draft(h.chat).editor) }
	f.wait(100 * time.Millisecond)
	if !focused() {
		t.Fatal("the field of a chat opened with the mouse has no keyboard")
	}
	f.tap(f32.Pt(300, 300))
	h.chat = 2
	f.wait(300 * time.Millisecond)
	if focused() {
		t.Fatal("the chat opened with a finger took the keyboard")
	}
	f.tap(f32.Pt(300, 690))
	f.wait(100 * time.Millisecond)
	if !focused() {
		t.Fatal("the field tapped has no keyboard")
	}
}

// A finger held on the button of a recording starts one, and a tap switches
// what it records.
func TestFingerRecords(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	starts := 0
	c.voice.record = func(context.Context, string) (voiceRecorder, error) { starts++; return &fakeRecorder{}, nil }
	f := finger{id: 1, router: &h.router, now: &h.now, frame: func() { h.frame() }}
	at := f32.Pt(642, 680)
	f.down(at)
	if c.control.phase != recordHolding {
		t.Fatal("the button does not take the finger")
	}
	f.wait(recordHoldDelay + 50*time.Millisecond)
	f.up(at)
	if starts != 1 || c.recording == nil {
		t.Fatalf("held: %d recordings started", starts)
	}
	c.cancelRecording()
	f.wait(100 * time.Millisecond)
	f.tap(at)
	if starts != 1 || !c.control.video {
		t.Fatalf("tapped: %d recordings started, of video %v", starts, c.control.video)
	}
}

// A picture of the box of files is lifted by a finger held on it, and takes
// the place it is let go at; a finger that moves at once leaves the order.
func TestFingerReordersFiles(t *testing.T) {
	h := newMenuHarness(t, nil)
	c := h.page.composer
	paths := boxPaths(t, "photo", "photo", "photo")
	c.files.addPaths(c, paths, false)
	settleBox(t, h)
	tiles := tilePoints(t, &h.router, 3)
	f := h.finger()
	order := func() []string {
		var names []string
		for _, b := range c.files.files {
			names = append(names, b.Path)
		}
		return names
	}
	f.down(tiles[0])
	f.move(tiles[0], tiles[1])
	f.up(tiles[1])
	if !slices.Equal(order(), paths) {
		t.Fatalf("a finger that moved at once made the order %v", order())
	}
	f.hold(tiles[0])
	f.move(tiles[0], tiles[1])
	f.up(tiles[1])
	if want := []string{paths[1], paths[0], paths[2]}; !slices.Equal(order(), want) {
		t.Fatalf("order %v, want %v", order(), want)
	}
}

// A finger draws in the editor, and another put down meanwhile does not.
func TestFingerDraws(t *testing.T) {
	h := newViewerEditHarness(t, anyPhoto)
	e := h.load()
	e.mode = editPaint
	h.frame()
	now := time.Now()
	a := finger{id: 1, router: h.router, now: &now, frame: h.frame}
	b := finger{id: 2, router: h.router, now: &now, frame: h.frame}
	from, to := f32.Pt(450, 300), f32.Pt(550, 340)
	a.down(from)
	b.down(f32.Pt(400, 400))
	a.move(from, to)
	b.up(f32.Pt(400, 400))
	a.up(to)
	if n := len(e.scene.Elements); n != 1 || e.scene.Elements[0].Stroke == nil || len(e.scene.Elements[0].Stroke.Points) < 8 {
		t.Fatalf("%d elements drawn", n)
	}
}
