// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"testing"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// undo presses the toast's button.
func (c *chatActions) undo() {
	c.t.Helper()
	if c.app.undo.offered == nil {
		c.t.Fatal("nothing to undo")
	}
	c.click("Отменить", pointer.ButtonPrimary)
	c.frame()
}

// shot saves the window with the toast faded in, and the pointer on its button.
func (c *chatActions) shot(name string) {
	c.t.Helper()
	for range 15 {
		c.frame()
	}
	if c.app.undo.offered != nil {
		hoverLabel(c.t, c.router, "Отменить")
		for range 15 {
			c.frame()
		}
	}
	c.capture(name)
}

// commit ends the time to undo.
func (c *chatActions) commit() {
	c.t.Helper()
	c.app.undo.settle()
	c.frame()
}

// take answers the dialog that item of the chat's menu opens.
func (c *chatActions) take(title, item string) {
	c.t.Helper()
	d := &c.app.removal
	c.choose(title, item)
	c.wait("the plan", func() bool { return d.ready && !d.busy })
	c.click("Удалить", pointer.ButtonPrimary)
	c.wait("the dialog to close", func() bool { return !d.modal.Shown() })
}

// noted is a store that notes and may refuse what is asked of Telegram.
type noted struct {
	*mockstore.Store
	removed []int64
	refuse  error
}

func (s *noted) RemoveChat(ctx context.Context, plan model.RemovalPlan, choice model.RemovalChoice) error {
	if s.refuse != nil {
		return s.refuse
	}
	s.removed = append(s.removed, plan.ChatID)
	return s.Store.RemoveChat(ctx, plan, choice)
}

func TestUndoRemoval(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", undoRemovalFlow) }

// A chat deleted is gone at once and Telegram is told later: undone, all is as
// it was, with what was begun in its field.
func undoRemovalFlow(t *testing.T) {
	c := newChatActions(t)
	s := &noted{Store: c.app.store.(*mockstore.Store)}
	c.app.removal.store = s
	fillField(&c.app.history.composer.draft(2).editor, "Недописанное")
	was, _ := c.chat(2)
	order := c.app.folderDialogs()

	c.take("Анна Смирнова", "Удалить чат")
	c.frame()
	c.shot("undo-delete")
	if _, ok := c.chat(2); ok || c.app.selected != 0 || len(s.removed) != 0 {
		t.Fatal("the chat is there, or Telegram was told")
	}
	c.undo()
	now, ok := c.chat(2)
	if !ok || now.Last.Text != was.Last.Text || now.Unread != was.Unread || len(c.app.folderDialogs()) != len(order) {
		t.Fatalf("undone, the chat is %+v", now)
	}
	if d := c.app.history.composer.drafts[2]; d == nil || d.editor.Text() != "Недописанное" {
		t.Fatal("undone, the field lost its text")
	}

	// Cleared, the history is empty until it is undone.
	c.app.open(chatPick{ID: 2})
	c.wait("the history", func() bool { return len(c.app.history.messages) > 0 })
	rows := len(c.app.history.messages)
	c.take("Анна Смирнова", "Очистить историю")
	c.wait("the history to go", func() bool { return len(c.app.history.messages) == 0 })
	c.shot("undo-clear")
	if now, _ := c.chat(2); !now.Last.IsZero() || now.Unread != 0 {
		t.Fatalf("cleared, the list shows %+v", now)
	}
	c.undo()
	c.wait("the history back", func() bool { return len(c.app.history.messages) == rows })
	c.shot("undo-cleared-back")
	if now, _ := c.chat(2); now.Last.Text != was.Last.Text || len(s.removed) != 0 {
		t.Fatalf("undone, the list shows %+v", now)
	}

	// The next action commits the one before.
	c.take("Анна Смирнова", "Удалить чат")
	c.take("Погодный бот", "Удалить чат")
	c.wait("the first removal", func() bool { return slices.Equal(s.removed, []int64{2}) })
	c.undo()
	if _, ok := c.chat(6); !ok {
		t.Fatal("the second is not undone")
	}

	// Refused, the chat is back, and why is told.
	s.refuse = errors.New("offline")
	c.take("Погодный бот", "Удалить чат")
	c.commit()
	c.wait("the refusal", func() bool { _, ok := c.chat(6); return ok && c.app.undo.offered == nil })

	// A window closed does not keep it from being done.
	s.refuse = nil
	c.take("Погодный бот", "Удалить чат")
	o := c.app.undo.offered
	c.app.undo.close()
	c.app.undo.commit(o)
	if _, ok := chatByID(s.Store.Chats(), 6); ok || !slices.Equal(s.removed, []int64{2, 6}) {
		t.Fatal("closed, the window left it undone")
	}
}

// Messages deleted for the account alone leave the history at once and come
// back undone; for the others too they are deleted without waiting.
func TestUndoMessages(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", undoMessagesFlow) }

func undoMessagesFlow(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	c.wait("the history", func() bool { return len(p.messages) > 0 })
	c.frame()
	store := c.app.store.(*mockstore.Store)
	kept := func(id model.MessageID) bool {
		_, state := store.LookupMessage(2, id)
		return state == model.LookupFound
	}
	last := p.messages[len(p.messages)-1]
	rows := len(p.messages)
	remove := func(revoke bool) {
		t.Helper()
		p.openDeleteParts(*c.gtx, messageParts(last), model.MessageRights{Delete: true, Revoke: true})
		c.wait("the question", p.deletion.modal.Entered)
		label := c.app.catalog().T("delete.self")
		if revoke {
			label = c.app.catalog().T("delete.all")
		}
		c.click(label, pointer.ButtonPrimary)
		c.wait("the message to go", func() bool { return len(p.messages) == rows-1 && !p.deletion.modal.Shown() })
	}
	remove(false)
	c.frame()
	c.shot("undo-message")
	if chat, _ := c.chat(2); chat.Last.ID == last.Key.MessageID {
		t.Fatal("the list shows the message deleted")
	}
	c.undo()
	c.wait("the message back", func() bool { return len(p.messages) == rows })
	if p.messages[rows-1].Key != last.Key || !kept(last.Key.MessageID) {
		t.Fatal("another message is back")
	}
	remove(false)
	c.commit()
	c.wait("the deletion", func() bool { return !kept(last.Key.MessageID) })

	rows, last = rows-1, p.messages[len(p.messages)-1]
	c.wait("the end", func() bool { return c.app.undo.offered == nil })
	remove(true)
	if c.app.undo.offered != nil || kept(last.Key.MessageID) {
		t.Fatal("deleted for all, it waits")
	}
}

func TestUndoArchiveAndPins(t *testing.T) {
	renderingWith(t, "FOLDER_MENU_PNG_DIR", undoArchiveFlow)
}

// Chats archived or unpinned go back to their places among the pinned ones.
func undoArchiveFlow(t *testing.T) {
	c := newChatActions(t)
	for _, id := range []int64{5, 12, 2} {
		if err := c.app.store.(model.ChatListActions).PinChat(t.Context(), id, true); err != nil {
			t.Fatal(err)
		}
	}
	c.frame()
	order := c.app.pinnedOrder()
	if !slices.Equal(order[:3], []int64{2, 12, 5}) {
		t.Fatal("pinned", order)
	}
	back := func(what string) {
		t.Helper()
		c.wait(what, func() bool { return c.app.undo.offered != nil })
		if slices.Equal(c.app.pinnedOrder(), order) {
			t.Fatal("nothing changed by", what)
		}
		c.undo()
		c.wait("the pins after "+what, func() bool { return slices.Equal(c.app.pinnedOrder(), order) })
		if chat, _ := c.chat(12); chat.Archived {
			t.Fatal("still archived after", what)
		}
	}
	c.app.changeVisibility(func(v *preferences.Visibility) { v.ChatArchive = true })
	c.frame()
	c.choose("Екатерина", "В архив")
	back("archiving")
	c.choose("Екатерина", "Открепить")
	back("unpinning")

	s := &c.app.chats.selection
	for i, title := range []string{"Анна Смирнова", "Екатерина"} {
		mod := key.Modifiers(0)
		if i == 0 {
			mod = key.ModShortcut
		}
		selectChatRow(t, c.router, c.frame, title, mod)
	}
	s.perform(chatRowArchive, &c.app.chats.menu, &c.app.chats.toast, c.app.catalog())
	c.wait("both archived", func() bool { return c.app.undo.offered != nil })
	c.frame()
	c.shot("undo-archive")
	back("archiving two")
}

// Hidden pinned messages show again.
func TestUndoPinnedHidden(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(2)) > 0 })
	c.click("Не показывать закреплённые", pointer.ButtonPrimary)
	c.wait("the bar to go", func() bool { return len(p.pinnedIDs(2)) == 0 })
	c.undo()
	if len(p.pinnedIDs(2)) == 0 {
		t.Fatal("undone, they are hidden")
	}
}

// A ban of the dialog that deletes messages is lifted, with the restrictions
// from before, unless they are others by then.
func TestUndoRestrictions(t *testing.T) {
	c := newChatActions(t)
	store := c.app.store.(*mockstore.Store)
	const chat = 3
	m := store.History(chat).Messages[0]
	if _, err := store.ChannelManage(t.Context(), chat); err != nil {
		t.Fatal(err)
	}
	who := func() model.ChannelPerson {
		t.Helper()
		a, err := store.ModeratedSender(t.Context(), m)
		if err != nil {
			t.Fatal(err)
		}
		return a
	}
	limited := model.GroupRestrictions{Flags: model.RestrictPhotos}
	if err := store.RestrictSender(t.Context(), chat, who(), limited); err != nil {
		t.Fatal(err)
	}
	give := func(r model.GroupRestrictions) {
		t.Helper()
		before := who()
		if err := store.RestrictSender(t.Context(), chat, before, r); err != nil {
			t.Fatal(err)
		}
		c.app.restrictionsGiven(chat, []restrictionGiven{{before, r}}, nil)
		c.frame()
	}
	ban := model.GroupRestrictions{Flags: model.RestrictView}
	give(ban)
	if !who().Banned {
		t.Fatal("not banned")
	}
	c.undo()
	c.wait("the ban lifted", func() bool { return !who().Banned })
	if a := who(); !a.Restrictions.Same(limited) || !a.Restricted {
		t.Fatalf("the restrictions from before are %+v", a.Restrictions)
	}
}

// The dialog that deletes messages offers to lift the ban it gave.
func TestUndoModeration(t *testing.T) {
	c := newChatActions(t)
	s := &moderationStore{}
	p, m := moderated(t, c.app, c.frame, s)
	m.restrict.set(true)
	c.click("Удалить", pointer.ButtonPrimary)
	c.wait("the ban", func() bool { return !p.deletion.modal.Shown() && c.app.undo.offered != nil })
	if want := []string{"restrict", "delete"}; !slices.Equal(s.log, want) || c.app.undo.plate.Text() != "Участник заблокирован" || c.app.undo.offered.commit != nil {
		t.Fatal(s.log, c.app.undo.plate.Text())
	}
}

// Removed from the member list of a supergroup, a person can be let in again,
// and the group's counts follow; the restrictions given there are taken back.
func TestUndoFromMembers(t *testing.T) {
	h := newColumnHarnessLanguage(t, image.Pt(1100, 850), "ru")
	m := h.manageSupergroup(mockstore.DemoForum)
	p := m.people(model.Subscribers)
	loaded := func() bool { return p.job == nil && len(p.people) > 0 }
	waitFor(t, "the members", h.frame, loaded)
	i := slices.IndexFunc(p.people, func(a model.ChannelPerson) bool {
		return m.draft.Allows(a, model.BanSubscriber) && !a.Restricted && m.draft.CanRestrict(a)
	})
	if i < 0 {
		t.Fatal("nobody to remove")
	}
	a, kicked, restricted := p.people[i], m.draft.Kicked, m.draft.Restricted
	undo := func(what string) {
		t.Helper()
		waitFor(t, what, h.frame, func() bool { return h.a.undo.offered != nil })
		h.frames(3)
		h.click("Отменить", 0)
		waitFor(t, what+" undone", h.frame, func() bool {
			return m.draft.Kicked == kicked && m.draft.Restricted == restricted && loaded()
		})
	}
	e := p.restrict(a)
	e.value.Flags = model.RestrictPhotos
	e.applyMember()
	undo("the restriction")
	p.change(a, model.BanSubscriber, 0, nil)
	undo("the removal")
	now, err := p.store.ChannelPerson(t.Context(), m.id, a.Chat)
	if err != nil || now.Banned || now.Restricted {
		t.Fatalf("%+v, %v", now, err)
	}
}
