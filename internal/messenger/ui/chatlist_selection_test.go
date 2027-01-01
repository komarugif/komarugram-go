// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
)

// Use the actual row, not a story or the open conversation's header.
func selectChatRow(t *testing.T, router *input.Router, frame func(), title string, mods key.Modifiers) {
	t.Helper()
	for _, n := range semanticsOf(router).labeled(title) {
		if n.Desc.Bounds.Dy() != int(chatRowHeight) {
			continue
		}
		at := center(n.Desc.Bounds)
		for _, k := range []pointer.Kind{pointer.Move, pointer.Press, pointer.Release} {
			var buttons pointer.Buttons
			if k == pointer.Press {
				buttons = pointer.ButtonPrimary
			}
			router.Queue(pointer.Event{Source: pointer.Mouse, Kind: k, Buttons: buttons, Position: at, Modifiers: mods})
			frame()
		}
		return
	}
	t.Fatalf("no visible chat row %q", title)
}

func TestChatSelection(t *testing.T) {
	c := newChatActions(t)
	a := c.app
	s := &a.chats.selection
	c.choose("Анна Смирнова", "Выбрать чаты")
	if !s.ids[2] || len(s.ids) != 1 {
		t.Fatal("menu did not start selection")
	}
	selectChatRow(t, c.router, c.frame, "Мама", 0)
	if !s.ids[5] || len(s.ids) != 2 || a.selected != 2 {
		t.Fatalf("after a click, selected %v and open %d", s.ids, a.selected)
	}
	selectChatRow(t, c.router, c.frame, "Мама", 0)
	if s.ids[5] || len(s.ids) != 1 {
		t.Fatal("click did not deselect")
	}
	selectChatRow(t, c.router, c.frame, "Команда разработки", key.ModShift)
	from, to := chatIndex(s.rows, 5), chatIndex(s.rows, 3)
	for _, chat := range s.rows[min(from, to) : max(from, to)+1] {
		if selectableChat(chat) && !s.ids[chat.ID] {
			t.Fatalf("missed %d in range", chat.ID)
		}
	}
	c.router.Queue(key.Event{Name: "A", Modifiers: key.ModShortcut, State: key.Press})
	c.frame()
	for _, chat := range s.rows {
		if s.ids[chat.ID] != selectableChat(chat) {
			t.Fatalf("select all missed %d", chat.ID)
		}
	}
	c.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	c.frame()
	if s.active() || a.selected != 2 {
		t.Fatal("Escape changed the open chat or left selection active")
	}
	selectChatRow(t, c.router, c.frame, "Анна Смирнова", key.ModShortcut)
	if !s.ids[2] {
		t.Fatal("shortcut click did not start selection")
	}
	a.openSection(*c.gtx, section{kind: sectionFolder, folder: 1})
	c.frame()
	if s.active() {
		t.Fatal("selection leaked to another folder")
	}
}

func TestChatSelectionActions(t *testing.T) {
	c := newChatActions(t)
	a := c.app
	s := &a.chats.selection
	act := func(action chatRowAction) {
		t.Helper()
		selectChatRow(t, c.router, c.frame, "Анна Смирнова", key.ModShift)
		selectChatRow(t, c.router, c.frame, "Мама", 0)
		if len(s.ids) != 2 {
			t.Fatalf("lost the selection for %d: %v", action, s.ids)
		}
		c.click(chatRowLabel(action, a.catalog()), pointer.ButtonPrimary)
		c.wait("the action", func() bool { return s.result == nil && !s.active() })
	}
	act(chatRowMute)
	for _, id := range []int64{2, 5} {
		if chat, _ := c.chat(id); !chat.Muted {
			t.Fatal("selected chat not muted", id)
		}
	}
	act(chatRowUnmute)
	act(chatRowPin)
	for _, id := range []int64{2, 5} {
		if chat, _ := c.chat(id); chat.Muted || !chat.Pinned {
			t.Fatal("mute or pin did not change", id)
		}
	}
	act(chatRowUnpin)
	if s.actions(&a.chats.menu) != nil {
		t.Fatal("actions still available after unpin")
	}
	act(chatRowArchive)
	for _, id := range []int64{2, 5} {
		if chat, _ := c.chat(id); !chat.Archived || chat.Pinned {
			t.Fatal("selected chat not archived", id)
		}
	}
	if chat, _ := c.chat(4); chat.Archived {
		t.Fatal("an unselected chat was archived")
	}
	a.openSection(*c.gtx, section{kind: sectionArchive})
	c.frame()
	act(chatRowUnarchive)
	for _, id := range []int64{2, 5} {
		if chat, _ := c.chat(id); chat.Archived {
			t.Fatal("selected chat still archived", id)
		}
	}
}

func TestChatSelectionReadAndFolder(t *testing.T) {
	c := newChatActions(t)
	a := c.app
	s := &a.chats.selection
	pick := func() {
		t.Helper()
		selectChatRow(t, c.router, c.frame, "Соседи по дому", key.ModShortcut)
		selectChatRow(t, c.router, c.frame, "Погодный бот", 0)
	}
	pick()
	c.click("Прочитано", pointer.ButtonPrimary)
	c.wait("the read", func() bool { return s.result == nil })
	for _, id := range []int64{7, 6} {
		if chat, _ := c.chat(id); chat.Unread != 0 {
			t.Fatal("unread", id)
		}
	}
	if chat, _ := c.chat(3); chat.Unread == 0 {
		t.Fatal("other chat was read")
	}
	pick()
	c.click("Отметить как непрочитанное", pointer.ButtonPrimary)
	c.wait("the unread marks", func() bool { return s.result == nil })
	for _, id := range []int64{7, 6} {
		if !a.store.(model.DialogUnreadMarks).MarkedUnread(id) {
			t.Fatal("no unread mark", id)
		}
	}
	pick()
	s.buttons[chatRowMore].click.Click()
	c.frame()
	c.click("Добавить в папку", pointer.ButtonPrimary)
	c.click("Личные", pointer.ButtonPrimary)
	c.wait("the folder save", func() bool { return s.result == nil && !s.active() })
	for _, id := range []int64{7, 6} {
		chat, _ := c.chat(id)
		if !a.store.Folders()[1].Contains(chat) {
			t.Fatal("missing folder member", id)
		}
	}
}

func TestChatSelectionDelete(t *testing.T) {
	c := newChatActions(t)
	s := &c.app.chats.selection
	selectChatRow(t, c.router, c.frame, "Анна Смирнова", key.ModShortcut)
	selectChatRow(t, c.router, c.frame, "Погодный бот", 0)
	ask := func() {
		t.Helper()
		c.click("Удалить выбранные", pointer.ButtonPrimary)
		c.wait("the plans", func() bool { return s.confirm.Shown() && s.confirm.prepare == nil })
		if !c.has("Удалить") || !c.has("Остановить и заблокировать выбранных ботов") {
			t.Fatal("missing confirmation")
		}
	}
	ask()
	c.click("Отмена", pointer.ButtonPrimary)
	c.frame()
	if _, ok := c.chat(2); !ok || len(s.ids) != 2 {
		t.Fatal("cancel lost a chat or selection")
	}
	ask()
	c.click("Остановить и заблокировать выбранных ботов", pointer.ButtonPrimary)
	c.click("Удалить", pointer.ButtonPrimary)
	c.wait("the removals", func() bool { return !s.active() && s.result == nil })
	for _, id := range []int64{2, 6} {
		if _, ok := c.chat(id); ok {
			t.Fatal("chat still here", id)
		}
	}
	if c.app.selected != 0 {
		t.Fatal("removed chat still open")
	}
	c.commit()
	c.wait("the bot to be blocked", func() bool { return c.app.blocking.store.Blocked(6) })
}

func TestRenderChatSelection(t *testing.T) {
	dir := os.Getenv("FOLDER_MENU_PNG_DIR")
	if dir == "" {
		t.Skip("set FOLDER_MENU_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, lang string
		size       image.Point
		width      int
		dark       bool
	}{
		{"desktop", "ru", image.Pt(1060, 800), 360, false},
		{"dark", "ru", image.Pt(960, 800), 320, true},
		{"phone", "en", image.Pt(360, 780), 360, false},
		{"avatars", "ru", image.Pt(900, 800), 80, true},
	} {
		renderingRun(t, tc.name, "FOLDER_MENU_PNG_DIR", func(t *testing.T) {
			t.Chdir("../../..")
			h := newColumnHarnessLanguage(t, tc.size, tc.lang)
			h.a.listRequest = unit.Dp(tc.width)
			h.dark = tc.dark
			if tc.name != "phone" {
				h.a.open(chatPick{ID: 5})
			}
			h.frames(4)
			h.animated = true
			h.frames(3)
			selectChatRow(t, &h.router, h.frame, "Анна Смирнова", key.ModShortcut)
			if tc.name == "desktop" {
				f := filmstrip{h: h, dir: dir, area: image.Rect(80, 160, 460, 800), scale: .7, cols: 5}
				f.film(10, 2)
				f.save("chat-selection-motion")
			}
			h.frames(24)
			selectChatRow(t, &h.router, h.frame, "Погодный бот", 0)
			h.frames(24)
			if ids := h.a.chats.selection.ids; len(ids) != 2 || !ids[2] || !ids[6] {
				t.Fatalf("wrong selection on screen: %v", ids)
			}
			win, err := headless.NewWindow(h.size.X, h.size.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
			save := func(name string) {
				saveInfoFrame(t, win, &h.ops, h.size, filepath.Join(dir, "chat-selection-"+tc.name+name+".png"))
			}
			save("")
			l := h.a.catalog()
			if tc.name == "desktop" {
				for _, item := range []struct{ key, name string }{{"menu.clear_selection", "cancel"}, {"chat_row.read", "read"}, {"menu.delete_selected", "delete"}} {
					hoverLabel(t, &h.router, l.T(item.key))
					h.frames(16)
					save("-hover-" + item.name)
				}
			}
			h.click(l.T("chat_menu.more"), 0)
			h.frames(24)
			if !h.a.chats.selection.menu.open {
				t.Fatal("the selection menu did not open")
			}
			hoverLabel(t, &h.router, l.T("field.select_all"))
			h.frames(14)
			save("-menu")
			if tc.name == "desktop" {
				h.escape()
				h.click(l.T("menu.delete_selected"), 0)
				waitFor(t, "confirmation", h.frame, func() bool {
					return h.a.chats.selection.confirm.Entered() && h.a.chats.selection.confirm.prepare == nil
				})
				h.frames(24)
				save("-confirm")
				h.escape()
				h.frames(24)
			} else {
				h.escape()
			}
			h.a.chats.selection.selectAll()
			h.frames(24)
			save("-all")
		})
	}
}
