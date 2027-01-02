// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"testing"
	"time"

	"gioui.org/io/key"
	"gioui.org/io/pointer"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

func TestPinnedAfter(t *testing.T) {
	ids := []model.MessageID{3, 8, 15}
	for _, c := range [][2]model.MessageID{{3, 8}, {8, 15}, {15, 3}, {5, 8}} {
		if got := pinnedAfter(ids, c[0]); got != c[1] {
			t.Errorf("after %d comes %d, want %d", c[0], got, c[1])
		}
	}
}

// listed are the messages a page shows.
func listed(p *chatPage) []model.MessageID {
	var out []model.MessageID
	for _, m := range p.messages {
		out = append(out, m.Key.MessageID)
	}
	return out
}

// openList opens the list of pinned messages by the bar's button.
func (c *chatActions) openList(p *chatPage) *chatPage {
	c.t.Helper()
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(p.chat)) > 1 })
	c.click(c.app.catalog().T("pinned.all"), pointer.ButtonPrimary)
	c.wait("the list", func() bool { return p.pinnedList.open() && len(p.pinnedList.page.messages) > 0 })
	return p.pinnedList.page
}

func TestPinnedList(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", pinnedListFlow) }

// The bar opens the list of what is pinned: a message of it is shown in the
// chat or unpinned, and with the last of them the list goes.
func pinnedListFlow(t *testing.T) {
	c := newChatActions(t)
	p, l := c.app.history, c.app.catalog()
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(2)) > 1 })
	hoverLabel(t, c.router, l.T("pinned.all"))
	c.shot("pinned-bar")
	all := p.pinnedIDs(2)
	list := c.openList(p)
	if got := listed(list); !slices.Equal(got, all) {
		t.Fatalf("the list has %v, pinned are %v", got, all)
	}
	if !c.has("4 закреплённых сообщения") || c.app.history.top() != list || list.pinnedHeight(*c.gtx, list.chat) != 0 {
		t.Fatal("the list is not open over the chat")
	}
	hoverLabel(t, c.router, "Открепить все 4 сообщения")
	c.shot("pinned-list")

	// Of a message: shown in the chat, which the list makes way for.
	m := list.messages[1]
	actions := list.menuActions(m)
	if !slices.Contains(actions, actionJournalShow) || !slices.Contains(actions, actionUnpin) || slices.Contains(actions, actionReply) || slices.Contains(actions, actionPin) {
		t.Fatal("the menu of a pinned message has", actions)
	}
	list.menuDo(*c.gtx, actionJournalShow, m, l)
	c.wait("the chat", func() bool { return !p.pinnedList.open() && p.messageIndex(m.Key.MessageID) >= 0 })
	if p.tint.id != m.Key.MessageID {
		t.Fatal("the chat is not at the message")
	}

	// Searched, it finds what is pinned alone.
	list = c.openList(p)
	page, err := c.app.store.(model.ChatSearcher).SearchChat(t.Context(), list.chat, "Сообщение", "", 50)
	if err != nil || slices.ContainsFunc(page.Messages, func(m model.Message) bool { return !slices.Contains(all, m.Key.MessageID) }) {
		t.Fatal("search in the list", err, len(page.Messages))
	}

	// One unpinned, and undone.
	list.menuDo(*c.gtx, actionUnpin, m, l)
	c.wait("the message to go", func() bool { return !slices.Contains(listed(list), m.Key.MessageID) })
	c.shot("pinned-list-undo")
	c.undo()
	c.wait("the message to come back", func() bool { return slices.Equal(listed(list), all) })

	// Escape goes back to the chat.
	c.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	c.frame()
	c.frame()
	if p.pinnedList.open() || p.chat != 2 {
		t.Fatal("Escape does not go back to the chat")
	}
	c.openList(p)
	c.click("Открепить все 4 сообщения", pointer.ButtonPrimary)
	c.wait("the list to close", func() bool { return !p.pinnedList.open() })
	if len(p.pinnedIDs(2)) != 0 {
		t.Fatal("all unpinned, some are left")
	}
	c.undo()
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(2)) == 4 })

	// The account cannot unpin in a channel of others: it hides the bar.
	c.app.open(chatPick{ID: 4})
	c.wait("the channel", func() bool { return p.chat == 4 && len(p.messages) > 0 })
	c.openList(p)
	c.shot("pinned-list-channel")
	c.click(l.T("pinned.hide"), pointer.ButtonPrimary)
	c.wait("the list to close", func() bool { return !p.pinnedList.open() && len(p.pinnedIDs(4)) == 0 })
	c.undo()
	c.wait("the bar", func() bool { return len(p.pinnedIDs(4)) == 4 })
}

// A right click on the bar goes to the next pinned message, and from the
// latest to the oldest.
func TestPinnedBarNext(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	c.wait("the pinned", func() bool { return len(p.pinnedIDs(2)) > 1 })
	all := p.pinnedIDs(2)
	title := "Закреплённое сообщение"
	for i, want := range all[:3] {
		c.click(title, pointer.ButtonSecondary)
		title = "Закреплённое сообщение #" + strconv.Itoa(i+1)
		c.wait("the message", func() bool { return p.messageIndex(want) >= 0 && p.tint.id == want })
		c.wait("the bar to show it", func() bool {
			shown, _ := pinnedShown(all, p.pinned.bottom, p.pinned.clicked)
			return shown == want
		})
	}
}

func TestPinSelected(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", pinSelectedFlow) }

// Several selected are pinned after one question, with one notification for
// them all, and unpinned together.
func pinSelectedFlow(t *testing.T) {
	c := newChatActions(t)
	c.app.open(chatPick{ID: 3})
	p, l := c.app.history, c.app.catalog()
	store := &pinning{Store: c.app.store.(*mockstore.Store)}
	p.source = store
	c.wait("the group", func() bool { return p.chat == 3 && len(p.pinnedIDs(3)) > 1 })
	before := p.pinnedIDs(3)
	var picked []model.MessageID
	for _, m := range slices.Backward(p.messages) {
		if len(picked) < 3 && p.pinnable(messageParts(m)) != 0 {
			picked = append(picked, m.Key.MessageID)
			p.selection.setRow(m.Key.MessageID, true)
		}
	}
	slices.Sort(picked)
	m, _ := store.LookupMessage(3, picked[0])
	if got := p.menuActions(m); !slices.Contains(got, actionPinSelected) || slices.Contains(got, actionUnpinSelected) || slices.Contains(got, actionPin) {
		t.Fatal("the menu of those selected has", got)
	}
	p.menuDo(*c.gtx, actionPinSelected, m, l)
	c.wait("the question", p.pinning.modal.Entered)
	c.shot("pin-selected")
	c.click(l.T("menu.pin"), pointer.ButtonPrimary)
	c.wait("the pins", func() bool { return !p.pinning.modal.Shown() })
	if !slices.Equal(store.options, []model.PinOptions{{}}) || p.selectionCount() != 0 {
		t.Fatalf("pinned with %+v, %d still selected", store.options, p.selectionCount())
	}
	// The queue tells in the bar how many are left, and the wait Telegram
	// asked for.
	store.left = model.PinsLeft{Pin: 2}
	c.frame()
	if !c.has("Закрепляю, осталось 2") {
		t.Fatal("the bar does not tell how many are left")
	}
	store.left.Until = c.gtx.Now.Add(37 * time.Second)
	c.shot("pin-queue-wait")
	if !c.has("Telegram просит подождать 37 секунд, осталось 2") {
		t.Fatal("the bar does not tell of the wait")
	}
	c.openList(p)
	c.shot("pin-queue-list")
	p.closeEdits()
	store.left = model.PinsLeft{}
	for _, id := range picked {
		if !slices.Contains(p.pinnedIDs(3), id) {
			t.Fatal("not pinned", id)
		}
		p.selection.setRow(id, true)
	}
	p.menuDo(*c.gtx, actionUnpinSelected, m, l)
	c.frame()
	if got := p.pinnedIDs(3); !slices.Equal(got, before) {
		t.Fatal("unpinned, left are", got)
	}
	// Too many, as in Telegram Desktop.
	p.clearSelection()
	for _, m := range p.messages[len(p.messages)-maxPinSelection-1:] {
		p.selection.setRow(m.Key.MessageID, true)
	}
	if pin, _ := p.pinSelection(); len(pin) != 0 {
		t.Fatal("more than can be pinned at once are offered:", len(pin))
	}
}

func TestPinnedOfTopic(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", pinnedOfTopicFlow) }

// A topic has a bar and a list of its own.
func pinnedOfTopicFlow(t *testing.T) {
	c := newChatActions(t)
	c.app.open(chatPick{ID: mockstore.DemoForum})
	c.frame()
	forum, _ := c.app.selectedChat()
	topics := c.app.store.(model.ForumSource).Topics(forum.ID).Topics
	c.app.openTopic(forum, topics[2])
	p, l := c.app.comments, c.app.catalog()
	c.wait("the topic", func() bool { return len(p.messages) > 0 })
	c.shot("pinned-topic")
	list := c.openList(p)
	if got := listed(list); !slices.Equal(got, p.pinnedIDs(p.chat)) || len(got) != 2 {
		t.Fatal("the topic's list has", got)
	}
	c.shot("pinned-topic-list")
	c.click("Открепить все 2 сообщения", pointer.ButtonPrimary)
	c.wait("the list to close", func() bool { return !p.pinnedList.open() && c.app.thread != nil })
	c.commit()
	c.wait("the pins to go", func() bool { return len(p.pinnedIDs(p.chat)) == 0 })

	// What is pinned in it is the topic's.
	i := slices.IndexFunc(p.messages, func(m model.Message) bool { return slices.Contains(p.menuActions(m), actionPin) })
	if i < 0 {
		t.Fatal("no message of the topic can be pinned")
	}
	m := p.messages[i]
	p.menuDo(*c.gtx, actionPin, m, l)
	c.wait("the question", p.pinning.modal.Entered)
	c.click(l.T("menu.pin"), pointer.ButtonPrimary)
	c.wait("the pin", func() bool { return slices.Equal(p.pinnedIDs(p.chat), []model.MessageID{m.Key.MessageID}) })

	// Another topic keeps its own, and the comments to a post have none.
	c.app.closeComments()
	c.app.openTopic(forum, topics[3])
	c.wait("the other topic", func() bool { return len(p.messages) > 0 && len(p.pinnedIDs(p.chat)) == 2 })
	p.topic = false
	if p.pinnedIDs(p.chat) != nil || p.unpinner() != nil {
		t.Fatal("the comments to a post have pinned messages")
	}
}

// keyStore has a pinned message with one button.
type keyStore struct{ *mockstore.Store }

func (s keyStore) LookupMessage(chat int64, id model.MessageID) (model.Message, model.LookupState) {
	m, state := s.Store.LookupMessage(chat, id)
	m.Buttons = [][]model.MessageButton{{{Kind: "url", Text: "Открыть приложение", URL: "https://telegram.org"}}}
	return m, state
}

func (s keyStore) PinnedMessages(int64) []model.MessageID { return []model.MessageID{35} }

func TestPinnedKey(t *testing.T) { renderingWith(t, "FOLDER_MENU_PNG_DIR", pinnedKeyFlow) }

// The only button of a pinned message is in the bar, and does what it does
// under the message.
func pinnedKeyFlow(t *testing.T) {
	c := newChatActions(t)
	p := c.app.history
	c.wait("the chat", func() bool { return len(p.messages) > 0 })
	p.source = keyStore{c.app.store.(*mockstore.Store)}
	c.frame()
	if p.messageIndex(35) >= 0 {
		p.messages = slices.DeleteFunc(p.messages, func(m model.Message) bool { return m.Key.MessageID == 35 })
	}
	c.frame()
	hoverLabel(t, c.router, "Открыть приложение")
	c.shot("pinned-key")
	c.click("Открыть приложение", pointer.ButtonPrimary)
	c.frame()
	if p.link != "https://telegram.org" {
		t.Fatalf("the button in the bar asks to open %q", p.link)
	}
}

// TestRenderPinnedPhone saves the bar and the list in a phone's window, dark:
// FOLDER_MENU_PNG_DIR.
func TestRenderPinnedPhone(t *testing.T) { rendering(t, pinnedPhoneRender) }

func pinnedPhoneRender(t *testing.T) {
	dir := os.Getenv("FOLDER_MENU_PNG_DIR")
	if dir == "" {
		t.Skip("FOLDER_MENU_PNG_DIR is not set")
	}
	h := newColumnHarness(t, phoneSize)
	h.dark = true
	save := func(name string) {
		t.Helper()
		h.frames(40)
		img, err := renderSnapshot(&h.ops, h.size)
		if err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	h.a.open(chatPick{ID: 2})
	save("pinned-bar-phone")
	h.a.history.openPinnedList(240)
	save("pinned-list-phone")
}
