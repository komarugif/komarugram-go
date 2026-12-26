// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
)

// newSwipeHarness has the viewer open on the fifteenth photo of twenty or
// more, its picture there.
func newSwipeHarness(t *testing.T, size image.Point) *viewerHarness {
	h := newViewerHarness(t)
	h.size = size
	h.viewer.Open(1, h.store.photos[14], h.store.photos)
	h.until("the photo", func() bool { return h.viewer.opening.start.IsZero() && h.viewer.touch.shown.picture != nil })
	h.frame()
	return h
}

// A phone's window gives all its width to the photo: no buttons beside it, and
// a press where they would be goes nowhere. A wider one has them.
func TestViewerSidesNeedRoom(t *testing.T) {
	h := newSwipeHarness(t, image.Pt(411, 860))
	v := h.viewer
	if w := v.touch.shown.area.Dx(); w != 411 {
		t.Fatalf("the photo is %d px wide of 411", w)
	}
	if h.click(395, 420); v.current != 150 {
		t.Fatalf("a press at the edge went to %d", v.current)
	}
	h.size = image.Pt(800, 600)
	h.frame()
	h.frame()
	if h.click(764, 286); v.current != 160 {
		t.Fatalf("the button of a wide window went to %d", v.current)
	}
}

// The mouse leafs as a finger does, and a drag down of it closes nothing.
func TestViewerMouseSwipes(t *testing.T) {
	h := newSwipeHarness(t, image.Pt(800, 600))
	v := h.viewer
	drag := func(d f32.Point) {
		at := f32.Pt(400, 286)
		send := func(kind pointer.Kind, buttons pointer.Buttons, at f32.Point) {
			h.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Position: at, Buttons: buttons, Time: time.Duration(h.now.UnixNano())})
			h.frame()
		}
		send(pointer.Press, pointer.ButtonPrimary, at)
		for i := 1; i <= 8; i++ {
			send(pointer.Move, pointer.ButtonPrimary, at.Add(d.Mul(float32(i)/8)))
		}
		send(pointer.Release, 0, at.Add(d))
		h.frame()
	}
	if drag(f32.Pt(-200, 0)); v.current != 160 {
		t.Fatalf("dragged left: %d", v.current)
	}
	if drag(f32.Pt(200, 0)); v.current != 150 {
		t.Fatalf("dragged right: %d", v.current)
	}
	if drag(f32.Pt(0, 200)); !v.open || v.current != 150 {
		t.Fatalf("dragged down: open %v, at %d", v.open, v.current)
	}
}

// A neighbour comes along the row from its side, from where the finger let it
// go; a photo further away crossfades in place; a key held shows each at once.
func TestViewerTurns(t *testing.T) {
	h := newSwipeHarness(t, image.Pt(411, 860))
	h.animate = true
	v, touch := h.viewer, &h.viewer.touch
	const row = 411 + 30
	rest := func(what string) {
		t.Helper()
		for range 60 {
			h.frame()
		}
		if touch.going || touch.shift != (f32.Point{}) || touch.left.picture != nil {
			t.Fatalf("%s: a second later still on its way, at %v", what, touch.shift)
		}
	}
	// decoded waits for the picture shown, which is what a crossfade is from.
	decoded := func() {
		t.Helper()
		h.until("the picture", func() bool { return touch.shown.key.MessageID == v.current && touch.shown.picture != nil })
	}
	rest("opened")

	h.key(key.NameRightArrow)
	if v.current != 160 || touch.fading || touch.shift.X < row*.8 || touch.shift.X > row {
		t.Fatalf("the next: %d at %v, fading %v", v.current, touch.shift, touch.fading)
	}
	if touch.left.key.MessageID != 150 {
		t.Fatalf("what goes away is %v", touch.left.key)
	}
	rest("the next")

	decoded()
	h.key(key.NameHome)
	if v.current == 160 || !touch.fading || touch.shift != (f32.Point{}) || touch.left.key.MessageID != 160 {
		t.Fatalf("the first: %d at %v, fading %v over %v", v.current, touch.shift, touch.fading, touch.left.key)
	}
	rest("the first")

	h.key(key.NameRightArrow)
	h.frame()
	was := v.current
	if h.key(key.NameRightArrow); v.current == was || touch.going {
		t.Fatalf("a key held: %d after %d, on its way %v", v.current, was, touch.going)
	}
	// The viewer drew nothing since: the time that passed counts all the same.
	h.now = h.now.Add(2 * time.Second)
	if h.key(key.NameLeftArrow); !touch.going {
		t.Fatal("a key pressed two seconds later moved nothing")
	}
	rest("a key held")

	// Let go 200 px to the left, the next one is that much nearer.
	was = v.current
	f := h.finger(1)
	from := f32.Pt(300, 400)
	f.down(from)
	f.move(from, from.Sub(f32.Pt(200, 0)))
	f.wait(200 * time.Millisecond)
	f.up(from.Sub(f32.Pt(200, 0)))
	if v.current == was || touch.shift.X <= 0 || touch.shift.X > row-200 {
		t.Fatalf("let go: %d after %d, at %v", v.current, was, touch.shift)
	}
	// Caught on its way, it goes on from there.
	at := touch.shift.X
	f.down(from)
	f.move(from, from.Add(f32.Pt(20, 0)))
	if touch.axis != swipeItems || touch.shift.X > at+20 || touch.shift.X < 20 {
		t.Fatalf("caught at %v: at %v", at, touch.shift)
	}
	f.wait(200 * time.Millisecond)
	f.up(from.Add(f32.Pt(20, 0)))
	rest("caught")

	// A second finger, and the window hidden halfway, leave nothing aside.
	b := h.finger(2)
	f.down(from)
	f.move(from, from.Sub(f32.Pt(100, 0)))
	b.down(from.Add(f32.Pt(50, 0)))
	rest("a second finger")
	b.up(from.Add(f32.Pt(50, 0)))
	f.up(from.Sub(f32.Pt(100, 0)))
	decoded()
	h.key(key.NameEnd)
	if !touch.fading {
		t.Fatal("the last did not crossfade")
	}
	v.Release()
	rest("hidden")
}

// An enlarged photo dragged on past its edge gives way to the neighbour.
func TestViewerSwipesFromTheEdge(t *testing.T) {
	h := newSwipeHarness(t, image.Pt(800, 600))
	v := h.viewer
	f := h.finger(1)
	middle := f32.Pt(400, 286)
	f.tap(middle)
	f.tap(middle)
	f.wait(time.Second)
	if !v.zoom.active() {
		t.Fatal("a double tap did not enlarge the photo")
	}
	swipe := func(d float32) {
		f.down(middle)
		f.move(middle, middle.Add(f32.Pt(d, 0)))
		f.up(middle.Add(f32.Pt(d, 0)))
		f.wait(100 * time.Millisecond)
	}
	for range 10 {
		if v.zoom.atEdge(-1, native(h.store.photos[14]), image.Pt(800, 460)) {
			break
		}
		if swipe(-300); v.current != 150 {
			t.Fatalf("moving the photo went to %d", v.current)
		}
	}
	if swipe(300); v.current != 150 {
		t.Fatalf("back from the edge went to %d", v.current)
	}
	swipe(-300)
	if swipe(-300); v.current != 160 {
		t.Fatalf("on from the edge: %d", v.current)
	}
	if v.zoom.active() {
		t.Fatal("the neighbour came enlarged")
	}
}
