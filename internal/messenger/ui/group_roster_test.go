// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"testing"

	"gioui.org/io/key"

	"komarugram/internal/messenger/model"
)

func (h *columnHarness) memberProfile(id int64) *chatInfo {
	h.t.Helper()
	h.a.open(chatPick{ID: id})
	waitFor(h.t, "group", h.frame, func() bool { return h.a.history.chat == id })
	c, _ := h.a.selectedChat()
	p := h.a.info
	p.Open(c)
	waitFor(h.t, "member profile", h.frame, func() bool {
		return p.modal.Entered() && h.shows(h.a.catalog().T("manage_group.subscribers")) && !p.loading
	})
	if p.canManage() {
		h.t.Fatal("member has management access")
	}
	return p
}

func (h *columnHarness) showDirectory() *managePage {
	h.t.Helper()
	p := h.a.info
	h.tap(h.a.catalog().T("manage_group.subscribers"))
	waitFor(h.t, "member list", h.frame, func() bool { return p.manage != nil && p.manage.top().job == nil })
	if err := p.manage.top().problem; err != nil {
		h.t.Fatal(err)
	}
	return p.manage
}

func (h *columnHarness) writeOwnTag(m *managePage, tag string) {
	h.t.Helper()
	l := h.a.catalog()
	h.tap(m.text(l, "addMyTag"))
	waitFor(h.t, "own tag", h.frame, func() bool { return m.top().key == "addMyTag" })
	h.frames(3)
	h.router.Queue(key.EditEvent{Text: tag}, key.SelectionEvent{Start: len([]rune(tag)), End: len([]rune(tag))})
	h.frames(3)
	if !m.top().valid() {
		h.t.Fatal("tag field did not take input")
	}
}

func (h *columnHarness) saveOwnTag(m *managePage) {
	h.t.Helper()
	h.tap(h.a.catalog().T("page.save"))
	waitFor(h.t, "saved tag", h.frame, func() bool { return len(m.stack) == 1 && m.top().job == nil })
}

type hiddenDirectory struct {
	model.SharedMediaSource
	model.PresenceSource
	model.GroupDirectory
	blocked bool
}

func (d hiddenDirectory) GroupRoster(ctx context.Context, id int64) (model.GroupRoster, error) {
	r, err := d.GroupDirectory.GroupRoster(ctx, id)
	r.Group.MembersHidden = true
	if d.blocked {
		r.Group.Restrictions.Flags |= model.RestrictRank
	}
	return r, err
}

func TestGroupDirectory(t *testing.T) {
	for _, id := range []int64{7, 10} {
		h := newColumnHarness(t, phoneSize)
		p := h.memberProfile(id)
		m := h.showDirectory()
		l := h.a.catalog()
		if len(m.stack) != 1 || !h.shows("Анна Смирнова") || h.shows(m.text(l, "hideMembers")) || h.shows(m.text(l, "invite")) || h.shows(l.T("manage.menu")) {
			t.Fatal("wrong member actions")
		}
		h.tap("Анна Смирнова")
		waitFor(t, "user profile", h.frame, func() bool { return p.chat.ID == 2 })
		h.escape()
		waitFor(t, "back to list", h.frame, func() bool { return p.manage == m && h.shows("Анна Смирнова") })
		h.writeOwnTag(m, "Artist")
		h.saveOwnTag(m)
		if !h.shows(m.text(l, "editMyTag")) {
			t.Fatal("no edit action")
		}
		h.escape()
		waitFor(t, "back to group profile", h.frame, func() bool { return p.manage == nil && p.chat.ID == id })
		m = h.showDirectory()
		h.tap(m.text(l, "editMyTag"))
		h.tap(m.text(l, "clearTag"))
		h.saveOwnTag(m)
		if !h.shows(m.text(l, "addMyTag")) {
			t.Fatal("tag not cleared")
		}
	}
}

func TestGroupDirectoryHidden(t *testing.T) {
	for _, blocked := range []bool{false, true} {
		h := newColumnHarness(t, phoneSize)
		p := h.memberProfile(7)
		p.source = hiddenDirectory{p.source, p.source.(model.PresenceSource), p.groupDirectory(), blocked}
		m := h.showDirectory()
		l := h.a.catalog()
		if h.shows("Анна Смирнова") || !h.shows(m.text(l, "membersHidden")) || h.shows(m.text(l, "addMyTag")) == blocked {
			t.Fatal("wrong hidden roster", blocked)
		}
		if !blocked {
			h.writeOwnTag(m, "Writer")
			h.saveOwnTag(m)
		}
	}
}

func (h *columnHarness) renderDirectory(shot func(string), hover func(string, string)) {
	p := h.memberProfile(7)
	l := h.a.catalog()
	h.frames(20)
	shot("directory-profile")
	hover("directory", l.T("manage_group.subscribers"))
	m := h.showDirectory()
	shot("directory")
	hover("directory-tag", m.text(l, "addMyTag"))
	h.writeOwnTag(m, "Сосед")
	shot("directory-tag")
	h.saveOwnTag(m)
	shot("directory-saved")
	hover("directory-edit", m.text(l, "editMyTag"))
	m.back()
	p.source = hiddenDirectory{p.source, p.source.(model.PresenceSource), p.groupDirectory(), false}
	h.frames(4)
	h.showDirectory()
	shot("directory-hidden")
}
