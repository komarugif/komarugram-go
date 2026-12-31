// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"gio-mw/wdk"
	"gioui.org/gpu/headless"
	"gioui.org/layout"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// Welcome can have more settings below it than fit on a phone.
func (h *columnHarness) showWelcomeRow(m *managePage) {
	h.t.Helper()
	h.frames(3)
	rows := semanticsOf(&h.router).labeled(h.a.catalog().T("manage.welcome"))
	if len(rows) == 0 {
		h.t.Fatal("no welcome row")
	}
	pos := &m.top().scroll.list.Position
	pos.Offset = max(0, pos.Offset+rows[0].Desc.Bounds.Min.Y-h.size.Y/2)
	h.frames(3)
}

func (h *columnHarness) welcomeSection(m *managePage) *welcomeView {
	h.t.Helper()
	h.showWelcomeRow(m)
	waitFor(h.t, "welcome preview", h.frame, func() bool { return m.welcome.ready })
	h.frames(3)
	h.tap(h.a.catalog().T("manage.welcome"))
	v := &h.a.history.welcome
	waitFor(h.t, "welcome page", h.frame, func() bool { return v.open() && v.page.chat == m.id && !h.a.info.visible })
	return v
}

func (h *columnHarness) addWelcome(v *welcomeView, text string) {
	h.t.Helper()
	c := v.page.composer
	d := c.draft(v.read.chat)
	n := len(v.page.messages)
	fillField(&d.editor, text)
	c.textChanged(d)
	c.submitText()
	waitFor(h.t, "welcome sent", h.frame, func() bool {
		if d.err != nil {
			h.t.Fatal(d.err)
		}
		return !d.sending && len(v.page.messages) == n+1
	})
}

func TestWelcomeSnippet(t *testing.T) {
	if got := welcomeSnippet("Welcome👋🏽 to the team"); got != "Welcome👋🏽…" {
		t.Fatal(got)
	}
}

func TestWelcomeSection(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	p := h.a.history
	original := p.composer.draft(m.id)
	fillField(&original.editor, "ordinary draft")
	before := len(p.messages)
	v := h.welcomeSection(m)
	if v.page.composer == p.composer || v.page.composer.draft(m.id).editor.Len() != 0 {
		t.Fatal("shared draft")
	}
	for i := 0; i < v.read.list.Limit; i++ {
		h.addWelcome(v, "Hello!")
	}
	l := h.a.catalog()
	if v.page.composer.permissions(m.id).Allows(model.SendText) {
		t.Fatal("sent past the limit")
	}
	first := v.page.messages[0]
	if first.SenderID != m.id || first.Outgoing || v.page.canReply(first) || !slices.Contains(v.page.menuActions(first), actionEdit) {
		t.Fatal("wrong actions")
	}
	v.page.menuDo(layout.Context{Now: h.now}, actionEdit, first, l)
	h.frame()
	c := v.page.composer
	d := c.draft(m.id)
	if d.editing == nil || !c.permissions(m.id).Allows(model.SendText) {
		t.Fatal("cannot edit at the limit")
	}
	fillField(&d.editor, "Welcome!")
	c.textChanged(d)
	c.submitText()
	waitFor(t, "welcome edited", h.frame, func() bool { return d.editing == nil && v.page.messages[0].Text == "Welcome!" })
	v.page.menuDo(layout.Context{Now: h.now}, actionDelete, v.page.messages[0], l)
	waitFor(t, "delete", h.frame, v.remove.modal.Entered)
	h.tap(l.T("menu.delete"))
	waitFor(t, "one deleted", h.frame, func() bool { return len(v.page.messages) == v.read.list.Limit-1 && !v.remove.modal.Shown() })
	h.tap(l.T("chat_menu.more"))
	h.tap(l.T("welcome.delete_all"))
	waitFor(t, "delete all", h.frame, v.remove.modal.Entered)
	h.tap(l.T("menu.delete"))
	waitFor(t, "all deleted", h.frame, func() bool { return len(v.page.messages) == 0 && !v.remove.modal.Shown() })
	fillField(&d.editor, "private draft")
	h.tap(l.T("settings.back"))
	if p.top() != p || p.chat != m.id || len(p.messages) != before || original.editor.Text() != "ordinary draft" {
		t.Fatal("did not return to the original chat and draft")
	}
}

func TestWelcomeAttachment(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	m := h.manageGroup()
	v := h.welcomeSection(m)
	c := v.page.composer
	d := c.draft(m.id)
	l := h.a.catalog()
	if c.canRecord(d) || c.schedules() {
		t.Fatal("ordinary delivery options in template composer")
	}
	c.files.addPaths(c, boxPaths(t, "photo", "photo"), false)
	waitFor(t, "welcome attachment", h.frame, c.files.ready)
	if len(c.files.files) != 1 || h.shows(l.T("files.add")) {
		t.Fatal("welcome accepted an album")
	}
	c.files.caption.SetText("Photo")
	c.files.send.click.Click()
	waitFor(t, "photo template", h.frame, func() bool { return len(v.page.messages) == 1 && !d.sending && !c.files.Shown() })
	photo := v.page.messages[0]
	if photo.Kind != model.MessagePhoto || photo.Text != "Photo" || photo.Media == nil {
		t.Fatal("wrong template", photo)
	}
	v.page.menuDo(layout.Context{Now: h.now}, actionEdit, photo, l)
	h.frame()
	fillField(&d.editor, "")
	c.textChanged(d)
	c.submitText()
	waitFor(t, "caption cleared", h.frame, func() bool { return d.editing == nil && v.page.messages[0].Text == "" })
	h.addWelcome(v, "Hello")
	for _, m := range v.page.messages {
		v.page.menuDo(layout.Context{Now: h.now}, actionSelect, m, l)
	}
	h.frames(3)
	h.tap(l.T("history.select_delete"))
	waitFor(t, "confirm selected", h.frame, v.remove.modal.Entered)
	if v.all || len(v.ids) != 2 {
		t.Fatal("selection turned into delete all")
	}
	h.tap(l.T("menu.delete"))
	waitFor(t, "selection deleted", h.frame, func() bool { return len(v.page.messages) == 0 })
}

func TestWelcomeReturn(t *testing.T) {
	for _, id := range []int64{8, mockstore.DemoBasicGroup, mockstore.DemoForum} {
		h := newColumnHarness(t, phoneSize)
		var m *managePage
		if id == 8 {
			m = h.manageChannel()
		} else {
			m = h.manageSupergroup(id)
		}
		v := h.welcomeSection(m)
		if id == mockstore.DemoForum {
			h.tap(h.a.catalog().T("settings.back"))
			if h.a.history.chat == id {
				t.Fatal("opened the forum as ordinary history")
			}
		} else {
			h.escape()
		}
		if v.open() || h.a.selected != id || id == mockstore.DemoForum && h.a.forum.chat != id {
			t.Fatal("did not return", id)
		}
	}
}

func TestRenderWelcome(t *testing.T) {
	dir := os.Getenv("GROUP_MANAGE_PNG_DIR")
	if dir == "" {
		t.Skip("set GROUP_MANAGE_PNG_DIR")
	}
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
				shot := func(name string) {
					h.frames(5)
					saveInfoFrame(t, win, &h.ops, size, filepath.Join(dir, "welcome-"+name+"-"+mode+".png"))
				}
				m := h.manageGroup()
				l := h.a.catalog()
				h.showWelcomeRow(m)
				waitFor(t, "welcome row", h.frame, func() bool { return m.welcome.ready })
				h.frames(3)
				hoverLabel(t, &h.router, l.T("manage.welcome"))
				h.frames(12)
				shot("manage")
				v := h.welcomeSection(m)
				shot("empty")
				text, more := "Добро пожаловать в команду! 👋", "Начните со знакомства и загляните в закреплённые сообщения."
				if lang == "en" {
					text, more = "Welcome to the team! 👋", "Introduce yourself and check out the pinned messages."
				}
				h.addWelcome(v, text)
				h.addWelcome(v, more)
				shot("preview")
				v.page.menuDo(layout.Context{Now: h.now}, actionEdit, v.page.messages[0], l)
				shot("edit")
				v.page.composer.endEdit(m.id)
				h.frames(2)
				h.tap(l.T("chat_menu.more"))
				shot("menu")
				h.tap(l.T("welcome.delete_all"))
				waitFor(t, "delete all", h.frame, v.remove.modal.Entered)
				shot("delete")
				h.tap(l.T("history.cancel"))
				waitFor(t, "confirmation closed", h.frame, func() bool { return !v.remove.modal.Shown() })
				if mode == "phone" || mode == "dark" {
					for _, line := range []string{"Здесь можно задать вопросы о проекте.", "Встречаемся по пятницам в 16:00.", "Рады знакомству!"} {
						h.addWelcome(v, line)
					}
					shot("limit")
				}
				h.tap(l.T("settings.back"))
				if mode == "light" {
					channel := h.manageChannel()
					vc := h.welcomeSection(channel)
					h.addWelcome(vc, "Спасибо за подписку! Здесь мы публикуем новости и полезные материалы.")
					shot("channel")
					h.tap(l.T("settings.back"))
					channel = h.manageChannel()
					channel.top().scroll.list.Position.Offset = 5000
					waitFor(t, "channel welcome preview", h.frame, func() bool { return channel.welcome.ready })
					shot("channel-manage")
				}
			})
		})
	}
}

// Delete through the confirmation and stop on the first frame of the
// refreshed history, before the remaining rows move into their places.
func (h *columnHarness) eraseWelcome(v *welcomeView, parts []model.Message) {
	h.t.Helper()
	left := len(v.page.messages) - len(parts)
	if parts == nil {
		left = 0
	}
	v.ask(parts, parts == nil)
	waitFor(h.t, "welcome confirmation", h.frame, v.remove.modal.Entered)
	v.remove.confirm.click.Click()
	waitFor(h.t, "welcome deletion", h.frame, func() bool { return len(v.page.messages) == left })
}

func TestWelcomeDeletionAndArrival(t *testing.T) {
	var h welcomeHistory
	h.set(model.History{Messages: []model.Message{{WelcomeID: 1}, {WelcomeID: 2}}})
	old := h.History(0).Messages
	h.set(model.History{Messages: []model.Message{{WelcomeID: 1}, {WelcomeID: 3}}})
	fresh := h.History(0).Messages
	if fresh[0].Key != old[0].Key || !h.MessageErased(old[1].Key) || h.MessageErased(fresh[1].Key) {
		t.Fatal("an arrival reused the row of a departing template")
	}
}

func TestWelcomeDeletionLeaves(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	v := h.welcomeSection(h.manageSupergroup(mockstore.DemoForum))
	for _, text := range []string{"First", "Second", "Third", "Fourth"} {
		h.addWelcome(v, text)
	}
	p := v.page
	h.animated = true
	h.disabled = ^wdk.AnimationMessageDelete
	p.deleteEffect = func() preferences.DeleteEffect { return preferences.DeleteFade }
	h.frames(3)
	kept := p.messages[1].Key
	h.eraseWelcome(v, []model.Message{p.messages[0], p.messages[2]})
	if len(p.leavings) != 1 || len(p.leavings[0].rows) != 2 || p.moves == nil || p.messages[0].Key != kept || p.leavings[0].rows[1].msg.Text != "Third" {
		t.Fatal("only the two deleted templates should leave")
	}
	waitFor(t, "welcome rows settled", h.frame, func() bool { return len(p.leavings) == 0 && p.moves == nil && !v.remove.modal.Shown() })
	h.eraseWelcome(v, nil)
	if len(p.leavings) != 1 || len(p.leavings[0].rows) != 2 || p.moves != nil {
		t.Fatal("the last templates should leave together")
	}
	waitFor(t, "empty welcome section", h.frame, func() bool { return len(p.leavings) == 0 && !v.remove.modal.Shown() })
	h.disabled = wdk.AnimationMessageDelete
	h.addWelcome(v, "No animation")
	h.eraseWelcome(v, nil)
	if len(p.leavings) != 0 || p.moves != nil {
		t.Fatal("deletion animation disabled")
	}
}

// Inspect the rendered label: placeMoves corrects its estimates after
// drawing the list, too late to detect a jump by inspecting the offsets.
func TestWelcomeNoticeDuringDeletion(t *testing.T) {
	for _, index := range []int{0, 1, 2} {
		h := newColumnHarness(t, phoneSize)
		v := h.welcomeSection(h.manageGroup())
		for _, text := range []string{"First", "Second", "Third"} {
			h.addWelcome(v, text)
		}
		h.animated = true
		h.disabled = ^wdk.AnimationMessageDelete
		v.page.deleteEffect = func() preferences.DeleteEffect { return preferences.DeleteFade }
		h.frame()
		notice := func() image.Rectangle {
			t.Helper()
			nodes := semanticsOf(&h.router).labeled(h.a.catalog().T("welcome.notice"))
			if len(nodes) != 1 {
				t.Fatalf("deleting item %d: got %d welcome notices", index, len(nodes))
			}
			return nodes[0].Desc.Bounds
		}
		before := notice()
		h.eraseWelcome(v, v.page.messages[index:index+1])
		for frame := range 3 {
			if at := notice(); at != before {
				t.Errorf("deleting item %d, frame %d: notice jumped from %v to %v", index, frame, before, at)
			}
			h.frame()
		}
	}
}

func TestRenderWelcomeLeaves(t *testing.T) {
	dir := os.Getenv("EFFECTS_PNG_DIR")
	if dir == "" {
		t.Skip("set EFFECTS_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"one", "all"} {
		t.Run(name, func(t *testing.T) {
			rendering(t, func(t *testing.T) {
				h := newColumnHarness(t, phoneSize)
				v := h.welcomeSection(h.manageGroup())
				for _, text := range []string{"Добро пожаловать! 👋", "Расскажите немного о себе.", "Правила группы в закреплённых сообщениях."} {
					h.addWelcome(v, text)
				}
				h.animated = true
				h.disabled = ^wdk.AnimationMessageDelete
				p := v.page
				p.deleteEffect = func() preferences.DeleteEffect { return preferences.DeleteDissolve }
				h.frames(4)
				var frames []*image.RGBA
				take := func() {
					img, err := renderSnapshot(&h.ops, h.size)
					if err != nil {
						t.Fatal(err)
					}
					frames = append(frames, img)
				}
				take()
				if name == "one" {
					h.eraseWelcome(v, p.messages[1:2])
				} else {
					h.eraseWelcome(v, nil)
				}
				take() // The first list layout after deletion, before offsets are corrected.
				waitFor(t, "welcome dust", h.frame, func() bool { return len(p.leavings) == 0 || p.leavings[0].dust != nil || !p.leavings[0].dissolves })
				for _, n := range []int{20, 20} {
					h.frames(n)
					take()
				}
				waitFor(t, "welcome deletion finished", h.frame, func() bool { return len(p.leavings) == 0 && p.moves == nil })
				h.frame()
				take()
				s := effectsShots{t: t, dir: dir, size: h.size}
				s.save("leave-welcome-"+name, strip(frames, image.Rect(0, 280, h.size.X, h.size.Y)))
			})
		})
	}
}
