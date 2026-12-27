// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

type banTestStore struct {
	model.ChannelPeople
	change func(context.Context, model.ChannelPerson, model.PersonAction) error
}

func (s banTestStore) ChangePerson(ctx context.Context, id int64, a model.ChannelPerson, k model.PersonAction, r model.AdminRights) error {
	return s.change(ctx, a, k)
}

func TestManageBanPacing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		people := []model.ChannelPerson{
			{Chat: model.Chat{ID: 1}, Admin: true, Member: true},
			{Chat: model.Chat{ID: 2}, Member: true},
			{Chat: model.Chat{ID: 3}, Member: true},
		}
		var times []time.Time
		var ids []int64
		var actions []model.PersonAction
		failure := errors.New("connection lost")
		store := banTestStore{change: func(ctx context.Context, p model.ChannelPerson, k model.PersonAction) error {
			times = append(times, time.Now())
			ids = append(ids, p.Chat.ID)
			actions = append(actions, k)
			if p.Admin && k == model.BanSubscriber {
				t.Fatal("banned an administrator")
			}
			switch len(times) {
			case 2:
				return tgerr.New(420, "FLOOD_WAIT_120")
			case 3:
				return tgerr.New(420, "FLOOD_WAIT_3")
			case 5:
				return failure
			}
			return nil
		}}
		var end banProgress
		runBans(t.Context(), store, 8, people, false, func(p banProgress) { end = p })
		if !end.done || end.canceled || end.succeeded != 2 || end.failed != 1 || end.firstErr != failure || len(end.demoted) != 1 {
			t.Fatal(end)
		}
		if !slices.Equal(ids, []int64{1, 1, 1, 1, 2, 3}) || actions[0] != model.RemoveAdmin {
			t.Fatal(ids, actions)
		}
		for i, d := range []time.Duration{200 * time.Millisecond, 120 * time.Second, 3 * time.Second, 200 * time.Millisecond, 200 * time.Millisecond} {
			if got := times[i+1].Sub(times[i]); got != d || actions[i+1] != model.BanSubscriber {
				t.Fatal(i, got, actions)
			}
		}
	})
}

func TestManageBanCancel(t *testing.T) {
	for _, flood := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			store := banTestStore{change: func(ctx context.Context, p model.ChannelPerson, k model.PersonAction) error {
				calls++
				if flood {
					return tgerr.New(420, "FLOOD_WAIT_60")
				}
				return nil
			}}
			var state banProgress
			go func() {
				defer crash.Recover("test cancel channel bans", func(e *crash.Panic) { t.Error(e) })
				runBans(ctx, store, 8, make([]model.ChannelPerson, 2), true, func(s banProgress) { state = s })
			}()
			synctest.Wait()
			if state.done || state.until.IsZero() == flood {
				t.Fatal(state)
			}
			cancel()
			synctest.Wait()
			if !state.canceled || !state.done || calls != 1 || (state.succeeded == 1) == flood {
				t.Fatal(calls, state)
			}
		})
	}
}

// pickPeople checks the selection of several.
func (h *columnHarness) pickPeople(p *peoplePage) {
	h.t.Helper()
	h.tap("Режим выборки")
	if !p.picking() {
		h.t.Fatal("selection is off")
	}
}

func TestManageBanSelection(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	p := m.people(model.Subscribers)
	waitFor(t, "subscribers", h.frame, func() bool { return p.job == nil })
	h.pickPeople(p)
	h.tap("Анна Смирнова")
	h.tap("Дарья Петрова")
	h.tap("Анна Смирнова")
	before := m.draft
	h.tap("Удалить")
	waitFor(t, "confirm one subscriber", h.frame, m.question.Entered)
	h.tap("Удалить")
	waitFor(t, "removed", h.frame, func() bool { return m.batch == nil && m.draft.Members == before.Members-1 })
	if m.top() != p.manageSection || m.draft.Kicked != before.Kicked+1 || !p.picking() {
		t.Fatal(m.draft)
	}
	for _, a := range p.people {
		if a.Chat.Title == "Дарья Петрова" {
			t.Fatal("still subscribed")
		}
	}
	if p.bans.canPick(m.draft, p.people[0]) || p.bans.canPick(model.ChannelManage{Rights: model.AdminBlock}, p.people[1]) {
		t.Fatal("selectable owner or protected administrator")
	}
	// The list took no input in the frame the dialog over it went in: it does
	// from the next, which is asked for.
	h.idle(100 * time.Millisecond)
	h.tap("Анна Смирнова")
	p.search.SetText("Антон")
	waitFor(t, "filtered", h.frame, func() bool { return p.query != "" && p.job == nil })
	h.tap("Антон Ким")
	if len(p.bans.picked) != 2 {
		t.Fatal(p.bans.picked)
	}
	p.store = banTestStore{ChannelPeople: p.store, change: func(context.Context, model.ChannelPerson, model.PersonAction) error {
		return tgerr.New(420, "FLOOD_WAIT_90")
	}}
	p.confirmBans(p.catalog)
	waitFor(t, "confirmation", h.frame, m.question.Entered)
	h.tap("Удалить")
	waitFor(t, "paused", h.frame, func() bool {
		return m.batch != nil && m.batch.modal.Entered() && !m.batch.progress.Load().until.IsZero()
	})
	h.tap("Отмена")
	waitFor(t, "stopped", h.frame, func() bool { return m.batch == nil })
	if m.draft.Members != before.Members-1 || len(p.bans.picked) != 2 {
		t.Fatal("canceled entries counted, or lost")
	}
	h.frames(2)
	h.tap("Режим выборки")
	if p.picking() || len(p.bans.picked) != 0 {
		t.Fatal("selection kept after it was turned off")
	}
}

// One is removed by the button of their row, in place.
func TestManageRemoveOne(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m := h.manageChannel()
	for _, kind := range []model.PeopleKind{model.Subscribers, model.Blacklist} {
		p := m.people(kind)
		waitFor(t, "people", h.frame, func() bool { return p.job == nil && len(p.people) > 5 })
		h.frames(2)
		if p.removable(p.people[0]) != (kind == model.Blacklist) {
			t.Fatal("the owner may be removed, or nobody of the blacklist")
		}
		before, n := m.draft, len(p.people)
		h.click("Удалить", 0)
		waitFor(t, "a question", h.frame, m.question.Entered)
		h.click("Удалить", -1)
		waitFor(t, "removed", h.frame, func() bool { return p.job == nil && len(p.people) == n-1 })
		kicked := before.Kicked + 1
		if kind == model.Blacklist {
			kicked = before.Kicked - 1
		}
		if m.draft.Kicked != kicked || m.top() != p.manageSection {
			t.Fatal(kind, m.draft.Kicked, before.Kicked)
		}
		m.back()
	}
}

// The menu of a row opens by its button, by a right click and by a finger
// held on the row.
func TestManageRowMenus(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m := h.manageChannel()
	menus := func(where string) {
		t.Helper()
		h.frames(3)
		h.click("Другие действия", 0)
		waitFor(t, where+": a menu", h.frame, func() bool { return m.menu.open })
		h.escape()
		waitFor(t, where+": closed", h.frame, func() bool { return !m.menu.open })
	}
	p := m.people(model.Administrators)
	waitFor(t, "administrators", h.frame, func() bool { return p.job == nil })
	menus("administrators")
	m.back()
	links := m.invites(0)
	waitFor(t, "links", h.frame, func() bool { return links.job == nil })
	menus("links")
	m.back()
	p = m.people(model.Subscribers)
	waitFor(t, "subscribers", h.frame, func() bool { return p.job == nil })
	h.frames(3)
	at := h.middle("Анна Смирнова", -1)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	waitFor(t, "a menu of a subscriber", h.frame, func() bool { return m.menu.open })
	h.escape()
	h.frames(10)
	h.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Touch, Position: at})
	waitFor(t, "a menu by a finger", h.frame, func() bool { return m.menu.open })
}

// middle is the middle of the first on the screen named label, for n 0, or of
// the last, for -1.
func (h *columnHarness) middle(label string, n int) f32.Point {
	h.t.Helper()
	found := semanticsOf(&h.router).labeled(label)
	if len(found) == 0 {
		h.t.Fatalf("no %q on the screen", label)
	}
	if n < 0 {
		n += len(found)
	}
	r := found[n].Desc.Bounds
	return layout.FPt(r.Min.Add(r.Max).Div(2))
}

// click clicks it with the mouse.
func (h *columnHarness) click(label string, n int) {
	h.t.Helper()
	at := h.middle(label, n)
	for _, e := range []pointer.Event{{Kind: pointer.Move}, {Kind: pointer.Press, Buttons: pointer.ButtonPrimary}, {Kind: pointer.Release}} {
		e.Source, e.Position = pointer.Mouse, at
		h.router.Queue(e)
		h.frame()
	}
}

func TestManageUnblockSelection(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	p := m.people(model.Blacklist)
	waitFor(t, "blacklist", h.frame, func() bool { return p.job == nil })
	before := m.draft
	h.pickPeople(p)
	h.tap("Иван")
	h.tap("Валентин")
	h.tap("Удалить")
	waitFor(t, "confirm unblocking", h.frame, m.question.Entered)
	if m.draft.Kicked != before.Kicked {
		t.Fatal("unblocked before confirmation")
	}
	h.tap("Удалить")
	waitFor(t, "unblocked", h.frame, func() bool { return m.batch == nil && m.draft.Kicked == before.Kicked-2 })
	if m.top() != p.manageSection || m.draft.Members != before.Members || len(p.bans.picked) != 0 || p.people[0].Chat.Title != "Настя Иванова" {
		t.Fatal(m.draft, p.bans.picked)
	}
	p.scroll.list.Position.First = 5
	p.scroll.list.Position.Offset = 7
	anchored := p.people[5]
	p.bans.toggle(p.people[0])
	p.bans.toggle(p.people[1])
	p.removePeople([]int64{p.people[0].Chat.ID})
	if p.people[p.scroll.list.Position.First].Chat.ID != anchored.Chat.ID || p.scroll.list.Position.Offset != 7 || len(p.bans.picked) != 1 {
		t.Fatal(p.scroll.list.Position, p.bans.picked)
	}
}

func TestManageUnblockCancelAfterSuccess(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	p := m.people(model.Blacklist)
	waitFor(t, "blacklist", h.frame, func() bool { return p.job == nil })
	before := m.draft.Kicked
	first, second := p.people[0], p.people[1]
	store := p.store
	p.store = banTestStore{ChannelPeople: store, change: func(ctx context.Context, a model.ChannelPerson, action model.PersonAction) error {
		if action != model.UnbanSubscriber {
			return model.ErrChatInaccessible
		}
		if a.Chat.ID == second.Chat.ID {
			return tgerr.New(420, "FLOOD_WAIT_300")
		}
		return store.ChangePerson(ctx, m.id, a, action, 0)
	}}
	p.bans.toggle(first)
	p.bans.toggle(second)
	p.confirmBans(p.catalog)
	waitFor(t, "confirm", h.frame, m.question.Entered)
	h.tap("Удалить")
	waitFor(t, "flood wait after first success", h.frame, func() bool {
		return m.batch != nil && !m.batch.progress.Load().until.IsZero()
	})
	if p.people[0].Chat.ID != first.Chat.ID || m.draft.Kicked != before {
		t.Fatal("list shifted during the queue")
	}
	h.tap("Отмена")
	waitFor(t, "cancel", h.frame, func() bool { return m.batch == nil })
	if p.people[0].Chat.ID != second.Chat.ID || !p.bans.list.selection[second.Chat.ID] || len(p.bans.picked) != 1 || m.draft.Kicked != before-1 {
		t.Fatal("wrong selection or count after cancellation")
	}
}
