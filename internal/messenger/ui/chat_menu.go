// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// chatMenuAction is an item of the menu of a chat's header.
type chatMenuAction int

// The items, in the order Telegram Desktop's menu of a chat has the ones
// that change nothing (window_peer_menu.cpp, Filler::fillHistoryActions),
// with AyuGram's "Jump to beginning".
const (
	chatMenuSearch chatMenuAction = iota
	chatMenuInfo
	chatMenuManage
	chatMenuJournal
	chatMenuStatistics
	// chatMenuTheme is Telegram Desktop's Change Colors: the chat's theme.
	chatMenuTheme
	chatMenuBeginning
	chatMenuFiltered
	chatMenuLeave
	chatMenuRemoveNews
	// chatMenuRemoveChats moves the channel's subscription into News:
	// Telegram Desktop's "Remove from Chats".
	chatMenuRemoveChats
	// chatMenuTranslate shows the translation bar the user hid: Telegram
	// Desktop's Translate (Filler::addTranslate).
	chatMenuTranslate
	// chatMenuGift is Telegram Desktop's Send a Gift (Filler::addSendGift),
	// which its profile's menu has.
	chatMenuGift
	// chatMenuBoosts shows an admin who boosts the chat, and chatMenuBoost
	// boosts it: Telegram Desktop's Boosts and Boost Channel.
	chatMenuBoosts
	chatMenuBoost
	// chatMenuClear is Telegram Desktop's Clear history, chatMenuDelete its
	// Delete chat, or a basic group's Delete and leave.
	chatMenuClear
	chatMenuDelete
	chatMenuSilent
	chatMenuAutoDelete
	chatMenuActions
	// Private actions stay out of the cloud menu customization catalog.
	chatMenuKey
	chatMenuTimer
	chatMenuPin
	chatMenuCount
)

// headButton is the size of a button of the header.
const headButton = 40

// chatMenu is the menu the header's button opens, and the header's
// buttons.
type chatMenu struct {
	menu  contextMenu
	open  bool
	rect  image.Rectangle
	items [chatMenuCount]surface
	// search and more are the header's buttons; dismiss takes clicks around
	// the open menu.
	search, more surface
	dismiss      byte
}

// chatMenuActions are the items the menu of the open chat offers.
func (p *chatPage) chatMenuActions() []chatMenuAction {
	if p.secret != nil && !p.secret.state.Ready {
		return []chatMenuAction{chatMenuSearch, chatMenuDelete}
	}
	if p.secret != nil {
		return []chatMenuAction{chatMenuSearch, chatMenuKey, chatMenuTimer, chatMenuSilent, chatMenuPin, chatMenuClear, chatMenuDelete}
	}
	if p.thread {
		return p.threadMenuActions()
	}
	var out []chatMenuAction
	if p.canSearchChat() {
		out = append(out, chatMenuSearch)
	}
	out = append(out, chatMenuInfo)
	if p.composer != nil && p.composer.source != nil && p.kind != model.KindSaved && p.composer.permissions(p.chat).Any(model.SendText|model.SendAttachments) {
		out = append(out, chatMenuSilent)
	}
	if source, ok := p.source.(historyTimerStore); ok && p.threadRoot == 0 && source.CanSetHistoryTimer(p.chat) {
		out = append(out, chatMenuAutoDelete)
	}
	if p.threadRoot == 0 && canManage(p.source, p.chat, p.kind) {
		out = append(out, chatMenuManage)
	}
	if p.canJournal() {
		out = append(out, chatMenuJournal)
	}
	if p.stats != nil && (p.kind == model.KindChannel || p.kind == model.KindGroup) && p.threadRoot == 0 && p.overChat == nil && p.stats.store.StatsAvailable(p.chat) {
		out = append(out, chatMenuStatistics)
	}
	if p.boosts != nil && p.threadRoot == 0 && p.overChat == nil && p.boosts.available(p.chat) {
		out = append(out, chatMenuBoosts)
	}
	if p.appearance != nil && p.appearance.source != nil && p.threadRoot == 0 {
		out = append(out, chatMenuTheme)
	}
	if p.takesGifts() {
		out = append(out, chatMenuGift)
	}
	if p.boosts != nil && p.threadRoot == 0 && p.overChat == nil && p.boosts.offered(p.chat) {
		out = append(out, chatMenuBoost)
	}
	if _, ok := p.source.(model.MessageRevealer); ok && p.threadRoot == 0 {
		out = append(out, chatMenuBeginning)
	}
	if p.filtered > 0 {
		out = append(out, chatMenuFiltered)
	}
	if p.chatTranslateRestorable() {
		out = append(out, chatMenuTranslate)
	}
	if s := p.membershipSource(); s != nil {
		m := s.Membership(p.chat)
		if m.InNews && p.newsMembershipAvailable(m) {
			out = append(out, chatMenuRemoveNews)
		}
		if p.chatToNewsAvailable(m) {
			out = append(out, chatMenuRemoveChats)
		}
	}
	can := p.removals()
	if can.Clear {
		out = append(out, chatMenuClear)
	}
	if can.Delete {
		out = append(out, chatMenuDelete)
	}
	if can.Leave {
		out = append(out, chatMenuLeave)
	}
	return arrangeMenu(p.menus, menuChatHeader, out, chatHeaderActionID)
}

// threadMenuActions are those of a topic or of a post's comments: what is of
// the thread itself, the rest being its chat's.
func (p *chatPage) threadMenuActions() []chatMenuAction {
	out := []chatMenuAction{chatMenuBeginning}
	if p.filtered > 0 {
		out = append(out, chatMenuFiltered)
	}
	if p.chatTranslateRestorable() {
		out = append(out, chatMenuTranslate)
	}
	return arrangeMenu(p.menus, menuChatHeader, out, chatHeaderActionID)
}

func (p *chatPage) chatMenuLabel(a chatMenuAction, l localization.Catalog) string {
	if p.secret != nil {
		switch a {
		case chatMenuPin:
			if p.secret.chat.Pinned {
				return l.T("chat_row.unpin")
			}
			return l.T("chat_row.pin")
		case chatMenuKey:
			return l.T("secret_chat.key_title")
		case chatMenuTimer:
			return l.T("secret_chat.timer")
		case chatMenuClear:
			return l.T("secret_chat.flush")
		case chatMenuDelete:
			if p.secret.state.State == secretchat.Closed {
				return l.T("secret_chat.remove")
			}
			return l.T("secret_chat.discard")
		}
	}
	switch a {
	case chatMenuAutoDelete:
		return l.T("chat_menu.auto_delete")
	case chatMenuSilent:
		if p.composer != nil && p.composer.drafts[p.chat] != nil && p.composer.drafts[p.chat].silent {
			return l.T("composer.with_sound")
		}
		return l.T("composer.silent_next")
	case chatMenuRemoveNews:
		return l.T("news.remove_channel")
	case chatMenuRemoveChats:
		return l.T("news.remove_from_chats")
	case chatMenuClear:
		return l.T("removal.clear")
	case chatMenuDelete, chatMenuLeave:
		return removalLabel(p.kind, a == chatMenuLeave, l)
	case chatMenuSearch:
		return l.T("chat_menu.search")
	case chatMenuJournal:
		return l.T("journal.menu")
	case chatMenuManage:
		return l.T("manage.title")
	case chatMenuStatistics:
		return l.T("stats.title")
	case chatMenuBoosts:
		return l.T("boost.title")
	case chatMenuBoost:
		return l.T(boostKey("boost.give", p.kind))
	case chatMenuInfo:
		switch p.kind {
		case model.KindGroup:
			return l.T("chat_menu.group")
		case model.KindChannel:
			return l.T("chat_menu.channel")
		}
		return l.T("chat_menu.profile")
	case chatMenuTheme:
		return l.T("chat_theme.title")
	case chatMenuTranslate:
		return l.T("menu.translate")
	case chatMenuGift:
		return l.T("gift_send.title")
	case chatMenuBeginning:
		return l.T("chat_menu.beginning")
	case chatMenuFiltered:
		if p.showFiltered[p.chat] {
			return l.T("chat_menu.hide_filtered")
		}
		return l.T("chat_menu.show_filtered")
	}
	return ""
}

func chatMenuIcon(a chatMenuAction) wdk.IconWidget {
	switch a {
	case chatMenuPin:
		return iconPinMenu
	case chatMenuSilent:
		return iconNotificationsOff
	case chatMenuAutoDelete:
		return iconHistory
	case chatMenuKey:
		return iconSecretKey
	case chatMenuTimer:
		return iconHistory
	case chatMenuRemoveNews, chatMenuRemoveChats:
		return iconClose
	case chatMenuClear:
		return iconClearHistory
	case chatMenuDelete:
		return iconDelete
	case chatMenuLeave:
		return iconLogOut
	case chatMenuSearch:
		return iconSearch
	case chatMenuJournal:
		return iconJournal
	case chatMenuManage:
		return iconEdit
	case chatMenuStatistics:
		return iconStatistics
	case chatMenuBoosts, chatMenuBoost:
		return iconBoost
	case chatMenuInfo:
		return iconInfo
	case chatMenuFiltered:
		return iconFilter
	case chatMenuTheme:
		return iconPalette
	case chatMenuTranslate:
		return iconTranslate
	case chatMenuGift:
		return iconGift
	}
	return iconToTop
}

// headActionsWidth is how much of the header's end its buttons take.
func (p *chatPage) headActionsWidth(gtx layout.Context) int {
	if p.secret != nil {
		if !p.secret.hasKey() {
			return gtx.Dp(headButton)
		}
		return 2 * gtx.Dp(headButton)
	}
	n := 0
	if p.hasHeadMenu() {
		n++
	}
	if p.canSearchChat() {
		n++
	}
	return n * gtx.Dp(headButton)
}

// hasHeadMenu tells whether the header has the menu's button: a thread's
// has none once the settings hide all it would show, and that of a page over
// the chat, as a message's edits, has none.
func (p *chatPage) hasHeadMenu() bool {
	return p.overChat == nil && (!p.thread || len(p.chatMenuActions()) > 0)
}

// layoutHeadActions draws the header's buttons, search and the menu, at
// its end, right to x, and takes their clicks.
func (p *chatPage) layoutHeadActions(gtx layout.Context, header image.Point, x int, l localization.Catalog) {
	m, menu := &p.chatMenu, p.hasHeadMenu()
	if m.search.Clicked(gtx) {
		p.openChatSearch(gtx)
	}
	if m.more.Clicked(gtx) && menu {
		m.open = !m.open
	}
	sc := scheme(gtx)
	button := gtx.Dp(headButton)
	draw := func(s *surface, icon wdk.IconWidget, name string) {
		x -= button
		offset(gtx, image.Pt(x, (header.Y-button)/2), func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(button, button)
			style := surfaceStyle{radius: button / 2, content: sc.Surface.OnColor, button: name}
			return s.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
				px := gtx.Dp(24)
				return offset(gtx, image.Pt((button-px)/2, (button-px)/2), func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
						return icon(gtx, sc.SurfaceVariant.OnColor)
					})
				})
			})
		})
	}
	if menu {
		draw(&m.more, iconMore, l.T("chat_menu.more"))
	}
	if p.secret != nil && p.secret.hasKey() {
		draw(&p.secret.key, iconSecretKey, l.T("secret_chat.key_title"))
	}
	if p.canSearchChat() && p.secret == nil {
		draw(&m.search, iconSearch, l.T("chat_menu.search"))
	}
	if !menu {
		return
	}
	// The menu opens under its button.
	actions := p.chatMenuActions()
	width := min(gtx.Dp(menuWidth), header.X-gtx.Dp(16))
	height := 2*gtx.Dp(menuPadding) + len(actions)*gtx.Dp(menuItemHeight)
	right := x + 2*button - gtx.Dp(4)
	if !p.canSearchChat() {
		right = x + button - gtx.Dp(4)
	}
	m.rect = image.Rect(right-width, header.Y-gtx.Dp(4), right, header.Y-gtx.Dp(4)+height)
}

// chatMenuUpdate does what was chosen in the header's menu.
func (p *chatPage) chatMenuUpdate(gtx layout.Context) {
	m := &p.chatMenu
	if !m.open {
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press})
		if !ok {
			break
		}
		if _, ok := ev.(pointer.Event); ok {
			m.open = false
		}
	}
	for m.open {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			m.open = false
		}
	}
	for _, a := range p.chatMenuActions() {
		if !m.items[a].Clicked(gtx) {
			continue
		}
		m.open = false
		if a == chatMenuSilent {
			d := p.composer.draft(p.chat)
			d.silent = !d.silent
			gtx.Execute(op.InvalidateCmd{})
			return
		}
		if a == chatMenuAutoDelete {
			p.historyTimer.open(p.chat)
			gtx.Execute(op.InvalidateCmd{})
			return
		}
		if s := p.secret; s != nil {
			switch a {
			case chatMenuPin:
				s.togglePin()
			case chatMenuSearch:
				p.openChatSearch(gtx)
			case chatMenuKey:
				s.showKey()
			case chatMenuTimer:
				s.screen = "timer"
			case chatMenuClear:
				s.screen = "flush"
			case chatMenuDelete:
				s.screen = "discard"
				if s.state.State == secretchat.Closed {
					s.screen = "remove"
				}
			}
			gtx.Execute(op.InvalidateCmd{})
			return
		}
		switch a {
		case chatMenuRemoveNews:
			p.startMembership(p.chat, membershipRemoveNews)
		case chatMenuRemoveChats:
			p.startMembership(p.chat, membershipToNews)
		case chatMenuClear, chatMenuDelete, chatMenuLeave:
			p.removeChat(p.chatShown(), a == chatMenuClear)
		case chatMenuSearch:
			p.openChatSearch(gtx)
		case chatMenuJournal:
			p.openJournal()
		case chatMenuManage:
			p.infoAsked, p.manageAsked = true, true
		case chatMenuStatistics:
			p.stats.open(p.chatShown())
		case chatMenuBoosts:
			p.boosts.page.open(p.chatShown())
		case chatMenuBoost:
			p.boosts.give(p.chatShown())
		case chatMenuInfo:
			p.infoAsked = true
		case chatMenuTheme:
			p.infoAsked, p.themeAsked = true, true
		case chatMenuTranslate:
			p.setTranslationHidden(false)
		case chatMenuGift:
			p.sendGift()
		case chatMenuBeginning:
			p.startAsked = true
		case chatMenuFiltered:
			if p.showFiltered == nil {
				p.showFiltered = map[int64]bool{}
			}
			p.showFiltered[p.chat] = !p.showFiltered[p.chat]
			// The history is read and filtered again.
			p.revision = 0
		}
		p.invalidate()
	}
}

// giftTaker is what the open chat takes as gifts, nothing where the client
// cannot send them, and in a thread.
func (p *chatPage) giftTaker(chat int64) model.GiftTaker {
	source, ok := p.source.(model.GiftSender)
	if !ok || p.sendGift == nil || p.threadRoot != 0 {
		return model.GiftTaker{}
	}
	return source.GiftTaker(chat)
}

// takesGifts tells whether a gift may be offered to the open chat.
func (p *chatPage) takesGifts() bool { return p.giftTaker(p.chat).Offered }

// takeInfoAsked reports, once, whether the menu asked for the chat's info.
func (p *chatPage) takeInfoAsked() bool {
	asked := p.infoAsked
	p.infoAsked = false
	p.manageShown, p.manageAsked = p.manageAsked, false
	p.themeShown, p.themeAsked = p.themeAsked, false
	return asked
}

// layoutChatMenu draws the header's menu over the page while it is open or
// closing.
func (p *chatPage) layoutChatMenu(gtx layout.Context, l localization.Catalog) {
	m := &p.chatMenu
	p.chatMenuUpdate(gtx)
	if m.open {
		area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
		event.Op(gtx.Ops, &m.dismiss)
		area.Pop()
	} else {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	}
	actions := p.chatMenuActions()
	if len(actions) == 0 {
		m.open = false
		return
	}
	radius := gtx.Dp(12)
	m.menu.Layout(gtx, m.open, m.rect, menuFromTopRight, radius, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		size := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		// The menu is drawn over the whole page, the history recorded is of
		// its body under the header.
		overlayFill(gtx, p.menuBackdrop().shifted(image.Pt(0, gtx.Dp(chatHeaderSize))), size, m.menu.bounds.Min, sc.SurfaceContainerHigh, radius)
		// Clicks on the menu itself do not close it.
		event.Op(gtx.Ops, &m.menu)
		y := gtx.Dp(menuPadding)
		for _, a := range actions {
			height := gtx.Dp(menuItemHeight)
			inRect(gtx, image.Rect(0, y, size.X, y+height), func(gtx layout.Context) layout.Dimensions {
				row := gtx.Constraints.Max
				text := p.chatMenuLabel(a, l)
				content, iconColor := sc.Surface.OnColor, sc.SurfaceVariant.OnColor
				if a == chatMenuLeave || a == chatMenuDelete {
					content, iconColor = sc.Error.Color, sc.Error.Color
				}
				style := surfaceStyle{background: content.SetOpacity(0), content: content, button: text}
				return m.items[a].Layout(gtx, row, style, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return chatMenuIcon(a)(gtx, iconColor) }),
							layout.Rigid(layout.Spacer{Width: 12}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints.Min = image.Point{}
									return label(gtx, text, token.TypestyleBodyMedium, content, 1)
								})
							}),
						)
					})
				})
			})
			y += height
		}
		return layout.Dimensions{Size: size}
	})
}
