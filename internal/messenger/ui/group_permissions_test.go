// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"testing"
	"time"

	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
)

type failingPermissionStore struct {
	model.ChannelManager
	sent []model.ChannelEdit
}

func (s *failingPermissionStore) SaveChannel(ctx context.Context, id int64, k model.ChannelEdit, b model.ChannelManage) error {
	s.sent = append(s.sent, k)
	if len(s.sent) == 2 {
		return errors.New("offline")
	}
	return s.ChannelManager.SaveChannel(ctx, id, k, b)
}

func TestGroupPermissionSave(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	m.title.editor.SetText("Unsaved")
	h.frames(2)
	s := &failingPermissionStore{ChannelManager: m.store}
	m.store = s
	e := m.permissions()
	h.frames(3)
	h.tap("Отправка сообщений")
	if e.value.Flags&model.RestrictLinks == 0 {
		t.Fatal("missing link dependency")
	}
	h.tap("Развернуть список медиа")
	// Observe the frame that handles the click, before a further input
	// can redraw a stale counter or switch.
	preview := semanticsOf(&h.router).control(t, semantic.Switch, "Предпросмотр ссылок")
	h.finger().tap(center(preview.Desc.Bounds))
	if !semanticsOf(&h.router).control(t, semantic.Switch, "Отправка сообщений").Desc.Selected || !h.shows("9/10") {
		t.Fatal("dependent controls waited for another input")
	}
	if e.value.Flags&model.RestrictText != 0 {
		t.Fatal("link previews require text")
	}
	h.tap("Фотографии")
	e.slow.SetValue(30)
	e.boost.want = 3
	e.boost.show()
	h.frames(2)
	if len(s.sent) != 0 {
		t.Fatal("settings saved before confirmation")
	}
	e.apply()
	waitFor(t, "slow mode failure", h.frame, func() bool { return e.job == nil })
	if !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelPermissions, model.ChannelSlowMode}) ||
		m.original.Restrictions.Flags&model.RestrictPhotos == 0 || m.original.SlowMode != 0 {
		t.Fatal(s.sent)
	}
	e.apply()
	waitFor(t, "resume permissions", h.frame, func() bool { return len(m.stack) == 1 })
	if !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelPermissions, model.ChannelSlowMode, model.ChannelSlowMode, model.ChannelBoosts}) ||
		!m.dirty() || m.original.Title == "Unsaved" || m.draft.BoostsToLift != 3 {
		t.Fatal(s.sent)
	}
	e = m.permissions()
	e.value.Flags = 0
	e.slow.SetValue(0)
	if e.draft().BoostsToLift != 0 {
		t.Fatal("exemption left without restrictions")
	}
	e.apply()
	waitFor(t, "cleared restrictions", h.frame, func() bool { return len(m.stack) == 1 })
	b, err := s.ChannelManage(t.Context(), m.id)
	if err != nil || b.SlowMode != 0 || b.BoostsToLift != 0 || b.Restrictions.Flags != 0 || b.Title == "Unsaved" {
		t.Fatal(b, err)
	}
}

func TestGroupPermissionLocksInUI(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	for _, tc := range []struct {
		public, linked bool
		key            string
	}{
		{true, false, "publicLock"}, {false, true, "linkedLock"}, {false, false, "cantEdit"},
	} {
		e := m.permissions()
		e.rules.Creator = false
		e.rules.Rights = model.AdminBlock
		e.rules.Linked = tc.linked
		if tc.public {
			e.rules.Username = "team"
		}
		h.frames(3)
		before := e.value
		h.tap("Закрепление сообщений")
		waitFor(t, "lock reason", h.frame, func() bool { return h.shows(m.text(h.a.catalog(), tc.key)) })
		if before != e.value {
			t.Fatal("locked permission changed")
		}
		m.back()
	}
}

func TestGroupMemberRestrictions(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	permissions := m.permissions()
	p := m.people(model.Exceptions)
	waitFor(t, "exceptions", h.frame, func() bool { return p.job == nil && len(p.people) == 3 })
	before := m.draft.Restricted
	pick := p.picker(model.RestrictionPicker)
	waitFor(t, "group members", h.frame, func() bool { return pick.job == nil && h.shows("Анна Смирнова") })
	h.tap("Анна Смирнова")
	if m.top().key != "memberPermissions" {
		t.Fatal(m.top().key)
	}
	h.tap("Отправка сообщений")
	h.tap("Срок ограничений")
	h.tap("На 1 неделю")
	h.tap("Сохранить")
	h.tap("Сохранить")
	waitFor(t, "added exception", h.frame, func() bool { return m.top() == p.manageSection && p.job == nil && len(p.people) == 4 })
	a := p.people[0]
	if a.Chat.ID != 2 || a.Rank != "Дизайнер" || a.Restrictions.Flags != model.RestrictText|model.RestrictLinks ||
		time.Until(time.Unix(int64(a.Restrictions.Until), 0)) < 6*24*time.Hour || m.draft.Restricted != before+1 {
		t.Fatal(a)
	}
	e := p.restrict(a)
	h.frames(2)
	h.tap("Развернуть список медиа")
	h.tap("Опросы")
	waitFor(t, "inherited restriction", h.frame, func() bool { return h.shows(m.text(h.a.catalog(), "defaultLock")) })
	if e.value != a.Restrictions {
		t.Fatal("default became personal")
	}
	e.value.Flags = 0
	e.apply()
	waitFor(t, "exception removed", h.frame, func() bool { return m.top() == p.manageSection && p.job == nil && len(p.people) == 3 })
	m.back()
	if m.top() != permissions.manageSection || m.draft.Restricted != before || m.dirty() {
		t.Fatal("wrong parent or counters")
	}
}

func TestGroupRemovedUsers(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	e := m.permissions()
	p := m.people(model.Blacklist)
	waitFor(t, "removed", h.frame, func() bool { return p.job == nil && len(p.people) > 1 })
	before := m.draft
	l := h.a.catalog()
	p.actions(p.people[1], l)
	if slices.ContainsFunc(m.menu.actions, func(a manageAction) bool { return a.text == m.text(l, "addBack") }) {
		t.Fatal("cannot invite a channel as a user")
	}
	m.menu.open = false
	p.addBack(p.people[0], l)
	waitFor(t, "restore member", h.frame, m.question.Entered)
	h.tap("Добавить в группу")
	waitFor(t, "restored", h.frame, func() bool { return p.job == nil && m.draft.Members == before.Members+1 })
	if m.top() != p.manageSection || m.draft.Kicked != before.Kicked-1 {
		t.Fatal("wrong list or counts")
	}
	p.removePerson(p.people[0], l)
	waitFor(t, "unblock", h.frame, m.question.Entered)
	h.tap(h.a.catalog().T("blocked.unblock"))
	waitFor(t, "unblocked", h.frame, func() bool { return p.job == nil && m.draft.Kicked == before.Kicked-2 })
	m.back()
	if m.top() != e.manageSection || m.draft.Members != before.Members+1 {
		t.Fatal("unblocking invited a member")
	}
}

type failingRestrictionStore struct {
	model.ChannelPeople
	dismissed, attempts int
}

func (s *failingRestrictionStore) ChangePerson(ctx context.Context, id int64, a model.ChannelPerson, k model.PersonAction, r model.AdminRights) error {
	if k == model.RemoveAdmin {
		s.dismissed++
	}
	return s.ChannelPeople.ChangePerson(ctx, id, a, k, r)
}

func (s *failingRestrictionStore) SetMemberRestrictions(ctx context.Context, id int64, a model.ChannelPerson, r model.GroupRestrictions) error {
	s.attempts++
	if s.attempts == 1 {
		return model.ErrChatInaccessible
	}
	return s.ChannelPeople.SetMemberRestrictions(ctx, id, a, r)
}

func TestGroupRestrictAdmin(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	p := m.people(model.Subscribers)
	waitFor(t, "members", h.frame, func() bool { return p.job == nil && len(p.people) > 1 })
	store := &failingRestrictionStore{ChannelPeople: p.store}
	p.store = store
	before := m.draft
	h.tap("Елена Волкова")
	h.tap("Отправка сообщений")
	h.tap("Сохранить")
	waitFor(t, "dismissal warning", h.frame, m.question.Entered)
	if store.dismissed != 0 || store.attempts != 0 {
		t.Fatal("wrote before confirmation")
	}
	h.tap("Ограничить права")
	waitFor(t, "refused restriction", h.frame, func() bool {
		return !m.busy() && m.top().key == "memberPermissions" && h.shows("Недостаточно прав")
	})
	if store.dismissed != 1 || store.attempts != 1 || m.draft.Admins != before.Admins-1 || m.draft.Restricted != before.Restricted {
		t.Fatal("lost partial success")
	}
	m.top().apply()
	waitFor(t, "retry without demotion", h.frame, func() bool { return m.top() == p.manageSection && p.job == nil })
	if store.dismissed != 1 || store.attempts != 2 || !p.people[1].Restricted || p.people[1].Admin || m.draft.Restricted != before.Restricted+1 {
		t.Fatal("repeated demotion or wrong counters")
	}
}

func TestGroupDismissalSurvivesRestrictionFailure(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	p := m.people(model.Administrators)
	waitFor(t, "admins", h.frame, func() bool { return p.job == nil && len(p.people) == 2 })
	p.store = &failingRestrictionStore{ChannelPeople: p.store}
	e := p.restrict(p.people[1])
	h.frames(2)
	h.tap("Отправка сообщений")
	e.apply()
	waitFor(t, "dismissal warning", h.frame, m.question.Entered)
	h.tap("Ограничить права")
	waitFor(t, "refused restriction", h.frame, func() bool { return !m.busy() && h.shows("Недостаточно прав") })
	h.escape()
	if m.top() != p.manageSection || m.draft.Admins != 1 || len(p.people) != 1 || !p.people[0].Owner {
		t.Fatal("dismissed admin still listed after cancel")
	}
}

func TestGroupFailedReinvite(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	m.permissions()
	p := m.people(model.Blacklist)
	waitFor(t, "removed", h.frame, func() bool { return p.job == nil && len(p.people) > 0 })
	before, target, store := m.draft, p.people[0], p.store
	p.store = banTestStore{ChannelPeople: store, change: func(ctx context.Context, a model.ChannelPerson, k model.PersonAction) error {
		if k == model.InviteSubscriber {
			return model.ErrChatInaccessible
		}
		return store.ChangePerson(ctx, m.id, a, k, 0)
	}}
	p.addBack(target, h.a.catalog())
	waitFor(t, "confirm invitation", h.frame, m.question.Entered)
	h.tap("Добавить в группу")
	waitFor(t, "refused invitation", h.frame, func() bool { return !m.busy() && h.shows("Недостаточно прав") })
	now, err := store.ChannelPerson(t.Context(), m.id, target.Chat)
	if err != nil || now.Banned || now.Member || m.draft.Members != before.Members || m.draft.Kicked != before.Kicked-1 ||
		slices.ContainsFunc(p.people, func(a model.ChannelPerson) bool { return a.Chat.ID == target.Chat.ID }) {
		t.Fatal("invitation failure rolled back the unblock or counted a new member", err)
	}
}

func TestGroupRestrictionTerm(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	m.permissions()
	p := m.people(model.Exceptions)
	waitFor(t, "exceptions", h.frame, func() bool { return p.job == nil && len(p.people) > 1 })
	a := p.people[1]
	e := p.restrict(a)
	term := e.term()
	h.frames(2)
	term.apply()
	if e.value.Until != a.Restrictions.Until {
		t.Fatal("original deadline rounded")
	}
	term = e.term()
	term.day = time.Now().AddDate(0, 0, -1)
	h.frames(2)
	term.apply()
	if m.top() != term.manageSection || e.value.Until != a.Restrictions.Until {
		t.Fatal("accepted expired restriction")
	}
	term.day = time.Now().AddDate(0, 0, 4)
	term.clock.Set(term.day)
	term.apply()
	if time.Until(time.Unix(int64(e.value.Until), 0)) < 3*24*time.Hour {
		t.Fatal("missing custom date")
	}
	e.term().choice.SetValue("forever")
	m.top().apply()
	if e.value.Until != 0 {
		t.Fatal("not forever")
	}
}

func (h *columnHarness) renderGroupPermissions(m *managePage, shot func(string), hover func(string, string), loaded func()) {
	t, l := h.t, h.a.catalog()
	e := m.permissions()
	shot("permissions")
	hover("expand-media", m.text(l, "expandMedia"))
	h.tap(m.text(l, "expandMedia"))
	shot("permissions-media")
	hover("media", m.text(l, "photos"))
	h.tap(m.text(l, "photos"))
	shot("permissions-some")
	h.tap(m.text(l, "collapseMedia"))
	e.slow.SetValue(30)
	e.boost.want = 3
	e.boost.show()
	e.scroll.list.Position.Offset = 5000
	shot("permissions-boosts")
	hover("slow", m.text(l, "slow"))
	p := m.people(model.Exceptions)
	loaded()
	shot("exceptions")
	hover("exception", p.people[0].Chat.Title)
	p.picker(model.RestrictionPicker)
	loaded()
	shot("exception-picker")
	h.tap("Елена Волкова")
	h.tap(m.text(l, "sendText"))
	m.top().apply()
	waitFor(t, "dismissal warning", h.frame, m.question.Entered)
	shot("restrict-admin")
	m.question.Hide()
	m.back()
	m.back()
	member := p.restrict(p.people[1])
	shot("exception")
	member.expanded = true
	shot("exception-media")
	member.expanded = false
	member.scroll.list.Position.Offset = 5000
	shot("exception-actions")
	term := member.term()
	shot("term-custom")
	hover("term", m.text(l, "forever"))
	term.scroll.list.Position.Offset = 5000
	shot("term-calendar")
	term.scroll.list.Position = layout.Position{}
	for _, k := range []string{"forever", "day", "week"} {
		term.choice.SetValue(k)
		shot("term-" + k)
	}
	m.back()
	m.back()
	p.clearException(p.people[0], l)
	waitFor(t, "clear exception", h.frame, m.question.Entered)
	shot("exception-clear")
	m.question.Hide()
	p.more = false
	p.people = nil
	shot("exceptions-empty")
	m.back()
	p = m.people(model.Blacklist)
	loaded()
	shot("removed")
	p.selecting.SetValues([]string{"select"})
	p.bans.toggle(p.people[0])
	p.bans.toggle(p.people[1])
	shot("removed-selection")
	p.confirmBans(l)
	waitFor(t, "confirm bulk unblocking", h.frame, m.question.Entered)
	shot("removed-confirm")
	m.question.Hide()
	p.selecting.SetValues(nil)
	m.menu.at = image.Pt(h.size.X/2, h.size.Y/3)
	p.actions(p.people[0], l)
	h.frames(12)
	shot("removed-menu")
	m.menu.open = false
	p.addBack(p.people[0], l)
	waitFor(t, "invite again", h.frame, m.question.Entered)
	shot("removed-add")
	m.question.Hide()
	p.more = false
	p.people = nil
	shot("removed-empty")
	m.back()
	m.back()
	e = m.permissions()
	e.rules.Creator = false
	e.rules.Rights = model.AdminBlock
	e.rules.Username = "team"
	shot("permissions-locked")
	hover("locked", m.text(l, "pin"))
	h.tap(m.text(l, "pin"))
	h.frames(12)
	shot("permissions-reason")
	m.info.modal.toast.Hide()
	m.back()
}
