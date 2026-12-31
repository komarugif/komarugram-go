// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

type testMigration struct {
	model.ChannelManager
	model.GroupMigration
	migrations, reads int
	failRead          bool
	sent              []model.ChannelEdit
}

func (s *testMigration) MigrateGroup(ctx context.Context, id int64) (int64, error) {
	s.migrations++
	return s.GroupMigration.MigrateGroup(ctx, id)
}

func (s *testMigration) ChannelManage(ctx context.Context, id int64) (model.ChannelManage, error) {
	if id == mockstore.DemoUpgradedGroup {
		s.reads++
		if s.failRead && s.reads == 1 {
			return model.ChannelManage{}, errors.New("offline")
		}
	}
	snapshot, err := s.ChannelManager.ChannelManage(ctx, id)
	if s.failRead && id == mockstore.DemoUpgradedGroup {
		snapshot.Restrictions.Flags |= model.RestrictRoundVideos
	}
	return snapshot, err
}

func (s *testMigration) SaveChannel(ctx context.Context, id int64, k model.ChannelEdit, b model.ChannelManage) error {
	if id != mockstore.DemoUpgradedGroup || b.Kind != model.Supergroup || s.reads == 0 {
		return errors.New("stale peer")
	}
	s.sent = append(s.sent, k)
	if k == model.ChannelHistory && len(s.sent) == 2 {
		return errors.New("offline")
	}
	return s.ChannelManager.SaveChannel(ctx, id, k, b)
}

func TestBasicGroupConfirmation(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageSupergroup(mockstore.DemoBasicGroup)
	s := &testMigration{ChannelManager: m.store, GroupMigration: m.store.(model.GroupMigration)}
	m.store = s
	l := h.a.catalog()
	if m.original.Kind != model.BasicGroup || m.top().rows["recent"] != nil || m.top().rows["look"] != nil {
		t.Fatal("wrong home")
	}
	d := h.a.history.composer.draft(m.id)
	fillField(&d.editor, "Unsent")
	d.reply = &model.Message{Key: model.MessageKey{ChatID: m.id, MessageID: 9}}
	m.title.editor.SetText("Workshop")
	h.frames(2)
	h.tap(m.text(l, "historyRow"))
	h.tap(m.text(l, "historyVisible"))
	h.tap(l.T("page.save"))
	if m.draft.HiddenHistory || m.question.Shown() || s.migrations != 0 {
		t.Fatal("premature conversion")
	}
	m.save()
	waitFor(t, "irreversible change", h.frame, m.question.Entered)
	if m.prompt != l.T("manage.basic") {
		t.Fatal(m.prompt)
	}
	h.escape()
	waitFor(t, "refused", h.frame, func() bool { return !m.question.Shown() })
	if s.migrations != 0 || len(s.sent) != 0 || m.id != mockstore.DemoBasicGroup || !m.dirty() || d.editor.Text() != "Unsent" || d.reply == nil {
		t.Fatal("refusal changed group or draft")
	}
	m.save()
	waitFor(t, "confirm again", h.frame, m.question.Entered)
	h.tap(m.text(l, "convert"))
	waitFor(t, "failed history write", h.frame, func() bool {
		return !m.busy() && m.original.Title == "Workshop" && h.a.history.chat == mockstore.DemoUpgradedGroup
	})
	if m.id != mockstore.DemoUpgradedGroup || m.info.chat.ID != m.id || h.a.selected != m.id || !m.original.HiddenHistory || m.draft.HiddenHistory || !m.dirty() || s.reads == 0 || s.migrations != 1 {
		t.Fatal(m.id, m.info.chat.ID, h.a.selected, s.sent)
	}
	next := h.a.history.composer.draft(m.id)
	if next.editor.Text() != "Unsent" || next.reply != nil {
		t.Fatal("composer did not follow migration")
	}
	m.save()
	waitFor(t, "resume new group", h.frame, func() bool { return m.info.manage == nil })
	if s.migrations != 1 || !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelTitle, model.ChannelHistory, model.ChannelHistory}) {
		t.Fatal(s.migrations, s.sent)
	}
}

func TestBasicGroupPermissions(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageSupergroup(mockstore.DemoBasicGroup)
	l := h.a.catalog()
	m.title.editor.SetText("Unsaved")
	h.frames(2)
	e := m.permissions()
	e.value.Flags |= model.RestrictPhotos
	e.apply()
	waitFor(t, "ordinary permissions", h.frame, func() bool { return len(m.stack) == 1 })
	if m.id != mockstore.DemoBasicGroup || m.original.Restrictions.Flags&model.RestrictPhotos == 0 {
		t.Fatal("unexpected conversion")
	}
	s := &testMigration{ChannelManager: m.store, GroupMigration: m.store.(model.GroupMigration), failRead: true}
	m.store = s
	e = m.permissions()
	e.slow.SetValue(30)
	e.boost.want = 2
	h.frames(2)
	if m.question.Shown() || e.rows["exceptions"] != nil {
		t.Fatal("unexpected basic controls")
	}
	e.apply()
	waitFor(t, "confirm slow mode", h.frame, m.question.Entered)
	h.tap(m.text(l, "convert"))
	waitFor(t, "failed fresh read", h.frame, func() bool { return e.problem != nil })
	if s.migrations != 1 || len(s.sent) != 0 {
		t.Fatal(s.migrations, s.sent)
	}
	h.tap(l.T("manage.retry"))
	waitFor(t, "supergroup restrictions", h.frame, func() bool { return len(m.stack) == 1 })
	if m.draft.Title != "Unsaved" || m.original.Title == "Unsaved" || m.original.Restrictions.Flags&model.RestrictRoundVideos == 0 || m.original.BoostsToLift != 2 || m.original.SlowMode != 30 || s.migrations != 1 || !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelSlowMode, model.ChannelBoosts}) {
		t.Fatal(m.draft.Title, s.migrations, s.sent)
	}
}

func TestBasicGroupPublic(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageSupergroup(mockstore.DemoBasicGroup)
	e := m.openType(nil)
	waitFor(t, "probe", h.frame, func() bool { return e.job == nil })
	e.choice.SetValue(true)
	e.field.editor.SetText("workshop_team")
	waitFor(t, "available name", h.frame, func() bool { return e.canSave() })
	e.apply()
	if m.question.Shown() || m.draft.Username != "workshop_team" || m.id != mockstore.DemoBasicGroup {
		t.Fatal("unexpected conversion")
	}
	m.save()
	waitFor(t, "confirm public group", h.frame, m.question.Entered)
	h.tap(m.text(h.a.catalog(), "convert"))
	waitFor(t, "saved new group", h.frame, func() bool { return m.info.manage == nil })
	if b, err := m.store.ChannelManage(t.Context(), mockstore.DemoUpgradedGroup); err != nil || b.PublicName() != "workshop_team" {
		t.Fatal(b, err)
	}
}

func TestBasicGroupAnotherDevice(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageSupergroup(mockstore.DemoBasicGroup)
	m.title.editor.SetText("Still editing")
	h.frames(2)
	to, err := m.store.(model.GroupMigration).MigrateGroup(t.Context(), m.id)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "external migration", h.frame, func() bool { return m.original.Kind == model.Supergroup && h.a.history.chat == to })
	if m.id != to || m.info.chat.ID != to || m.draft.Title != "Still editing" || m.original.Title == m.draft.Title || m.question.Shown() {
		t.Fatal(m.id, m.draft.Title)
	}
}

func TestBasicGroupPeople(t *testing.T) {
	for _, kind := range []string{"full", "partial", "restriction"} {
		t.Run(kind, func(t *testing.T) {
			h := newColumnHarness(t, phoneSize)
			m := h.manageSupergroup(mockstore.DemoBasicGroup)
			l := h.a.catalog()
			p := m.people(model.Subscribers)
			waitFor(t, "basic roster", h.frame, func() bool { return p.job == nil && len(p.people) > 2 })
			a := p.people[2]
			if kind == "restriction" {
				h.tap(a.Chat.Title)
				h.tap("Отправка сообщений")
			} else {
				p.rights(a)
				h.frames(3)
				if kind == "partial" {
					h.tap(m.text(l, "right4"))
				}
			}
			if m.question.Shown() {
				t.Fatal("asked before save")
			}
			m.top().apply()
			if kind != "full" {
				waitFor(t, "confirm migration", h.frame, m.question.Entered)
				h.tap(m.text(l, "convert"))
			}
			waitFor(t, "reloaded list", h.frame, func() bool { return m.top() == p.manageSection && p.job == nil && len(p.people) > 2 })
			got := p.people[2]
			if (kind == "full") != (m.id == mockstore.DemoBasicGroup) || got.Chat.ID != a.Chat.ID || (kind == "restriction") != got.Restricted || (kind != "restriction") != got.Admin || kind == "partial" && got.Rights&model.AdminDeletePosts != 0 {
				t.Fatal(m.id, got)
			}
		})
	}
}

func TestBasicGroupHistory(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	old := mockstore.DemoBasicGroup
	h.a.open(chatPick{ID: old})
	p := h.a.history
	waitFor(t, "old history", h.frame, func() bool { return p.chat == old && len(p.messages) > 0 })
	first, n := p.messages[0], len(p.messages)
	s := h.a.store.(*mockstore.Store)
	if _, err := s.ChannelManage(t.Context(), old); err != nil {
		t.Fatal(err)
	}
	to, err := s.MigrateGroup(t.Context(), old)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "previous messages in the empty supergroup", h.frame, func() bool { return p.chat == to && len(p.messages) == n })
	if before := p.messages[0]; before.MigratedID != 1 || before.Text != first.Text || p.newest != 0 || p.bottomMessage() != 0 || p.canReact(before) || p.canReply(before) || !slices.Equal(p.menuActions(before), []menuAction{actionCopyText}) {
		t.Fatal("the old history must be read-only", before.Key, before.MigratedID, p.newest, p.bottomMessage())
	}
	if err := s.Send(t.Context(), to, model.OutgoingMessage{RandomID: 1234, Text: "after"}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "new message after the old history", h.frame, func() bool { return len(p.messages) == n+1 })
	waitFor(t, "delivery in the new chat", h.frame, func() bool {
		m, ok := p.messageByID(1)
		return ok && !m.Sending
	})
	if now, ok := p.messageByID(1); !ok || now.Text != "after" || now.Key.ChatID != to || p.newest != 1 || p.bottomMessage() != 1 {
		t.Fatal("supergroup message 1", now.Key, p.newest, p.bottomMessage())
	}
	p.save(true)
	if v, ok := s.Viewport(to); !ok || v.AnchorMessageID != 1 || !v.AtEnd {
		t.Fatal("invalid supergroup viewport", v)
	}
	if before, state, _ := p.referenced(old, 1); state != model.LookupFound || before.Key != first.Key || before.Text != first.Text {
		t.Fatal("old group message 1", before.Key, state)
	}
	if s.History(old).Messages[0].Key != first.Key || len(s.History(to).Messages) != 1 {
		t.Fatal("merged the underlying histories")
	}
}

type groupHistoryStore struct {
	benchmarkHistory
	old    benchmarkHistory
	opened int64
}

func (s *groupHistoryStore) MigratedFrom(chat int64) int64 {
	if chat == 44 {
		return 33
	}
	return 0
}

func (s *groupHistoryStore) OpenChat(chat int64) { s.opened = chat }

func (s *groupHistoryStore) HistorySince(chat int64, revision uint64) (model.History, bool) {
	if chat == 33 {
		return s.old.HistorySince(chat, revision)
	}
	return s.benchmarkHistory.HistorySince(chat, revision)
}

func TestGroupHistoryPaging(t *testing.T) {
	s := new(groupHistoryStore)
	msg := func(chat int64, id model.MessageID) model.Message {
		return model.Message{Key: model.MessageKey{ChatID: chat, MessageID: id}}
	}
	s.h = model.History{Revision: 1, HasOlder: true, Messages: []model.Message{msg(44, 2)}}
	s.old.h = model.History{Revision: 1, HasOlder: true, Messages: []model.Message{msg(33, 2)}}
	p := &chatPage{chat: 44, kind: model.KindGroup, source: s}
	read := func(n int, older, newer int64) model.History {
		t.Helper()
		h, changed := p.historySnapshot()
		if !changed || len(h.Messages) != n || p.olderChat() != older || p.newerChat() != newer {
			t.Fatal("wrong window", changed, len(h.Messages), p.olderChat(), p.newerChat())
		}
		p.revision = h.Revision
		if _, again := p.historySnapshot(); again {
			t.Fatal("unchanged histories rebuilt")
		}
		return h
	}
	read(1, 44, 44)
	if s.opened != 0 {
		t.Fatal("basic group requested too early")
	}
	s.h.HasOlder = false
	s.h.Revision++
	h := read(2, 33, 44)
	if s.opened != 33 || !h.HasOlder || h.Messages[0].MigratedID != 2 || h.Messages[1].Key != s.h.Messages[0].Key {
		t.Fatal("boundary", s.opened)
	}
	s.old.h = model.History{Revision: 2, HasNewer: true, Messages: []model.Message{msg(33, 1)}}
	if h := read(1, 33, 33); !h.HasNewer || h.Messages[0].MigratedID != 1 {
		t.Fatal("gap at the end of the basic group")
	}
	s.old.h.HasNewer = false
	s.old.h.Messages = append(s.old.h.Messages, msg(33, 2))
	s.old.h.Revision++
	read(3, 33, 44)
	s.h.HasOlder = true
	s.h.Revision++
	read(1, 44, 44)
}
