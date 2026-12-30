// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func (h *columnHarness) manageGroup() *managePage {
	h.t.Helper()
	return h.manageSupergroup(3)
}

func (h *columnHarness) manageSupergroup(id int64) *managePage {
	h.t.Helper()
	h.a.open(chatPick{ID: id})
	title := h.a.catalog().T("manage_group.title")
	if id == mockstore.DemoForum {
		// A forum opens its topic list with a profile header.
		waitFor(h.t, "forum", h.frame, func() bool { return h.a.forum.chat == id })
	} else {
		waitFor(h.t, "group", h.frame, func() bool { return h.a.history.chat == id })
		if !slices.Contains(h.a.history.chatMenuActions(), chatMenuManage) || h.a.history.chatMenuLabel(chatMenuManage, h.a.catalog()) != title {
			h.t.Fatal("no group management in menu")
		}
	}
	c, _ := h.a.selectedChat()
	p := h.a.info
	p.Open(c)
	waitFor(h.t, "group pencil", h.frame, func() bool { return h.shows(title) && p.modal.Entered() })
	h.tap(title)
	waitFor(h.t, "group management", h.frame, func() bool { return p.manage != nil && p.manage.ready })
	return p.manage
}

func TestGroupManageHome(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	if m.draft.Kind != model.Supergroup || canManage(m.store, 10, model.KindGroup) || !canManage(m.store, mockstore.DemoForum, model.KindGroup) {
		t.Fatal("wrong groups")
	}
	for _, role := range []struct {
		creator, admin, info bool
		rights               model.AdminRights
		rows                 []string
	}{
		{true, true, true, 0, []string{"type", "reactions", "permissions", "links", "admins", "members", "requests", "recent", "delete"}},
		{false, true, false, model.AdminAdd, []string{"links", "admins", "members", "requests", "recent"}},
		{false, true, false, model.AdminBlock, []string{"permissions", "admins", "members", "recent"}},
		{false, true, true, model.AdminInfo, []string{"reactions", "admins", "members", "recent"}},
		{false, false, true, 0, []string{"admins", "members"}},
	} {
		m.draft.Creator, m.draft.Admin, m.draft.ChangeInfo, m.draft.Rights = role.creator, role.admin, role.info, role.rights
		clear(m.top().rows)
		h.frames(2)
		for _, key := range []string{"type", "reactions", "permissions", "links", "admins", "members", "requests", "recent", "delete", "direct", "discussion", "look", "blacklist"} {
			if (m.top().rows[key] != nil) != slices.Contains(role.rows, key) {
				t.Errorf("role %+v, row %s", role, key)
			}
		}
	}
	m.title.editor.SetText("New group")
	m.about.editor.SetText("Changed by a member")
	h.frames(2)
	if !m.dirty() || !m.valid() {
		t.Fatal("member cannot edit group info")
	}
	h.escape()
	waitFor(t, "save question", h.frame, m.question.Entered)
	if !h.shows("Сохранить изменения группы?") {
		t.Fatal("wrong prompt")
	}
}

func TestGroupManageSave(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	e := m.openType(nil)
	waitFor(t, "group type", h.frame, func() bool { return e.job == nil && h.shows("Публичная группа") })
	h.tap("Публичная группа")
	e.field.editor.SetText("team_group")
	waitFor(t, "public group", h.frame, func() bool { return e.status == "available" && e.job == nil })
	h.tap("Одобрять новых участников")
	h.tap("Запретить копирование")
	e.commit()
	waitFor(t, "apply to links", h.frame, m.question.Entered)
	m.question.Hide()
	m.accept()
	if !m.draft.NoForwards || !m.draft.JoinRequest || !m.draft.ApplyToInvites {
		t.Fatal("public group lost approval")
	}
	m.title.editor.SetText("New title")
	m.about.editor.SetText("New description")
	h.frames(2)
	s := &failingManager{ChannelManager: m.store}
	m.store = s
	m.save()
	waitFor(t, "failed save", h.frame, func() bool { return !m.saving })
	if !m.dirty() || m.original.Title != "New title" || m.original.About == "New description" {
		t.Fatal("wrong resume point", s.sent)
	}
	m.save()
	waitFor(t, "saved", h.frame, func() bool { return m.info.manage == nil })
	if !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelUsername, model.ChannelTitle, model.ChannelAbout, model.ChannelAbout, model.ChannelProtect, model.ChannelJoin}) {
		t.Fatal(s.sent)
	}
}

func TestGroupManageReactions(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	for _, mode := range []string{"some", "none", "all"} {
		m.reactions()
		waitFor(t, "group reactions", h.frame, func() bool { return m.top().job == nil })
		if h.shows("Разрешить платные реакции") {
			t.Fatal("paid reactions in group")
		}
		h.tap(h.a.catalog().T("manage_group." + mode))
		if mode == "some" {
			h.tap("🔥")
		}
		m.top().apply()
		waitFor(t, "saved reactions", h.frame, func() bool { return len(m.stack) == 1 })
		a := m.draft.Reactions
		if a.Enabled != (mode != "none") || a.All != (mode == "all") || a.Has(model.Reaction{Emoji: "🔥"}) != (mode == "some") {
			t.Fatal(mode, a)
		}
	}
}

type rejectGroupOption struct{ model.ChannelPeople }

func (rejectGroupOption) SetGroupOption(context.Context, int64, model.GroupOption, bool) error {
	return model.ErrChatInaccessible
}

func TestGroupManageOptions(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageSupergroup(mockstore.DemoForum)
	m.title.editor.SetText("Draft")
	h.frames(2)
	for _, tc := range []struct {
		kind  model.PeopleKind
		title string
		on    func(model.ChannelManage) bool
	}{
		{model.Subscribers, "Скрыть участников", func(b model.ChannelManage) bool { return b.MembersHidden }},
		{model.Administrators, "Агрессивный антиспам", func(b model.ChannelManage) bool { return b.AntiSpam }},
	} {
		p := m.people(tc.kind)
		waitFor(t, "group list", h.frame, func() bool { return p.job == nil && h.shows(tc.title) })
		actual := p.store
		p.store = rejectGroupOption{actual}
		h.tap(tc.title)
		waitFor(t, "rejected change", h.frame, func() bool { return p.job == nil && h.shows("Недостаточно прав") })
		if tc.on(m.draft) || tc.on(m.original) {
			t.Fatal("failed option took effect")
		}
		p.store = actual
		h.tap(tc.title)
		waitFor(t, "saved change", h.frame, func() bool { return p.job == nil && tc.on(m.draft) })
		saved, err := m.store.ChannelManage(t.Context(), m.id)
		if err != nil || !tc.on(saved) || !tc.on(m.original) || !m.dirty() || m.draft.Title != "Draft" || saved.Title == "Draft" {
			t.Fatal("list setting changed the draft", err)
		}
		m.back()
	}
}

func TestGroupManagePeople(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	p := m.people(model.Administrators)
	waitFor(t, "admins", h.frame, func() bool { return p.job == nil && len(p.people) == 2 })
	if !h.shows("Антиспам можно включить, когда в группе будет хотя бы 100 участников.") {
		t.Fatal("missing minimum")
	}
	h.tap("Агрессивный антиспам")
	if m.draft.AntiSpam || p.job != nil {
		t.Fatal("locked switch changed")
	}
	h.tap("Добавить администратора")
	waitFor(t, "promote", h.frame, func() bool {
		return m.top().key == "promote" && m.top().job == nil && h.shows("Анна Смирнова")
	})
	h.tap("Анна Смирнова")
	waitFor(t, "rights", h.frame, func() bool { return m.top().key == "rights" && h.shows("Приглашение по ссылке") })
	shared := semanticsOf(&h.router).controls(semantic.Switch, "Изменение профиля группы")
	if len(shared) != 1 || !shared[0].Desc.Disabled || !shared[0].Desc.Selected || !h.shows("Это разрешено всем участникам группы.") {
		t.Fatal("shared permission not explained or unlocked")
	}
	h.tap("Удаление сообщений")
	h.tap("Сохранить")
	waitFor(t, "promoted", h.frame, func() bool { return m.top() == p.manageSection && p.job == nil && len(p.people) == 3 })
	a := p.people[2]
	if a.Chat.ID != 2 || a.Rank != "Дизайнер" || a.Rights&(model.AdminDeletePosts|model.AdminGrant|model.AdminAnonymous|model.AdminTopics) != 0 ||
		a.Rights&model.AdminPinPosts == 0 || m.draft.Admins != 3 || m.draft.Members != 12 {
		t.Fatal(a)
	}
	p.demote(a, p.catalog)
	waitFor(t, "confirm demotion", h.frame, m.question.Entered)
	h.tap("Снять администратора")
	waitFor(t, "dismissed", h.frame, func() bool { return p.job == nil && len(p.people) == 2 && m.draft.Admins == 2 })
	m.back()
	p = m.people(model.Subscribers)
	waitFor(t, "members", h.frame, func() bool { return p.job == nil && len(p.people) == 12 })
	if h.shows("Скрыть участников") || p.people[2].Rank != "" {
		t.Fatal("small group or dismissed rank")
	}
	h.tap("Добавить участников")
	waitFor(t, "invite", h.frame, func() bool { return m.top().key == "invite" && m.top().job == nil && h.shows("Мария") })
	h.tap("Мария")
	waitFor(t, "added", h.frame, func() bool { return m.top() == p.manageSection && p.job == nil && len(p.people) == 13 })
	if m.draft.Members != 13 {
		t.Fatal("member count after invitation")
	}
	h.pickPeople(p)
	h.tap("Анна Смирнова")
	h.tap("Удалить")
	waitFor(t, "confirm removal", h.frame, m.question.Entered)
	if !strings.Contains(m.prompt, "участников") {
		t.Fatal(m.prompt)
	}
	h.tap("Удалить")
	waitFor(t, "removed", h.frame, func() bool { return m.batch == nil && m.draft.Members == 12 && len(p.people) == 12 })
}

func TestRenderGroupManage(t *testing.T) {
	dir := os.Getenv("GROUP_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set GROUP_MANAGE_PNG_DIR")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(assetsRoot)
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"light", "dark", "phone", "english"} {
		t.Run(mode, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				size, lang := image.Pt(1000, 800), "ru"
				if mode == "phone" || mode == "english" {
					size = phoneSize
				}
				if mode == "english" {
					lang = "en"
				}
				h := newColumnHarnessLanguage(t, size, lang)
				h.dark = mode == "dark"
				win, err := headless.NewWindow(size.X, size.Y)
				if err != nil {
					t.Fatal(err)
				}
				defer win.Release()
				m := h.manageGroup()
				l := h.a.catalog()
				shot := func(name string) {
					t.Helper()
					h.frames(3)
					saveInfoFrame(t, win, &h.ops, size, filepath.Join(dir, "group-"+name+"-"+mode+".png"))
				}
				hover := func(name, label string) {
					t.Helper()
					h.frames(3)
					hoverLabel(t, &h.router, label)
					h.frames(12)
					shot("hover-" + name)
					h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(image.Pt(1, 1))})
					h.frames(12)
				}
				loaded := func() {
					t.Helper()
					waitFor(t, m.top().key, h.frame, func() bool { return m.top().job == nil })
					if err := m.top().problem; err != nil {
						t.Fatal(err)
					}
				}
				shot("home")
				hover("type", m.text(l, "type"))
				m.top().scroll.list.Position.Offset = 5000
				shot("actions")
				m.top().scroll.list.Position = layout.Position{}
				m.draft.Creator, m.draft.Rights = false, model.AdminAdd
				shot("admin")
				m.draft.Admin, m.draft.ChangeInfo, m.draft.Rights = false, true, 0
				shot("member")
				m.draft.MembersHidden = true
				shot("member-hidden")
				m.draft = m.original
				admins := m.people(model.Administrators)
				loaded()
				shot("admins-small")
				admins.rights(admins.people[1])
				shot("rights-shared")
				m.back()
				m.back()
				e := m.openType(nil)
				loaded()
				shot("private")
				hover("public", m.text(l, "publicTitle"))
				e.choice.SetValue(true)
				e.field.editor.SetText("team_group")
				e.status, e.checked = "available", "team_group"
				shot("public")
				hover("approve", m.text(l, "approve"))
				m.back()
				m.reactions()
				loaded()
				shot("reactions")
				hover("radio", l.T("manage_group.some"))
				h.tap(l.T("manage_group.some"))
				h.tap("🔥")
				shot("selected")
				hover("reaction", "🎉")
				h.tap(l.T("manage_group.none"))
				shot("none")
				m.back()
				links := m.invites(0)
				loaded()
				shot("links")
				links.form(model.ChannelInvite{})
				shot("invite")
				m.back()
				m.invites(501)
				loaded()
				shot("other-links")
				m.back()
				m.back()
				m.importers(nil, true)
				loaded()
				shot("requests")
				h.tap(l.T("manage.reject"))
				waitFor(t, "one pending request", h.frame, func() bool { return m.top().job == nil && m.draft.Requests == 1 })
				h.tap(l.T("manage.approveUser"))
				waitFor(t, "requests resolved", h.frame, func() bool { return len(m.stack) == 1 })
				m.importers(nil, true)
				loaded()
				shot("requests-empty")
				m.back()
				m.title.editor.SetText("Team")
				h.frames(2)
				h.escape()
				waitFor(t, "unsaved changes", h.frame, m.question.Entered)
				shot("unsaved")
				h.escape()
				waitFor(t, "stay", h.frame, func() bool { return !m.question.Shown() })
				m.title.editor.SetText(m.original.Title)
				m.top().scroll.list.Position.Offset = 5000
				h.frames(4)
				h.tap(m.text(l, "delete"))
				waitFor(t, "delete group", h.frame, func() bool { return h.a.removal.ready && h.a.removal.modal.Entered() })
				shot("delete")

				// The larger forum has topics and enough members for both switches.
				h = newColumnHarnessLanguage(t, size, lang)
				h.dark = mode == "dark"
				m = h.manageSupergroup(mockstore.DemoForum)
				h.renderGroupPermissions(m, shot, hover, loaded)
				members := m.people(model.Subscribers)
				loaded()
				shot("members")
				hover("hide-members", m.text(l, "hideMembers"))
				h.tap(m.text(l, "hideMembers"))
				loaded()
				shot("members-hidden")
				hover("member", "Анна Смирнова")
				hover("menu", l.T("manage.menu"))
				m.menu.at = image.Pt(size.X/2, size.Y/2)
				members.actions(members.people[2], l)
				h.frames(12)
				shot("member-menu")
				m.menu.open = false
				members.ban(members.people[2], l)
				waitFor(t, "confirm removal", h.frame, m.question.Entered)
				shot("remove")
				m.question.Hide()
				members.selecting.SetValues([]string{"select"})
				members.bans.toggle(members.people[1])
				members.bans.toggle(members.people[2])
				shot("selection")
				members.confirmBans(l)
				waitFor(t, "confirm removals", h.frame, m.question.Entered)
				shot("remove-many")
				m.question.Hide()
				members.selecting.SetValues(nil)
				m.back()
				admins = m.people(model.Administrators)
				loaded()
				shot("admins")
				hover("anti-spam", m.text(l, "antiSpam"))
				h.tap(m.text(l, "antiSpam"))
				loaded()
				shot("anti-spam")
				admins.rights(admins.people[1])
				shot("rights")
				hover("right", m.text(l, "topics"))
				m.top().scroll.list.Position.Offset = 5000
				shot("rights-more")
				admins.demote(admins.people[1], l)
				waitFor(t, "confirm demotion", h.frame, m.question.Entered)
				shot("demote")
				m.question.Hide()
				m.back()
				m.back()
				m.draft.Creator, m.draft.Rights = false, model.AdminAdd
				admins = m.people(model.Administrators)
				loaded()
				shot("admins-limited")
				admins.rights(admins.people[1])
				shot("rights-readonly")
				m.back()
				m.back()
				m.draft = m.original
				for _, kind := range []model.PeopleKind{model.Invite, model.Promote, model.Subscribers, model.Administrators} {
					list := m.people(kind)
					loaded()
					if kind == model.Invite {
						shot("invite-member")
					}
					if kind == model.Promote {
						shot(list.key)
						h.tap("Анна Смирнова")
						waitFor(t, "new administrator", h.frame, func() bool { return m.top().key == "rights" })
						shot("promote-rights")
						m.back()
					}
					list.search.SetText("No matches")
					h.frame()
					waitFor(t, "empty search", h.frame, func() bool {
						return list.query != "" && list.job == nil && len(list.people) == 0
					})
					shot(list.key + "-empty")
					m.back()
				}
			})
		})
	}
}
