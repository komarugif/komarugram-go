// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// plainMessages are a group's: somebody who writes every minute for half an
// hour, others between them, the account's own, and replies.
func plainMessages() []model.Message {
	var msgs []model.Message
	now := time.Date(2026, 9, 18, 12, 0, 0, 0, time.UTC)
	add := func(after time.Duration, sender int64, m model.Message) {
		now = now.Add(after)
		m.Key = model.MessageKey{ChatID: 1, MessageID: model.MessageID(len(msgs) + 1)}
		m.Date, m.ContentRevision = now, 1
		if sender == 0 {
			m.Outgoing = true
		} else {
			m.SenderID, m.SenderName = sender, fmt.Sprintf("Member %d", sender)
		}
		if m.Text == "" {
			m.Text = strings.Repeat(fmt.Sprintf("Message %d. ", len(msgs)+1), 1+len(msgs)%7*4)
		}
		msgs = append(msgs, m)
	}
	for range 4 {
		add(time.Minute, 7, model.Message{})
		add(30*time.Second, 7, model.Message{})
		add(3*time.Minute, 7, model.Message{})
		add(time.Minute, 0, model.Message{})
		add(time.Minute, 0, model.Message{})
		add(time.Minute, 8, model.Message{ReplyToMessageID: 2})
		add(10*time.Second, 8, model.Message{})
		add(10*time.Second, 8, model.Message{EditedAt: now})
		for range 30 {
			add(time.Minute, 9, model.Message{})
		}
	}
	return msgs
}

// A group of plain messages ends by their minutes, and at a reply; the
// account's own, in bubbles, join as they always did.
func TestPlainJoins(t *testing.T) {
	msgs := plainMessages()
	joins, _ := plainJoins(msgs, false, 0)
	starts := func(i int) bool { return joins[i]&joinAbove == 0 }
	want := map[int]bool{0: true, 1: false, 2: true, 3: true, 4: false, 5: true, 6: true, 7: false, 8: true, 9: false, 12: false, 13: true, 17: false, 18: true}
	for i, start := range want {
		if starts(i) != start {
			t.Errorf("message %d starts a group: %v, want %v", i+1, starts(i), start)
		}
	}
	for i := 1; i < len(joins); i++ {
		if (joins[i]&joinAbove != 0) != (joins[i-1]&joinBelow != 0) {
			t.Errorf("messages %d and %d disagree on joining", i, i+1)
		}
	}
	// In a thread what replies to its root tells no reply.
	if joins, _ := plainJoins(msgs, false, 2); joins[6]&joinAbove == 0 {
		t.Error("a reply to the root of the thread ended its group")
	}
	// Loaded from any message on, the joins past the unsure ones are those of
	// the whole history.
	for from := range msgs {
		part, unsure := plainJoins(msgs[from:], false, 0)
		for i := unsure; i < len(part); i++ {
			if part[i] != joins[from+i] {
				t.Fatalf("loaded from message %d, %d unsure: message %d joins %b, of the whole %b", from+1, unsure, from+i+1, part[i], joins[from+i])
			}
		}
		if unsure > 31 {
			t.Fatalf("loaded from message %d, %d are unsure", from+1, unsure)
		}
	}
}

// plainStore keeps in memory what a cache would of a history: where it was
// left and how high its rows are.
type plainStore struct {
	benchmarkHistory
	view    *model.Viewport
	layouts map[model.RenderEnvironment]map[model.MessageID]model.MessageLayout
}

func (s *plainStore) Viewport(int64) (model.Viewport, bool) {
	if s.view == nil {
		return model.Viewport{}, false
	}
	return *s.view, true
}

func (s *plainStore) SaveView(v model.Viewport, ls []model.MessageLayout) {
	s.view = &v
	for _, l := range ls {
		if s.layouts == nil {
			s.layouts = map[model.RenderEnvironment]map[model.MessageID]model.MessageLayout{}
		}
		if s.layouts[l.Environment] == nil {
			s.layouts[l.Environment] = map[model.MessageID]model.MessageLayout{}
		}
		s.layouts[l.Environment][l.Key.MessageID] = l
	}
}

func (s *plainStore) Layouts(_ int64, env model.RenderEnvironment) []model.MessageLayout {
	var out []model.MessageLayout
	for _, l := range s.layouts[env] {
		out = append(out, l)
	}
	return out
}

// plainPage is a page of store whose messages are plain or not, and frame
// draws it.
func plainPage(t *testing.T, store *plainStore) (p *chatPage, frame func(plain bool)) {
	t.Helper()
	p = newChatPage(store, func() {})
	p.canPlain = true
	p.avatar = func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, size unit.Dp) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Dp(size), gtx.Dp(size))}
	}
	ops, now := new(op.Ops), time.Unix(1800000000, 0)
	metric := unit.Metric{PxPerDp: 1, PxPerSp: 1}
	theme := testTheme(layout.Context{Ops: ops, Metric: metric, Values: map[string]any{}}, schemes.SchemeBaselineLight())
	return p, func(plain bool) {
		ops.Reset()
		now = now.Add(time.Second / 60)
		gtx := layout.Context{Ops: ops, Now: now, Constraints: layout.Exact(image.Pt(620, 700)), Metric: metric, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, theme)
		withLook(gtx, preferences.Look{BubbleRadius: 16, AvatarCorners: preferences.AvatarRound, Plain: plain})
		p.Layout(gtx, model.Chat{ID: 1, Title: "Group", Kind: model.KindGroup}, localization.For("en"), false)
	}
}

// A plain history opens where it was left, its rows as high as they were
// kept: nothing in it moves as they are laid out again.
func TestPlainHistoryOpensWhereItWasLeft(t *testing.T) {
	store := &plainStore{benchmarkHistory: benchmarkHistory{h: model.History{Revision: 1, Messages: plainMessages()}}}
	p, frame := plainPage(t, store)
	for range 5 {
		frame(true)
	}
	// Every row is laid out, on screen or off it.
	waitFrames(t, "the rows to be laid out", func() bool { frame(true); return !p.measureLeft() })
	p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = 61, 9, true
	for range 3 {
		frame(true)
	}
	// Up to the last row, which has the composer's room under it once it was
	// drawn.
	last := len(store.h.Messages) - 1
	left, total := p.list.Position, p.heights.Prefix(last)
	p.Close()
	if kept := len(store.layouts[p.env]); kept != len(store.h.Messages) {
		t.Fatalf("%d heights kept of %d", kept, len(store.h.Messages))
	}

	p, frame = plainPage(t, store)
	defer p.Close()
	for i := range 30 {
		frame(true)
		if at := p.list.Position; at.First != left.First || at.Offset != left.Offset {
			t.Fatalf("frame %d: the history is at row %d, %d px, left at %d, %d px", i, at.First, at.Offset, left.First, left.Offset)
		}
		if h := p.heights.Prefix(last); h != total {
			t.Fatalf("frame %d: the history is %d px high, it was %d", i, h, total)
		}
	}
	if len(p.dirty) != 0 {
		t.Fatalf("%d rows came out of another height than kept", len(p.dirty))
	}
}

// What a history loaded in part keeps of its rows is what the whole one has:
// a group whose start is not loaded yet keeps nothing.
func TestPlainHeightsOfAPartAreOfTheWhole(t *testing.T) {
	msgs := plainMessages()
	heights := func(from int) map[model.MessageID]int {
		store := &plainStore{benchmarkHistory: benchmarkHistory{h: model.History{Revision: 1, Messages: msgs[from:], HasOlder: from > 0, LoadingOlder: from > 0}}}
		p, frame := plainPage(t, store)
		for range 5 {
			frame(true)
		}
		waitFrames(t, "the rows to be laid out", func() bool { frame(true); return !p.measureLeft() })
		p.Close()
		out := map[model.MessageID]int{}
		for id, l := range store.layouts[p.env] {
			out[id] = l.HeightPx
		}
		return out
	}
	whole := heights(0)
	for _, from := range []int{5, 9, 15, 21, 40} {
		part := heights(from)
		// Nor do the replies whose message is not loaded, one in each round.
		if len(part) < len(msgs)-from-31-4 {
			t.Errorf("loaded from message %d: %d heights kept of %d", from+1, len(part), len(msgs)-from)
		}
		for id, h := range part {
			if h != whole[id] {
				t.Errorf("loaded from message %d: message %d kept %d px high, %d in the whole history", from+1, id, h, whole[id])
			}
		}
	}
}

// Turning plain messages on and off draws the history anew, at its end, and
// saves nothing of how it was laid out before.
func TestPlainTurnedOverOpensAnew(t *testing.T) {
	store := &plainStore{benchmarkHistory: benchmarkHistory{h: model.History{Revision: 1, Messages: plainMessages()}}}
	p, frame := plainPage(t, store)
	defer p.Close()
	for _, plain := range []bool{false, true, false} {
		// As the store does before a page is drawn the other way.
		store.view, store.layouts = nil, nil
		for range 5 {
			frame(plain)
		}
		if p.plain != plain || !p.restored || p.list.Position.BeforeEnd {
			t.Fatalf("plain %v: drawn plain %v, restored %v, at its end %v", plain, p.plain, p.restored, !p.list.Position.BeforeEnd)
		}
		p.save(true)
		if len(store.layouts) != 1 || store.layouts[p.env] == nil {
			t.Fatalf("plain %v: heights saved of %d layouts", plain, len(store.layouts))
		}
		p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = 20, 0, true
		frame(plain)
	}
}

// waitFrames draws frames by done until it is true.
func waitFrames(t *testing.T, what string, done func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !done(); {
		if time.Now().After(end) {
			t.Fatalf("waited for %s", what)
		}
	}
}

// Turned over in the settings, plain messages reach the chat open in the
// window and the store: the places chats were left at go, and the chat is at
// its end.
func TestPlainChosenInSettings(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	a := h.a
	a.open(chatPick{ID: 3})
	h.frames(20)
	p := a.history
	p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = 40, 0, true
	h.frames(3)
	p.save(true)
	if v, ok := p.source.Viewport(3); !ok || v.AtEnd {
		t.Fatalf("the chat was left at %+v, %v", v, ok)
	}
	chats := a.settings.chats
	for _, plain := range []bool{true, false} {
		look := chats.look()
		look.Plain = plain
		chats.setLook(look)
		h.frames(5)
		if p.plain != plain || len(p.messages) == 0 || p.list.Position.BeforeEnd {
			t.Fatalf("plain %v: drawn plain %v, %d messages, at the end %v", plain, p.plain, len(p.messages), !p.list.Position.BeforeEnd)
		}
		if v, ok := p.source.Viewport(3); ok && !v.AtEnd {
			t.Fatalf("plain %v: the chat is still left at %+v", plain, v)
		}
		p.list.Position.First, p.list.Position.Offset, p.list.Position.BeforeEnd = 40, 0, true
		h.frames(3)
		p.save(true)
	}
}
