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
		{true, true, true, 0, []string{"type", "look", "reactions", "welcome", "permissions", "links", "admins", "members", "requests", "recent", "delete"}},
		{false, true, false, model.AdminAdd, []string{"links", "admins", "members", "requests", "recent"}},
		{false, true, false, model.AdminWelcome, []string{"welcome", "admins", "members", "recent"}},
		{false, true, false, model.AdminBlock, []string{"permissions", "admins", "members", "recent"}},
		{false, true, true, model.AdminInfo, []string{"look", "reactions", "admins", "members", "recent"}},
		{false, false, true, 0, []string{"admins", "members"}},
	} {
		m.draft.Creator, m.draft.Admin, m.draft.ChangeInfo, m.draft.Rights = role.creator, role.admin, role.info, role.rights
		role.rows = append(role.rows, "discussion")
		clear(m.top().rows)
		h.frames(2)
		for _, key := range []string{"type", "look", "reactions", "welcome", "permissions", "links", "admins", "members", "requests", "recent", "delete", "direct", "discussion", "blacklist"} {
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
	t.Run("invite-link", func(t *testing.T) {
		rendering(t, func(t *testing.T) {
			h := newColumnHarness(t, phoneSize)
			m := h.manageGroup()
			p := m.people(model.Invite)
			waitFor(t, "invitees", h.frame, func() bool { return p.job == nil && h.shows("Мария") })
			p.store = &missingInviteStore{Store: m.store.(*mockstore.Store)}
			h.tap("Мария")
			waitFor(t, "send invite link", h.frame, m.question.Entered)
			win, err := headless.NewWindow(phoneSize.X, phoneSize.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
			saveInfoFrame(t, win, &h.ops, phoneSize, filepath.Join(dir, "group-invite-link.png"))
		})
	})
	t.Run("gigagroup", func(t *testing.T) {
		rendering(t, func(t *testing.T) {
			h := newColumnHarness(t, phoneSize)
			win, err := headless.NewWindow(phoneSize.X, phoneSize.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
			shot := func(name, key string) {
				t.Helper()
				h.frames(3)
				hoverLabel(t, &h.router, key)
				h.frames(12)
				saveInfoFrame(t, win, &h.ops, phoneSize, filepath.Join(dir, "group-gigagroup-"+name+".png"))
			}
			m := h.gigagroupOffer()
			l := h.a.catalog()
			shot("offer", m.text(l, "gigagroup"))
			h.tap(m.text(l, "gigagroup"))
			shot("details", m.text(l, "convert"))
			h.tap(m.text(l, "convert"))
			waitFor(t, "confirmation", h.frame, m.question.Entered)
			shot("confirm", l.T("page.cancel"))
		})
	})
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
				h.renderGroupDiscussion(m, shot, hover, loaded)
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
				h.useMemberClock()
				h.dark = mode == "dark"
				m = h.manageSupergroup(mockstore.DemoForum)
				h.renderGroupPermissions(m, shot, hover, loaded)
				members := m.people(model.Subscribers)
				loaded()
				shot("members")
				original := members.people[1]
				members.people[1].Chat.Title = "Елена Волкова · Команда разработки"
				members.people[1].Rank = "Главный редактор"
				shot("members-long")
				members.people[1] = original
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
				field := members.editTag(members.people[2])
				shot("tag-edit")
				hover("tag-clear", m.text(l, "clearTag"))
				fillField(&field.editor, "Арт-директор")
				shot("tag-preview")
				h.tap(m.text(l, "clearTag"))
				shot("tag-cleared")
				m.back()
				members.editTag(members.people[0])
				shot("tag-self")
				m.back()
				members.editTag(members.people[5])
				shot("tag-add")
				m.back()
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
				h = newColumnHarnessLanguage(t, size, lang)
				h.useMemberClock()
				h.dark = mode == "dark"
				m = h.manageSupergroup(mockstore.DemoBasicGroup)
				shot("basic-home")
				people := m.people(model.Subscribers)
				loaded()
				shot("basic-members")
				people.editTag(people.people[1])
				shot("basic-tag-admin")
				m.back()
				people.rights(people.people[2])
				shot("basic-rights")
				m.back()
				m.back()
				perm := m.permissions()
				perm.scroll.list.Position.Offset = 5000
				shot("basic-permissions")
				m.back()
				m.historyVisibility()
				shot("basic-history")
				h.tap(m.text(l, "historyVisible"))
				shot("basic-visible")
				m.top().apply()
				m.save()
				waitFor(t, "migration", h.frame, m.question.Entered)
				shot("basic-confirm")
				hover("convert", m.text(l, "convert"))

				h = newColumnHarnessLanguage(t, size, lang)
				h.useMemberClock()
				h.dark = mode == "dark"
				h.renderDirectory(shot, hover)
			})
		})
	}
}

func TestGroupDiscussion(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	l := h.a.catalog()
	if !h.shows(m.text(l, "discussion")) || h.shows(m.text(l, "historyRow")) {
		t.Fatal("wrong linked settings")
	}
	h.tap(m.text(l, "forumSwitch"))
	if m.draft.Forum || m.dirty() {
		t.Fatal("enabled topics while linked")
	}
	h.tap(m.text(l, "discussion"))
	if m.top().job != nil || !h.shows("Новости Go") {
		t.Fatal("expected the linked channel, not the group picker")
	}
	h.tap(m.text(l, "unlink"))
	waitFor(t, "unlink confirmation", h.frame, m.question.Entered)
	h.escape()
	waitFor(t, "canceled unlink", h.frame, func() bool { return !m.question.Shown() })
	if m.dirty() {
		t.Fatal("cancel detached the group")
	}
	h.tap(m.text(l, "unlink"))
	waitFor(t, "unlink again", h.frame, m.question.Entered)
	h.tap(m.text(l, "unlink"))
	if m.draft.Linked || !m.original.Linked || !h.shows(m.text(l, "historyRow")) {
		t.Fatal("unlink did not expose history in the draft")
	}
	h.tap(m.text(l, "historyRow"))
	h.tap(m.text(l, "historyHidden"))
	h.tap(l.T("page.save"))
	if !m.draft.HiddenHistory || m.original.HiddenHistory || !m.dirty() {
		t.Fatal("history did not stay in the draft")
	}
	h.tap(m.text(l, "forumSwitch"))
	if m.draft.Forum || !h.shows("Для включения тем в группе должно быть хотя бы 200 участников.") {
		t.Fatal("missing forum minimum")
	}
	s := &failingPermissionStore{ChannelManager: m.store}
	m.store = s
	m.save()
	waitFor(t, "history failure", h.frame, func() bool { return !m.saving })
	if m.original.Linked || m.original.HiddenHistory || !m.dirty() {
		t.Fatal("wrong resume point", s.sent)
	}
	m.save()
	waitFor(t, "history saved", h.frame, func() bool { return m.info.manage == nil })
	if !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelLink, model.ChannelHistory, model.ChannelHistory}) {
		t.Fatal(s.sent)
	}
}

func TestGroupJoinToSend(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	l := h.a.catalog()
	e := m.openType(nil)
	waitFor(t, "linked group type", h.frame, func() bool { return e.job == nil })
	for _, public := range []bool{false, true} {
		e.choice.SetValue(public)
		h.frames(2)
		h.tap(m.text(l, "onlyMembers"))
		if e.value.JoinToSend || h.shows(m.text(l, "approve")) {
			t.Fatal("approval without membership", public)
		}
		h.tap(m.text(l, "onlyMembers"))
		if !e.value.JoinToSend || !h.shows(m.text(l, "approve")) {
			t.Fatal("missing approval", public)
		}
	}
	e.choice.SetValue(false)
	h.frames(2)
	h.tap(m.text(l, "approve"))
	h.tap(m.text(l, "onlyMembers"))
	e.commit()
	if len(m.stack) != 1 || m.draft.JoinRequest || m.draft.JoinToSend {
		t.Fatal("saved a hidden approval setting")
	}
	m.save()
	waitFor(t, "membership saved", h.frame, func() bool { return m.info.manage == nil })
	if b, err := m.store.ChannelManage(t.Context(), m.id); err != nil || b.JoinToSend || b.JoinRequest {
		t.Fatal(b, err)
	}
}

func (h *columnHarness) renderGroupDiscussion(m *managePage, shot func(string), hover func(string, string), loaded func()) {
	l := h.a.catalog()
	hover("discussion", m.text(l, "discussion"))
	m.discussion()
	shot("linked")
	hover("unlink", m.text(l, "unlink"))
	h.tap(m.text(l, "unlink"))
	waitFor(h.t, "unlink", h.frame, m.question.Entered)
	shot("unlink")
	m.question.Hide()
	m.accept()
	shot("history-home")
	hover("history", m.text(l, "historyRow"))
	m.historyVisibility()
	shot("history")
	hover("hidden", m.text(l, "historyHidden"))
	h.tap(m.text(l, "historyHidden"))
	shot("history-hidden")
	m.top().apply()
	m.draft.Members = m.draft.Limits.ForumMin
	m.original.HiddenHistory = true
	h.frames(3)
	hover("forum", m.text(l, "forumSwitch"))
	h.tap(m.text(l, "forumSwitch"))
	shot("forum-on")
	m.original.HiddenHistory = false
	m.draft = m.original
	m.openType(nil)
	loaded()
	hover("only-members", m.text(l, "onlyMembers"))
	h.tap(m.text(l, "onlyMembers"))
	shot("nonmembers")
	m.back()
}

func TestGroupForumHistory(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageSupergroup(mockstore.DemoForum)
	l := h.a.catalog()
	if h.shows(m.text(l, "historyRow")) {
		t.Fatal("forum offered to hide history")
	}
	h.tap(m.text(l, "forumSwitch"))
	h.tap(m.text(l, "historyRow"))
	h.tap(m.text(l, "historyHidden"))
	h.tap(l.T("page.save"))
	m.save()
	waitFor(t, "forum disabled", h.frame, func() bool { return m.info.manage == nil })
	p := m.info
	p.openManagement()
	waitFor(t, "reopen", h.frame, func() bool { return p.manage != nil && p.manage.ready })
	m = p.manage
	if !m.original.HiddenHistory || m.original.Forum {
		t.Fatal("failed to hide history after disabling topics")
	}
	h.tap(m.text(l, "forumSwitch"))
	if h.shows(m.text(l, "historyRow")) || !h.shows(l.T("manage.history")) {
		t.Fatal("no explanation of history change")
	}
	h.tap(m.text(l, "forumSwitch"))
	if m.dirty() || !m.draft.HiddenHistory {
		t.Fatal("toggling twice exposed history")
	}
	h.tap(m.text(l, "forumSwitch"))
	s := &failingPermissionStore{ChannelManager: m.store}
	m.store = s
	m.save()
	waitFor(t, "forum failed", h.frame, func() bool { return !m.saving })
	if m.original.HiddenHistory || m.original.Forum || !m.dirty() {
		t.Fatal("history did not stay visible after a partial save")
	}
	m.save()
	waitFor(t, "forum saved", h.frame, func() bool { return p.manage == nil })
	if !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelHistory, model.ChannelForum, model.ChannelForum}) {
		t.Fatal(s.sent)
	}
}

func TestGroupOpenLinkedChannel(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	m.draft.Creator, m.draft.Rights = false, model.AdminInfo
	waitFor(t, "admin settings", h.frame, func() bool { return !h.shows(m.text(h.a.catalog(), "type")) })
	h.tap(m.text(h.a.catalog(), "discussion"))
	if len(m.stack) != 2 || h.shows(m.text(h.a.catalog(), "unlink")) {
		t.Fatal("expected a read-only link without pin rights")
	}
	h.tap("Новости Go")
	waitFor(t, "linked channel", h.frame, func() bool { return h.a.history.chat == 4 })
}

func TestGroupMemberTag(t *testing.T) {
	for _, id := range []int64{mockstore.DemoForum, mockstore.DemoBasicGroup} {
		h := newColumnHarness(t, phoneSize)
		m := h.manageSupergroup(id)
		p := m.people(model.Subscribers)
		waitFor(t, "roster", h.frame, func() bool { return p.job == nil && len(p.people) > 2 })
		l := h.a.catalog()
		p.actions(p.people[2], l)
		h.frames(10)
		h.tap(m.text(l, "editMemberTag"))
		if m.top().key != "tagTitle" {
			t.Fatal("tag entry missing")
		}
		h.tap(m.text(l, "clearTag"))
		h.tap(l.T("page.save"))
		waitFor(t, "tag removed", h.frame, func() bool { return m.top() == p.manageSection && p.people[2].Rank == "" })
		a := p.people[2]
		f := p.editTag(a)
		fillField(&f.editor, " UI👩‍💻 team ")
		h.frames(3)
		if f.Text() != " UI team " {
			t.Fatal(f.Text())
		}
		h.tap(l.T("page.save"))
		waitFor(t, "tag added", h.frame, func() bool { return m.top() == p.manageSection && p.people[2].Rank == "UI team" })
		if m.id != id || m.dirty() {
			t.Fatal("tag changed group")
		}
		got, err := p.store.ChannelPerson(t.Context(), id, a.Chat)
		if err != nil || got.Rank != "UI team" || got.Admin != a.Admin {
			t.Fatal(got, err)
		}
		f = p.editTag(got)
		fillField(&f.editor, "Discard")
		h.frames(2)
		h.tap(l.T("page.cancel"))
		if m.top() != p.manageSection || p.people[2].Rank != "UI team" {
			t.Fatal("cancel changed tag")
		}
	}
}
