// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"slices"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/model"
)

func TestChatRowFolderActions(t *testing.T) {
	renderingWith(t, "FOLDER_MENU_PNG_DIR", chatRowFolderActions)
}

func chatRowFolderActions(t *testing.T) {
	f := newFolderMenuFixture(t, "chat-row", image.Pt(1100, 850))
	a := f.app
	a.section = section{kind: sectionAll}
	c := model.Chat{ID: 3, Title: "Команда разработки", Kind: model.KindGroup}
	// Leave a different conversation open throughout the row menu actions.
	a.selected = 2
	f.frame()
	f.frame()
	find := func(id int64) model.Folder {
		t.Helper()
		for _, folder := range a.store.Folders() {
			if id == folder.ID {
				return folder
			}
		}
		t.Fatalf("missing folder %d", id)
		return model.Folder{}
	}
	m := &a.chats.menu
	open := func() {
		t.Helper()
		f.click(c.Title, pointer.ButtonSecondary)
		if !m.open || m.id != c.ID || a.selected != 2 {
			t.Fatalf("wrong row target %d; selected %d", m.id, a.selected)
		}
	}
	settle := func() {
		waitFor(t, "folder write", f.frame, func() bool { return m.folderSave == nil && !m.open && !m.folderChoice.modal.Shown() })
		f.frame()
	}
	mainPins := model.PinnedOrder(a.store.Chats())
	open()
	f.click("Добавить в папку", pointer.ButtonPrimary)
	f.frame()
	if got := nestedIDs(m, false); m.folderChoice.modal.Shown() || !slices.Equal(got, []int64{1, 2, 3, 4}) || !slices.Equal(nestedIDs(m, true), []int64{2}) {
		t.Fatalf("the submenu has %v, checked %v", got, nestedIDs(m, true))
	}
	f.capture("add-to-folder")
	f.click("Личные", pointer.ButtonPrimary)
	settle()
	if !find(1).Contains(c) || !slices.Contains(find(1).Included, c.ID) {
		t.Fatal("chat was not explicitly included")
	}
	a.openSection(*f.gtx, section{kind: sectionFolder, folder: 1})
	f.frame()
	open()
	f.capture("folder-pin-menu")
	f.click("Закрепить в этой папке", pointer.ButtonPrimary)
	settle()
	if !slices.Equal(find(1).Pinned, []int64{3}) || slices.Contains(find(1).Included, 3) || !slices.Equal(model.PinnedOrder(a.store.Chats()), mainPins) {
		t.Fatal("folder pin changed the wrong list")
	}
	open()
	f.click("Открепить в этой папке", pointer.ButtonPrimary)
	settle()
	if !find(1).Contains(c) || len(find(1).Pinned) != 0 {
		t.Fatal("unpin lost membership")
	}
	open()
	if slices.Contains(m.shown, chatRowRemoveFolder) {
		t.Fatal("the menu has an item to remove beside the submenu that does")
	}
	f.click("Добавить в папку", pointer.ButtonPrimary)
	f.frame()
	if !slices.Equal(nestedIDs(m, true), []int64{1, 2}) {
		t.Fatalf("checked %v", nestedIDs(m, true))
	}
	f.click("Личные", pointer.ButtonPrimary)
	settle()
	if find(1).Contains(c) || !find(2).Contains(c) || len(find(1).Excluded) != 0 {
		t.Fatal("explicit removal created a spurious exclusion")
	}
	a.openSection(*f.gtx, section{kind: sectionFolder, folder: 2})
	f.frame()
	open()
	f.click("Закрепить в этой папке", pointer.ButtonPrimary)
	settle()
	open()
	f.click("Добавить в папку", pointer.ButtonPrimary)
	f.frame()
	f.click("Группы", pointer.ButtonPrimary)
	settle()
	if find(2).Contains(c) || len(find(2).Pinned) != 0 || !slices.Contains(find(2).Excluded, 3) {
		t.Fatal("rule-based removal did not unpin and exclude")
	}
	a.openSection(*f.gtx, section{kind: sectionAll})
	f.frame()
	open()
	f.click("Добавить в папку", pointer.ButtonPrimary)
	f.frame()
	f.click("Группы", pointer.ButtonPrimary)
	settle()
	if !find(2).Contains(c) || len(find(2).Excluded)+len(find(2).Included) != 0 {
		t.Fatal("restoring the rule added an unnecessary exception")
	}
}

// nestedIDs are the folders of the open submenu, those checked alone if in.
func nestedIDs(m *chatRowMenu, in bool) (ids []int64) {
	if !m.open || !m.nest.open {
		return nil
	}
	for _, f := range m.folders {
		if f.in || !in {
			ids = append(ids, f.ID)
		}
	}
	return ids
}

// A window too narrow for a menu beside the menu has the dialog instead.
func TestChatFolderDialogWithoutRoom(t *testing.T) {
	renderingWith(t, "FOLDER_MENU_PNG_DIR", func(t *testing.T) {
		f := newFolderMenuFixture(t, "narrow", image.Pt(480, 850))
		a := f.app
		a.section = section{kind: sectionAll}
		// An emoji stands where the others have an icon.
		if err := a.store.(model.FolderManager).SaveFolder(t.Context(), nil, model.Folder{ID: 9, Title: "Работа", Emoticon: "🎓", Included: []int64{2}}); err != nil {
			t.Fatal(err)
		}
		f.frame()
		f.frame()
		m := &a.chats.menu
		f.click("Команда разработки", pointer.ButtonSecondary)
		f.frame()
		f.capture("folder-row-without-submenu")
		f.click("Добавить в папку", pointer.ButtonPrimary)
		f.frame()
		if m.nest.open || !m.folderChoice.modal.Shown() || !slices.Equal(model.FolderIDs(m.folderChoice.folders), []int64{1, 3, 4, 9}) {
			t.Fatalf("submenu %t, dialog %t with %v", m.nest.open, m.folderChoice.modal.Shown(), model.FolderIDs(m.folderChoice.folders))
		}
		f.capture("add-to-folder-dialog")
		hoverLabel(t, f.router, "Работа")
		for range 20 {
			f.frame()
		}
		f.capture("add-to-folder-dialog-hover")
		if !slices.Contains(m.shown, chatRowRemoveFolder) {
			t.Fatal("without the submenu nothing takes the chat out of a folder")
		}
		f.click("Личные", pointer.ButtonPrimary)
		waitFor(t, "folder write", f.frame, func() bool { return m.folderSave == nil && !m.folderChoice.modal.Shown() })
		for _, folder := range a.store.Folders() {
			if folder.ID == 1 && !slices.Contains(folder.Included, 3) {
				t.Fatal("the dialog did not add the chat")
			}
		}
	})
}

// The submenu follows the pointer: it opens over its row, stays as the pointer
// crosses other rows on its way to it, and goes when the pointer rests on one.
func TestChatFolderSubmenu(t *testing.T) {
	renderingWith(t, "FOLDER_MENU_PNG_DIR", func(t *testing.T) {
		f := newFolderMenuFixture(t, "submenu", image.Pt(1100, 850))
		a := f.app
		a.section = section{kind: sectionAll}
		f.frame()
		f.frame()
		m := &a.chats.menu
		move := func(at f32.Point) {
			f.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
			f.frame()
			f.frame()
		}
		middle := func(label string) f32.Point {
			t.Helper()
			found := semanticsOf(f.router).labeled(label)
			if len(found) == 0 {
				t.Fatalf("missing %q", label)
			}
			return center(found[len(found)-1].Desc.Bounds)
		}
		open := func() {
			t.Helper()
			f.click("Команда разработки", pointer.ButtonSecondary)
			f.frame()
		}
		open()
		row := middle("Добавить в папку")
		move(row)
		if !m.nest.open || m.nest.row != int(chatRowAddFolder) {
			t.Fatal("the pointer over the row did not open its submenu")
		}
		f.capture("submenu-row-hover")
		// On its way to the first folder it crosses the row over its own.
		target := layout.FPt(m.nest.rect.Min).Add(f32.Pt(30, 26))
		start := row.Add(f32.Pt(90, 0))
		move(start)
		below := f32.Pt(float32(m.rect.Max.X)-4, start.Y+float32(menuItemHeight)/2+4)
		if !inTriangle(below, start, f32.Pt(float32(m.nest.rect.Min.X), float32(m.nest.rect.Min.Y)), f32.Pt(float32(m.nest.rect.Min.X), float32(m.nest.rect.Max.Y))) {
			t.Fatal("the test's way is not one to the submenu")
		}
		move(below)
		if !m.nest.open || m.nest.row != int(chatRowAddFolder) {
			t.Fatal("the submenu went as the pointer crossed another row on its way")
		}
		move(target)
		if !m.nest.open {
			t.Fatal("the submenu went under the pointer")
		}
		f.capture("submenu-folder-hover")
		// Resting on another row, it means that row, which has none.
		move(row)
		move(start)
		move(below)
		waitFor(t, "the submenu gone from the row rested on", f.frame, func() bool { return !m.nest.open })
		// Escape closes the submenu, then the menu, though the pointer rests on
		// its row.
		move(row)
		f.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		f.frame()
		f.frame()
		if m.nest.open || !m.open {
			t.Fatalf("after Escape submenu %t, menu %t", m.nest.open, m.open)
		}
		f.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
		f.frame()
		f.frame()
		if m.open {
			t.Fatal("the second Escape left the menu")
		}

		// With Shift the menus stay for one folder more; the check follows.
		folder := func(id int64) nestedFolder {
			t.Helper()
			for _, one := range m.folders {
				if one.ID == id {
					return one
				}
			}
			t.Fatalf("no folder %d in %v", id, m.folders)
			return nestedFolder{}
		}
		click := func(label string, mods key.Modifiers) {
			t.Helper()
			at := middle(label)
			for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
				buttons := pointer.ButtonPrimary
				if kind == pointer.Release {
					buttons = 0
				}
				f.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: buttons, Position: at, Modifiers: mods})
				f.frame()
			}
		}
		open()
		f.click("Добавить в папку", pointer.ButtonPrimary)
		f.frame()
		click("Личные", key.ModShift)
		waitFor(t, "the folder checked", f.frame, func() bool { return m.folderSave == nil && m.nest.open && folder(1).in })
		// The check takes the chat out again, and closes the menus.
		click("Личные", 0)
		waitFor(t, "the folder written", f.frame, func() bool { return m.folderSave == nil && !m.open })
		for _, one := range a.store.Folders() {
			if one.ID == 1 && slices.Contains(one.Included, 3) {
				t.Fatal("the chat is still in the folder")
			}
		}

		// A new folder starts with the chat in it.
		open()
		f.click("Добавить в папку", pointer.ButtonPrimary)
		f.frame()
		f.click(a.catalog().T("folders.create"), pointer.ButtonPrimary)
		f.frame()
		if v := a.settings.folders; m.open || a.settings.section != settingsFolders || !v.draft || v.base != nil || !slices.Equal(v.working.Included, []int64{3}) {
			t.Fatalf("menu %t, section %d, draft %t with %v", m.open, a.settings.section, v.draft, v.working.Included)
		}
	})
}

// The last chat of a folder without rules cannot be taken out of it; more
// folders than fit scroll.
func TestChatFolderSubmenuLast(t *testing.T) {
	renderingWith(t, "FOLDER_MENU_PNG_DIR", func(t *testing.T) {
		f := newFolderMenuFixture(t, "submenu-last", image.Pt(1100, 650))
		a := f.app
		a.section = section{kind: sectionAll}
		save := func(id int64, title string, include int64) {
			t.Helper()
			if err := a.store.(model.FolderManager).SaveFolder(t.Context(), nil, model.Folder{ID: id, Title: title, Emoticon: map[int64]string{20: "🎓", 21: "🎮"}[id], Included: []int64{include}}); err != nil {
				t.Fatal(err)
			}
		}
		save(9, "Одна", 3)
		f.frame()
		f.frame()
		open := func() {
			f.click("Команда разработки", pointer.ButtonSecondary)
			f.click("Добавить в папку", pointer.ButtonPrimary)
			f.frame()
		}
		open()
		f.capture("submenu-disabled")
		f.click("Одна", pointer.ButtonPrimary)
		f.frame()
		m := &a.chats.menu
		if !m.open || m.folderSave != nil {
			t.Fatal("a folder that would be left empty took a click")
		}
		m.close()
		for id := int64(20); id < 32; id++ {
			save(id, fmt.Sprint("Папка ", id), 2)
		}
		f.frame()
		open()
		if m.nest.rect.Dy() > 650 || !m.nest.list.Position.BeforeEnd {
			t.Fatalf("%d folders at %v do not scroll", len(m.folders), m.nest.rect)
		}
		f.capture("submenu-scroll")
	})
}

// The submenu opens to the right, to the left where there is no room, and not
// at all with neither, or in a window too low.
func TestSubmenuSide(t *testing.T) {
	gtx := layout.Context{Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	for _, tc := range []struct {
		name     string
		x        int
		viewport image.Point
		left, ok bool
	}{
		{"right", 100, image.Pt(1000, 600), false, true},
		{"left", 600, image.Pt(1000, 600), true, true},
		{"neither", 170, image.Pt(600, 600), true, false},
		{"low", 100, image.Pt(1000, 140), false, false},
	} {
		left, ok := submenuSide(gtx, image.Rect(tc.x, 50, tc.x+menuWidth, 300), menuWidth, tc.viewport)
		if ok != tc.ok || ok && left != tc.left {
			t.Errorf("%s: left %t, room %t", tc.name, left, ok)
		}
	}
}
