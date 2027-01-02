// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/widget/button"

	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// pinnedListBar is the height of the button under the list of pinned
// messages, where a chat has its message field.
const pinnedListBar = unit.Dp(52)

// pinnedListView is the list of the pinned messages of a chat or a topic,
// open over it as Telegram Desktop's pinned section is: a page of its own,
// whose history the store makes of them (model.PinnedListSource), with a
// button that unpins them all, or hides them where the account may not.
type pinnedListView struct {
	overlayView
	// chat is the store's chat of the list, and paper the one whose
	// wallpaper is behind it.
	chat, paper int64
	all         surface
	// goTo is a message to show in the chat, once this frame is over: the
	// page is left for it.
	goTo model.MessageID
}

// openPinnedList opens the list at the pinned message at.
func (p *chatPage) openPinnedList(at model.MessageID) {
	s, ok := p.source.(model.PinnedListSource)
	if !ok || p.newPinnedPage == nil {
		return
	}
	p.closeEdits()
	chat := s.OpenPinnedList(p.chat, at)
	if chat == 0 {
		return
	}
	v := &p.pinnedList
	if v.page == nil {
		v.page = p.newPinnedPage()
		v.page.overChat, v.page.pins = p, v
		v.page.overlayEmpty, v.page.overlayFailed = "pinned.none", "pinned.list_failed"
		v.back, v.clear = button.Text(), func() {}
	}
	v.active, v.chat, v.paper, v.goTo = true, chat, p.chat, 0
	if p.topic && p.topicForum != 0 {
		v.paper = p.topicForum
	}
	if at != 0 {
		v.page.tint = messageTint{chat: chat, id: at}
		v.page.glide = &historyGlide{chat: chat, id: at, placed: true}
	}
	p.invalidate()
}

func (v *pinnedListView) close() {
	if !v.open() {
		return
	}
	p := v.page
	p.closeEdits()
	p.closeChatSearch()
	p.closeMenu()
	p.clearSelection()
	p.dropLeaving()
	v.overlayView.close()
	if w, ok := p.source.(model.ChatWatcher); ok {
		w.WatchChat(p, 0)
	}
	v.goTo = 0
}

// layoutPinnedList draws the list in place of the page of chat c, when it is
// open; false when it is not, or was just closed: with the last message
// unpinned, or all of them hidden, there is nothing to list.
func (p *chatPage) layoutPinnedList(gtx layout.Context, c model.Chat, l localization.Catalog) bool {
	v := &p.pinnedList
	if !v.open() {
		return false
	}
	pinned := p.pinnedIDs(p.chat)
	if p.chat != c.ID || clickedAway(gtx, v.back) || len(pinned) == 0 {
		v.close()
		return false
	}
	if id := v.goTo; id != 0 {
		v.close()
		p.jumpTo(id)
		return false
	}
	v.layingOut = true
	may := v.page.unpinner() != nil
	if v.all.Clicked(gtx) {
		if may {
			v.page.unpin(nil, l)
		} else {
			p.hidePinned(p.chat, l)
		}
	}
	count := len(pinned)
	if s, ok := p.source.(musicHistorySource); ok {
		if h, _ := s.HistorySince(v.chat, v.page.revision); h.Counted {
			count = max(h.Count, 1)
		}
	}
	list := c
	list.ID, list.ReadOutbox = v.chat, max(c.ReadOutbox, p.readOutbox)
	head := chatHead{back: v.back, title: l.Count("pinned.list", count, nil), subtitle: l.ChatTitle(c)}
	if left := p.pinsLeft(gtx, p.chat, l); left != "" {
		head.subtitle = left
	}
	layoutChatPageHead(gtx, list, l, nil, nil, &head, nil, func(gtx layout.Context) layout.Dimensions {
		size, bar := gtx.Constraints.Max, gtx.Dp(pinnedListBar)
		page := gtx
		page.Constraints = layout.Exact(image.Pt(size.X, max(size.Y-bar, 0)))
		v.page.Layout(page, list, l, p.animated)
		// What is told of the page is over the button too.
		v.page.toastLift += bar
		text := l.T("pinned.hide")
		if may {
			text = l.Count("pinned.unpin_all", count, nil)
		}
		offset(gtx, image.Pt(0, size.Y-bar), func(gtx layout.Context) layout.Dimensions {
			return pinnedListButton(gtx, &v.all, image.Pt(size.X, bar), text)
		})
		return layout.Dimensions{Size: size}
	}, v.page, nil)
	v.layingOut = false
	return true
}

// pinnedListButton is the button under the list, as wide as it is.
func pinnedListButton(gtx layout.Context, s *surface, size image.Point, text string) layout.Dimensions {
	sc := scheme(gtx)
	gtx.Constraints = layout.Exact(size)
	fillWindowSurface(gtx, sc.Surface.Color, size)
	dims := s.Layout(gtx, size, surfaceStyle{content: sc.Primary.Color, button: text}, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			gtx.Constraints.Max.X = max(gtx.Constraints.Max.X-2*gtx.Dp(16), 0)
			return label(gtx, text, token.TypestyleLabelLarge, sc.Primary.Color, 1)
		})
	})
	fillRect(gtx, sc.OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
	return dims
}

// followReply goes to the message another one replies to: in the chat, from
// the list of pinned messages, which does not have it.
func (p *chatPage) followReply(id model.MessageID) {
	if p.pins != nil && p.messageIndex(id) < 0 {
		p.pins.goTo = id
	} else {
		p.jumpPending = id
	}
	p.invalidate()
}

// showsPins reports whether the page is of a chat or a topic that has pinned
// messages, or is the list of them.
func (p *chatPage) showsPins() bool {
	switch {
	case p.pins != nil || p.topic:
		return true
	case p.overChat != nil || p.queue != nil || p.templates != nil:
		return false
	}
	return !p.thread && p.threadRoot == 0
}
