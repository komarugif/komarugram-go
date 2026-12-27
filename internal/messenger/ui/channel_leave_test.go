// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strings"
	"sync/atomic"
	"testing"

	"komarugram/internal/messenger/model"
)

// slowManager answers a change once it is let to, and tells whether it was
// given up on; its channel changes with rev.
type slowManager struct {
	model.ChannelManager
	model.ChannelPeople
	let       chan struct{}
	cancelled atomic.Bool
	rev       atomic.Uint64
	title     string
	about     string
	repeat    bool
	asked     atomic.Int32
}

func (s *slowManager) ManageRevision(int64) uint64 { return s.rev.Load() }

func (s *slowManager) ChannelManage(ctx context.Context, id int64) (model.ChannelManage, error) {
	c, err := s.ChannelManager.ChannelManage(ctx, id)
	if s.title != "" {
		c.Title = s.title
	}
	if s.about != "" {
		c.About = s.about
	}
	return c, err
}

func (s *slowManager) ChangePerson(ctx context.Context, _ int64, _ model.ChannelPerson, _ model.PersonAction, _ model.AdminRights) error {
	select {
	case <-ctx.Done():
		s.cancelled.Store(true)
		return ctx.Err()
	case <-s.let:
		return nil
	}
}

func (s *slowManager) People(ctx context.Context, id int64, k model.PeopleKind, q string, offset int) (model.PeoplePage, error) {
	s.asked.Add(1)
	if s.repeat {
		page, err := s.ChannelPeople.People(ctx, id, k, q, 0)
		page.People = page.People[:1]
		page.Offset, page.More = offset+1, true
		return page, err
	}
	return s.ChannelPeople.People(ctx, id, k, q, offset)
}

func (h *columnHarness) slowChannel() (*managePage, *slowManager) {
	m := h.manageChannel()
	s := &slowManager{ChannelManager: m.store, ChannelPeople: m.store.(model.ChannelPeople), let: make(chan struct{})}
	m.store = s
	return m, s
}

// A change asked for may be made though its page is left: the page waits to
// tell what became of it.
func TestManageChangeIsWaitedFor(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m, s := h.slowChannel()
	p := m.people(model.Subscribers)
	waitFor(t, "subscribers", h.frame, func() bool { return p.job == nil && len(p.people) > 3 })
	p.change(p.people[3], model.BanSubscriber, 0, nil)
	h.frames(2)
	h.escape()
	m.info.goBack()
	m.info.modal.Close()
	h.frames(2)
	if m.top() != p.manageSection || s.cancelled.Load() || m.info.modal.closing {
		t.Fatal("left a change on its way")
	}
	kicked := m.draft.Kicked
	close(s.let)
	waitFor(t, "banned", h.frame, func() bool { return m.draft.Kicked == kicked+1 })
	h.escape()
	waitFor(t, "back", h.frame, func() bool { return len(m.stack) == 1 })
}

func TestManageDraftUnderAProfile(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m := h.manageChannel()
	m.title.editor.SetText("New title")
	h.frames(2)
	p := m.people(model.Subscribers)
	waitFor(t, "subscribers", h.frame, func() bool { return p.job == nil && len(p.people) > 2 })
	m.profile(p.people[2].Chat)
	h.frames(3)
	m.info.modal.Close()
	h.frames(3)
	if m.info.manage != m || !m.question.Shown() || m.info.modal.closing {
		t.Fatal("closed over unsaved edits")
	}
	m.question.Hide()
	m.decline()
	waitFor(t, "closed", h.frame, func() bool { return !m.info.visible })
}

// The account's own row opens its profile over the channel, as itself: online,
// nobody to write to, and with the details covered that its page covers.
func TestManageOwnProfile(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	me, private := h.a.store.Me(), false
	const phone = "+7 900 000 00 00"
	h.a.info.hideWalletBalance = func() bool { return private }
	m := h.manageChannel()
	p := m.people(model.Subscribers)
	waitFor(t, "subscribers", h.frame, func() bool { return p.job == nil && h.shows(me.Name()) })
	h.tap(me.Name())
	h.frames(3)
	info := m.info
	if !info.visible || info.chat.ID != me.ID || h.a.section.kind == sectionProfile {
		t.Fatal("left the channel for the profile", info.chat)
	}
	l := h.a.catalog()
	if !h.shows(l.T("status.user_online")) || h.shows(l.T("info.open_chat")) || !h.shows(phone) || !h.shows("@"+me.Username) {
		t.Fatal("the account shown as somebody else")
	}
	private = true
	h.frames(2)
	if h.shows(phone) || h.shows("@"+me.Username) {
		t.Fatal("details in sight that the account's page covers")
	}
	info.stepBack()
	h.frames(3)
	if info.manage != m || m.top() != p.manageSection {
		t.Fatal("no way back to the list")
	}
	// Another person is still somebody to write to.
	h.tap(p.people[3].Chat.Title)
	h.frames(3)
	if !h.shows(l.T("info.open_chat")) || info.mine() != nil {
		t.Fatal("somebody else shown as the account")
	}
}

func TestManageReadAgain(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m, s := h.slowChannel()
	s.title = "Renamed elsewhere"
	field := m.title
	s.rev.Add(1)
	waitFor(t, "the new title", h.frame, func() bool {
		if m.top().job != nil && !m.top().soft {
			t.Fatal("the page went while it was read again")
		}
		return m.draft.Title == s.title
	})
	if m.title != field || field.Text() != s.title || m.dirty() {
		t.Fatal("fields", field.Text())
	}
	// What is typed meanwhile stays.
	s.title = "And again"
	m.read()
	field.editor.SetText("Mine")
	waitFor(t, "the answer", h.frame, func() bool { return m.top().job == nil })
	if m.draft.Title != "Mine" || !m.dirty() {
		t.Fatal(m.draft.Title)
	}
}

// A channel nobody edited is left without a question, whatever its texts are.
func TestManageNothingChanged(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m, s := h.slowChannel()
	s.title, s.about = "Two  spaces ", "First line\nSecond\r\n\n"+strings.Repeat("long ", 60)
	m.ready = false
	m.read()
	waitFor(t, "read", h.frame, func() bool { return m.ready && m.top().job == nil })
	h.frames(3)
	if !strings.Contains(m.about.Text(), "First line\nSecond") {
		t.Fatalf("line breaks lost: %q", m.about.Text())
	}
	if m.dirty() {
		t.Fatalf("edited by nobody: %q, %q", m.draft.Title, m.draft.About)
	}
	// Changed and changed back.
	was := m.about.Text()
	m.about.editor.SetText("Mine")
	h.frames(2)
	if !m.dirty() {
		t.Fatal("an edit is not one")
	}
	m.about.editor.SetText(was)
	h.frames(2)
	h.escape()
	waitFor(t, "left", h.frame, func() bool { return m.info.manage == nil })
	if m.question.Shown() {
		t.Fatal("asked about nothing")
	}
}

func TestManageSamePeopleAgain(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m, s := h.slowChannel()
	s.repeat = true
	p := m.people(model.Administrators)
	waitFor(t, "administrators", h.frame, func() bool { return p.job == nil && !p.more })
	n := s.asked.Load()
	h.frames(20)
	if len(p.people) != 1 || s.asked.Load() != n {
		t.Fatal(len(p.people), n, s.asked.Load())
	}
}

func TestManageSaveWithoutTitle(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m := h.manageChannel()
	m.title.editor.SetText(" ")
	h.frames(2)
	m.people(model.Subscribers)
	m.save()
	if len(m.stack) != 1 || m.saving {
		t.Fatal("the field without a title is out of sight")
	}
}
