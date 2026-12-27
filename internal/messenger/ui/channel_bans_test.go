// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"
	"testing/synctest"
	"time"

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
		if !end.done || end.canceled || end.succeeded != 2 || end.failed != 1 || end.firstErr != failure || end.demoted != 1 {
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

func TestManageBanSelection(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	subs := m.people(model.Subscribers)
	waitFor(t, "subscribers", h.frame, func() bool { return subs.job == nil })
	h.tap("Удалить подписчиков")
	waitFor(t, "picker", h.frame, func() bool { return m.top().job == nil })
	h.tap("Анна Смирнова")
	h.tap("Дарья Петрова")
	h.tap("Анна Смирнова")
	h.tap("Заблокировать")
	waitFor(t, "confirm one subscriber", h.frame, m.question.Entered)
	before := m.draft
	h.tap("Заблокировать")
	waitFor(t, "removed", h.frame, func() bool { return m.top() == subs.manageSection && subs.job == nil })
	if m.draft.Members != before.Members-1 || m.draft.Kicked != before.Kicked+1 {
		t.Fatal(m.draft)
	}
	for _, p := range subs.people {
		if p.Chat.Title == "Дарья Петрова" {
			t.Fatal("still subscribed")
		}
	}

	page := m.people(model.Ban)
	waitFor(t, "picker", h.frame, func() bool { return page.job == nil })
	if page.bans.canPick(m.draft, page.people[0]) || page.bans.canPick(model.ChannelManage{Rights: model.AdminBlock}, page.people[1]) {
		t.Fatal("selectable owner or protected administrator")
	}
	h.tap("Анна Смирнова")
	page.search.SetText("Антон")
	waitFor(t, "filtered", h.frame, func() bool { return page.query != "" && page.job == nil })
	h.tap("Антон Ким")
	if len(page.bans.picked) != 2 {
		t.Fatal(page.bans.picked)
	}
	page.store = banTestStore{ChannelPeople: page.store, change: func(context.Context, model.ChannelPerson, model.PersonAction) error {
		return tgerr.New(420, "FLOOD_WAIT_90")
	}}
	page.confirmBans(page.catalog)
	waitFor(t, "confirmation", h.frame, m.question.Entered)
	h.tap("Заблокировать")
	waitFor(t, "paused", h.frame, func() bool {
		return m.batch != nil && m.batch.modal.Entered() && !m.batch.progress.Load().until.IsZero()
	})
	h.tap("Отмена")
	waitFor(t, "back to subscribers", h.frame, func() bool { return m.batch == nil && m.top() == subs.manageSection && subs.job == nil })
	if m.draft.Members != before.Members-1 {
		t.Fatal("canceled entries counted")
	}
}
func TestManageUnblockSelection(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	p := m.people(model.Blacklist)
	waitFor(t, "blacklist", h.frame, func() bool { return p.job == nil })
	before := m.draft
	h.tap("Иван")
	h.tap("Валентин")
	h.tap("Разблокировать")
	waitFor(t, "confirm unblocking", h.frame, m.question.Entered)
	if m.draft.Kicked != before.Kicked {
		t.Fatal("unblocked before confirmation")
	}
	h.tap("Разблокировать")
	waitFor(t, "unblocked", h.frame, func() bool { return m.batch == nil && m.draft.Kicked == before.Kicked-2 })
	if m.top() != p.manageSection || m.draft.Members != before.Members || len(p.bans.picked) != 0 || p.people[0].Chat.Title != "Настя Иванова" {
		t.Fatal(m.draft, p.bans.picked)
	}
	p.scroll.list.Position.First = 5
	p.scroll.list.Position.Offset = 7
	anchored := p.people[5]
	p.bans.toggle(p.people[0])
	p.bans.toggle(p.people[1])
	p.removeUnblocked([]int64{p.people[0].Chat.ID})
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
	h.tap("Разблокировать")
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
