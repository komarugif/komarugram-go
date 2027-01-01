// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"strings"
	"testing"
	"time"

	"gio-mw/widget/button"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/motion"
)

// TestRenderCommentsHead saves the header of the comments page, for looking
// at it: COMMENTS_PNG=/tmp/comments.png.
func TestRenderCommentsHead(t *testing.T) { rendering(t, commentsHeadRender) }

func commentsHeadRender(t *testing.T) {
	path := os.Getenv("COMMENTS_PNG")
	if path == "" {
		t.Skip("set COMMENTS_PNG to a file")
	}
	head := chatHead{back: button.Text(), title: "9 комментариев", subtitle: "Новости Go"}
	l := localization.For("ru")
	renderFrames(t, image.Pt(500, 200), path, func(gtx layout.Context) {
		layoutChatPageHead(gtx, model.Chat{ID: 1, Title: "x"}, l, nil, nil, &head, nil, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}, nil, nil)
	})
	// The same back button before a chat avatar keeps the comments' gap.
	back := button.Text()
	renderFrames(t, image.Pt(500, 200), path+".chat.png", func(gtx layout.Context) {
		layoutChatPage(gtx, model.Chat{ID: 2, Title: "Анна Смирнова", Kind: model.KindUser}, l, avatar, nil, back, func(gtx layout.Context) layout.Dimensions {
			return layout.Dimensions{Size: gtx.Constraints.Max}
		}, nil)
	})
	w := &appwindow.Window{Motion: motion.Unwatched()}
	t.Cleanup(w.Motion.Close)
	store := mockstore.New(time.Now(), 0)
	a := New(w, store, Services{})
	t.Cleanup(a.Close)
	a.selected = 4 // News channel.
	a.openComments(model.Message{
		Key: model.MessageKey{ChatID: a.selected, MessageID: 2000}, Date: time.Now(), Post: true,
		Text: "Заметка из канала\n\n" + strings.Repeat("У длинного поста может быть несколько абзацев. Его обсуждение начинается под самим постом.\n\n", 4),
	})
	draw := func(gtx layout.Context) {
		a.images.BeginFrame()
		a.comments.media.BeginFrame()
		a.layoutComments(gtx, l)
		a.comments.media.EndFrame()
		a.images.EndFrame()
	}
	renderFrames(t, image.Pt(620, 660), path+".empty.png", draw)
	a.comments.chatMenu.open = true
	renderFrames(t, image.Pt(620, 660), path+".menu.png", draw)
	a.comments.chatMenu.open = false
	a.closeComments()
	a.selected = mockstore.DemoForum
	forum, _ := a.selectedChat()
	a.openTopic(forum, store.Topics(forum.ID).Topics[0])
	renderFrames(t, image.Pt(620, 660), path+".topic.png", draw)
	a.comments.chatMenu.open = true
	renderFrames(t, image.Pt(620, 660), path+".topic-menu.png", draw)
}

// The header of a post's comments and of a topic has a menu, of what is of
// the thread: its beginning, which the history goes to. The pages over a chat
// have none.
func TestThreadMenu(t *testing.T) {
	for _, topic := range []bool{false, true} {
		h := newColumnHarness(t, phoneSize)
		if topic {
			h.a.open(chatPick{ID: mockstore.DemoForum})
			h.frames(5)
			forum, _ := h.a.selectedChat()
			h.a.openTopic(forum, h.a.store.(model.ForumSource).Topics(forum.ID).Topics[0])
		} else {
			h.a.open(chatPick{ID: 4})
			h.frames(5)
			for _, m := range h.a.store.(model.ConversationStore).History(4).Messages {
				if m.Comments > 0 {
					h.a.openComments(m)
				}
			}
		}
		p := h.a.comments
		waitFor(t, "the thread", h.frame, func() bool { return h.a.thread != nil && p.restored && len(p.messages) > 0 })
		h.frames(40)
		l := h.a.catalog()
		if got := p.chatMenuActions(); len(got) != 1 || got[0] != chatMenuBeginning {
			t.Fatalf("topic %t: the menu has %v", topic, got)
		}
		h.tap(l.T("chat_menu.more"))
		h.frames(30)
		if !p.chatMenu.open {
			t.Fatalf("topic %t: the button did not open the menu", topic)
		}
		h.escape()
		h.frames(30)
		if p.chatMenu.open || h.a.thread == nil {
			t.Fatalf("topic %t: Escape closed the menu: %t, and left the thread: %t", topic, !p.chatMenu.open, h.a.thread == nil)
		}
		p.list.Position.BeforeEnd = false
		h.frames(3)
		h.tap(l.T("chat_menu.more"))
		h.frames(30)
		h.tap(l.T("chat_menu.beginning"))
		h.frames(60)
		if pos := p.list.Position; pos.First != 0 || p.heights.Total() > int64(p.viewHeight) && pos.Offset != 0 {
			t.Errorf("topic %t: the beginning is at %d+%d", topic, pos.First, pos.Offset)
		}

		// With its items hidden in the settings the button is not there; the
		// bar of a topic's pinned messages has one of the same name.
		if err := h.a.store.(model.MessageUnpinner).UnpinMessages(t.Context(), p.chat, nil); err != nil {
			t.Fatal(err)
		}
		p.menus = func() preferences.Menus {
			return preferences.Menus{menuChatHeader: {Hidden: []string{chatHeaderActionID(chatMenuBeginning)}}}
		}
		h.frames(3)
		if h.shows(l.T("chat_menu.more")) {
			t.Errorf("topic %t: a button opens an empty menu", topic)
		}
	}
}

func TestEmptyCommentsNoticeUsesHistorySpace(t *testing.T) {
	h := newMenuHarness(t, nil)
	p := h.page
	history := &h.store.benchmarkHistory.h
	root, reply := history.Messages[0], history.Messages[1]
	normalTail := p.tail

	p.thread = true
	history.ThreadRoot, history.Counted = root.Key.MessageID, true
	history.Messages = []model.Message{root}
	history.Revision++
	h.frames(3)
	if p.tail <= normalTail {
		t.Fatal("the empty discussion did not reserve room under its post")
	}
	if measured := p.measures[root.Key.MessageID]; int64(measured.HeightPx+p.tail) != p.heights.Total() {
		t.Fatal("the notice's height was not kept separate from the post's height")
	}

	history.Messages = append(history.Messages, reply)
	history.Count++
	history.Revision++
	h.frames(3)
	if p.tail != normalTail {
		t.Fatal("the notice stayed after the first comment arrived")
	}
}

// TestCommentsBarOpens clicks the comments bar of a channel post.
func TestCommentsBarOpens(t *testing.T) {
	h := newMenuHarness(t, func(_ *menuStore, messages []model.Message) {
		for i := range messages {
			messages[i].Post, messages[i].SenderName = true, ""
		}
		messages[4].CommentsOpen, messages[4].Comments = true, 3
	})
	var opened []model.Message
	h.page.openComments = func(m model.Message) { opened = append(opened, m) }
	h.frames(2)
	if r := h.page.rows[5]; r == nil {
		t.Fatal("post 5 is not shown")
	}
	// The bar is the bottom of the post's bubble.
	at := h.messageAt(5)
	for y := at.Y; y < at.Y+80 && len(opened) == 0; y += 4 {
		h.press(pointer.ButtonPrimary, f32.Pt(100, y))
	}
	if len(opened) != 1 || opened[0].Key.MessageID != 5 {
		t.Fatalf("opened %+v", opened)
	}
	// Posts without a discussion have no bar.
	for y := h.messageAt(4).Y - 30; y < h.messageAt(4).Y+30; y += 4 {
		h.press(pointer.ButtonPrimary, f32.Pt(100, y))
	}
	if len(opened) != 1 {
		t.Fatalf("a post without comments opened them: %+v", opened)
	}
}

// TestThreadRootNotQuoted checks that in a thread a reply to its root
// quotes nothing, while a reply to another message there still does.
func TestThreadRootNotQuoted(t *testing.T) {
	h := newMenuHarness(t, func(_ *menuStore, messages []model.Message) {
		messages[2].ReplyToMessageID = 1
		messages[3].ReplyToMessageID = 2
	})
	h.store.benchmarkHistory.h.ThreadRoot = 1
	h.store.benchmarkHistory.h.Revision++
	h.frames(3)
	p := h.page
	height := func(id model.MessageID) int64 {
		for i, m := range p.messages {
			if m.Key.MessageID == id {
				return p.heights.Prefix(i+1) - p.heights.Prefix(i)
			}
		}
		t.Fatalf("message %d not shown", id)
		return 0
	}
	plain, toRoot, toComment := height(5), height(3), height(4)
	if toRoot != plain {
		t.Errorf("a reply to the root is %d high, a plain message %d: it quotes the root", toRoot, plain)
	}
	if toComment <= plain {
		t.Errorf("a reply to a comment is %d high, a plain message %d: it lost its quote", toComment, plain)
	}
}
