// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// chatActions is a window of the demo with its list of chats, driven by the
// labels a person reads. FOLDER_MENU_PNG_DIR saves what it shows.
type chatActions struct {
	*folderMenuFixture
	t *testing.T
}

func newChatActions(t *testing.T) *chatActions {
	f := newFolderMenuFixture(t, "chat-actions", image.Pt(1100, 850))
	f.app.section = section{kind: sectionAll}
	f.app.selected = 2
	f.frame()
	f.frame()
	return &chatActions{folderMenuFixture: f, t: t}
}

// menu opens the menu of the chat titled title in the list: the open chat's
// header, and the row of stories, name it too.
func (c *chatActions) menu(title string) {
	c.t.Helper()
	for _, n := range semanticsOf(c.router).controls(semantic.Button, title) {
		if r := n.Desc.Bounds; r.Dy() == c.gtx.Dp(chatRowHeight) {
			for _, e := range []pointer.Event{{Kind: pointer.Press, Buttons: pointer.ButtonSecondary}, {Kind: pointer.Release}} {
				e.Source, e.Position = pointer.Mouse, center(r)
				c.router.Queue(e)
				c.frame()
			}
			return
		}
	}
	c.t.Fatalf("no row of %q", title)
}

// choose picks item of the menu of the chat titled title.
func (c *chatActions) choose(title, item string) {
	c.t.Helper()
	c.menu(title)
	c.click(item, pointer.ButtonPrimary)
	c.frame()
}

func (c *chatActions) has(label string) bool {
	return len(semanticsOf(c.router).labeled(label)) > 0
}

func (c *chatActions) wait(what string, done func() bool) {
	c.t.Helper()
	waitFor(c.t, what, c.frame, done)
	c.frame()
}

func (c *chatActions) chat(id int64) (model.Chat, bool) { return chatByID(c.app.folderDialogs(), id) }

func TestChatRemoval(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", chatRemovalFlow) }

func chatRemovalFlow(t *testing.T) {
	c := newChatActions(t)
	d := &c.app.removal
	ready := func() bool { return d.ready && !d.busy }

	// The menu of a person's chat, the pointer over an item of it.
	c.menu("Анна Смирнова")
	hoverLabel(t, c.router, "Удалить чат")
	c.frame()
	c.frame()
	c.capture("chat-menu")
	c.click("Очистить историю", pointer.ButtonPrimary)
	c.wait("the plan", ready)
	c.capture("clear-history")
	c.click("Отмена", pointer.ButtonPrimary)
	c.wait("the dialog to close", func() bool { return !d.modal.Shown() })
	if len(c.app.history.messages) == 0 {
		t.Fatal("cancelled, the history was cleared")
	}

	// Cleared, the open chat stays, empty.
	c.choose("Анна Смирнова", "Очистить историю")
	c.wait("the plan", ready)
	c.click("Удалить", pointer.ButtonPrimary)
	c.wait("the history to go", func() bool { return !d.modal.Shown() && len(c.app.history.messages) == 0 })
	if chat, ok := c.chat(2); !ok || !chat.Last.IsZero() || chat.Unread != 0 || c.app.selected != 2 {
		t.Fatalf("after clearing: %+v, in the list %v, %d open", chat, ok, c.app.selected)
	}

	// Deleted, it closes, and what was begun in its field does not come back.
	fillField(&c.app.history.composer.draft(2).editor, "Недописанное")
	c.choose("Анна Смирнова", "Удалить чат")
	c.wait("the plan", ready)
	c.click("Удалить", pointer.ButtonPrimary)
	c.wait("the chat to go", func() bool { _, ok := c.chat(2); return !ok && !d.modal.Shown() })
	if c.app.selected != 0 {
		t.Fatal("the chat deleted is still open")
	}
	if left := c.app.history.composer.drafts[2]; left != nil {
		t.Fatal("the draft outlived its chat")
	}

	// A bot is blocked with its chat when that is ticked.
	c.choose("Погодный бот", "Удалить чат")
	c.wait("the plan", ready)
	c.click("Остановить и заблокировать", pointer.ButtonPrimary)
	c.capture("delete-bot")
	c.click("Удалить", pointer.ButtonPrimary)
	c.wait("the bot to go", func() bool { _, ok := c.chat(6); return !ok })
	if c.app.blocking.store.Blocked(6) {
		t.Fatal("the bot was blocked while it can be undone")
	}
	c.commit()
	c.wait("the bot to be blocked", func() bool { return c.app.blocking.store.Blocked(6) })

	// A group the account created tells who it is left to, until it is to
	// be deleted for everyone.
	c.choose("Команда разработки", "Выйти из группы")
	c.wait("the plan", ready)
	if !c.has("Выйти") {
		t.Fatal("the button does not say it leaves")
	}
	c.capture("leave-group")
	c.click("Удалить для всех", pointer.ButtonPrimary)
	c.frame()
	if c.has("Выйти") || !c.has("Удалить") {
		t.Fatal("ticked for everyone, the button does not say it deletes")
	}
	c.capture("delete-group")
}

func TestBlockUser(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", blockUserFlow) }

func blockUserFlow(t *testing.T) {
	c := newChatActions(t)
	store := c.app.blocking.store
	c.app.open(chatPick{ID: 9})
	c.choose("Дмитрий Козлов", "Заблокировать")
	c.capture("block-user")
	if store.Blocked(9) {
		t.Fatal("blocked before the answer")
	}
	c.click("Заблокировать", pointer.ButtonPrimary)
	c.wait("the block", func() bool { return store.Blocked(9) && !c.app.blocking.modal.Shown() })
	c.frame()
	c.capture("blocked-chat")
	// The field gives way to the button that unblocks.
	c.click("Разблокировать", pointer.ButtonPrimary)
	c.wait("the unblock", func() bool { return !store.Blocked(9) })
	if c.has("Разблокировать") {
		t.Fatal("unblocked, the chat still has the button")
	}

	// The settings' list: one goes, another is chosen.
	c.app.section = section{kind: sectionSettings}
	c.app.settings.show(settingsPrivacy)
	c.frame()
	c.frame()
	c.click("Заблокированные пользователи", pointer.ButtonPrimary)
	c.frame()
	hoverLabel(t, c.router, "Казино Бот")
	c.frame()
	c.frame()
	c.capture("blocked-list")
	c.click("Разблокировать", pointer.ButtonPrimary)
	c.wait("one to go", func() bool { return len(store.BlockedPeers().Peers) == 2 })
	c.click("Заблокировать пользователя", pointer.ButtonPrimary)
	c.frame()
	c.frame()
	c.capture("block-picker")
	c.click("Екатерина", pointer.ButtonPrimary)
	c.wait("one more", func() bool { return store.Blocked(12) })
	if c.app.blockedView().picker != nil && c.app.blockedView().picker.modal.Shown() {
		t.Fatal("the choice is still open")
	}
	for _, p := range store.BlockedPeers().Peers {
		if err := store.SetBlocked(t.Context(), p.Chat.ID, false); err != nil {
			t.Fatal(err)
		}
	}
	c.frame()
	c.capture("blocked-none")
}

func TestBlockFromInfo(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", blockFromInfoFlow) }

// The info of a bot stops and blocks it at once, and starts it again.
func blockFromInfoFlow(t *testing.T) {
	c := newChatActions(t)
	store := c.app.blocking.store
	bot, _ := c.chat(6)
	c.app.open(chatPick{ID: 6})
	c.frame()
	c.app.info.Open(bot)
	c.wait("the info's row", func() bool { return c.has("Остановить и заблокировать") })
	// It is the last of them.
	c.router.Queue(pointer.Event{Kind: pointer.Scroll, Source: pointer.Mouse, Position: f32.Pt(550, 600), Scroll: f32.Pt(0, 5000)})
	c.frame()
	c.frame()
	hoverLabel(t, c.router, "Остановить и заблокировать")
	c.frame()
	c.frame()
	c.capture("info-block")
	c.click("Остановить и заблокировать", pointer.ButtonPrimary)
	c.wait("the block", func() bool { return store.Blocked(6) })
	c.capture("info-blocked")
	c.click("Перезапустить бота", pointer.ButtonPrimary)
	c.wait("the bot to start", func() bool {
		messages := c.app.history.source.History(6).Messages
		return !store.Blocked(6) && len(messages) > 0 && slices.ContainsFunc(messages, func(m model.Message) bool { return m.Outgoing && m.Text == "/start" })
	})
}

func TestUnreadMarks(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", unreadMarksFlow) }

func unreadMarksFlow(t *testing.T) {
	c := newChatActions(t)
	marker := c.app.store.(model.UnreadMarker)
	ids := func(kind model.UnreadMark) []model.MessageID { _, ids := marker.Marked(3, kind); return ids }
	c.app.open(chatPick{ID: 3})
	c.wait("the history", func() bool { return c.app.history.restored })
	c.frame()
	hoverLabel(t, c.router, "К упоминанию")
	c.frame()
	c.frame()
	c.capture("unread-marks")
	if got := ids(model.UnreadMentions); !slices.Equal(got, []model.MessageID{150, 260}) {
		t.Fatalf("mentions %v before any was seen", got)
	}

	// The button goes to the oldest, which is read as it shows.
	c.click("К упоминанию", pointer.ButtonPrimary)
	c.wait("the first mention", func() bool { return slices.Equal(ids(model.UnreadMentions), []model.MessageID{260}) })
	c.click("К реакции", pointer.ButtonPrimary)
	c.wait("the reaction", func() bool { return len(ids(model.UnreadReactions)) == 0 })
	if c.has("К реакции") {
		t.Fatal("the last reaction seen, its button stays")
	}

	// Hidden by the settings, the mentions are there all the same.
	calm := func(v preferences.Calm) {
		c.app.changeVisibility(func(s *preferences.Visibility) { s.Calm = v })
		c.frame()
		c.frame()
	}
	calm(preferences.Calm{On: true, HideMentions: true})
	if c.has("К упоминанию") {
		t.Fatal("the button shows though mentions are hidden")
	}
	calm(preferences.Calm{On: true, HideReactions: true})
	if !c.has("К упоминанию") {
		t.Fatal("hiding the reactions hid the mentions")
	}

	// Its menu reads all.
	c.click("К упоминанию", pointer.ButtonSecondary)
	c.frame()
	c.capture("read-mentions")
	c.click("Прочитать все упоминания", pointer.ButtonPrimary)
	c.wait("all read", func() bool { return len(ids(model.UnreadMentions)) == 0 })
	if chat, _ := c.chat(3); chat.UnreadMentions != 0 {
		t.Fatalf("the list still counts %d mentions", chat.UnreadMentions)
	}
}

func TestReadMarksFromList(t *testing.T) {
	renderingWith(t, "FOLDER_MENU_PNG_DIR", readMarksFromListFlow)
}

// The menu of a chat reads its mentions and its reactions apart, and offers
// only what there is and what the settings show.
func readMarksFromListFlow(t *testing.T) {
	c := newChatActions(t)
	const title, mentions, reactions = "Команда разработки", "Прочитать все упоминания", "Прочитать все реакции"
	c.menu(title)
	hoverLabel(t, c.router, mentions)
	c.frame()
	c.frame()
	c.capture("read-marks-menu")
	c.click(mentions, pointer.ButtonPrimary)
	c.wait("the mentions to be read", func() bool { chat, _ := c.chat(3); return chat.UnreadMentions == 0 })
	if chat, _ := c.chat(3); chat.UnreadReactions != 1 || chat.Unread == 0 {
		t.Fatalf("reading the mentions changed the rest: %+v", chat)
	}
	c.app.changeVisibility(func(v *preferences.Visibility) { v.Calm = preferences.Calm{On: true, HideReactions: true} })
	c.frame()
	c.menu(title)
	if c.has(mentions) || c.has(reactions) {
		t.Fatal("the menu offers mentions there are none of, or reactions that are hidden")
	}
	c.app.changeVisibility(func(v *preferences.Visibility) { v.Calm = preferences.Calm{} })
	c.app.chats.menu.close()
	c.frame()
	c.choose(title, reactions)
	c.wait("the reactions to be read", func() bool { chat, _ := c.chat(3); return chat.UnreadReactions == 0 })
}
