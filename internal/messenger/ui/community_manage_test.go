// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"os"
	"path/filepath"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestCommunityCreation(t *testing.T) { communityCreation(t, func(string, *columnHarness) {}) }

func communityCreation(t *testing.T, shot func(string, *columnHarness)) {
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	s := m.store.(model.CommunityManager)
	l := h.a.catalog()
	m.top().scroll.list.Position.Offset = 5000
	h.frames(5)
	shot("group", h)
	h.tap(l.T("community.add"))
	waitFor(t, "joined communities", h.frame, func() bool { return h.shows("Фотоклуб") })
	shot("chooser", h)
	h.tap(l.T("community.create"))
	if m.top().valid() {
		t.Fatal("empty name allowed")
	}
	h.tap(l.T("community.name"))
	h.router.Queue(key.EditEvent{Text: "Go Club"})
	h.frames(4)
	if !m.top().valid() {
		t.Fatal("name required")
	}
	shot("new", h)
	h.tap(l.T("community.next"))
	h.frames(4)
	shot("visibility", h)
	h.tap(l.T("community.hidden"))
	h.tap(l.T("community.create"))
	waitFor(t, "created", h.frame, func() bool { return len(m.stack) == 1 && !m.busy() && s.LinkedCommunity(3) != 0 })
	id := s.LinkedCommunity(3)
	d := s.Community(id)
	if d.Title != "Go Club" || !d.Creator || len(d.Peers) != 1 || !d.Peers[0].Hidden {
		t.Fatal(d)
	}
	m.top().scroll.list.Position.Offset = 5000
	h.frames(6)
	h.tap("Go Club")
	waitFor(t, "open linked community", h.frame, func() bool { return h.a.selected == id && h.shows(l.T("community.manage")) })
	shot("page", h)
	h.tap(l.T("community.manage"))
	waitFor(t, "settings", h.frame, func() bool { return h.shows(l.T("community.onlyAdmins")) })
	shot("settings", h)
	h.tap(l.T("community.onlyAdmins"))
	h.tap(l.T("page.save"))
	waitFor(t, "settings saved", h.frame, func() bool { return h.a.info.manage == nil && s.Community(id).OnlyAdmins })
	h.frames(6)
	h.tap(l.T("community.addChat"))
	waitFor(t, "available chats", h.frame, func() bool { return h.shows("Material Design") })
	shot("chats", h)
	h.tap("Material Design")
	h.tap(l.T("community.addTo"))
	waitFor(t, "linked channel", h.frame, func() bool { return h.a.info.manage == nil && s.LinkedCommunity(8) == id })
	if len(s.Community(id).Peers) != 2 {
		t.Fatal(s.Community(id))
	}
}

func TestCommunityChannelRequest(t *testing.T) {
	communityChannelRequest(t, func(string, *columnHarness) {})
}

func communityChannelRequest(t *testing.T, shot func(string, *columnHarness)) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	l := h.a.catalog()
	m.top().scroll.list.Position.Offset = 5000
	h.frames(6)
	shot("channel", h)
	h.tap(l.T("community.addChannel"))
	waitFor(t, "existing communities", h.frame, func() bool { return h.shows("Фотоклуб") })
	h.tap("Фотоклуб")
	h.tap(l.T("community.addTo"))
	h.frames(5)
	if !m.question.Shown() {
		t.Fatal("no approval prompt")
	}
	shot("approval", h)
	h.tap(l.T("community.accept"))
	waitFor(t, "requested", h.frame, func() bool { return len(m.stack) == 1 && !m.busy() })
	if m.store.(model.CommunityManager).LinkedCommunity(8) != 0 {
		t.Fatal("unapproved request attached")
	}
}

func TestCommunityRequests(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	l := h.a.catalog()
	h.a.openCommunity(mockstore.DemoCommunity)
	h.frames(6)
	h.tap(l.T("community.manage"))
	h.frames(6)
	h.tap(l.T("community.requests"))
	waitFor(t, "requests", h.frame, func() bool { return h.shows(l.T("community.acceptAll")) })
	h.tap(l.T("community.acceptAll"))
	h.frames(6)
	h.tap(l.T("community.acceptAll"))
	s := h.a.store.(model.CommunityManager)
	waitFor(t, "approved", h.frame, func() bool {
		return s.Community(mockstore.DemoCommunity).Requests == 0 && h.shows(l.T("community.noRequests"))
	})
}

func TestRenderCommunityManage(t *testing.T) {
	dir := os.Getenv("COMMUNITY_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set COMMUNITY_MANAGE_PNG_DIR")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	rendering(t, func(t *testing.T) {
		win, err := headless.NewWindow(phoneSize.X, phoneSize.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
		shot := func(name string, h *columnHarness) {
			h.frames(5)
			saveInfoFrame(t, win, &h.ops, phoneSize, filepath.Join(dir, "community-"+name+".png"))
		}
		communityCreation(t, shot)
		communityChannelRequest(t, shot)
	})
}

func TestCommunityNewChatAndDelete(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	l := h.a.catalog()
	s := h.a.store.(model.CommunityManager)
	id := mockstore.DemoCommunity
	h.a.openCommunity(id)
	h.frames(5)
	h.tap(l.T("community.addChat"))
	waitFor(t, "picker", h.frame, func() bool { return h.shows(l.T("community.newGroup")) })
	h.tap(l.T("community.newGroup"))
	h.tap(l.T("manage_group.name"))
	h.router.Queue(key.EditEvent{Text: "New team"})
	h.frames(3)
	h.tap(l.T("community.createChat"))
	waitFor(t, "visibility", h.frame, func() bool { return h.shows(l.T("community.visible")) })
	h.escape()
	waitFor(t, "created separately", h.frame, func() bool { return h.shows("New team") })
	h.tap("New team")
	h.tap(l.T("community.addTo"))
	waitFor(t, "joined community", h.frame, func() bool { return h.a.info.manage == nil })
	var created int64
	for _, c := range h.a.store.Chats() {
		if c.Title == "New team" {
			if created != 0 {
				t.Fatal("duplicate group")
			}
			created = c.ID
		}
	}
	if created == 0 || s.LinkedCommunity(created) != id {
		t.Fatal("new group missing")
	}
	h.frames(5)
	h.tap(l.T("community.manage"))
	m := h.a.info.manage
	m.top().scroll.list.Position.Offset = 5000
	h.frames(6)
	h.tap(l.T("community.delete"))
	h.frames(5)
	h.tap(l.T("community.delete"))
	waitFor(t, "community deleted", h.frame, func() bool { return h.a.selected == 0 && h.a.info.manage == nil })
	if _, ok := chatByID(h.a.store.Chats(), created); !ok || s.LinkedCommunity(created) != 0 || s.LinkedCommunity(4) != 0 {
		t.Fatal("chats not detached")
	}
}

func TestCommunityAdminEditor(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	l := h.a.catalog()
	id := mockstore.DemoCommunity
	h.a.openCommunity(id)
	h.frames(5)
	h.tap(l.T("community.manage"))
	h.frames(5)
	h.tap(l.T("manage.admins"))
	waitFor(t, "admins", h.frame, func() bool { return h.shows("Мария") })
	h.tap(l.T("manage.promote"))
	waitFor(t, "promotion", h.frame, func() bool { return h.shows("Денис") })
	h.tap("Денис")
	h.tap(l.T("community.grant"))
	h.tap(l.T("page.save"))
	s := h.a.store.(model.CommunityManager)
	waitFor(t, "new admin", h.frame, func() bool { return s.Community(id).Admins == 3 && h.shows("Денис") })
	admins, err := s.CommunityPeople(t.Context(), id, model.Administrators, "", 0)
	if err != nil || len(admins.People) != 3 || admins.People[2].Rights&model.AdminGrant == 0 {
		t.Fatal(admins, err)
	}
	h.tap("Денис")
	h.tap(l.T("manage.removeAdmin"))
	h.frames(6)
	h.tap(l.T("manage.removeAdmin"))
	waitFor(t, "demoted", h.frame, func() bool { return s.Community(id).Admins == 2 && h.shows("Мария") })
}
