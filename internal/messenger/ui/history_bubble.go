// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/gesture"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

var (
	iconViews    = wdk.RequireIconWidget(icons.ActionVisibility)
	iconComments = wdk.RequireIconWidget(icons.CommunicationChatBubbleOutline)
	iconFileRow  = wdk.RequireIconWidget(icons.EditorInsertDriveFile)
	iconPlayFile = wdk.RequireIconWidget(icons.AVPlayArrow)
	// iconStop stops a draft a bot streams.
	iconStop      = wdk.RequireIconWidget(icons.AVStop)
	iconPauseFile = wdk.RequireIconWidget(icons.AVPause)
	// iconAudiotrack marks music in the box for sending files.
	iconAudiotrack = wdk.RequireIconWidget(icons.ImageAudiotrack)
	iconInfo       = wdk.RequireIconWidget(icons.ActionInfoOutline)
	// The marks of a chat's kind before its title in the chat list; a
	// channel's stands for channels everywhere.
	iconKindGroup   = wdk.RequireIconWidget(icons.SocialPeople)
	iconKindChannel = wdk.RequireIconWidget(icons.CommunicationRSSFeed)
	iconKindBot     = wdk.RequireIconWidget(icons.NotificationADB)
)

const (
	// bubbleRadiusJoined rounds a bubble's corners where it touches
	// another bubble of the same sender, as materialgram draws them; the
	// others are as round as the look asks (bubbleRadiusOf).
	bubbleRadiusJoined = unit.Dp(6)
	// joinGap is the time within which messages of one sender join.
	joinGap = 15 * time.Minute
)

// bubbleJoin tells whether a message joins the one above or below it into
// one group: a sender's messages in a row show its name once, at the top,
// and its avatar once, at the bottom.
type bubbleJoin uint8

const (
	joinAbove bubbleJoin = 1 << iota
	joinBelow
)

// joinable reports whether b, the message after a, continues a's group. In
// Saved Messages, whose messages tell no sender, the group is of whom they
// were forwarded from, whose avatar each group shows, as Telegram
// Desktop's.
func joinable(a, b model.Message, saved bool) bool {
	if saved && (a.ForwardFromID != b.ForwardFromID || a.ForwardName != b.ForwardName) {
		return false
	}
	return a.Key.ChatID == b.Key.ChatID && a.Kind != model.MessageService && b.Kind != model.MessageService &&
		a.Outgoing == b.Outgoing && a.SenderID == b.SenderID && a.SenderName == b.SenderName &&
		(a.WelcomeID != 0 && b.WelcomeID != 0 || sameDay(a.Date, b.Date) && b.Date.Sub(a.Date) < joinGap)
}

// messageJoins tells for each message of msgs, in order, how it joins its
// neighbours; saved for those of Saved Messages.
func messageJoins(msgs []model.Message, saved bool) []bubbleJoin {
	joins := make([]bubbleJoin, len(msgs))
	for i := 1; i < len(msgs); i++ {
		if joinable(msgs[i-1], msgs[i], saved) {
			joins[i-1] |= joinBelow
			joins[i] |= joinAbove
		}
	}
	return joins
}

// bubbleShape is the radius of each corner of a bubble.
type bubbleShape struct{ nw, ne, se, sw int }

// shapeOf is the shape of a bubble that joins its neighbours so: the
// corners on its sender's side that touch them are less round.
func shapeOf(gtx layout.Context, join bubbleJoin, outgoing bool) bubbleShape {
	r := bubbleRadiusOf(gtx)
	small := min(gtx.Dp(bubbleRadiusJoined), r)
	s := bubbleShape{r, r, r, r}
	if outgoing {
		if join&joinAbove != 0 {
			s.ne = small
		}
		if join&joinBelow != 0 {
			s.se = small
		}
	} else {
		if join&joinAbove != 0 {
			s.nw = small
		}
		if join&joinBelow != 0 {
			s.sw = small
		}
	}
	return s
}

func (s bubbleShape) rrect(size image.Point) clip.RRect {
	return clip.RRect{Rect: image.Rectangle{Max: size}, NW: s.nw, NE: s.ne, SE: s.se, SW: s.sw}
}

// senderColor is the color of a sender's name: the color of its avatar,
// darker on a light theme and lighter on a dark one, so that it reads on a
// bubble.
func senderColor(gtx layout.Context, id int64) token.MatColor {
	c := avatarColors[avatarColorIndex(id)]
	sc := scheme(gtx)
	if token.IsDarkColorSet(sc.Surface) {
		return token.LerpColor(c, white, .25)
	}
	return token.LerpColor(c, token.NewMatColorFromHexRGB(0), .28)
}

// datePill draws a date over the history, tinted as materialgram's are.
func datePill(gtx layout.Context, txt string) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, sc.SecondaryContainer.Color, gtx.Constraints.Min, gtx.Constraints.Min.Y/2)
			return layout.Dimensions{Size: gtx.Constraints.Min}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 5, Bottom: 5, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, txt, token.TypestyleLabelLargeEmphasized, sc.SecondaryContainer.OnColor, 1)
			})
		}),
	)
}

// row draws a message of the history: the date over it when a day starts,
// then its bubble, which join fits to its neighbours.
func (p *chatPage) row(gtx layout.Context, m model.Message, date bool, join bubbleJoin, l localization.Catalog, animate bool) layout.Dimensions {
	if p.appearance != nil {
		gtx = p.appearance.messageContext(gtx, m.Outgoing)
	}
	r := p.rows[m.Key.MessageID]
	if r == nil || r.revision != m.ContentRevision {
		if p.activeText == r {
			p.activeText = nil
		}
		var resize messageResize
		var transcript *transcriptView
		if r != nil && r.key == m.Key {
			// A read mark or reaction may arrive while the user is waiting
			// for speech recognition. Keep the row open for the same recording.
			if r.transcript != nil && r.shown.Media != nil && m.Media != nil && r.shown.Kind == m.Kind && r.shown.Media.ID == m.Media.ID {
				transcript = r.transcript
			}
			resize = r.resize
			// A streaming draft (and the message it becomes) already grows
			// through the typing caret's own height transition.
			resize.changing = resize.height.initialized && !r.streaming && !m.Streaming && p.typing[m.Key.MessageID] == nil
		}
		r = newMessageRow(m, l, gtx.Now)
		r.resize, r.transcript = resize, transcript
		for _, row := range m.Buttons {
			r.buttons = append(r.buttons, make([]surface, len(row)))
		}
		p.rows[m.Key.MessageID] = r
	}
	if p.snapshotting {
		// The snapshot option also applies to rows that were just created.
		// A reveal wave in the history cannot uncover part of a snapshot.
		revealed, wave := r.revealed, r.text.reveal
		r.revealed, r.text.reveal = p.snapshotRevealSpoilers, spoilerReveal{}
		defer func() { r.revealed, r.text.reveal = revealed, wave }()
	}
	if m.Media != nil && (m.Transcript != nil || m.Kind == model.MessageVoice || m.Kind == model.MessageRound) {
		p.updateTranscript(gtx, r, m, l)
	}
	r.refreshDates(gtx, m, l)
	p.refreshStamps(gtx, r, m, l)
	r.capture = rowCapture{on: p.wantsProfile(r, m), chips: r.capture.chips[:0], parts: r.capture.parts[:0]}
	// Where the article is in the history, as the last frame put it.
	r.viewKnown = p.rowTopKnown
	plain := p.bubbleless(&m)
	if r.viewKnown {
		r.viewTop = p.rowTop + r.bodyTop + padsOf(gtx.Metric, plain).top + r.articleAbove
	}
	if m.SenderBoosts > 0 && r.boosts.Clicked(gtx) && p.boosts != nil && p.selectionCount() == 0 && p.boosts.offered(p.chat) {
		p.boosts.give(p.chatShown())
	}
	if r.avatar.Clicked(gtx) && p.senderOpens(m) {
		p.openSender(p.avatarSender(m))
	}
	if r.forward.Clicked(gtx) && p.forwardOpens(m) {
		p.openSender(forwardSender(m))
	}
	if r.via != nil && r.via.Clicked(gtx) && p.openViaBot != nil && p.selectionCount() == 0 {
		p.openViaBot(gtx, m.ViaBotID, m.ViaBot)
	}
	p.updatePlace(gtx, r, m)
	if id := journalPillTarget(m); id != 0 && m.Kind == model.MessageService && p.showJournal != nil && r.reply.Clicked(gtx) {
		p.showJournal(id)
	}
	if m.ReplyToMessageID != 0 && r.reply.Clicked(gtx) {
		if m.MigratedID == 0 {
			p.followReply(m.ReplyToMessageID)
		} else if id := previousRow(m.ReplyToMessageID); p.messageIndex(id) >= 0 {
			p.jumpPending = id
		}
		p.invalidate()
	}
	if story := m.ReplyToStory; story != nil && m.ReplyToMessageID == 0 && r.reply.Clicked(gtx) && p.openStoryOf != nil {
		p.openStoryOf(*story)
	}
	if m.Service != nil && m.Service.Kind == model.ServiceStoryMention && r.reply.Clicked(gtx) && m.StoryShown() && p.openStory != nil {
		p.openStory(m)
	}
	for {
		e, ok := r.quick.Update(gtx.Source)
		if !ok {
			break
		}
		if e.Kind == gesture.KindClick {
			if len(m.Attachments) > 1 && !m.Local() && len(p.selection.selected) > 0 {
				p.selection.toggleAlbumPart(m, 0)
				gtx.Execute(op.InvalidateCmd{})
			} else if e.NumClicks == 2 {
				p.quickReact(m)
			}
		}
	}
	if m.Service != nil && m.Service.Kind == model.ServiceHidden && !date {
		// Telegram Desktop shows nothing for it, as a group's migration.
		r.bodySize = image.Point{}
		return layout.Dimensions{}
	}
	top, bottom := unit.Dp(4), unit.Dp(4)
	if join&joinAbove != 0 {
		top = 1
	}
	if join&joinBelow != 0 {
		bottom = 1
	}
	if plain {
		top, bottom = p.plainInsets(&m, join)
	}
	r.under = gtx.Dp(bottom)
	dateHeight := 0
	record := op.Record(gtx.Ops)
	dims := layout.Inset{Top: top, Bottom: bottom, Left: rowInsetLeft, Right: rowInsetRight}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !date {
					return layout.Dimensions{}
				}
				datePlaced := op.Record(gtx.Ops)
				dims := layout.Inset{Top: 10, Bottom: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if p.templates != nil {
							return servicePlate(gtx, l.T("welcome.notice"), nil)
						}
						return datePill(gtx, messageDay(l, m, m.Date.Local().Format("02.01.2006"), gtx.Now))
					})
				})
				dateHeight = dims.Size.Y
				pill := datePlaced.Stop()
				defer op.Offset(image.Pt(0, p.moving.date)).Push(gtx.Ops).Pop()
				pill.Add(gtx.Ops)
				return dims
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				align := layout.W
				if m.Outgoing {
					align = layout.E
				}
				if p.moving.cut > 0 {
					// The name it got from the message that left over it shows
					// as that one's room is taken (history_leave.go).
					defer clip.Rect(image.Rect(-gtx.Constraints.Max.X, p.moving.cut, 2*gtx.Constraints.Max.X, 1<<20)).Push(gtx.Ops).Pop()
				}
				if m.ServicePill() {
					dims := layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return p.servicePill(gtx, r, m, l, animate)
					})
					r.bodySize = dims.Size
					return dims
				}
				return align.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(messageMaxWidth(plain)))
					gtx.Constraints.Min = image.Point{}
					if plain {
						// Read from the row: m itself would be moved to the
						// heap for it, as in bubbleContent.
						r.shown = m
						dims := p.plainRow(gtx, r, &r.shown, join, l, animate)
						r.bodySize = dims.Size
						return dims
					}
					bodyDims := p.withSenderAvatar(gtx, m, func(gtx layout.Context) layout.Dimensions {
						if p.unwrapped(m) {
							return r.resize.layout(gtx, animate && !p.snapshotting, func(gtx layout.Context) layout.Dimensions {
								return p.unwrappedBody(gtx, r, m, join, l, animate)
							})
						}
						if len(m.Buttons) > 0 {
							return p.withKeyboard(gtx, r, m, join, l, func(gtx layout.Context) layout.Dimensions {
								return p.bubble(gtx, r, m, join, l, animate)
							})
						}
						return p.bubble(gtx, r, m, join, l, animate)
					})
					r.bodySize = bodyDims.Size
					return bodyDims
				})
			}),
		)
	})
	call := record.Stop()
	if !p.snapshotting {
		fading := messageFading
		if p.profileFiles {
			fading = selectionFading
		}
		selected := r.tint.step(gtx, p.selection.selected[m.Key.MessageID] && p.selection.parts[m.Key.MessageID] == nil, fading)
		selectionTint(gtx, selected, dims.Size)
		p.layoutTint(gtx, m, selected, dims.Size)
	}
	call.Add(gtx.Ops)
	r.bodyTop = gtx.Dp(top) + dateHeight
	x := gtx.Dp(rowInsetLeft)
	if m.Outgoing {
		x = max(x, gtx.Constraints.Max.X-gtx.Dp(rowInsetRight)-r.bodySize.X)
	}
	r.bodyLeft = x
	// The avatar is at the start of an incoming message, at the end of a
	// sent one.
	if m.Outgoing {
		x += max(0, r.bodySize.X-gtx.Dp(34))
	}
	r.avatarPoint = image.Pt(x, r.bodyTop+r.bodySize.Y-gtx.Dp(34))
	if plain {
		r.avatarPoint.Y = r.bodyTop + r.avatarTop
	}
	if r.capture.on {
		r.capture.rest = dims.Size.Y - r.bodySize.Y
	}
	r.resize.rowHeight = dims.Size.Y
	return dims
}

// A row of the history is rowInsetLeft and rowInsetRight in from its
// edges; a bubble is at most bubbleMaxWidth wide, a plain message
// plainMaxWidth, a service message's plate serviceMaxWidth.
const (
	rowInsetLeft    unit.Dp = 16
	rowInsetRight   unit.Dp = 20
	bubbleMaxWidth  unit.Dp = 660
	serviceMaxWidth unit.Dp = 480
)

// rowsWidth is the width of the history past which no row is laid out
// wider: its rows are as high in any history wider than it, so the heights
// of rows are kept under the history's width up to it (layoutWidth). It is
// wider where others' messages are plain.
func rowsWidth(m unit.Metric, plain bool) int {
	return m.Dp(rowInsetLeft) + m.Dp(rowInsetRight) + max(m.Dp(messageMaxWidth(plain)), m.Dp(bubbleMaxWidth), m.Dp(serviceMaxWidth))
}

// messageMaxWidth is how wide a message is at most, plain or in a bubble.
func messageMaxWidth(plain bool) unit.Dp {
	if plain {
		return plainMaxWidth
	}
	return bubbleMaxWidth
}

// layoutWidth is the width the heights of rows in a history width px wide
// are kept under: rows are as high in any history wider than rowsWidth.
func layoutWidth(m unit.Metric, width int, plain bool) int {
	return min(width, rowsWidth(m, plain))
}

// bubblePadTop is the space over what a bubble holds, bubblePadSide
// beside it and bubblePadBottom under it.
const (
	bubblePadTop    unit.Dp = 8
	bubblePadSide   unit.Dp = 12
	bubblePadBottom unit.Dp = 7
)

// mediaInset is the space between the edges of a bubble and a photo, a
// video or an album of them in it: the gap between the pictures of an
// album, as Telegram for Android leaves it. Over media at the top of a
// bubble it is the space over it too.
const mediaInset = albumGap

// bubble draws a message's bubble and what it holds.
func (p *chatPage) bubble(gtx layout.Context, r *messageRow, m model.Message, join bubbleJoin, l localization.Catalog, animate bool) layout.Dimensions {
	shape := shapeOf(gtx, join, m.Outgoing)
	// The bubble is as wide as the buttons under it or its comments bar,
	// whatever it holds: its media are told.
	least, natural := gtx.Constraints.Min.X, 0
	if p.showsComments(m) {
		natural = commentsNatural(gtx, m, l)
		least = max(least, min(gtx.Constraints.Max.X, natural))
	}
	least -= 2 * gtx.Dp(bubblePadSide)
	return layout.Stack{}.Layout(gtx,
		layout.Expanded(func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Min
			col := scheme(gtx).Surface.Color
			if m.Outgoing {
				col = scheme(gtx).PrimaryContainer.Color
			}
			if p.lifted != (model.MessageKey{}) && m.Key == p.lifted {
				// Taken by a drag, as a row of the settings' menus is.
				col = scheme(gtx).SecondaryContainer.Color
			}
			paint.FillShape(gtx.Ops, col.AsNRGBA(), shape.rrect(size).Op(gtx.Ops))
			if p.appearance != nil {
				p.appearance.Bubble(gtx, m.Outgoing, animate, shape)
			}
			// A double click on the bubble, where nothing over it takes
			// clicks, reacts to it.
			area := shape.rrect(size).Push(gtx.Ops)
			r.quick.Add(gtx.Ops)
			area.Pop()
			return layout.Dimensions{Size: size}
		}),
		layout.Stacked(func(gtx layout.Context) layout.Dimensions {
			return r.resize.layout(gtx, animate && !p.snapshotting, func(gtx layout.Context) layout.Dimensions {
				content := func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: bubblePadTop, Bottom: bubblePadBottom, Left: bubblePadSide, Right: bubblePadSide}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return p.bubbleBody(gtx, r, m, join, least, l, animate)
					})
				}
				if !p.showsComments(m) {
					return content(gtx)
				}
				// The comments bar spans the bubble under what it holds.
				dims := content(gtx)
				width := max(dims.Size.X, min(gtx.Constraints.Max.X, natural))
				bar := gtx.Dp(commentsBarHeight)
				if r.capture.on {
					r.capture.bar, r.capture.barNatural = bar, natural
				}
				size := image.Pt(width, dims.Size.Y+bar)
				defer shape.rrect(size).Push(gtx.Ops).Pop()
				offset(gtx, image.Pt(0, dims.Size.Y), func(gtx layout.Context) layout.Dimensions {
					return p.commentsBar(gtx, r, m, width, l)
				})
				return layout.Dimensions{Size: size}
			})
		}),
	)
}

// bubblePartKind is what a part of a bubble is, for bubbleBody to place it.
type bubblePartKind uint8

const (
	// partWidget is drawn by its widget, as it would be alone.
	partWidget bubblePartKind = iota
	// partMedia is a photo, a video, an album or a file, drawn by its
	// widget; a text under one narrower than it wraps to keep the bubble
	// narrow (captionWidth).
	partMedia
	// partSpace is a gap of its space.
	partSpace
	// partText is the message's text, whose last line the time may go on.
	partText
	// partArticle is a rich message's article; what is over it is measured,
	// for links to its anchors.
	partArticle
	// partReply is the quote of the message replied to, which takes two
	// lines where one would make the bubble much wider than the rest.
	partReply
	// partReactions are the reactions, wrapped to keep the bubble narrow,
	// with the time on their last row when it fits there.
	partReactions
	// partHead is a line over a plain message: the one of its sender's name,
	// or of the message it replies to.
	partHead
)

// bubblePart is one of what a bubble holds, top to bottom.
type bubblePart struct {
	kind   bubblePartKind
	space  unit.Dp
	widget layout.Widget
	// edge is set for media that come mediaInset from the bubble's edges,
	// not as far as the rest of what it holds: a photo, a video or a GIF,
	// or an album of them.
	edge bool
	// row is the row of a caption of an album's member, whose text the
	// part is: the message's own row for any other.
	row *messageRow
}

// laidPart is a part of a bubble laid out, to be drawn where it goes: x
// from the left of the rest of what the bubble holds.
type laidPart struct {
	call op.CallOp
	size image.Point
	x    int
}

// edgeMedia tells whether media of kind come to the edges of a bubble, as
// the tiles of an album do: a picture, not a file, a sticker or a round
// video.
func edgeMedia(kind model.MessageKind) bool {
	switch kind {
	case model.MessagePhoto, model.MessageVideo, model.MessageGIF:
		return true
	}
	return false
}

func bubbleWidget(w layout.Widget) bubblePart { return bubblePart{widget: w} }
func bubbleGap(dp unit.Dp) bubblePart         { return bubblePart{kind: partSpace, space: dp} }

// headParts puts in parts what is over the media and the text of a message:
// its sender, where a forward came from, the bot it was sent through and the
// message it replies to. msg is the row's, which the parts read it from.
func (p *chatPage) headParts(parts []bubblePart, r *messageRow, msg *model.Message, join bubbleJoin, l localization.Catalog) []bubblePart {
	// As Telegram Desktop's Message::hasFromName: a chat with one person,
	// a bot or Saved Messages names no sender over a message, whatever
	// Telegram told of it; where a forward came from says the rest.
	private := p.kind == model.KindUser || p.kind == model.KindBot || p.kind == model.KindSaved
	plain := p.bubbleless(msg)
	if plain {
		parts = p.plainHead(parts, r, msg, join, l)
	} else if msg.SenderName != "" && !msg.Outgoing && !private && join&joinAbove == 0 {
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions {
			return p.layoutSenderLine(gtx, r, msg, msg.SenderID, msg.SenderName, l)
		}), bubbleGap(3))
	}
	if msg.StoryOf != nil && !msg.StoryOf.Mention {
		// Whose story it is, as Telegram Desktop heads one: it drops the
		// forward's own.
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions {
			text := l.Format("history.story_from", map[string]string{"user": msg.StoryOf.From})
			return label(gtx, text, token.TypestyleLabelMedium, scheme(gtx).Primary.Color, 1)
		}), bubbleGap(4))
	} else if !msg.ForwardDate.IsZero() && !(plain && p.kind == model.KindSaved) {
		// In Saved Messages the name over a plain message is theirs.
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions {
			return p.forwardLine(gtx, r, *msg, l)
		}), bubbleGap(4))
	}
	if msg.ViaBot != "" {
		parts = append(parts, bubbleWidget(p.viaLine(r, msg.ViaBot, l)), bubbleGap(4))
	}
	if !plain && tellsReply(msg, p.threadRoot) {
		parts = append(parts, bubblePart{kind: partReply}, bubbleGap(6))
	}
	return parts
}

// bubbleContent is what a bubble holds, top to bottom: the sender, where a
// forward came from, the message replied to, media, the text, buttons and
// reactions; bubbleBody adds the line of its time.
func (p *chatPage) bubbleContent(gtx layout.Context, r *messageRow, m model.Message, join bubbleJoin, l localization.Catalog, animate bool) []bubblePart {
	// The closures below, kept in what this returns, read the message from
	// the row: captured, m itself would be moved to the heap, 480 bytes for
	// each message drawn in each frame.
	r.shown = m
	msg := &r.shown
	sc := scheme(gtx)
	// The row keeps what it held last, for this frame to fill again: grown
	// from nothing, the list was made anew in each frame.
	parts := r.parts[:0]
	defer func() { r.parts = parts[:0] }()
	parts = p.headParts(parts, r, msg, join, l)
	if len(msg.Attachments) > 1 {
		parts = append(parts, bubblePart{kind: partMedia, edge: tiledAlbum(msg.Attachments), widget: func(gtx layout.Context) layout.Dimensions { return p.albumLayout(gtx, r, *msg, l, animate) }}, bubbleGap(6))
	} else if msg.Media != nil {
		parts = append(parts, bubblePart{kind: partMedia, edge: edgeMedia(msg.Kind), widget: func(gtx layout.Context) layout.Dimensions { return p.mediaLayout(gtx, r, *msg, l, animate) }}, bubbleGap(6))
	}
	if r.transcript != nil && r.transcript.expanded {
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions {
			return p.transcriptBody(gtx, r.transcript, *msg, l, sc.Surface.OnColor)
		}))
	}
	if msg.Poll != nil {
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions { return p.pollLayout(gtx, msg, l) }))
	}
	if msg.Todo != nil {
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions { return p.todoLayout(gtx, msg, l) }))
	}
	if msg.Place != nil {
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions { return p.placeLayout(gtx, r, msg, l) }))
	} else if msg.Contact != nil {
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions { return p.contactLayout(gtx, r, msg, l) }))
	}
	if r.article != nil {
		parts = append(parts, bubblePart{kind: partArticle, widget: func(gtx layout.Context) layout.Dimensions { return p.articleLayout(gtx, r, *msg, l, animate) }})
		if r.article.part && p.openArticle != nil {
			parts = append(parts, bubbleGap(6), bubbleWidget(func(gtx layout.Context) layout.Dimensions { return p.showMore(gtx, r, *msg, l) }))
		}
	} else if len(msg.Attachments) > 1 {
		seen := map[string]bool{}
		for _, member := range msg.Attachments {
			if member.Text != "" && !seen[member.Text] {
				seen[member.Text] = true
				member := member
				// A caption of the album, wrapped as narrow as the
				// album lets it be, as the message's own (captionWidth).
				child := albumRow(gtx, r, member, l)
				parts = append(parts, bubblePart{kind: partText, row: child, widget: func(gtx layout.Context) layout.Dimensions {
					// The caption's profile is the row's.
					child.capture = rowCapture{on: r.capture.on}
					p.refreshStamps(gtx, child, member, l)
					return p.richText(gtx, child, l, animate)
				}}, bubbleGap(4))
			}
		}
	} else if msg.Text != "" {
		parts = append(parts, bubblePart{kind: partText, widget: func(gtx layout.Context) layout.Dimensions { return p.richText(gtx, r, l, animate) }})
		// The time may go on its last line; not while a bot streams it.
		r.textLast = !msg.Streaming
	} else if msg.Media == nil && msg.Poll == nil && msg.Todo == nil && msg.Place == nil && msg.Contact == nil {
		parts = append(parts, bubbleWidget(func(gtx layout.Context) layout.Dimensions {
			if msg.Kind == model.MessageService {
				return label(gtx, p.serviceText(*msg, l), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
			}
			text := l.T("history.empty_message")
			if story := msg.StoryOf; story != nil {
				// Gone, or not told yet: the store asks for it.
				text = l.T("history.story")
				if story.Expired {
					text = l.T("history.story_expired")
				}
			}
			if msg.Rich != nil {
				if kind := msg.Rich.Fallback(); kind != "" {
					text = l.T("rich." + kind)
				}
			}
			return label(gtx, text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		}))
	}
	if msg.WebPage != nil && msg.Rich == nil {
		r.textLast = false
		parts = append(parts, bubbleGap(6), bubbleWidget(func(gtx layout.Context) layout.Dimensions { return p.webPreview(gtx, r, *msg, l, animate) }))
	}
	if len(msg.Reactions) > 0 {
		r.textLast = false
		parts = append(parts, bubbleGap(8), bubblePart{kind: partReactions})
	}
	return parts
}

// captionFit is the width a caption under media wraps at, as captionWidth
// found it, for the text, the width and the scale it was found for.
type captionFit struct {
	revision uint64
	most     int
	least    int
	metric   unit.Metric
	width    int
	// height is how high the text is at width: a text laid out higher, as
	// in another font, is measured again.
	height int
}

// check forgets the width when the text, laid out at it, is not as high as
// it was measured: it is found again in the next frame.
func (c *captionFit) check(height int) {
	if c.width > 0 && height != c.height {
		*c = captionFit{}
	}
}

// captionWidth is the width the text of r, under media least wide, wraps
// at: the narrowest, but not narrower than the media, that keeps it on as
// many lines as the whole width does, so that a caption of two lines under
// a narrow video leaves no half of the bubble empty beside the video; or,
// where a line more saves a good deal of the width, as for the reactions
// (reactionFit), the narrowest on a line more, but not narrower than
// minCaptionWidth. A text of quotes or code keeps the whole width. It is
// measured once, with the layout of the text, and kept in the row.
func (p *chatPage) captionWidth(gtx layout.Context, r *messageRow, l localization.Catalog, animate bool, least int) int {
	most := gtx.Constraints.Max.X
	c := &r.caption
	if c.width > 0 && c.revision == r.revision && c.most == most && c.least == least && c.metric == gtx.Metric {
		return c.width
	}
	r.prepareTextBlocks()
	for _, b := range r.textBlocks {
		// A quote that does not fold is measured as quoteBlock lays it
		// out; code, or a quote with its button, keeps the whole width.
		if run := r.runs[b.first]; run.Block != 0 && (!run.Quote || run.Collapsed) {
			return most
		}
	}
	line := 0
	height := func(w int) int {
		mgtx := gtx
		mgtx.Constraints = layout.Constraints{Max: image.Pt(w, gtx.Constraints.Max.Y)}
		keep := len(r.text.fragments)
		p.sizing = true
		// In a defer: a panic must not leave the texts after it unseen.
		defer func() { p.sizing = false }()
		macro := op.Record(gtx.Ops)
		h := 0
		for i := range r.textBlocks {
			b := &r.textBlocks[i]
			if b.end-b.first == 1 && r.runs[b.first].Block == 0 && r.runs[b.first].Text == "\n" && (b.trimStart || b.trimEnd) {
				continue
			}
			if h > 0 {
				h += gtx.Dp(6)
			}
			if r.runs[b.first].Block == 0 {
				h += p.textFlow(mgtx, r, b, image.Pt(0, h), animate).Size.Y
				continue
			}
			// A quote, as quoteBlock: padded, and its whole text.
			pad, top := min(gtx.Dp(10), w/2), gtx.Dp(6)
			qgtx := mgtx
			qgtx.Constraints.Max.X = max(1, w-2*pad)
			b.maxLines = 0
			h += p.textFlow(qgtx, r, b, image.Pt(pad, h+top), animate).Size.Y + 2*top
		}
		macro.Stop()
		for _, f := range r.text.fragments[keep:] {
			line = max(line, f.Line.Dy())
		}
		r.text.fragments = r.text.fragments[:keep]
		return h
	}
	width := captionFitWidth(gtx.Metric, most, least, func() int { return line }, height)
	*c = captionFit{revision: r.revision, most: most, least: least, metric: gtx.Metric, width: width, height: height(width)}
	return width
}

// captionFitWidth is the width a caption wraps at under media least wide,
// in a bubble most wide (captionWidth): height tells how high the text is
// at a width, and line how high its highest line laid out so far is. The
// history's row profiles (row_predict.go) find it at another width with it.
func captionFitWidth(m unit.Metric, most, least int, line func() int, height func(int) int) int {
	// narrowest is the narrowest width from floor on, to a few pixels,
	// where the text is no higher than limit.
	narrowest := func(floor, limit int) int {
		lo, hi := min(floor, most), most
		if height(lo) <= limit {
			return lo
		}
		for hi-lo > m.Dp(4) {
			mid := (lo + hi) / 2
			if height(mid) <= limit {
				hi = mid
			} else {
				lo = mid
			}
		}
		return hi
	}
	full := height(most)
	width := narrowest(least, full)
	if more := narrowest(max(least, m.Dp(minCaptionWidth)), full+line()); more <= width-max(m.Dp(64), width/4) {
		width = more
	}
	return width
}

// minCaptionWidth is the narrowest a caption takes a line more to be.
const minCaptionWidth unit.Dp = 200

// footerGap is the least space between the end of a text's last line and
// the time beside it, Telegram Desktop's msgDateSpace less msgDateDelta.x.
const footerGap unit.Dp = 10

// footerSpace is the space over the time on a line of its own.
const footerSpace unit.Dp = 4

// bubbleBody lays out what a bubble holds, and its time at the bottom
// right: on the text's last line, or the last row of the reactions, when
// it fits there with footerGap before it, the bubble widening for it as far
// as it may, as Telegram Desktop and Telegram for Android place it (lib_ui's
// skip block, the reactions' InlineList::updateSkipBlock); on a line of its
// own otherwise. What the time says, the seconds and the edited mark
// included, sets its width.
//
// Photos and videos come mediaInset from the bubble's edges (edgeMedia),
// at its top too when nothing is over them, their corners there as round
// as the bubble's less the inset.
//
// What would make the bubble much wider than the rest of what it holds
// wraps to keep it narrow: a caption under narrower media as narrow as it
// keeps its lines, the reactions onto more rows, the quote of the message
// replied to onto two lines.
//
// Media still narrower than the rest are drawn last, in a tile as wide as
// the bubble, which is least wide at least (media_backdrop.go).
func (p *chatPage) bubbleBody(gtx layout.Context, r *messageRow, m model.Message, join bubbleJoin, least int, l localization.Catalog, animate bool) layout.Dimensions {
	r.textLast = false
	parts := p.bubbleContent(gtx, r, m, join, l, animate)
	most := gtx.Constraints.Max.X
	cgtx := gtx
	cgtx.Constraints.Min = image.Point{}
	// What takes its own width is laid out first; a caption, the reply and
	// the reactions then fit around it.
	laid := r.laid[:0]
	defer func() { r.laid = laid[:0] }()
	base, reply, reactions := 0, -1, -1
	media := false
	for _, part := range parts {
		media = media || part.kind == partMedia
	}
	// out is how far media go past the side of the rest; lift, how far
	// media at the top go over it.
	plain := p.bubbleless(&m)
	pads := padsOf(gtx.Metric, plain)
	out := pads.side - pads.inset
	lift := 0
	r.corners = tileCorners{}
	for _, part := range parts {
		if part.kind == partSpace {
			continue
		}
		if part.edge {
			lift = pads.top - pads.inset
			shape := shapeOf(gtx, join, m.Outgoing)
			inset := gtx.Dp(mediaInset)
			r.corners = tileCorners{nw: max(1, shape.nw-inset), ne: max(1, shape.ne-inset)}
		}
		break
	}
	// Media that end the bubble carry its time on a plate in their corner,
	// as Telegram for Android puts it, where it fits there: the tile tells
	// (timePlate).
	r.time = timePlate{}
	last := -1
	for i, part := range parts {
		if part.kind != partSpace {
			last = i
		}
	}
	if plain {
		// On the page itself they are round at every corner, and the time is
		// over them, on the line of the name.
		radius := max(1, bubbleRadiusOf(gtx))
		r.corners = tileCorners{radius, radius, radius, radius}
	} else if last >= 0 && parts[last].edge && !m.Streaming && m.WelcomeID == 0 {
		macro := op.Record(gtx.Ops)
		size := p.mediaFooter(cgtx, r, l).Size
		r.time = timePlate{call: macro.Stop(), size: size}
		// Where the time goes on them, the media end the bubble: their
		// bottom corners are round as its, but over the comments bar.
		if !p.showsComments(m) {
			shape := shapeOf(gtx, join, m.Outgoing)
			inset := gtx.Dp(mediaInset)
			r.corners.se, r.corners.sw = max(1, shape.se-inset), max(1, shape.sw-inset)
		}
	}
	egtx := cgtx
	egtx.Constraints.Max.X += 2 * out
	r.fill = 0
	// What is not text is no wider in a plain message than in a bubble.
	wgtx := cgtx
	widgets := widgetWidth(gtx.Metric, most, plain)
	wgtx.Constraints.Max.X = widgets
	for i, part := range parts {
		var lp laidPart
		switch {
		case part.kind == partSpace:
			lp.size.Y = gtx.Dp(part.space)
		case part.kind == partReply:
			reply = i
		case part.kind == partReactions:
			reactions = i
		case part.kind == partText && media:
			// Laid out next, around the media.
		case part.edge:
			// Drawn once the bubble's width is known.
			var timed image.Point
			lp.size, timed = r.edgeMediaSize(gtx.Metric, &m, egtx.Constraints.Max.X)
			r.time.drawn = timeFits(r.time, timed, gtx.Dp(8))
			lp.x = -out
			base = max(base, lp.size.X-2*out)
		default:
			pgtx := cgtx
			if part.kind == partWidget || part.kind == partMedia {
				pgtx = wgtx
			}
			macro := op.Record(gtx.Ops)
			lp.size = part.widget(pgtx).Size
			lp.call = macro.Stop()
			base = max(base, lp.size.X)
		}
		laid = append(laid, lp)
	}
	// The captions, the message's own or its album's.
	captions := base
	for i, part := range parts {
		if part.kind != partText || !media {
			continue
		}
		tr := r
		if part.row != nil {
			tr = part.row
		}
		tgtx := cgtx
		if !plain {
			tgtx.Constraints.Max.X = p.captionWidth(cgtx, tr, l, animate, captions)
		}
		macro := op.Record(gtx.Ops)
		laid[i].size = part.widget(tgtx).Size
		laid[i].call = macro.Stop()
		if !plain {
			tr.caption.check(laid[i].size.Y)
		}
		base = max(base, laid[i].size.X)
	}
	onMedia := r.time.drawn
	// A plain message's time is on the line of the name; one without it has
	// none, but for what else the line of the time tells.
	timeless := plain && (join&joinAbove == 0 || !plainTold(&m))
	macro := op.Record(gtx.Ops)
	var footer layout.Dimensions
	if !timeless {
		footer = p.bubbleFooter(cgtx, r, l)
	}
	foot := macro.Stop()
	if !onMedia {
		base = max(base, footer.Size.X)
	}
	right, bottom, onText := r.lastLine()
	onText = onText && r.textLast && m.WelcomeID == 0
	if onText {
		if end := right + gtx.Dp(footerGap) + footer.Size.X; end <= most {
			base = max(base, end)
		} else {
			onText = false
		}
	}
	var fit reactionFit
	if reactions >= 0 {
		chips := p.measureReactions(cgtx, r, m, animate)
		fit = newReactionFit(gtx, r, chips, base, most, footer.Size)
	}
	if reply >= 0 {
		// The reply wraps to the width the reactions keep the bubble at,
		// when they keep it wider than the rest.
		within := base
		if reactions >= 0 {
			_, within, _ = fit.at(fit.choose())
		}
		macro := op.Record(gtx.Ops)
		laid[reply].size = p.replyQuote(cgtx, r, m, l, within, p.title).Size
		laid[reply].call = macro.Stop()
		base = max(base, laid[reply].size.X)
	}
	onChips := false
	if reactions >= 0 {
		fit.base = base
		w := fit.choose()
		if plain {
			// With no bubble to keep narrow they take the whole width.
			w = most
		}
		_, _, onChips = fit.at(w)
		macro := op.Record(gtx.Ops)
		laid[reactions].size = p.placeReactions(cgtx, r, r.chips, w).Size
		laid[reactions].call = macro.Stop()
	}
	width := 0
	for i, lp := range laid {
		if parts[i].kind != partSpace {
			width = max(width, lp.size.X+2*lp.x)
		}
	}
	if m.WelcomeID == 0 && !timeless && !onMedia {
		width = max(width, footer.Size.X)
		if onText {
			// The text is the last of what the bubble holds.
			width = max(width, right+gtx.Dp(footerGap)+footer.Size.X)
		} else if onChips {
			width = max(width, r.lastChips.Max.X+gtx.Dp(footerGap)+footer.Size.X)
		}
	}
	for i, part := range parts {
		if !part.edge {
			continue
		}
		if !plain {
			width = max(width, least)
			r.fill = width + 2*out
		}
		macro := op.Record(gtx.Ops)
		laid[i].size = part.widget(egtx).Size
		laid[i].call = macro.Stop()
	}
	y, textTop, chipsTop, mediaBottom := -lift, 0, 0, 0
	for i, lp := range laid {
		if i == last {
			mediaBottom = y + lp.size.Y
		}
		switch parts[i].kind {
		case partSpace:
			y += lp.size.Y
			continue
		case partText:
			textTop = y
		case partArticle:
			r.articleAbove = y
		case partReactions:
			chipsTop = y
		}
		stack := op.Offset(image.Pt(lp.x, y)).Push(gtx.Ops)
		lp.call.Add(gtx.Ops)
		stack.Pop()
		y += lp.size.Y
	}
	if r.capture.on {
		c := &r.capture
		c.bubble, c.footer, c.onText, c.plate, c.textLast = true, footer.Size, onText, r.time.size, r.textLast
		if reactions >= 0 {
			c.chips, c.chipRow = append(c.chips[:0], fit.widths...), fit.row
		}
		c.parts = c.parts[:0]
		for i, part := range parts {
			room := most
			if part.kind == partWidget || part.kind == partMedia {
				room = widgets
			}
			c.parts = append(c.parts, p.partProfile(r, part, laid[i].size, room))
		}
	}
	if m.WelcomeID != 0 || timeless {
		return layout.Dimensions{Size: image.Pt(width, y)}
	}
	if onMedia {
		// The media end the bubble, mediaInset from its bottom as from its
		// sides, the time on them.
		return layout.Dimensions{Size: image.Pt(width, mediaBottom-(gtx.Dp(bubblePadBottom)-gtx.Dp(mediaInset)))}
	}
	at := image.Pt(0, y+gtx.Dp(footerSpace))
	height := at.Y + footer.Size.Y
	switch {
	case onText:
		at.Y = textTop + bottom - footer.Size.Y
		height = y
	case last >= 0 && parts[last].kind == partMedia && m.Kind == model.MessageVoice &&
		r.time.voiceLine.Y >= footer.Size.Y && r.time.voiceLine.X+gtx.Dp(footerGap)+footer.Size.X <= width:
		// The sent time fits beside the duration under the waveform.
		at.Y = mediaBottom - (r.time.voiceLine.Y+footer.Size.Y)/2
		height = mediaBottom
	case onChips:
		// The reactions are: the time is in the middle of their last row.
		row := r.lastChips
		at.Y = chipsTop + row.Min.Y + (row.Dy()-footer.Size.Y)/2
		height = y
	}
	at.X = width - footer.Size.X
	stack := op.Offset(at).Push(gtx.Ops)
	foot.Add(gtx.Ops)
	stack.Pop()
	return layout.Dimensions{Size: image.Pt(width, height)}
}

// timePlate is the time of a message on a plate, for the tile of media
// that end its bubble to draw in its corner: recorded by the bubble, and
// drawn, when the tile has room for it, by mediaTile, which sets drawn.
type timePlate struct {
	call  op.CallOp
	size  image.Point
	drawn bool
	// A voice message reserves this much of its bottom line for the
	// duration, elapsed time and unread dot. Zero for external players.
	voiceLine image.Point
}

// mediaFooter is the line of the time of the message r shows on a plate,
// as on media: the footer's, in the colors of the plates over pictures.
func (p *chatPage) mediaFooter(gtx layout.Context, r *messageRow, l localization.Catalog) layout.Dimensions {
	msg := &r.shown
	sc := scheme(gtx)
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 2, Bottom: 2, Left: 7, Right: 7}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return messageFooterIn(gtx, *msg, l, !p.showsComments(*msg), p.sendState(gtx, *msg), sc.InverseSurface.OnColor)
	})
	call := macro.Stop()
	fillRounded(gtx, sc.InverseSurface.Color.SetOpacity(0.55), dims.Size, dims.Size.Y/2)
	call.Add(gtx.Ops)
	return dims
}

// bubbleFooter is the line of the time of the message r shows, which it
// reads from the row, as bubbleContent does.
func (p *chatPage) bubbleFooter(gtx layout.Context, r *messageRow, l localization.Catalog) layout.Dimensions {
	msg := &r.shown
	if msg.Playlist || msg.WelcomeID != 0 {
		// Neither a profile song nor a welcome preview has a delivery time.
		return layout.Dimensions{}
	}
	if msg.Streaming {
		// A draft a bot streams turns a ring before its time while the
		// bot writes it.
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.writing.sized(gtx, l, 12) }),
			layout.Rigid(layout.Spacer{Width: 6}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return messageFooter(gtx, *msg, l, false, model.SendNone) }))
	}
	return messageFooter(gtx, *msg, l, !p.showsComments(*msg), p.sendState(gtx, *msg))
}

// messageFooter is the line at the bottom of a bubble: comments and views
// of a post, its author, whether it was edited, its time, and the mark of
// state, of a message the account sent. The comments are left to the
// comments bar when it is not counted here.
func messageFooter(gtx layout.Context, m model.Message, l localization.Catalog, countComments bool, state model.SendState) layout.Dimensions {
	return messageFooterIn(gtx, m, l, countComments, state, scheme(gtx).SurfaceVariant.OnColor)
}

// messageFooterIn is messageFooter in col.
func messageFooterIn(gtx layout.Context, m model.Message, l localization.Catalog, countComments bool, state model.SendState, col token.MatColor) layout.Dimensions {
	var items []layout.FlexChild
	text := func(s string) {
		items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, s, token.TypestyleLabelSmall, col, 1)
		}))
	}
	counter := func(icon wdk.IconWidget, n int) {
		items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(gtx.Dp(14), gtx.Dp(14)), func(gtx layout.Context) layout.Dimensions { return icon(gtx, col) })
		}), layout.Rigid(layout.Spacer{Width: 3}.Layout))
		text(shortCount(n))
		items = append(items, layout.Rigid(layout.Spacer{Width: 8}.Layout))
	}
	if m.Comments > 0 && countComments {
		counter(iconComments, m.Comments)
	}
	if m.Views > 0 {
		counter(iconViews, m.Views)
	}
	if m.Scheduled != nil {
		if m.Scheduled.Schedule.WhenOnline {
			if state == model.SendNone {
				return layout.Dimensions{}
			}
			return sendStateMark(gtx, state, sendStateMarkSize, col)
		}
		if m.Scheduled.Schedule.Repeat != 0 {
			items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(gtx.Dp(14), gtx.Dp(14)), func(gtx layout.Context) layout.Dimensions { return iconRepeat(gtx, col) })
			}), layout.Rigid(layout.Spacer{Width: 3}.Layout))
		}
	}
	if !m.ExpiresAt.IsZero() {
		items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return secretCountdown{until: m.ExpiresAt, ttl: m.LifeTime}.line(gtx, l, col)
		}))
		text(" · ")
	}
	if m.Translated != 0 {
		// What it says is not what was written.
		items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(gtx.Dp(12), gtx.Dp(12)), func(gtx layout.Context) layout.Dimensions { return iconTranslate(gtx, col) })
		}), layout.Rigid(layout.Spacer{Width: 4}.Layout))
	}
	text(footerText(gtx, m, l))
	if state != model.SendNone {
		items = append(items, layout.Rigid(layout.Spacer{Width: 3}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return sendStateMark(gtx, state, sendStateMarkSize, col)
		}))
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
}

// footerText is the line of a message's time: who signed it, whether it
// was edited or deleted, with the look's marks, and the time.
func footerText(gtx layout.Context, m model.Message, l localization.Catalog) string {
	if e := m.Ephemeral; e != nil {
		label := l.T("ephemeral.you")
		if e.Anchored {
			label = l.T("ephemeral.updated")
		} else if m.Outgoing {
			label = l.T("ephemeral.private")
			if e.Receiver != "" {
				label = l.Format("ephemeral.to", map[string]string{"user": e.Receiver})
			}
		}
		return label + " · " + m.Date.Local().Format(timeFormat(gtx))
	}
	if m.LocalStatus != "" {
		return m.LocalStatus + " · " + m.Date.Local().Format(timeFormat(gtx))
	}
	look := lookOf(gtx)
	key := footerKey{date: m.Date.Unix(), format: timeFormat(gtx), author: m.PostAuthor}
	_, key.zone = m.Date.Local().Zone()
	if !m.EditedAt.IsZero() {
		key.edited = look.EditedMark
		if key.edited == "" {
			key.edited = l.T("history.edited")
		}
	}
	if m.Deleted {
		key.deleted = look.DeletedMark
		if key.deleted == "" {
			key.deleted = l.T("history.deleted_mark")
		}
	}
	footers.mu.Lock()
	defer footers.mu.Unlock()
	if text, ok := footers.texts[key]; ok {
		return text
	}
	if footers.texts == nil || len(footers.texts) >= footersKept {
		footers.texts = make(map[footerKey]string)
	}
	text := writeFooter(m, key)
	footers.texts[key] = text
	return text
}

// footerKey is what the line of a message's time is made of.
type footerKey struct {
	date            int64
	zone            int
	format, author  string
	edited, deleted string
}

// footersKept is how many lines of time footers keeps before it starts
// afresh: those of the messages of a few screens.
const footersKept = 1024

// footers keeps the lines of time written, which every message shown asked
// for in every frame, each a slice and two strings made anew. Windows ask
// from their own goroutines.
var footers struct {
	mu    sync.Mutex
	texts map[footerKey]string
}

// writeFooter writes the line of time of m that key describes.
func writeFooter(m model.Message, key footerKey) string {
	var parts []string
	if key.author != "" {
		parts = append(parts, key.author)
	}
	if key.edited != "" {
		parts = append(parts, key.edited)
	}
	if key.deleted != "" {
		// Kept after Telegram deleted it, with AyuGram's mark.
		parts = append(parts, key.deleted)
	}
	parts = append(parts, m.Date.Local().Format(key.format))
	return strings.Join(parts, " · ")
}

// shortCount writes a count as Telegram does: 1.2K, 3.4M.
func shortCount(n int) string {
	switch {
	case n >= 1_000_000:
		return strconv.FormatFloat(float64(n)/1_000_000, 'f', 1, 64) + "M"
	case n >= 10_000:
		return strconv.Itoa(n/1000) + "K"
	case n >= 1000:
		return strconv.FormatFloat(float64(n)/1000, 'f', 1, 64) + "K"
	}
	return strconv.Itoa(n)
}

// reactions draws the reactions to m as chips that wrap onto more lines, in
// Telegram Desktop's order; the account's own are in the primary color. A
// click on a chip chooses the reaction or takes it back, as in Telegram
// Desktop; the paid one is left to clients that pay.
func (p *chatPage) reactions(gtx layout.Context, r *messageRow, m model.Message, animate bool) layout.Dimensions {
	chips := p.measureReactions(gtx, r, m, animate)
	return p.placeReactions(gtx, r, chips, gtx.Constraints.Max.X)
}

// reactionChip is the chip of a reaction laid out, before it is placed.
type reactionChip struct {
	call                op.CallOp
	size                image.Point
	background, content token.MatColor
	// still is set for a chip that takes no clicks: the paid reaction's,
	// or any where the account cannot react.
	still bool
	// label names the chip to accessibility: its emoji and its count;
	// chosen, whether the account chose it.
	label  string
	chosen bool
}

// measureReactions lays out the chips of the reactions to m, which the row
// keeps, and chooses or takes back the reaction of one clicked.
func (p *chatPage) measureReactions(gtx layout.Context, r *messageRow, m model.Message, animate bool) []reactionChip {
	var rank func(model.Reaction) (int, bool)
	if orderer, ok := p.source.(model.ReactionOrderer); ok {
		rank = orderer.ReactionRank
	}
	r.shownReactions = model.ShownReactions(r.shownReactions, m.Reactions, rank)
	reactions := r.shownReactions
	sc := scheme(gtx)
	for len(r.reactions) < len(reactions) {
		r.reactions = append(r.reactions, surface{})
	}
	reactor, canReact := p.source.(model.Reactor)
	canReact = canReact && p.canReact(m)
	chips := r.chips[:0]
	for i, reaction := range reactions {
		if r.reactions[i].Clicked(gtx) && canReact && !reaction.Paid {
			if r.news && p.reactNews != nil {
				p.reactNews(m, reaction)
			} else {
				reactor.ToggleReaction(m, reaction, p.reportMedia)
			}
		}
		background, content := reactionChipColors(sc, reaction.Chosen, m.Outgoing)
		count := shortCount(reaction.Count)
		cgtx := gtx
		cgtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, gtx.Dp(40))}
		// The chip is as high as its count's line, whatever font draws the
		// emoji: one that the text's fonts lack comes from a font of other
		// metrics (Noto Sans Symbols 2 on Haiku, which has no emoji font),
		// whose taller line made its chips taller than the rest, their rows
		// uneven, and the row's height other than what its profile tells.
		measure := op.Record(gtx.Ops)
		line := label(cgtx, count, token.TypestyleLabelLargeEmphasized, content, 1)
		measure.Stop()
		top, side, end := gtx.Dp(4), gtx.Dp(8), gtx.Dp(10)
		height := line.Size.Y + 2*top
		inner := op.Record(gtx.Ops)
		// An emoji of the fonts sits on the count's baseline, which puts
		// its middle at the digits', as in Telegram Desktop; a picture
		// is centered on them.
		align := layout.Baseline
		if reaction.DocumentID != 0 {
			align = layout.Middle
		}
		fgtx := cgtx
		fgtx.Constraints.Max.X = max(0, cgtx.Constraints.Max.X-side-end)
		dims := layout.Flex{Alignment: align}.Layout(fgtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.reactionIcon(gtx, reaction, animate)
			}),
			layout.Rigid(layout.Spacer{Width: 5}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, count, token.TypestyleLabelLargeEmphasized, content, 1)
			}),
		)
		call := inner.Stop()
		// The count's baseline where it is in a chip of the count alone; a
		// picture's row centered.
		y := top + line.Size.Y - line.Baseline - (dims.Size.Y - dims.Baseline)
		if align == layout.Middle {
			y = (height - dims.Size.Y) / 2
		}
		macro := op.Record(gtx.Ops)
		offset(gtx, image.Pt(side, y), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return dims
		})
		size := image.Pt(side+dims.Size.X+end, height)
		name := strings.TrimSpace(reaction.Emoji + " " + count)
		chips = append(chips, reactionChip{call: macro.Stop(), size: size, background: background, content: content, still: !canReact || reaction.Paid, label: name, chosen: reaction.Chosen})
	}
	r.chips = chips
	return chips
}

// reactionGap is the space between reaction chips, across and down.
const reactionGap unit.Dp = 6

// placeReactions draws chips in rows width wide, a chip that would go
// past the end starting the next, and keeps the last row in the row.
func (p *chatPage) placeReactions(gtx layout.Context, r *messageRow, chips []reactionChip, width int) layout.Dimensions {
	gap := gtx.Dp(reactionGap)
	x, y, lineHeight, widest := 0, 0, 0, 0
	for i, c := range chips {
		if x > 0 && x+c.size.X > width {
			x, y = 0, y+lineHeight+gap
			lineHeight = 0
		}
		chip := &r.reactions[i]
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			if c.still {
				fillRounded(gtx, c.background, c.size, c.size.Y/2)
				c.call.Add(gtx.Ops)
				return layout.Dimensions{Size: c.size}
			}
			style := surfaceStyle{radius: c.size.Y / 2, background: c.background, content: c.content, button: c.label, checkable: true, selected: c.chosen}
			return chip.Layout(gtx, c.size, style, func(gtx layout.Context) layout.Dimensions {
				c.call.Add(gtx.Ops)
				return layout.Dimensions{Size: c.size}
			})
		})
		x += c.size.X
		widest = max(widest, x)
		lineHeight = max(lineHeight, c.size.Y)
		r.lastChips = image.Rect(0, y, x, y+lineHeight)
		x += gap
	}
	return layout.Dimensions{Size: image.Pt(widest, y+lineHeight)}
}

// reactionRows wraps chips of widths into rows w wide, gap apart, as
// placeReactions does, and tells how many rows they take, how wide the
// widest is and where the last ends.
func reactionRows(widths []int, gap, w int) (rows, widest, last int) {
	x := 0
	rows = 1
	for _, cw := range widths {
		if x > 0 && x+cw > w {
			rows++
			x = 0
		}
		x += cw
		widest = max(widest, x)
		last = x
		x += gap
	}
	return rows, widest, last
}

// firstRow is how wide the first row of chips of widths is, wrapped at w,
// gap apart.
func firstRow(widths []int, gap, w int) int {
	x := 0
	for _, cw := range widths {
		if x > 0 && x+cw > w {
			break
		}
		x += cw + gap
	}
	return max(0, x-gap)
}

// reactionFit chooses the width a bubble's reactions wrap at, from the
// widths of their chips, the width of the rest of what the bubble holds and
// the time's. Telegram Desktop wraps them at the widest a bubble may be;
// here they wrap where the bubble is narrowest without growing taller, so
// that the rows come out even, and, where the chips alone would make it
// much wider than the rest, onto a row more.
type reactionFit struct {
	widths []int
	// gap is between the chips, row the height of a row of them.
	gap, row int
	// base is how wide the rest of the bubble is, most the widest it may be.
	base, most int
	foot       image.Point
	// footGap is the space before the time beside the chips; footSpace, over
	// one on a line of its own.
	footGap, footSpace int
	// worth is the least width a row more must save.
	worth int
}

// minChipsPerRow is the fewest chips a row has on average where the
// reactions take a row more to keep a bubble narrow.
const minChipsPerRow = 2

func newReactionFit(gtx layout.Context, r *messageRow, chips []reactionChip, base, most int, foot image.Point) reactionFit {
	widths := r.chipWidths[:0]
	row := 0
	for _, c := range chips {
		widths = append(widths, c.size.X)
		row = max(row, c.size.Y)
	}
	r.chipWidths = widths
	return reactionFit{widths: widths, gap: gtx.Dp(reactionGap), row: row, base: base, most: most, foot: foot,
		footGap: gtx.Dp(footerGap), footSpace: gtx.Dp(footerSpace), worth: gtx.Dp(64)}
}

// at tells how high the reactions and the time under them are when the
// chips wrap at w, how wide the bubble is then, and whether the time is on
// the chips' last row: where it fits within w, or the rest of the bubble.
// It goes on a line of its own otherwise, which choose weighs as a row of
// chips more: a long signature of a post's author beside the chips made
// the bubble as wide as they and it, half of it empty over them.
func (f *reactionFit) at(w int) (height, width int, inline bool) {
	rows, widest, last := reactionRows(f.widths, f.gap, w)
	height = rows*f.row + (rows-1)*f.gap
	width = max(f.base, widest)
	if end := last + f.footGap + f.foot.X; end <= max(w, f.base) && end <= f.most {
		return height, max(width, end), true
	}
	return height + f.footSpace + f.foot.Y, max(width, f.foot.X), false
}

// choose is the width the chips wrap at. A row ends where a chip, or the
// time after the last, ends, so only the widths of runs of chips, with the
// time or without it, are tried. Of the ways no higher than the fewest
// rows take, and of those a row higher, each of those about as narrow as
// the narrowest of its kind, with the time on the chips' row rather than
// alone on a line, then the lowest: a line or a row more is taken for the
// width it saves, not for a few px. The higher is taken where it saves a
// fifth of the width, at least worth; worth alone where the reactions then
// keep to the rest of the bubble.
func (f *reactionFit) choose() int {
	least := 0
	for _, w := range f.widths {
		least = max(least, w)
	}
	if len(f.widths) == 0 || least >= f.most {
		return f.most
	}
	type pick struct {
		w, height, width int
		// inline is set where the time is on the chips' last row, and
		// settled where that row is no wider than the first.
		inline, settled bool
	}
	tallest, _, _ := f.at(f.most)
	fewest, _, _ := reactionRows(f.widths, f.gap, f.most)
	// each calls visit with every width to try, and how high and wide the
	// bubble is at it, and whether it is no higher than the fewest rows,
	// or a row higher.
	each := func(visit func(p pick, even, taller bool)) {
		try := func(w int) {
			if w < least || w > f.most {
				return
			}
			height, width, inline := f.at(w)
			// A row more of chips holds a couple each: one alone on its
			// row looks scattered, and saves little. The time on a line of
			// its own scatters none.
			rows, _, last := reactionRows(f.widths, f.gap, w)
			few := rows > fewest && len(f.widths) < minChipsPerRow*rows
			settled := last <= firstRow(f.widths, f.gap, w)
			visit(pick{w, height, width, inline, settled}, height <= tallest, height <= tallest+f.row+f.gap && !few)
		}
		try(f.most)
		try(f.base)
		for i := range f.widths {
			run := 0
			for j := i; j < len(f.widths) && run <= f.most; j++ {
				if j > i {
					run += f.gap
				}
				run += f.widths[j]
				try(run)
				try(run + f.footGap + f.foot.X)
			}
		}
	}
	narrowEven, narrowTaller := -1, -1
	each(func(p pick, even, taller bool) {
		if even && (narrowEven < 0 || p.width < narrowEven) {
			narrowEven = p.width
		}
		if taller && (narrowTaller < 0 || p.width < narrowTaller) {
			narrowTaller = p.width
		}
	})
	// better is whether q beats p: the time beside the chips, not alone on
	// a line under them, then a lower bubble, then a narrower one, then
	// the last row no wider than the first, then rows as even as they can
	// be: the chips wrapped as narrow as they go on as many rows, where the
	// rest of the bubble is wider than they.
	better := func(p, q pick) bool {
		switch {
		case p.w < 0:
			return true
		case q.inline != p.inline:
			return q.inline
		case q.height != p.height:
			return q.height < p.height
		case q.width != p.width:
			return q.width < p.width
		case q.settled != p.settled:
			return q.settled
		}
		return q.w < p.w
	}
	slack := f.worth / 2
	even, taller := pick{w: -1}, pick{w: -1}
	each(func(q pick, isEven, isTaller bool) {
		if isEven && q.width <= narrowEven+slack && better(even, q) {
			even = q
		}
		if isTaller && q.width <= narrowTaller+slack && better(taller, q) {
			taller = q
		}
	})
	// Where the reactions then keep to the rest of the bubble, worth alone
	// does.
	saves := max(f.worth, even.width/5)
	if taller.width <= f.base {
		saves = f.worth
	}
	if taller.w >= 0 && taller.width <= even.width-saves {
		return taller.w
	}
	return even.w
}

// reactionChipColors are the background and the content of a reaction's
// chip in a bubble of sc, as Telegram Desktop's: the bubble's accent,
// faint, under the accent's text (kInNonChosenOpacity,
// kOutNonChosenOpacity), and solid for the account's own. The bubble's
// colors are a chat theme's where it has one, which the app's containers
// are not: chips of those were darker than a dark theme's bubble.
func reactionChipColors(sc *token.Scheme, chosen, outgoing bool) (background, content token.MatColor) {
	if chosen {
		return sc.Primary.Color, sc.Primary.OnColor
	}
	faint := token.OpacityLevel(.12)
	if outgoing {
		faint = .18
	}
	return sc.Primary.Color.SetOpacity(faint), sc.Primary.Color
}

// reactionIcon draws a reaction's emoji, custom emoji or the star of paid
// reactions.
func (p *chatPage) reactionIcon(gtx layout.Context, reaction model.Reaction, animate bool) layout.Dimensions {
	size := gtx.Dp(18)
	if reaction.DocumentID != 0 && p.media != nil {
		if frame := customEmoji(p.media, p.images, reaction.DocumentID, size, animate && wdk.AnimationAllowed(gtx, wdk.AnimationEmoji), scheme(gtx).Surface.OnColor.AsNRGBA()); frame != nil {
			return drawImage(gtx, p.images, frame, image.Pt(size, size))
		}
		if reaction.Emoji == "" {
			return layout.Dimensions{Size: image.Pt(size, size)}
		}
	}
	emoji := reaction.Emoji
	if reaction.Paid {
		emoji = "⭐"
	}
	return label(gtx, emoji, token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 1)
}

// repliedTo is what is told of the message another replies to: who wrote it
// and what, text in place of runs where it is not at hand, and how a quote
// of its sender looks. quoted is set for a part of it quoted, and found when
// it is there, by sender.
type repliedTo struct {
	name, text string
	runs       []model.TextRun
	look       quoteLook
	quoted     bool
	found      bool
	// own is set for one of the account's own.
	own    bool
	sender int64
}

// replied is what is told of the message m replies to, or of the story.
func (p *chatPage) replied(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, channelTitle string) repliedTo {
	if story := m.ReplyToStory; story != nil && m.ReplyToMessageID == 0 {
		name := story.From
		if name == "" {
			name = l.T("history.story")
		}
		return repliedTo{name: name, text: l.T("history.story"), look: p.peerLook(gtx, story.Peer), found: true, sender: story.Peer}
	}
	replied, state, known := p.referenced(m.Key.ChatID, m.ReplyToMessageID)
	name, text := l.T("history.reply_missing"), ""
	var runs []model.TextRun
	switch {
	case known && state == model.LookupLoading:
		text = l.T("service.loading")
	case known && state == model.LookupGone:
		text = l.T("service.deleted_message")
	}
	look := quoteLook{accent: scheme(gtx).Primary.Color}
	sender := int64(0)
	if state == model.LookupFound {
		var senderName string
		sender, senderName = p.quotedSender(replied)
		if senderName != "" {
			name = senderName
		} else if replied.Post && channelTitle != "" {
			// A channel post, as the post at the top of its comments.
			name = channelTitle
		} else if replied.Outgoing {
			name = l.T("history.you")
		}
		if !replied.Outgoing {
			look = p.peerLook(gtx, sender)
		}
		if m.Outgoing {
			look = look.inOutgoing(gtx)
		}
		runs = p.quoteRuns(replied, l)
	}
	quoted := m.ReplyQuoted && !r.news
	if quoted {
		runs = []model.TextRun{{Text: m.ReplyQuote}}
	}
	if r.news {
		if quote := strings.Join(strings.Fields(m.ReplyQuote), " "); quote != "" {
			runs = []model.TextRun{{Text: quote}}
			name = channelTitle
		} else if state == model.LookupFound && len(runs) == 0 {
			runs = []model.TextRun{{Text: newsAttachment(replied, l)}}
		}
	}
	return repliedTo{name: name, text: text, runs: runs, look: look, quoted: quoted, found: state == model.LookupFound, own: replied.Outgoing, sender: sender}
}

// replyQuote draws the message a message replies to, as a quote in its
// sender's color with their pattern; a click shows it. As Telegram
// Desktop's Reply: a reply's text takes one line, cut where it ends, and
// widens the bubble by maxSignatureSize at most; a part of the message
// quoted (ReplyQuoted) takes its lines, up to replyQuoteLines, with a
// quote mark.
func (p *chatPage) replyQuote(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, within int, channelTitle string) layout.Dimensions {
	if m.ReplyToStory != nil && m.ReplyToMessageID == 0 {
		return p.storyQuote(gtx, r, *m.ReplyToStory, l)
	}
	q := p.replied(gtx, r, m, l, channelTitle)
	name, text, runs, look, quoted := q.name, q.text, q.runs, q.look, q.quoted

	inset := layout.Inset{Top: 5, Bottom: 5, Left: 11, Right: 10}
	if quoted {
		// Room for the quote mark, as Telegram Desktop's blockquote.
		inset.Right = 20
	}
	least := gtx.Dp(120)
	lines := 1
	if r.news {
		lines = 2
	} else if quoted {
		lines = replyQuoteLines
	} else if len(runs) > 0 {
		var w int
		var named, line, lineHeight int
		lines, w, named, line, lineHeight = p.replyLines(gtx, name, runs, inset, least, within)
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, w)
		if r.capture.on {
			// As wide as they are, which a narrower bubble cuts.
			_ = named
			natural := gtx
			natural.Constraints = layout.Constraints{Max: image.Pt(1<<20, gtx.Constraints.Max.Y)}
			macro := op.Record(gtx.Ops)
			named = label(natural, name, token.TypestyleLabelLargeEmphasized, look.accent, 1).Size.X
			line = p.quoteLines(natural, runs, scheme(gtx).Surface.OnColor, 1).Size.X
			macro.Stop()
			r.capture.reply = replyProfile{named: named, line: line, lineHeight: lineHeight, lines: lines, pad: gtx.Dp(inset.Left + inset.Right), least: least}
		}
	}
	macro := op.Record(gtx.Ops)
	dims := inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, name, token.TypestyleLabelLargeEmphasized, look.accent, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if runs != nil {
					return p.quoteLines(gtx, runs, scheme(gtx).Surface.OnColor, lines)
				}
				if text == "" {
					return layout.Dimensions{}
				}

				return label(gtx, text, token.TypestyleBodySmall, scheme(gtx).Surface.OnColor, 1)
			}),
		)
	})
	call := macro.Stop()
	size := image.Pt(max(dims.Size.X, least), dims.Size.Y)
	if r.capture.on {
		r.capture.reply.size = size
	}
	radius := gtx.Dp(6)
	return r.reply.Layout(gtx, size, quoteStyle(radius, look, name), func(gtx layout.Context) layout.Dimensions {
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		p.drawQuote(gtx, size, look)
		if quoted {
			mark := gtx.Dp(14)
			offset(gtx, image.Pt(size.X-mark-gtx.Dp(4), gtx.Dp(4)), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(mark, mark))
				return iconQuote(gtx, look.accent)
			})
		}
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
}

// replyQuoteLines is how many lines a part quoted takes at most, Telegram
// Desktop's kNonExpandedLinesLimit.
const replyQuoteLines = 5

// replyTextMost is how much a reply's text widens its bubble at most,
// Telegram Desktop's maxSignatureSize; the name widens it whole.
const replyTextMost = 144

// quotedSender is who wrote replied, a message of the open chat, and their
// name: its sender, or in a chat with one person that person, whom
// Telegram does not name in the messages they send there.
func (p *chatPage) quotedSender(replied model.Message) (int64, string) {
	if p.kind == model.KindSecret && !replied.Outgoing {
		return replied.SenderID, p.title
	}
	if replied.SenderID == 0 && !replied.Outgoing && (p.kind == model.KindUser || p.kind == model.KindBot) {
		return replied.Key.ChatID, p.title
	}
	return replied.SenderID, replied.SenderName
}

// replyLines is how many lines the text of a reply takes, one, and how
// wide its quote is (replyLineCount). The name stays on its line whole.
//
// named and line are how wide the name and one line of the text are,
// lineHeight how high the line is.
func (p *chatPage) replyLines(gtx layout.Context, name string, runs []model.TextRun, inset layout.Inset, least, within int) (lines, width, named, line, lineHeight int) {
	pad := gtx.Dp(inset.Left + inset.Right)
	macro := op.Record(gtx.Ops)
	measure := gtx
	measure.Constraints = layout.Constraints{Max: image.Pt(max(0, gtx.Constraints.Max.X-pad), gtx.Constraints.Max.Y)}
	named = label(measure, name, token.TypestyleLabelLargeEmphasized, scheme(gtx).Primary.Color, 1).Size.X
	one := p.quoteLines(measure, runs, scheme(gtx).Surface.OnColor, 1).Size
	macro.Stop()
	line, lineHeight = one.X, one.Y
	lines, width = replyLineCount(gtx.Metric, named, line, pad, least, within)
	return lines, width, named, line, lineHeight
}

// replyLineCount is replyLines' choice for a reply whose name is named
// wide and text, on one line, line wide, pad its padding, least the
// narrowest it is: one line, as wide as it is where the rest of the bubble
// is within wide; otherwise as wide as the rest, its name, or its text cut
// at replyTextMost, as Telegram Desktop's Reply::updateName.
func replyLineCount(m unit.Metric, named, line, pad, least, within int) (lines, width int) {
	one := max(named, line) + pad
	if one <= within {
		return 1, one
	}
	return 1, min(one, max(within, named+pad, least, min(line, m.Dp(replyTextMost))+pad))
}

// storyQuote draws the story a message replies to, as Telegram Desktop's
// reply to one: whose it is and the word; a click opens it.
func (p *chatPage) storyQuote(gtx layout.Context, r *messageRow, story model.StoryRef, l localization.Catalog) layout.Dimensions {
	look := p.peerLook(gtx, story.Peer)
	color := look.accent
	name := story.From
	if name == "" {
		name = l.T("history.story")
	}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 5, Bottom: 5, Left: 11, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, name, token.TypestyleLabelLargeEmphasized, color, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("history.story"), token.TypestyleBodySmall, scheme(gtx).Surface.OnColor, 1)
			}),
		)
	})
	call := macro.Stop()
	size := image.Pt(max(dims.Size.X, gtx.Dp(120)), dims.Size.Y)
	radius := gtx.Dp(6)
	return r.reply.Layout(gtx, size, quoteStyle(radius, look, name), func(gtx layout.Context) layout.Dimensions {
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		p.drawQuote(gtx, size, look)
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
}

// quoteRuns are the line a quote of m shows: what media it has and its
// text, on one line, with its custom emoji, which Telegram Desktop's
// quotes draw as they are: as plain text they would be their fallback
// emoji.
func quoteRuns(m model.Message, l localization.Catalog) []model.TextRun {
	var emoji []model.Entity
	for _, e := range m.Entities {
		if e.Kind == model.EntityEmoji {
			emoji = append(emoji, e)
		}
	}
	var runs []model.TextRun
	for _, r := range model.TextRuns(m.Text, emoji) {
		runs = append(runs, model.TextRun{Text: strings.ReplaceAll(r.Text, "\n", " "), Emoji: r.Emoji})
	}
	if len(runs) > 0 {
		runs[0].Text = strings.TrimLeft(runs[0].Text, " ")
	}
	if media := foundText(model.Message{Kind: m.Kind, Media: m.Media, StoryOf: m.StoryOf}, l); media != "" {
		if len(runs) > 0 {
			media += ", "
		}
		runs = append([]model.TextRun{{Text: media}}, runs...)
	}
	if len(runs) == 0 && m.Todo != nil {
		return []model.TextRun{{Text: m.Todo.Title}}
	}
	if len(runs) == 0 {
		return []model.TextRun{}
	}
	return runs
}

// quotedRuns are the runs of a quote made before, and what of.
type quotedRuns struct {
	revision uint64
	kind     model.MessageKind
	text     string
	language localization.Catalog
	runs     []model.TextRun
}

// maxQuotedRuns is how many quotes' runs a page keeps: more than are on
// screen at a time.
const maxQuotedRuns = 64

// quoteRuns is the quoteRuns of m, made once: a quote is drawn in every
// frame, and while an emoji plays there are thirty of them a second.
func (p *chatPage) quoteRuns(m model.Message, l localization.Catalog) []model.TextRun {
	if q, ok := p.quotes[m.Key]; ok && q.revision == m.ContentRevision && q.kind == m.Kind && q.text == m.Text && q.language == l {
		return q.runs
	}
	if p.quotes == nil || len(p.quotes) >= maxQuotedRuns {
		p.quotes = map[model.MessageKey]quotedRuns{}
	}
	runs := slices.Clip(quoteRuns(m, l))
	p.quotes[m.Key] = quotedRuns{m.ContentRevision, m.Kind, m.Text, l, runs}
	return runs
}

// quoteLine draws runs, a quote's line, in color.
func (p *chatPage) quoteLine(gtx layout.Context, runs []model.TextRun, color token.MatColor) layout.Dimensions {
	return p.quoteLines(gtx, runs, color, 1)
}

// quoteLines is quoteLine on up to lines lines, the text one paragraph.
func (p *chatPage) quoteLines(gtx layout.Context, runs []model.TextRun, color token.MatColor, lines int) layout.Dimensions {
	if len(runs) == 0 {
		return layout.Dimensions{}
	}
	return richLabel{runs: runs, style: token.TypestyleBodySmall, color: color, maxLines: lines, flat: true, media: p.media, images: p.images, animate: p.animate}.Layout(gtx)
}

// referenced is a message another one names, as the one it replies to:
// the loaded one, or else one the store looks up, which may be on its way
// or gone. known is false when the store cannot look it up.
func (p *chatPage) referenced(chat int64, id model.MessageID) (m model.Message, state model.LookupState, known bool) {
	if p.measuring {
		// Laid out off screen: nothing is looked up on Telegram for it.
		return p.measuredReference(id)
	}
	if chat == p.previous.chat && chat != 0 {
		if m, ok := p.messageByID(previousRow(id)); ok && m.Key.ChatID == chat {
			return originalGroupMessage(m), model.LookupFound, true
		}
	}
	if m, ok := p.messageByID(id); ok && m.Key.ChatID == chat {
		return m, model.LookupFound, true
	}
	if id < 0 {
		return model.Message{}, model.LookupGone, true
	}
	if s, ok := p.source.(model.MessageLookup); ok && chat != 0 {
		m, state = s.LookupMessage(chat, id)
		return m, state, true
	}
	return model.Message{}, model.LookupGone, false
}

// messageByID is the loaded message with the id, a part of an album too.
func (p *chatPage) messageByID(id model.MessageID) (model.Message, bool) {
	for _, m := range p.messages {
		if m.Key.MessageID == id {
			return m, true
		}
		for _, part := range m.Attachments {
			if part.Key.MessageID == id {
				return part, true
			}
		}
	}
	return model.Message{}, false
}

// forwardLine is the line of whom m, a forward, came from. Before the name
// is their avatar, as big as a custom emoji in the text, when Telegram told who
// they are, but in Saved Messages, which draws it beside the bubble, as
// Telegram Desktop's; a click on it opens their chat, as a group member's
// avatar does.
func (p *chatPage) forwardLine(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	text := l.T("history.forward")
	if m.ForwardName != "" {
		text = l.Format("history.forwarded_from", map[string]string{"name": m.ForwardName, "user": m.ForwardName})
	}
	line := func(gtx layout.Context) layout.Dimensions {
		if m.ForwardFromID == 0 || p.kind == model.KindSaved || p.avatar == nil {
			return label(gtx, text, token.TypestyleLabelMedium, sc.Primary.Color, 1)
		}
		// As big as a custom emoji in the message's text: one of this
		// small line's size was much smaller than those beside it.
		ty := wdk.GetMaterialTheme(gtx).Typescale[token.TypestyleBodyLarge]
		side := emojiBox(gtx, ty.Size).Size.X
		kind := model.KindUser
		if model.IsChannelID(m.ForwardFromID) {
			kind = model.KindChannel
		}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.avatar(gtx, m.ForwardFromID, kind, m.ForwardName, unit.Dp(float32(side)/gtx.Metric.PxPerDp))
			}),
			layout.Rigid(layout.Spacer{Width: 4}.Layout),
			// Rigid, not Flexed: a Flexed child is given the whole rest of
			// the width as its minimum, and the bubble grew to its widest
			// with it. Rigid still ends a long name with an ellipsis.
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, text, token.TypestyleLabelMedium, sc.Primary.Color, 1)
			}),
		)
	}
	if !p.forwardOpens(m) || p.selectionCount() > 0 {
		return line(gtx)
	}
	return clickTarget(gtx, &r.forward, gtx.Dp(4), func(gtx layout.Context) layout.Dimensions {
		pointer.CursorPointer.Add(gtx.Ops)
		return line(gtx)
	})
}

func (p *chatPage) viaLine(r *messageRow, bot string, l localization.Catalog) layout.Widget {
	text := l.Format("history.via_bot", map[string]string{"bot": bot})
	line := func(gtx layout.Context) layout.Dimensions {
		return label(gtx, text, token.TypestyleLabelMedium, scheme(gtx).Primary.Color, 1)
	}
	if p.openViaBot == nil || p.selectionCount() > 0 || p.snapshotting || r.news {
		return line
	}
	if r.via == nil {
		r.via = new(widget.Clickable)
	}
	return func(gtx layout.Context) layout.Dimensions {
		return clickTarget(gtx, r.via, gtx.Dp(4), func(gtx layout.Context) layout.Dimensions {
			semantic.Button.Add(gtx.Ops)
			semantic.LabelOp(text).Add(gtx.Ops)
			pointer.CursorPointer.Add(gtx.Ops)
			return line(gtx)
		})
	}
}

// layoutSenderLine is sender, the name of msg's sender id, with the boosts they
// gave the group after it, as Telegram Desktop has them: a click boosts it too.
func (p *chatPage) layoutSenderLine(gtx layout.Context, r *messageRow, msg *model.Message, id int64, sender string, l localization.Catalog) layout.Dimensions {
	if msg.SenderBoosts <= 0 {
		return p.layoutSenderName(gtx, id, sender)
	}
	count := ""
	if msg.SenderBoosts > 1 {
		count = strconv.Itoa(msg.SenderBoosts)
	}
	sc := scheme(gtx)
	side, gap := gtx.Dp(14), gtx.Dp(8)
	text := measureLabel(gtx, count, token.TypestyleLabelMedium)
	if count == "" {
		text.X = 0
	}
	mark := image.Pt(side+text.X, max(side, text.Y))
	name := gtx
	name.Constraints.Min.X = 0
	name.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gap-mark.X)
	dims := p.layoutSenderName(name, id, sender)
	// A little larger than what it shows, for a finger; it takes no room.
	pad := image.Pt(gtx.Dp(4), max(0, (dims.Size.Y-mark.Y)/2))
	offset(gtx, image.Pt(dims.Size.X+gap-pad.X, 0), func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(mark.X+2*pad.X, dims.Size.Y)
		style := surfaceStyle{radius: size.Y / 2, content: sc.SurfaceVariant.OnColor, button: l.Count("boost.boosts", msg.SenderBoosts, nil)}
		return r.boosts.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
			offset(gtx, image.Pt(pad.X, (size.Y-side)/2), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions { return iconBoost(gtx, sc.SurfaceVariant.OnColor) })
			})
			if count != "" {
				offset(gtx, image.Pt(pad.X+side, (size.Y-text.Y)/2), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return label(gtx, count, token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
				})
			}
			return layout.Dimensions{Size: size}
		})
	})
	dims.Size.X += gap + mark.X
	return dims
}

// layoutSenderName draws called, the name of sender id, over a message, in the
// sender's color, with all the marks beside it a chat's name has in the
// list: Telegram Desktop shows only the emoji status or the Premium star.
func (p *chatPage) layoutSenderName(gtx layout.Context, id int64, called string) layout.Dimensions {
	name := func(gtx layout.Context) layout.Dimensions {
		return label(gtx, called, token.TypestyleLabelLargeEmphasized, p.peerAccent(gtx, id), 1)
	}
	if p.senderBadges == nil {
		return name(gtx)
	}
	before, after := p.senderBadges(id, called)
	return withBadges(gtx, before, name, after)
}

// openStatusSet shows the set the emoji status emoji, clicked beside a
// sender's name, belongs to, once the emoji tells it.
func (p *chatPage) openStatusSet(emoji int64) {
	source, ok := p.source.(customEmojiSource)
	if !ok || emoji == 0 {
		return
	}
	ch := make(chan emojiSetResult, 1)
	p.statusSet = ch
	chat, invalidate := p.chat, p.invalidate
	go func() {
		defer crash.Recover("emoji set of a status", func(*crash.Panic) { ch <- emojiSetResult{chat: chat} })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		var ref *model.StickerSetRef
		if m, err := source.CustomEmoji(ctx, emoji); err == nil && m.Media != nil {
			ref = m.Media.StickerSet
		}
		ch <- emojiSetResult{chat: chat, ref: ref}
		invalidate()
	}()
}

// updateStatusSet opens the set openStatusSet found, if the page is still
// of the chat it was asked in.
func (p *chatPage) updateStatusSet() {
	select {
	case r := <-p.statusSet:
		p.statusSet = nil
		if r.chat == p.chat && r.ref != nil {
			p.stickers.open(p, *r.ref)
		}
	default:
	}
}
