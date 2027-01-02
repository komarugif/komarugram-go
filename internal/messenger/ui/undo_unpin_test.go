// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// pinnedMenu opens the menu of the pinned messages' bar and picks item of it,
// "" for none.
func (c *chatActions) pinnedMenu(item string) {
	c.t.Helper()
	// The header has a button of the same name, over the bar's.
	more := semanticsOf(c.router).controls(semantic.Button, c.app.catalog().T("chat_menu.more"))
	slices.SortFunc(more, func(a, b input.SemanticNode) int { return a.Desc.Bounds.Min.Y - b.Desc.Bounds.Min.Y })
	at := center(more[len(more)-1].Desc.Bounds)
	for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
		e := pointer.Event{Kind: kind, Source: pointer.Mouse, Position: at}
		if kind == pointer.Press {
			e.Buttons = pointer.ButtonPrimary
		}
		c.router.Queue(e)
		c.frame()
	}
	if !c.app.history.pinned.menu.open {
		c.t.Fatal("the bar's button did not open its menu")
	}
	for range 20 {
		c.frame()
	}
	if item != "" {
		c.click(item, pointer.ButtonPrimary)
		c.frame()
	}
}

// ctrlZ presses Ctrl+Z.
func (c *chatActions) ctrlZ() {
	c.t.Helper()
	c.router.Queue(key.Event{Name: "Z", Modifiers: key.ModShortcut, State: key.Press})
	c.frame()
	c.router.Queue(key.Event{Name: "Z", Modifiers: key.ModShortcut, State: key.Release})
	c.frame()
}

func TestUndoUnpin(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", undoUnpinFlow) }

// A message unpinned leaves the bar at once, and Telegram is told later: of
// one, of all, and from the menu of the message.
func undoUnpinFlow(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	store := c.app.store.(*mockstore.Store)
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(2)) > 1 })
	all := p.pinnedIDs(2)
	last := all[len(all)-1]
	c.pinnedMenu("")
	c.capture("unpin-menu")
	c.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	c.frame()
	c.pinnedMenu("Открепить")
	c.shot("undo-unpin")
	if got := p.pinnedIDs(2); !slices.Equal(got, all[:len(all)-1]) {
		t.Fatal("one unpinned leaves", got)
	}
	c.undo()
	if got := p.pinnedIDs(2); !slices.Equal(got, all) {
		t.Fatal("undone, pinned are", got)
	}

	c.pinnedMenu("Открепить все 4 сообщения")
	if len(p.pinnedIDs(2)) != 0 {
		t.Fatal("all unpinned, some are left")
	}
	c.undo()
	if got := p.pinnedIDs(2); !slices.Equal(got, all) {
		t.Fatal("undone, pinned are", got)
	}

	// The menu of a message has it while it is pinned.
	m, _ := store.LookupMessage(2, last)
	if !slices.Contains(p.menuActions(m), actionUnpin) {
		t.Fatal("the menu of a pinned message does not unpin it")
	}
	p.menuDo(*c.gtx, actionUnpin, m, c.app.catalog())
	c.frame()
	if slices.Contains(p.menuActions(m), actionUnpin) {
		t.Fatal("a message unpinned is offered to be unpinned")
	}
	c.commit()
	c.wait("the end", func() bool { return !store.CanUnpin(2, last) })
	if got := p.pinnedIDs(2); !slices.Equal(got, all[:len(all)-1]) {
		t.Fatal("unpinned, left are", got)
	}
}

// Where the account may not unpin, the bar's button hides it, as before.
func TestPinnedOfOthers(t *testing.T) {
	c := newChatActions(t)
	c.app.open(chatPick{ID: 4})
	p := c.app.history
	c.wait("the pinned", func() bool { return p.chat == 4 && len(p.pinnedIDs(4)) > 0 })
	if p.unpinner() != nil {
		t.Fatal("the account unpins messages of a channel of others")
	}
	c.click("Не показывать закреплённые", pointer.ButtonPrimary)
	c.wait("the bar to go", func() bool { return len(p.pinnedIDs(4)) == 0 })
}

// refusing is a store that refuses what was put off.
type refusing struct{ *mockstore.Store }

func (refusing) UnpinMessages(context.Context, int64, []model.MessageID) error {
	return errors.New("CHAT_ADMIN_REQUIRED")
}

func TestUnpinRefused(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(2)) > 0 })
	all := p.pinnedIDs(2)
	u := refusing{c.app.store.(*mockstore.Store)}
	source := p.source
	p.source = struct {
		model.ConversationStore
		model.PinnedSource
		model.MessageUnpinner
	}{source, u, u}
	p.unpin(nil, c.app.catalog())
	c.commit()
	c.wait("the pinned back", func() bool { return slices.Equal(p.pinnedIDs(2), all) })
}

func TestUndoFolder(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", undoFolderFlow) }

// A folder removed is gone at once, and comes back to its place undone.
func undoFolderFlow(t *testing.T) {
	c := newChatActions(t)
	order := model.FolderIDs(c.app.store.Folders())
	folder := c.app.store.Folders()[2]
	remove := func() {
		c.app.folderMenu.folder = folder
		c.app.folderMenu.run(c.app, folderRemove, nil)
		c.frame()
		if slices.Contains(model.FolderIDs(c.app.store.Folders()), folder.ID) {
			t.Fatal("the folder removed is there")
		}
	}
	remove()
	c.shot("undo-folder")
	// The others put in another order meanwhile.
	left := model.FolderIDs(c.app.store.Folders())
	next := slices.Clone(left)
	slices.Reverse(next[1:])
	editor := c.app.store.(interface {
		ReorderFolders(context.Context, []int64, []int64) error
	})
	if err := editor.ReorderFolders(t.Context(), left, next); err != nil {
		t.Fatal("the folders left cannot be put in order:", err)
	}
	c.undo()
	if got := model.FolderIDs(c.app.store.Folders()); len(got) != len(order) || got[2] != folder.ID {
		t.Fatal("undone, the folders are", got)
	}
	remove()
	c.commit()
	c.wait("the end", func() bool {
		_, all := c.app.store.(*mockstore.Store).FolderTagSnapshot()
		return !slices.Contains(model.FolderIDs(all), folder.ID)
	})
}

// Ctrl+Z undoes the action offered from wherever the keyboard is, but for a
// field typed in since, whose own it is.
func TestUndoShortcut(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(2)) > 0 })
	all := p.pinnedIDs(2)
	undone := func() bool { return slices.Equal(p.pinnedIDs(2), all) }

	c.router.Source().Execute(key.FocusCmd{})
	c.frame()
	p.unpin(nil, c.app.catalog())
	c.frame()
	c.ctrlZ()
	if !undone() {
		t.Fatal("Ctrl+Z with the keyboard nowhere did nothing")
	}

	e := &p.composer.draft(2).editor
	focus := func() {
		c.router.Source().Execute(key.FocusCmd{Tag: e})
		c.frame()
		c.frame()
		if !c.router.Source().Focused(e) {
			t.Fatal("the field has no keyboard")
		}
	}
	fillField(e, "Начатое")
	focus()
	p.unpin(nil, c.app.catalog())
	c.frame()
	c.ctrlZ()
	if !undone() || e.Text() != "Начатое" {
		t.Fatalf("Ctrl+Z in a field not typed in: undone %v, text %q", undone(), e.Text())
	}

	p.unpin(nil, c.app.catalog())
	c.frame()
	e.Insert(" ещё")
	c.frame()
	c.ctrlZ()
	if undone() {
		t.Fatal("Ctrl+Z was not the field's, typed in since")
	}
	c.undo()
}

// A sticker set removed in its dialog closes it, and is put back.
func TestUndoStickerSet(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	store := c.app.store.(*mockstore.Store)
	installed := func() bool {
		set, err := store.StickerSet(t.Context(), model.StickerSetRef{Type: "id", ID: 1})
		return err == nil && set.Installed
	}
	p.stickers.open(p, model.StickerSetRef{Type: "id", ID: 1})
	c.wait("the set", func() bool { return p.stickers.pack != nil && !p.stickers.working() })
	p.stickers.change(p, false)
	c.wait("the offer", func() bool { return c.app.undo.offered != nil })
	c.wait("the dialog to close", func() bool { return !p.stickers.modal.Shown() })
	if installed() {
		t.Fatal("the set is not removed")
	}
	c.undo()
	c.wait("the set back", installed)
}
