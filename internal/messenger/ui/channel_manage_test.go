// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (h *columnHarness) manageChannel() *managePage {
	return h.manageNamed("Управление каналом")
}

func (h *columnHarness) manageNamed(name string) *managePage {
	h.t.Helper()
	h.a.open(chatPick{ID: 8})
	waitFor(h.t, "channel", h.frame, func() bool { return h.a.history.chat == 8 })
	if !slices.Contains(h.a.history.chatMenuActions(), chatMenuManage) {
		h.t.Fatal("no menu entry")
	}
	c, _ := h.a.selectedChat()
	p := h.a.info
	p.Open(c)
	waitFor(h.t, "channel pencil", h.frame, func() bool { return h.shows(name) && p.modal.Entered() })
	h.tap(name)
	waitFor(h.t, "channel management", h.frame, func() bool { return p.manage != nil && p.manage.ready })
	return p.manage
}

func TestManageChannel(t *testing.T) {
	for _, size := range []image.Point{image.Pt(1000, 800), phoneSize} {
		h := newColumnHarness(t, size)
		m := h.manageChannel()
		if !m.draft.Creator || canManage(m.info.source, 8, model.KindGroup) || canManage(m.info.source, 3, model.KindChannel) {
			t.Fatal("management rights")
		}
		h.escape()
		waitFor(t, "back to profile", h.frame, func() bool { return m.info.manage == nil && m.info.visible })
		h.escape()
		waitFor(t, "closed", h.frame, func() bool { return !m.info.visible })
	}
}

func TestManageRecovery(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	m.top().body = nil
	panicked := false
	func() { defer func() { panicked = recover() != nil }(); h.frame() }()
	if !panicked || !h.a.RecoverFrame() || m.info.manage != nil || !m.info.visible {
		t.Fatal("management kept after a panic")
	}
}

func TestRenderChannelManage(t *testing.T) { rendering(t, renderManagement) }
func renderManagement(t *testing.T) {
	dir := os.Getenv("CHANNEL_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set CHANNEL_MANAGE_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []string{"light", "dark", "phone", "english"} {
		size := image.Pt(1000, 800)
		lang, title := "ru", "Управление каналом"
		if mode == "english" {
			lang, title = "en", "Manage Channel"
		}
		if mode == "phone" || mode == "english" {
			size = phoneSize
		}
		h := newColumnHarnessLanguage(t, size, lang)
		h.useMemberClock()
		h.dark = mode == "dark"
		shoot := func(name string) {
			t.Helper()
			h.frame()
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, "manage-"+name+"-"+mode+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
		m := h.manageNamed(title)
		photo := &m.info.photo
		m.info.manage = nil
		h.frames(3)
		photo.menu.at = onAvatar(h, m.info).Round()
		photo.menu.show(manageAction{iconAttachPhoto, m.info.photoLabel(h.a.catalog()), nil})
		h.frames(12)
		shoot("photo-menu")
		photo.menu.open = false
		path := samplePhoto(t)
		m.info.runPhoto(func(context.Context) photoChanged { return photoOf(path) })
		waitFor(t, "photo dialog", h.frame, photo.modal.Entered)
		shoot("photo")
		photo.stop()
		m.info.manage = m
		h.frames(3)
		shoot("home")
		about := m.about.Text()
		m.about.editor.SetText("Material Design: системы, компоненты и движение.\n\n— разборы новых компонентов;\n— анимации и токены;\n— ответы на вопросы.\n\nСвязь: @material_design")
		h.frames(12)
		shoot("home-about")
		m.about.editor.SetText(about)
		h.frames(12)
		l := m.top().catalog
		hoverAt := func(name, label string, index int) {
			t.Helper()
			h.frames(2)
			h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: h.middle(label, index)})
			h.frames(12)
			shoot("hover-" + name)
			h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(image.Pt(1, 1))})
			h.frames(12)
		}
		hover := func(name, label string) { t.Helper(); hoverAt(name, label, -1) }
		hover("section", l.T("manage.type"))
		home := m.top()
		home.scroll.list.Position.Offset = 5000
		h.frames(4)
		shoot("home-actions")
		h.animated = true
		h.frames(20)
		m.draft.Requests = 0
		h.frames(4)
		shoot("requests-out")
		m.draft.Requests = m.original.Requests
		m.draft.Signatures = false
		home.scroll.list.Position = layout.Position{Offset: 320}
		h.frames(22)
		m.draft.Signatures = true
		h.frames(4)
		shoot("authors-in")
		h.animated = false
		home.scroll.list.Position = layout.Position{}
		h.frames(3)
		m.saving = true
		home.job = make(chan func(localization.Catalog))
		shoot("saving")
		m.saving = false
		home.job = nil
		h.frames(3)
		look := m.look()
		waitFor(t, "palette", h.frame, func() bool { return m.top().job == nil })
		h.frames(10)
		shoot("look")
		hover("color", l.Format("manage.color", map[string]string{"number": "2"}))
		look.scroll.list.Position.Offset = 500
		h.frames(4)
		shoot("look-profile")
		look.chooseDecoration("replyIcon", m.draft.Limits.ReplyIcon, &look.value.Reply.Pattern)
		h.frames(12)
		shoot("look-icons")
		m.back()
		m.wallpaper()
		h.frames(5)
		shoot("wallpaper-locked")
		m.draft.Level = 12
		h.frames(5)
		shoot("wallpaper")
		m.wallGallery()
		waitFor(t, "gallery", h.frame, func() bool { return m.top().job == nil })
		h.frames(20)
		shoot("gallery")
		m.back()
		m.wallThemes()
		waitFor(t, "themes", h.frame, func() bool { return m.top().job == nil })
		shoot("themes")
		m.back()
		m.back()
		look.chooseDecoration("status", m.draft.Limits.Status, &look.value.Status)
		h.frames(12)
		shoot("statuses")
		m.back()
		m.back()
		m.draft = m.original
		h.frames(3)
		m.reactions()
		waitFor(t, "reactions", h.frame, func() bool { return m.top().job == nil })
		shoot("reactions")
		reactions := m.top()
		h.tap(l.T("manage.noneReactions"))
		for _, emoji := range []string{"👍", "🔥", "🎉"} {
			h.tap(emoji)
		}
		h.frames(20)
		shoot("reactions-some")
		m.draft.Level = 0
		h.frames(3)
		reactions.scroll.list.Position.Offset = 5000
		h.frames(5)
		shoot("reactions-level")
		m.draft.Level = m.original.Level
		m.emoji(m.top().catalog, func(model.PickerItem) {})
		h.frames(20)
		shoot("emoji")
		m.back()
		m.back()
		h.frames(3)
		links := m.invites(0)
		waitFor(t, "links", h.frame, func() bool { return links.job == nil })
		shoot("invites")
		hover("link", "Material Weekly")
		links.scroll.list.Position.Offset = 500
		h.frames(5)
		shoot("invites-bottom")
		links.scroll.list.Position = layout.Position{}
		h.frames(5)
		link := links.active.Links[1]
		m.menu.at = image.Pt(size.X/2, size.Y/3)
		links.actions(link, links.catalog)
		h.frames(14)
		shoot("invite-menu")
		m.menu.open = false
		links.form(model.ChannelInvite{})
		h.frames(4)
		shoot("invite-new")
		m.back()
		links.form(link)
		h.frames(4)
		shoot("invite-edit")
		m.back()
		links.detail(link)
		h.frames(4)
		shoot("invite-detail")
		m.info.qr.address = link.URL
		m.info.OpenQR()
		h.frames(8)
		shoot("invite-qr")
		m.info.goBack()
		m.importers(&link, false)
		waitFor(t, "importers", h.frame, func() bool { return m.top().job == nil })
		shoot("invite-joined")
		m.back()
		m.back()
		m.back()
		m.importers(nil, true)
		waitFor(t, "requests", h.frame, func() bool { return m.top().job == nil })
		shoot("requests")
		m.back()
		h.frames(3)
		for _, kind := range []model.PeopleKind{model.Administrators, model.Subscribers, model.Blacklist, model.Promote, model.Invite} {
			page := m.people(kind)
			waitFor(t, "people", h.frame, func() bool { return page.job == nil })
			shoot(page.key)
			if kind == model.Subscribers || kind == model.Blacklist {
				page.selecting.SetValues([]string{"select"})
				prefix := "ban"
				items := page.people
				if kind == model.Blacklist {
					prefix = "unban"
				} else {
					items = items[2:]
				}
				for _, a := range items[:4] {
					page.bans.toggle(a)
				}
				h.frames(5)
				shoot(prefix + "-selection")
				page.confirmBans(page.catalog)
				waitFor(t, "confirm removals", h.frame, m.question.Entered)
				shoot(prefix + "-confirm")
				m.question.Hide()
				m.batch = page.newBanDialog(4, func() {})
				state := banProgress{total: 4, succeeded: 1, current: items[1].Chat.Title}
				m.batch.progress.Store(&state)
				waitFor(t, "removing", h.frame, m.batch.modal.Entered)
				shoot(prefix + "-progress")
				paused := state
				paused.until = time.Now().Add(45 * time.Second)
				m.batch.progress.Store(&paused)
				shoot(prefix + "-wait")
				m.batch = nil
				h.frames(2)
			}
			if kind == model.Subscribers {
				page.selecting.SetValues(nil)
				hover("person", "Анна Смирнова")
				hoverAt("remove-subscriber", l.T("manage.kick"), 0)
				// The account itself, as its row opens it: plain, and with
				// its details covered.
				hidden := m.info.hideWalletBalance
				for name, cover := range map[string]bool{"own-profile": false, "own-profile-private": true} {
					m.info.hideWalletBalance = func() bool { return cover }
					m.profile(page.people[0].Chat)
					h.frames(30)
					shoot(name)
					m.info.stepBack()
					h.frames(3)
				}
				m.info.hideWalletBalance = hidden
			}
			if kind == model.Blacklist {
				hover("button", l.T("manage.kick"))
			}
			if kind == model.Administrators {
				page.rights(page.people[1])
				h.frames(5)
				shoot("rights")
				m.back()
			}
			if kind == model.Subscribers {
				m.menu.at = image.Pt(size.X/2, size.Y/3)
				page.actions(page.people[2], page.catalog)
				h.frames(12)
				shoot("person-menu")
				m.menu.open = false
				page.more = false
				page.people = nil
				shoot("people-empty")
			}
			m.back()
			h.frames(2)
		}
		m.discussion()
		waitFor(t, "discussion groups", h.frame, func() bool { return m.top().job == nil })
		shoot("discussion")
		m.selectDiscussion(model.DiscussionGroup{Chat: model.Chat{ID: 3, Title: "Go Developers"}, Basic: true}, m.top().catalog)
		waitFor(t, "confirm migration", h.frame, m.question.Entered)
		shoot("discussion-question")
		m.question.Hide()
		m.accept()
		m.discussion()
		h.frames(5)
		shoot("discussion-linked")
		m.back()
		m.draft.Direct = model.ChannelMessages{Enabled: true, Price: 125}
		m.direct()
		h.frames(4)
		shoot("direct")
		m.back()
		m.draft = m.original
		h.frames(3)
		e := m.openType(nil)
		h.frames(5)
		for _, sample := range []struct{ name, status string }{{"design_news", "available"}, {"taken", "taken"}, {"abc", "invalid"}, {"fragment", "sale"}} {
			e.field.editor.SetText(sample.name)
			e.checked = sample.name
			e.status = sample.status
			h.frames(4)
			shoot("type-" + sample.status)
		}
		e.choice.SetValue(false)
		h.frames(5)
		shoot("type-private")
		m.back()
		h.frames(3)
		m.draft.Level = 0
		m.draft.Creator = false
		shoot("level")
		m.draft.CanViewMembers = false
		m.draft.Rights = model.AdminAdd
		shoot("limited")
		m.draft.Rights = model.AdminInfo
		h.frames(3)
		shoot("info-only")
		m.draft = m.original
		m.title.editor.SetText("New title")
		h.frames(2)
		h.escape()
		waitFor(t, "save question", h.frame, m.question.Entered)
		shoot("unsaved")
		h.escape()
		waitFor(t, "stay", h.frame, func() bool { return !m.question.Shown() })
		m.title.editor.SetText(m.original.Title)
		h.frames(2)
		v := m.top()
		v.problem = errors.New("offline")
		shoot("retry")
		v.problem = nil
		v.job = make(chan func(localization.Catalog))
		shoot("loading")
		v.job = nil
		h.escape()
		waitFor(t, "return to profile", h.frame, func() bool { return m.info.manage == nil && !m.info.loading })
		shoot("profile")
	}
}

type failingManager struct {
	model.ChannelManager
	sent []model.ChannelEdit
}

func (s *failingManager) SaveChannel(ctx context.Context, id int64, k model.ChannelEdit, b model.ChannelManage) error {
	s.sent = append(s.sent, k)
	if len(s.sent) == 3 {
		return errors.New("offline")
	}
	return s.ChannelManager.SaveChannel(ctx, id, k, b)
}

func TestChannelSave(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m := h.manageChannel()
	s := &failingManager{ChannelManager: m.store}
	m.store = s
	m.title.editor.SetText("New title")
	m.about.editor.SetText("New description")
	m.draft.AutoTranslation = true
	m.draft.SignatureProfiles = true
	h.frames(2)
	m.save()
	m.save()
	waitFor(t, "failed save", h.frame, func() bool { return !m.saving })
	if !m.draft.AutoTranslation || m.original.AutoTranslation || !m.dirty() || m.original.Title != "New title" {
		t.Fatal(m.original, m.draft)
	}
	m.save()
	waitFor(t, "saved", h.frame, func() bool { return m.info.manage == nil })
	if !slices.Equal(s.sent, []model.ChannelEdit{model.ChannelTitle, model.ChannelAbout, model.ChannelTranslation, model.ChannelTranslation, model.ChannelSignatures}) {
		t.Fatal(s.sent)
	}
}

func TestManageExit(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	m := h.manageChannel()
	m.title.editor.SetText("New title")
	h.frames(2)
	for i, exit := range []func(){h.escape, func() { m.info.goBack() }, func() { m.info.modal.Close() }, func() { h.finger().tap(f32.Pt(20, 300)) }} {
		exit()
		h.frames(3)
		if !m.question.Shown() || m.info.modal.closing {
			t.Fatal(i)
		}
		h.escape()
		waitFor(t, "continue editing", h.frame, func() bool { return !m.question.Shown() })
		if m.info.manage != m || !m.dirty() {
			t.Fatal(i)
		}
	}
}

func TestManageLateRead(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	returned := make(chan struct{})
	manageJob(m, func(ctx context.Context) (int, error) {
		<-ctx.Done()
		close(returned)
		return 1, nil
	}, func(int, error, localization.Catalog) { t.Fatal("applied a stale reply") })
	m.info.Close()
	<-returned
	h.frames(2)
	if m.info.manage != nil || m.top().job != nil {
		t.Fatal("job survived closing")
	}
}

func TestChannelType(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	e := m.openType(nil)
	e.field.editor.SetText("taken")
	h.frame()
	old := e.job
	if old == nil {
		t.Fatal("no check")
	}
	e.field.editor.SetText("design_news")
	h.frame()
	if e.job == old {
		t.Fatal("old request still attached")
	}
	waitFor(t, "name check", h.frame, func() bool { return e.job == nil })
	if e.status != "available" || !e.canSave() {
		t.Fatal(e.status)
	}
	e.commit()
	if m.original.Username != "" || m.draft.Username != "design_news" {
		t.Fatal("not staged")
	}
	e = m.openType(nil)
	e.choice.SetValue(false)
	h.frames(2)
	e.commit()
	if !m.question.Shown() {
		t.Fatal("missing collectible warning")
	}
	m.question.Hide()
	m.accept()
	if m.draft.PublicName() != "" || m.original.NextEdit(m.draft) != model.ChannelDeactivate {
		t.Fatal(m.draft)
	}
}

func TestChannelDiscussion(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	m.discussion()
	waitFor(t, "groups", h.frame, func() bool { return m.top().job == nil })
	m.selectDiscussion(model.DiscussionGroup{Chat: model.Chat{ID: 3, Title: "Test"}, Hidden: true}, m.top().catalog)
	waitFor(t, "approval", h.frame, m.question.Entered)
	if m.dirty() {
		t.Fatal("already linked")
	}
	m.question.Hide()
	m.accept()
	if !m.draft.Discussion.Hidden || !m.dirty() {
		t.Fatal("missing history change")
	}
	m.save()
	waitFor(t, "linked", h.frame, func() bool { return m.info.manage == nil })
	b, err := m.store.ChannelManage(t.Context(), 8)
	if err != nil || b.Discussion.Hidden || b.Discussion.Chat.ID != 3 {
		t.Fatal(b, err)
	}
}

func TestChannelDirectPrices(t *testing.T) {
	steps := channelPrices(10000, 119)
	for _, n := range []int{0, 99, 100, 119, 990, 1000, 1100, 10000} {
		if !slices.Contains(steps, n) {
			t.Fatal(n)
		}
	}
	if !slices.IsSorted(steps) || slices.Contains(steps, 101) || slices.Contains(steps, 1010) {
		t.Fatal(steps)
	}
}

func TestChannelPeopleProfile(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	p := m.people(model.Subscribers)
	waitFor(t, "first page", h.frame, func() bool { return p.job == nil })
	if len(p.people) != 16 {
		t.Fatal(len(p.people))
	}
	p.scroll.list.Position.First = 12
	waitFor(t, "next page", h.frame, func() bool { return p.job == nil && len(p.people) > 16 })
	first := p.scroll.list.Position.First
	m.profile(p.people[2].Chat)
	h.frames(3)
	if m.info.manage != nil || m.info.chat.ID != 2 {
		t.Fatal(m.info.chat.ID)
	}
	h.escape()
	waitFor(t, "back in list", h.frame, func() bool { return m.info.manage == m })
	if m.top() != p.manageSection || p.scroll.list.Position.First != first {
		t.Fatal(first, p.scroll.list.Position)
	}
}

func TestChannelInvite(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	links := m.invites(0)
	waitFor(t, "invites", h.frame, func() bool { return links.job == nil })
	old := m.original.Permanent
	links.confirm(model.RevokeInvite, links.active.Links[0], links.catalog)
	if !m.question.Shown() {
		t.Fatal("replaced without asking")
	}
	m.question.Hide()
	m.accept()
	waitFor(t, "replaced", h.frame, func() bool { return links.job == nil && m.original.Permanent != old })
	if m.dirty() {
		t.Fatal("immediate action marked dirty")
	}
	m.back()
	m.importers(nil, true)
	waitFor(t, "requests", h.frame, func() bool { return m.top().job == nil && h.shows("Добавить") })
	h.tap("Добавить")
	waitFor(t, "approved", h.frame, func() bool { return m.top().job == nil && m.draft.Requests == 1 })
	h.tap("Отклонить")
	waitFor(t, "no requests", h.frame, func() bool { return len(m.stack) == 1 && m.draft.Requests == 0 })
}

func TestManageRows(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageChannel()
	for _, test := range []struct {
		creator bool
		rights  model.AdminRights
		want    []string
	}{
		{true, 0, []string{"type", "discussion", "direct", "look", "reactions", "links", "admins", "members", "requests", "blacklist", "recent", "delete"}},
		{false, model.AdminAdd, []string{"links", "admins", "requests", "blacklist", "recent"}},
		{false, model.AdminInfo, []string{"discussion", "direct", "look", "reactions", "admins", "blacklist", "recent"}},
	} {
		m.draft.Creator, m.draft.Rights, m.draft.CanViewMembers = test.creator, test.rights, false
		clear(m.top().rows)
		h.frames(2)
		for _, k := range []string{"type", "discussion", "direct", "look", "reactions", "links", "admins", "members", "requests", "blacklist", "recent", "delete"} {
			if (m.top().rows[k] != nil) != slices.Contains(test.want, k) {
				t.Errorf("creator %v rights %v: unexpected visibility for %s", test.creator, test.rights, k)
			}
		}
	}
}
