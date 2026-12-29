// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func (h *columnHarness) manageGroup() *managePage {
	h.t.Helper()
	h.a.open(chatPick{ID: 3})
	waitFor(h.t, "group", h.frame, func() bool { return h.a.history.chat == 3 })
	title := h.a.catalog().T("manage_group.title")
	if !slices.Contains(h.a.history.chatMenuActions(), chatMenuManage) || h.a.history.chatMenuLabel(chatMenuManage, h.a.catalog()) != title {
		h.t.Fatal("no group management in menu")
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
		{true, true, true, 0, []string{"type", "reactions", "links", "requests", "recent", "delete"}},
		{false, true, false, model.AdminAdd, []string{"links", "requests", "recent"}},
		{false, true, true, model.AdminInfo, []string{"reactions", "recent"}},
		{false, false, true, 0, nil},
	} {
		m.draft.Creator, m.draft.Admin, m.draft.ChangeInfo, m.draft.Rights = role.creator, role.admin, role.info, role.rights
		clear(m.top().rows)
		h.frames(2)
		for _, key := range []string{"type", "reactions", "links", "requests", "recent", "delete", "direct", "discussion", "look"} {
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
				m.draft = m.original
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
			})
		})
	}
}
