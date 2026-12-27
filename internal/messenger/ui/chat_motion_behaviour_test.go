// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
	"time"

	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// The messages over one sent stay where they are in the frame it comes in,
// and go up by its height from there: they jumped by all of it at once.
func TestHistoryRisesFromWhereItWas(t *testing.T) {
	h := newSendHarness(t)
	p := h.p
	last := p.messages[len(p.messages)-1].Key.MessageID
	top := func() int {
		for i, m := range p.messages {
			if m.Key.MessageID == last {
				return int(p.heights.Prefix(len(p.above)+i)-p.heights.Prefix(p.list.Position.First)) - p.list.Position.Offset
			}
		}
		t.Fatal("the message is gone")
		return 0
	}
	h.frame()
	before := top()
	sendAndWait(t, h, "one\ntwo\nthree\nfour")
	if at := top(); at < before-2 || at > before+2 {
		t.Fatalf("the message before was at %d, and is at %d as another comes", before, at)
	}
	at := top()
	for range 60 {
		h.frame()
		next := top()
		if next > at {
			t.Fatalf("it goes down, from %d to %d", at, next)
		}
		at = next
	}
	if height := p.measures[p.messages[len(p.messages)-1].Key.MessageID].HeightPx; at > before-height+2 || at < before-height-2 {
		t.Fatalf("it went from %d to %d, for a message %d high", before, at, height)
	}
}

// Each switch of the settings turns its own animation off, and leaves the
// others: what it moves is there at once.
func TestAnimationSwitches(t *testing.T) {
	for _, c := range []struct {
		name   string
		kind   wdk.AnimationKind
		start  func(h *columnHarness)
		moving func(h *columnHarness) bool
	}{
		{"section", wdk.AnimationSection, func(h *columnHarness) {
			h.a.openTopic(model.Chat{ID: mockstore.DemoForum}, h.a.store.(model.ForumSource).Topics(mockstore.DemoForum).Topics[0])
		}, func(h *columnHarness) bool { return h.a.slide.moving }},
		{"header", wdk.AnimationHeaderButtons, func(h *columnHarness) {
			p := h.a.history
			p.selection.setRow(p.messages[len(p.messages)-1].Key.MessageID, true)
		}, func(h *columnHarness) bool {
			shown := h.a.history.actions.bar.shown(layout.Context{Now: h.now, Values: map[string]any{}, Ops: new(op.Ops)}, h.a.selected, true)
			return shown < 1
		}},
		{"message_send", wdk.AnimationMessageSend, func(h *columnHarness) {
			p := h.a.history
			before := len(p.messages)
			p.composer.submit(h.a.selected, model.OutgoingMessage{Text: "hello"})
			waitFor(t, "the message", h.frame, func() bool { return len(p.messages) > before })
		}, func(h *columnHarness) bool {
			gtx := layout.Context{Now: h.now, Values: map[string]any{}, Ops: new(op.Ops)}
			wdk.SetDisabledAnimations(gtx, h.disabled)
			for _, f := range h.a.history.flights {
				if f.step(gtx) < 1 {
					return true
				}
			}
			return false
		}},
		{"list_scroll, as a message is sent", wdk.AnimationListScroll, func(h *columnHarness) {
			p := h.a.history
			before := len(p.messages)
			p.composer.submit(h.a.selected, model.OutgoingMessage{Text: "hello"})
			waitFor(t, "the message", h.frame, func() bool { return len(p.messages) > before })
		}, func(h *columnHarness) bool {
			gtx := layout.Context{Now: h.now, Values: map[string]any{}, Ops: new(op.Ops)}
			wdk.SetDisabledAnimations(gtx, h.disabled)
			for _, f := range h.a.history.flights {
				if f.rise(gtx) < 1 {
					return true
				}
			}
			return false
		}},
		{"list_scroll, to a message", wdk.AnimationListScroll, func(h *columnHarness) {
			p := h.a.history
			p.jumpTo(p.messages[len(p.messages)/2].Key.MessageID)
		}, func(h *columnHarness) bool { return h.a.history.glide != nil }},
		{"message_content", wdk.AnimationMessageContent, func(h *columnHarness) {
			poll, _ := h.a.store.(*mockstore.Store).Landmark("poll")
			h.a.OpenMessage(poll.ChatID, poll.MessageID)
			p := h.a.history
			waitFor(t, "the poll", h.frame, func() bool { return p.polls[poll.MessageID] != nil })
			h.frames(5)
			p.polls[poll.MessageID].authorResults = p.polls[poll.MessageID].revealed == 0
		}, func(h *columnHarness) bool {
			for _, st := range h.a.history.polls {
				if st.revealed > 0 && st.revealed < 1 {
					return true
				}
			}
			return false
		}},
		{"message_delete", wdk.AnimationMessageDelete, func(h *columnHarness) {
			p := h.a.history
			before, last := len(p.messages), p.messages[len(p.messages)-1]
			if err := h.a.store.(model.MessageDeleter).DeleteMessages(t.Context(), h.a.selected, []model.MessageID{last.Key.MessageID}, true); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "the message to go", h.frame, func() bool { return len(p.messages) < before })
		}, func(h *columnHarness) bool { return len(h.a.history.leavings) > 0 }},
	} {
		for _, off := range []bool{false, true} {
			h := newColumnHarness(t, image.Pt(1000, 700))
			chat := int64(mockstore.LandmarkChat)
			if c.name == "section" {
				chat = mockstore.DemoForum
			}
			h.a.open(chatPick{ID: chat})
			h.animated = true
			if off {
				h.disabled = c.kind
			} else {
				h.disabled = ^c.kind
			}
			h.frames(20)
			c.start(h)
			h.frames(3)
			if moving := c.moving(h); moving == off {
				t.Errorf("%s, off %t: it moves: %t", c.name, off, moving)
			}
			h.frames(240)
			if c.moving(h) {
				t.Errorf("%s, off %t: it has no end", c.name, off)
			}
		}
	}
}

// A page that slides away takes no clicks, and nothing of its frame is kept
// once it is gone.
func TestPageOnItsWayOutTakesNoClicks(t *testing.T) {
	var s pageSlide
	var router input.Router
	var ops op.Ops
	now := time.Unix(1000, 0)
	clicks := 0
	var tag int
	thread := new(commentsView)
	path := pagePath{chat: 1, thread: thread}
	frame := func() {
		ops.Reset()
		now = now.Add(16 * time.Millisecond)
		gtx := layout.Context{Ops: &ops, Source: router.Source(), Now: now, Constraints: layout.Exact(image.Pt(400, 300)), Values: map[string]any{}}
		s.layout(gtx, func(gtx layout.Context) pagePath {
			for {
				if _, ok := gtx.Event(pointer.Filter{Target: &tag, Kinds: pointer.Press}); !ok {
					break
				}
				clicks++
			}
			if path.thread != nil {
				area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
				event.Op(gtx.Ops, &tag)
				area.Pop()
			}
			return path
		})
		router.Frame(&ops)
	}
	press := func() {
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(390, 150)})
		frame()
		router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: f32.Pt(390, 150)})
		frame()
	}
	frame()
	press()
	if clicks != 1 {
		t.Fatalf("%d clicks on the page open", clicks)
	}
	path.thread = nil
	frame()
	if !s.moving || s.still < 0 {
		t.Fatal("the page closed does not slide away")
	}
	press()
	if clicks != 1 {
		t.Fatal("the page on its way out took a click")
	}
	for range 40 {
		frame()
	}
	if s.moving || s.still >= 0 {
		t.Fatal("the page that left is kept")
	}
}

// A badge comes and goes over a few frames, a count rolls to the next, and
// what was out of sight is there at once.
func TestRowBadges(t *testing.T) {
	var b rowBadges
	var number uint64
	now := time.Unix(1000, 0)
	draw := func(unread int, disabled wdk.AnimationKind) (taken int) {
		number++
		now = now.Add(16 * time.Millisecond)
		gtx := layout.Context{Ops: new(op.Ops), Now: now, Constraints: layout.Constraints{Max: image.Pt(300, 40)}, Values: map[string]any{}}
		gtx.Metric.PxPerDp, gtx.Metric.PxPerSp = 1, 1
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, appColors{}.scheme(false)))
		wdk.SetDisabledAnimations(gtx, disabled)
		gtx.Values[frameNumberKey] = &number
		sc := scheme(gtx)
		taken, _ = b.layout(gtx, image.Pt(300, 0), rowMarks{unread: unread, background: sc.Primary.Color, foreground: sc.Primary.OnColor})
		return taken
	}
	draw(0, 0)
	if taken := draw(3, 0); taken == 0 || !b.unread.moving || b.unread.shown >= 1 {
		t.Fatalf("a badge that comes takes %d, and moves: %t", taken, b.unread.moving)
	}
	for range 20 {
		draw(3, 0)
	}
	if b.unread.moving || b.unread.shown != 1 {
		t.Fatal("the badge does not come to rest")
	}
	draw(4, 0)
	if b.count.was != "3" || !b.count.grows {
		t.Fatalf("the count does not roll: %+v", b.count)
	}
	if taken := draw(0, 0); taken != 0 || !b.unread.moving {
		t.Fatalf("a badge on its way out takes %d", taken)
	}
	for range 20 {
		draw(0, 0)
	}
	number += 5
	if draw(7, 0); b.unread.moving {
		t.Fatal("a badge that comes to the screen with its row moves")
	}
	if draw(0, wdk.AnimationCounter); b.unread.moving || b.unread.shown != 0 {
		t.Fatal("it moves with the setting off")
	}
}
