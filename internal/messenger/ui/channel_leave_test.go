// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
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
	repeat    bool
	asked     atomic.Int32
}

func (s *slowManager) ManageRevision(int64) uint64 { return s.rev.Load() }

func (s *slowManager) ChannelManage(ctx context.Context, id int64) (model.ChannelManage, error) {
	c, err := s.ChannelManager.ChannelManage(ctx, id)
	if s.title != "" {
		c.Title = s.title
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
