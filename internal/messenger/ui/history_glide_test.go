// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"gio-mw/wdk"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// rowTopOf is where the row of loaded message i is in the view, and its
// height, without the tail of the history.
func rowTopOf(p *chatPage, i int) (top, height int) {
	row, pos := len(p.above)+i, p.list.Position
	top = int(p.heights.Prefix(row)-p.heights.Prefix(pos.First)) - pos.Offset
	height = int(p.heights.Prefix(row+1) - p.heights.Prefix(row))
	if i == len(p.messages)-1 {
		height -= p.tail
	}
	return top, height
}

func glideHarness(t *testing.T) (*columnHarness, *chatPage) {
	h := newColumnHarness(t, image.Pt(1000, 700))
	h.a.open(chatPick{ID: 5})
	h.animated = true
	h.frames(60)
	return h, h.a.history
}

// The history scrolls to a message without a jump on the way, and has it in
// the middle; to one far away it goes the last view of the way.
func TestHistoryGlidesToAMessage(t *testing.T) {
	for _, back := range []int{7, 200} {
		h, p := glideHarness(t)
		i := len(p.messages) - back
		// Where the rows seen before were, for the way from them.
		last := len(p.messages) - 1
		lastTop, _ := rowTopOf(p, last)
		p.jumpTo(p.messages[i].Key.MessageID)
		h.frame()
		top, height := rowTopOf(p, i)
		if back == 7 {
			if now, _ := rowTopOf(p, last); now != lastTop {
				t.Errorf("%d back: the first frame moved the history by %d", back, now-lastTop)
			}
		}
		if top < -2*p.viewHeight {
			t.Errorf("%d back: it starts %d away, in a view %d high", back, top, p.viewHeight)
		}
		frames := 0
		for p.glide != nil {
			was := top
			h.frame()
			if top, height = rowTopOf(p, i); top < was {
				t.Fatalf("%d back: it goes back from %d to %d", back, was, top)
			}
			if step := top - was; step > p.viewHeight/4 {
				t.Errorf("%d back: a step of %d in a frame", back, step)
			}
			if frames++; frames > 60 {
				t.Fatal("the scroll has no end")
			}
		}
		if want := time.Duration(frames) * time.Second / 60; want < glideTime-40*time.Millisecond || want > glideTime+40*time.Millisecond {
			t.Errorf("%d back: it took %v", back, want)
		}
		if above, below := top, p.viewHeight-top-height; above <= 0 || below < above {
			// The composer is over the bottom of the view.
			t.Errorf("%d back: %d over it and %d under", back, above, below)
		}
	}
}

// Scrolling on the way takes the history from the glide.
func TestScrollingEndsTheGlide(t *testing.T) {
	h, p := glideHarness(t)
	i := len(p.messages) - 40
	p.jumpTo(p.messages[i].Key.MessageID)
	h.frames(4)
	at := f32.Pt(700, 350)
	h.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: at, Scroll: f32.Pt(0, 10)})
	h.frame()
	if p.glide != nil {
		t.Fatal("the glide goes on against the user")
	}
	top, _ := rowTopOf(p, i)
	h.frames(40)
	if now, _ := rowTopOf(p, i); now != top {
		t.Errorf("the message went on from %d to %d", top, now)
	}
}

// The message gone to is tinted: half a second in, three out, and for three
// with the animations off. One opened from elsewhere waits for its history.
func TestMessageTint(t *testing.T) {
	h, p := glideHarness(t)
	id := p.messages[len(p.messages)-30].Key.MessageID
	p.jumpTo(id)
	h.frame()
	if p.tint.id != id || p.tint.since != h.now {
		t.Fatalf("the tint did not start: %+v", p.tint)
	}
	h.idle(tintIn + tintOut - 100*time.Millisecond)
	if p.tint.id == 0 {
		t.Error("the tint is gone early")
	}
	h.idle(200 * time.Millisecond)
	h.frame()
	if p.tint.id != 0 {
		t.Error("the tint stays")
	}

	key, _ := h.a.store.(*mockstore.Store).Landmark("album")
	h.a.OpenMessage(key.ChatID, key.MessageID)
	h.frames(5)
	i := p.messageIndex(key.MessageID)
	if p.tint.id != key.MessageID || p.tint.since.IsZero() || i < 0 {
		t.Fatalf("the message of another chat is not tinted: %+v, at %d", p.tint, i)
	}
	if top, height := rowTopOf(p, i); top+height <= 0 || top >= p.viewHeight {
		t.Errorf("it is at %d, %d high, out of the view", top, height)
	}
}

// A part of an album is gone to and tinted as the album it is in.
func TestGlideToAPartOfAnAlbum(t *testing.T) {
	h, p := glideHarness(t)
	key, _ := h.a.store.(*mockstore.Store).Landmark("album")
	h.a.open(chatPick{ID: key.ChatID})
	h.frames(30)
	i := p.messageIndex(key.MessageID)
	if i < 0 {
		t.Fatal("no album is loaded")
	}
	parts := p.messages[i].Attachments
	p.jumpTo(parts[len(parts)-1].Key.MessageID)
	h.frames(60)
	if top, height := rowTopOf(p, i); top < 0 || top+height > p.viewHeight && top != 0 {
		t.Errorf("the album is at %d, %d high", top, height)
	}
}

// The history scrolls to its end by the button and to its start by the menu,
// from far away its last view of the way, and follows its end once there.
func TestHistoryGlidesToItsEnds(t *testing.T) {
	for _, far := range []bool{false, true} {
		h, p := glideHarness(t)
		at := func(i int) { p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = i, 0, true }
		glide := func(what string, i int, sign int) {
			t.Helper()
			h.frame()
			if p.glide == nil {
				t.Fatalf("%s, far %t: it is there at once", what, far)
			}
			for was, frames := 0, 0; p.glide != nil; frames++ {
				top, _ := rowTopOf(p, i)
				if frames > 0 && (top-was)*sign < 0 {
					t.Fatalf("%s, far %t: it goes back from %d to %d", what, far, was, top)
				}
				was = top
				if h.frame(); frames > 60 {
					t.Fatalf("%s, far %t: it has no end", what, far)
				}
			}
		}
		last := len(p.messages) - 1
		if at(last - 7); far {
			at(last - 200)
		}
		h.frame()
		p.scrollToEnd(model.History{})
		glide("the end", last, -1)
		if p.list.Position.BeforeEnd {
			t.Errorf("far %t: the history does not follow its end", far)
		}
		if at(6); far {
			at(200)
		}
		h.frame()
		p.startAsked = true
		glide("the start", 0, 1)
		if pos := p.list.Position; pos.First != 0 || pos.Offset != 0 {
			t.Errorf("far %t: the start is at %d+%d", far, pos.First, pos.Offset)
		}
	}
}

// A message sent from up in the history takes it to the end, which moves as
// the message comes, in one way without a jump back.
func TestSendGlidesToTheEnd(t *testing.T) {
	h, p := glideHarness(t)
	p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = len(p.messages)-8, 0, true
	h.frame()
	before, i := len(p.messages), len(p.messages)-1
	p.composer.submit(5, model.OutgoingMessage{Text: "Первая строка.\nВторая строка."})
	was, _ := rowTopOf(p, i)
	waitFor(t, "the message", h.frame, func() bool {
		top, _ := rowTopOf(p, i)
		if top > was {
			t.Fatalf("it goes back from %d to %d", was, top)
		}
		was = top
		return len(p.messages) > before && p.glide == nil
	})
	if p.list.Position.BeforeEnd {
		t.Error("the history is not at its end")
	}
}

// The button to the end comes and goes, and takes no click on its way out.
func TestToEndButtonComesAndGoes(t *testing.T) {
	h, p := glideHarness(t)
	m := &p.jumpMotion[0]
	seek := func(i int, end bool) {
		p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = i, 0, !end
		h.frames(4)
	}
	seek(100, false)
	if v := m.shown.Animate(h.context(), 1); v <= 0 || v >= 1 {
		t.Errorf("the button is there at once: %v", v)
	}
	h.frames(30)
	if !h.shows(h.a.catalog().T("history.to_end")) {
		t.Fatal("there is no button to the end")
	}
	seek(0, true)
	if !h.shows(h.a.catalog().T("history.to_end")) {
		t.Error("the button is gone at once")
	}
	h.frames(30)
	if h.shows(h.a.catalog().T("history.to_end")) {
		t.Error("the button stays at the end")
	}
}

// jumpMotion films the history on its way to a message, near and far, and the
// tint, and a message sent with each of its two switches off.
func jumpMotion(window func() (*columnHarness, *filmstrip), dark string) {
	jump := func(name string, back int) {
		h, f := window()
		h.dark = dark != ""
		h.frames(5)
		p := h.a.history
		f.area, f.scale, f.cols = h.a.drop.area, .35, 8
		p.jumpTo(p.messages[len(p.messages)-back].Key.MessageID)
		h.frame()
		f.film(8, 2)
		// The tint: at its most, and as it goes.
		for range 8 {
			h.frames(28)
			f.take()
		}
		f.save("jump-" + name + dark)
	}
	jump("near", 9)
	jump("far", 150)
	if dark != "" {
		return
	}
	ends := func(name string, from int, act func(*chatPage)) {
		h, f := window()
		p := h.a.history
		if from >= 0 {
			p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = from, 0, true
		}
		h.frames(40)
		f.area, f.scale, f.cols = h.a.drop.area, .35, 8
		act(p)
		h.frame()
		f.film(16, 2)
		f.save("jump-" + name)
	}
	ends("end", 150, func(p *chatPage) { p.scrollToEnd(model.History{}) })
	ends("start", -1, func(p *chatPage) { p.startAsked = true })
	for _, off := range []struct {
		name string
		kind wdk.AnimationKind
	}{{"no-scroll", wdk.AnimationListScroll}, {"no-flight", wdk.AnimationMessageSend}} {
		h, f := window()
		h.disabled = off.kind
		p := h.a.history
		before := len(p.messages)
		f.area, f.scale, f.cols = h.a.drop.area, .35, 8
		p.composer.submit(5, model.OutgoingMessage{Text: "Первая строка.\nВторая строка.\nТретья строка.\nЧетвёртая строка."})
		waitFor(h.t, "the message", h.frame, func() bool { return len(p.messages) > before })
		f.film(8, 2)
		f.save("send-" + off.name)
	}
}
