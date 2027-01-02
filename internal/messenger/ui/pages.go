// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"gio-mw/wdk"
	"image"

	"gio-mw/token"
	"gio-mw/widget/button"
	"gio-mw/widget/scroll"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const (
	pageMaxWidth       = unit.Dp(560)
	chatHeaderSize     = unit.Dp(56)
	pageAvatarSize     = unit.Dp(96)
	chatHeaderImage    = unit.Dp(40)
	defaultCardPadding = unit.Dp(20)
)

// layoutEmptyPage is shown when no chat is open.
func layoutEmptyPage(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	fillRect(gtx, sc.SurfaceContainerLow, size)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return pill(gtx, l.T("page.choose_chat"))
	})
	return layout.Dimensions{Size: size}
}

// layoutChatPage composes the chat header, history and message composer.
// back, when set, is a button before the avatar that goes back to the
// chat this one was opened from.
func layoutChatPage(gtx layout.Context, c model.Chat, l localization.Catalog, drawAvatar avatarLayout, badges badgesLayout, back *button.Button, body layout.Widget, selection *chatPage) layout.Dimensions {
	return layoutChatPageHead(gtx, c, l, drawAvatar, badges, nil, back, body, selection, nil)
}

// pageBar is a bar that takes the place of the header of a page that is not a
// chat's history: shown of it is down, and open tells that it is to be there.
type pageBar struct {
	shown float32
	open  bool
	draw  func(gtx layout.Context, header image.Point)
	// over draws what the page has over the header, which goes with it, and
	// button tells that a button is among it, at the header's end.
	over   func(gtx layout.Context, header image.Point)
	button bool
}

// chatHead is the header of a page that is not a chat itself, such as the
// comments to a post: a way back, a title and a line under it.
type chatHead struct {
	close           *surface
	back            *button.Button
	title, subtitle string
}

// layoutChatPageHead is layoutChatPage with head, when set, in place of
// the chat's avatar, name and status, and of back; bar, when set, is the page's
// own over the header.
func layoutChatPageHead(gtx layout.Context, c model.Chat, l localization.Catalog, drawAvatar avatarLayout, badges badgesLayout, head *chatHead, back *button.Button, body layout.Widget, selection *chatPage, bar *pageBar) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	if selection != nil {
		selection.over = pageOverNone
		switch {
		case selection.layoutWelcome(gtx, c, l):
			selection.over = pageOverWelcome
			return layout.Dimensions{Size: size}
		case selection.layoutScheduled(gtx, c, l):
			selection.over = pageOverScheduled
			return layout.Dimensions{Size: size}
		case selection.layoutJournal(gtx, c, l):
			selection.over = pageOverJournal
			return layout.Dimensions{Size: size}
		case selection.layoutPinnedList(gtx, c, l):
			selection.over = pageOverPinned
			return layout.Dimensions{Size: size}
		case selection.layoutEdits(gtx, c, l):
			selection.over = pageOverEdits
			return layout.Dimensions{Size: size}
		}
	}
	header := image.Pt(size.X, gtx.Dp(chatHeaderSize))
	// Record the ordinary header, but replay it only as far as search or
	// selection does not replace it. They share one background: stacking
	// translucent headers would hide the desktop.
	headerRecording := op.Record(gtx.Ops)
	pad := gtx.Dp(16)
	imagePx := gtx.Dp(chatHeaderImage)
	title, status := c.Title, chatStatus(c, l)
	statusColor := sc.SurfaceVariant.OnColor
	if selection != nil {
		var active bool
		status, active = selection.chatStatusLine(gtx, c, false, l)
		if selection.secret != nil {
			status, active = l.T("secret_chat.title"), true
		}
		if active {
			statusColor = sc.Primary.Color
		}
	}
	infoPx := 0
	if head != nil {
		back = nil
	}
	avatarX := pad
	if back != nil {
		avatarX = gtx.Dp(headBackWidth)
	}
	if head == nil {
		if ring, ok := selection.headStories(c); ok {
			// Around the avatar, as the row of stories draws them: the
			// avatar keeps its size, and the ring takes from the margins.
			out := gtx.Dp(storyRingGap) + gtx.Dp(storyRing)
			side := imagePx + 2*out
			offset(gtx, image.Pt(avatarX-out, (header.Y-side)/2), func(gtx layout.Context) layout.Dimensions {
				drawStoryRing(gtx, side, ring.Count, ring.Unread, sc.Primary.Color, sc.Tertiary.Color, sc.OutlineVariant)
				return layout.Dimensions{Size: image.Pt(side, side)}
			})
		}
		offset(gtx, image.Pt(avatarX, (header.Y-imagePx)/2), func(gtx layout.Context) layout.Dimensions {
			return drawAvatar(gtx, c.ID, c.Kind, c.Title, chatHeaderImage)
		})
		if selection != nil {
			// The buttons at the end: search and the chat's menu.
			infoPx = selection.headActionsWidth(gtx) - pad + gtx.Dp(8)
		} else if bar != nil && bar.button {
			infoPx = gtx.Dp(headButton) - pad + gtx.Dp(8)
		} else if c.Kind != model.KindCommunity {
			// The info mark at the end tells that the header opens the chat's
			// info; a community's page is its info.
			infoPx = gtx.Dp(24)
			offset(gtx, image.Pt(size.X-pad-infoPx, (header.Y-infoPx)/2), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(infoPx, infoPx), func(gtx layout.Context) layout.Dimensions {
					return iconInfo(gtx, sc.SurfaceVariant.OnColor)
				})
			})
		}
	} else {
		title, status = head.title, head.subtitle
		statusColor = sc.SurfaceVariant.OnColor
		// The back button takes the avatar's place; it is laid out last,
		// over the header's own click.
		pad = gtx.Dp(8)
		if selection != nil {
			infoPx = max(0, selection.headActionsWidth(gtx)-pad)
		}
	}
	textX := pad + imagePx + gtx.Dp(12)
	if head == nil {
		textX = avatarX + imagePx + gtx.Dp(12)
	} else {
		textX = gtx.Dp(headBackWidth)
	}
	textGtx := gtx
	textGtx.Constraints = layout.Constraints{Max: image.Pt(max(size.X-textX-2*pad-infoPx, 0), header.Y)}
	offset(textGtx, image.Pt(textX, gtx.Dp(8)), func(gtx layout.Context) layout.Dimensions {
		var before, after layout.Widget
		if badges != nil && head == nil {
			before, after = badges(c.Badges, title, 18, false)
		}
		if c.Kind == model.KindSecret {
			before = func(gtx layout.Context) layout.Dimensions {
				px := gtx.Dp(17)
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconPrivacy(gtx, secretAccent(gtx)) })
			}
		}
		return withBadges(gtx, before, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleTitleMediumEmphasized, sc.Surface.OnColor, 1)
		}, after)
	})
	offset(textGtx, image.Pt(textX, gtx.Dp(30)), func(gtx layout.Context) layout.Dimensions {
		if selection != nil && head == nil {
			if dims, ok := selection.layoutActivity(gtx, c, l); ok {
				return dims
			}
		}
		return label(gtx, status, token.TypestyleBodySmall, statusColor, 1)
	})
	if selection != nil && head == nil {
		hgtx := gtx
		hgtx.Constraints = layout.Exact(header)
		clickTarget(hgtx, &selection.header, 0, func(gtx layout.Context) layout.Dimensions {
			// The header opens the chat's info: it is named by the chat.
			wdk.Semantic{Class: semantic.Button, Label: l.ChatTitle(c)}.Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			return layout.Dimensions{Size: header}
		})
		if c.Kind != model.KindSaved {
			layoutAvatarTarget(gtx, &selection.headAvatar, avatarX, l)
		}
		if selection.communityOf != nil && c.Kind != model.KindCommunity && selection.communityOf(c.ID) != 0 {
			// Over the avatar's click, as the list's badge.
			drawCommunityBadge(gtx, &selection.communityBadge, image.Pt(avatarX, (header.Y-imagePx)/2), imagePx, sc.Surface.Color, l.T("chat_row.community"))
		}
		selection.layoutHeadActions(gtx, header, size.X-gtx.Dp(8), l)
	}
	if selection != nil && head != nil {
		selection.layoutHeadActions(gtx, header, size.X-gtx.Dp(8), l)
	}
	if head != nil {
		// The button's target is 48 dp, around where the avatar would be.
		x := pad + (imagePx-gtx.Dp(48))/2
		if head.close != nil {
			offset(gtx, image.Pt(x, (header.Y-gtx.Dp(48))/2), func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, head.close, iconClose, l.T("audio.close"))
			})
		} else {
			layoutHeadBack(gtx, head.back, x, header.Y, l)
		}
	}
	if back != nil {
		// Over the header's own click, as the avatar's.
		layoutHeadBack(gtx, back, gtx.Dp(4), header.Y, l)
	}
	if bar != nil {
		hgtx := gtx
		hgtx.Constraints = layout.Exact(header)
		bar.over(hgtx, header)
	}
	headerCall := headerRecording.Stop()
	bodyGtx := gtx
	bodyGtx.Constraints = layout.Exact(image.Pt(size.X, max(size.Y-header.Y, 0)))
	offset(bodyGtx, image.Pt(0, header.Y), func(gtx layout.Context) layout.Dimensions {
		if selection == nil {
			// A chat's history fills its own background, up to the classic
			// composer's bar, which is a surface of the window.
			fillRect(gtx, sc.SurfaceContainerLow, gtx.Constraints.Max)
		}
		return body(gtx)
	})
	headerGtx := gtx
	headerGtx.Constraints = layout.Exact(header)
	active := selection != nil && selection.chat == c.ID
	if active && selection.chatSearch.open {
		selection.chatSearchUpdate(headerGtx)
	}
	fillWindowSurface(headerGtx, sc.Surface.Color, header)
	if head == nil || head.close == nil {
		offset(gtx, image.Pt(0, header.Y), func(gtx layout.Context) layout.Dimensions {
			fillRect(gtx, sc.OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
			return layout.Dimensions{}
		})
	}
	var selecting, searching float32
	if active {
		selecting = selection.actions.bar.shown(gtx, c.ID, selection.selectionCount() > 0)
		searching = selection.chatSearch.bar.shown(gtx, c.ID, selection.chatSearch.open)
	} else if bar != nil {
		searching = bar.shown
	}
	// The bar that comes pushes down what is there: the header, or the
	// search under the selection.
	if y := int(float32(header.Y)*max(selecting, searching) + .5); y < header.Y {
		area := clip.Rect(image.Rect(0, 0, header.X, header.Y)).Push(gtx.Ops)
		offset(gtx, image.Pt(0, y), func(gtx layout.Context) layout.Dimensions {
			headerCall.Add(gtx.Ops)
			return layout.Dimensions{}
		})
		area.Pop()
	}
	if active {
		layoutHeadBar(headerGtx, header, searching, selecting, selection.chatSearch.open, func(gtx layout.Context) {
			selection.layoutChatSearch(gtx, header, l)
		})
		layoutHeadBar(headerGtx, header, selecting, 0, selection.selectionCount() > 0, func(gtx layout.Context) {
			selection.selectionHeader(gtx, l)
		})
	}
	if bar != nil {
		layoutHeadBar(headerGtx, header, bar.shown, 0, bar.open, func(gtx layout.Context) { bar.draw(gtx, header) })
	}
	if head != nil && head.close != nil {
		newsPanelEdge(gtx, image.Rectangle{Max: header}, false)
	}
	if selection != nil && selection.chat == c.ID {
		if selection.hasHeadMenu() {
			selection.layoutChatMenu(gtx, l)
		}
		selection.layoutDialogs(gtx, l)
		selection.historyTimer.layout(gtx, selection, l)
	}
	return layout.Dimensions{Size: size}
}

// scrollPage lays out content in a centered, scrollable column, with a
// toast at its bottom for what the page has to tell.
type scrollPage struct {
	list  scroll.List
	toast toast
}

func (p *scrollPage) layout(gtx layout.Context, content layout.Widget) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	fillRect(gtx, sc.SurfaceContainerLow, size)
	p.list.Axis = layout.Vertical
	gtx.Constraints = layout.Exact(size)
	p.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
		return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(pageMaxWidth))
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.UniformInset(scrollPageMargin).Layout(gtx, content)
		})
	})
	p.toast.Layout(gtx, image.Rectangle{Max: size})
	return layout.Dimensions{Size: size}
}

const (
	// scrollPageMargin is what a scrollPage leaves around its content.
	scrollPageMargin = unit.Dp(24)
	// fullWidthPage is the page, in dp, from which fullWidth keeps to the
	// margins: a phone's is narrower, and a page beside the sidebar wider.
	fullWidthPage = 480
)

// fullWidth lays out w, a card of a list on a scrollPage, from edge to edge
// in a page as narrow as a phone's, where the margins would take the room of
// the names in it, and within the margins in others.
func fullWidth(gtx layout.Context, w layout.Widget) layout.Dimensions {
	width, margin := gtx.Constraints.Max.X, gtx.Dp(scrollPageMargin)
	if width+2*margin >= gtx.Dp(fullWidthPage) {
		return w(gtx)
	}
	gtx.Constraints.Max.X = width + 2*margin
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	dims := offset(gtx, image.Pt(-margin, 0), w)
	dims.Size.X = width
	return dims
}

// headBackWidth is how much of a chat's header its back button takes
// before the avatar or title: the 4 dp leading inset, its 48 dp target,
// and the same gap as a settings header.
const headBackWidth = unit.Dp(4+48) + backButtonGap

// layoutHeadBack lays out the back button of a page's header, its 48 dp
// target x from the start, in a header height high.
func layoutHeadBack(gtx layout.Context, back *button.Button, x, height int, l localization.Catalog) {
	target := gtx.Dp(48)
	offset(gtx, image.Pt(x, (height-target)/2), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(target, target))
		defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
		// The button describes itself, by its title.
		title := l.T("settings.back")
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return back.LayoutIconOnly(gtx, title, iconBack)
		})
	})
}

// layoutAvatarTarget lays out, over the avatar of a chat's header, the click
// that opens its photo, x from the start; laid out after the header's own,
// it takes the clicks on the avatar from it.
func layoutAvatarTarget(gtx layout.Context, target *avatarViewerTarget, x int, l localization.Catalog) {
	side := gtx.Dp(chatHeaderImage)
	offset(gtx, image.Pt(x, (gtx.Dp(chatHeaderSize)-side)/2), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(side, side))
		return target.layout(gtx, 1, func(gtx layout.Context) layout.Dimensions {
			wdk.Semantic{Class: semantic.Button, Label: l.T("info.open_avatar")}.Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
	})
}

// openHeadAvatar opens in v what the avatar of chat c's header, in page,
// shows: the stories in its ring, alone, as Telegram Desktop's top bar
// opens them, or else its photos, which the chat's info still opens.
func openHeadAvatar(v *mediaViewer, page *chatPage, c model.Chat) bool {
	if ring, ok := page.headStories(c); ok && v.OpenPeerStories(c.ID, ring.Open) {
		return false
	}
	return v.OpenProfile(c.ID)
}
