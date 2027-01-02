// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"gio-mw/token"

	"gioui.org/f32"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// Plain messages are others' without bubbles, as Telegram Desktop's plain
// mode draws them (history_view_plain_layout.cpp): on a page of the color
// the bubbles had, in place of the wallpaper, each group under a line of its
// sender's name and time, with the avatar beside that line. The account's
// own messages keep their bubbles.
//
// They are laid out by the code of the bubbles (bubbleBody), their padding
// none, with what is here over what the bubble would hold: a line of the
// message replied to, and the line of the name (plainHead).

const (
	// plainSkip is the space over and under a group, plainInset what each
	// message of it has over and under it beside that, and plainJoined the
	// space under a message another of its group follows.
	plainSkip   unit.Dp = 7
	plainInset  unit.Dp = 5
	plainJoined unit.Dp = 2
	// plainPostSkip and plainBotSkip are more space over a channel's post
	// and over a bot's message.
	plainPostSkip unit.Dp = 6
	plainBotSkip  unit.Dp = 3
	// plainNameGap is the space under the line of the name, over a text,
	// and plainReplyGap the one under the line of the reply, over the name.
	plainNameGap  unit.Dp = 2
	plainReplyGap unit.Dp = 3
	// plainLineHeight is how high the line of the reply is, whatever is on
	// it: it does not change as the message replied to is found.
	plainLineHeight = 18
	// plainAvatar is the avatar on the line of the name, where none is
	// beside the messages, and plainReplyAvatar the one of who is replied
	// to.
	plainAvatar      unit.Dp = 16
	plainReplyAvatar unit.Dp = 15
	// plainNarrow is the width of the history under which no room is left
	// for the avatars beside the messages.
	plainNarrow unit.Dp = 480
	// plainMaxWidth is how wide the text of a plain message is at most. In
	// Telegram Desktop it is as wide as the chat; its lines are then too long
	// to read in a wide one.
	plainMaxWidth unit.Dp = 1000
	// plainKeysWidth is how wide the buttons under a message are, where
	// they need no more.
	plainKeysWidth unit.Dp = 430
	// plainCurveWidth and plainCurveRadius are of the line that leads from
	// the reply to the avatar.
	plainCurveWidth  unit.Dp = 1.6
	plainCurveRadius unit.Dp = 9.9

	// A plain group ends where plainJoinGap passed between two messages,
	// and plainRunLimit after its first, by the minutes their times show.
	plainJoinGap  = 2
	plainRunLimit = 5
)

// bubbleless tells whether m is drawn plain, without a bubble.
func (p *chatPage) bubbleless(m *model.Message) bool {
	return p.plain && !p.snapshotting && !m.Outgoing && m.WelcomeID == 0 && !m.ServicePill()
}

// bubblePads are the spaces between the edges of a bubble and what it holds,
// in px: over it, beside it and under it; and inset, the one of media that
// come closer to them (mediaInset). A plain message has none.
type bubblePads struct{ top, side, bottom, inset int }

// widgetWidth is how wide what is not text may be in a message that has most
// for its text: media, polls, previews of pages. In a plain one it stays as
// wide as in a bubble.
func widgetWidth(m unit.Metric, most int, plain bool) int {
	if plain {
		return min(most, m.Dp(bubbleMaxWidth))
	}
	return most
}

func padsOf(m unit.Metric, plain bool) bubblePads {
	if plain {
		return bubblePads{}
	}
	return bubblePads{top: m.Dp(bubblePadTop), side: m.Dp(bubblePadSide), bottom: m.Dp(bubblePadBottom), inset: m.Dp(mediaInset)}
}

// plainJoins is messageJoins for plain messages: others' join for a shorter
// time, and not where one replies, whose line is over the name. root is the
// message of a thread whose replies are not told.
//
// How long a group lasts is counted from its first message, which may not
// be loaded: the joins of the first unsure of msgs, a row of messages that
// nothing else parts, may come out otherwise once what is before them is.
func plainJoins(msgs []model.Message, saved bool, root model.MessageID) (joins []bubbleJoin, unsure int) {
	joins = make([]bubbleJoin, len(msgs))
	if len(msgs) == 0 {
		return joins, 0
	}
	minute := func(m *model.Message) int64 { return m.Date.Unix() / 60 }
	apart := func(a, b int64) int64 { return max(a-b, b-a) }
	unsure = 1
	start, open := minute(&msgs[0]), true
	for i := 1; i < len(msgs); i++ {
		a, b := &msgs[i-1], &msgs[i]
		join := joinable(*a, *b, saved)
		if b.Outgoing {
			open = false
		} else {
			join = join && !b.Post && apart(minute(b), minute(a)) < plainJoinGap && !tellsReply(a, root) && !tellsReply(b, root)
			open = open && join
			if open {
				unsure = i + 1
			}
			join = join && apart(minute(b), start) < plainRunLimit
		}
		if !join {
			start = minute(b)
			continue
		}
		joins[i-1] |= joinBelow
		joins[i] |= joinAbove
	}
	return joins, unsure
}

// tellsReply tells whether m shows what it replies to. In a thread, as the
// comments to a post, what replies to its root quotes nothing, as in
// Telegram Desktop: all of it does.
func tellsReply(m *model.Message, root model.MessageID) bool {
	return m.ReplyToMessageID != 0 && m.ReplyToMessageID != root || m.ReplyToStory != nil
}

// joinsOf tells how msgs, messages of the open chat in order, join, and how
// many of the first of them may join otherwise once what is before them is
// loaded.
func (p *chatPage) joinsOf(msgs []model.Message) ([]bubbleJoin, int) {
	saved := p.kind == model.KindSaved
	if p.plain {
		return plainJoins(msgs, saved, p.threadRoot)
	}
	return messageJoins(msgs, saved), min(1, len(msgs))
}

// plainInsets are the spaces over and under a plain message's row.
func (p *chatPage) plainInsets(m *model.Message, join bubbleJoin) (top, bottom unit.Dp) {
	top, bottom = plainInset, plainInset
	if join&joinAbove == 0 {
		top += plainSkip
		switch {
		case m.Post:
			top += plainPostSkip
		case p.kind == model.KindBot:
			top += plainBotSkip
		}
	}
	if join&joinBelow != 0 {
		return top, bottom + plainJoined
	}
	return top, bottom + plainSkip
}

// plainBeside tells whether plain messages as m have the avatar of their
// sender beside them, in a history wide enough: not a channel's posts or a
// bot's messages.
func (p *chatPage) plainBeside(m *model.Message) bool {
	return p.avatar != nil && !m.Post && !p.direct && p.kind != model.KindChannel && p.kind != model.KindBot
}

// plainNarrowIn tells whether a history width px wide has no room for avatars
// beside its plain messages.
func plainNarrowIn(m unit.Metric, width int) bool { return width < m.Dp(plainNarrow) }

// avatarRoom is the room an avatar takes beside m's row in the history's
// environment, its gap too.
func (p *chatPage) avatarRoom(m *model.Message) int {
	metric := unit.Metric{PxPerDp: float32(p.env.ScaleMilli) / 1000, PxPerSp: float32(p.env.TextScaleMilli) / 1000}
	beside := p.avatar != nil && p.senderAvatar(*m) != 0
	if p.bubbleless(m) {
		beside = p.plainBeside(m) && !plainNarrowIn(metric, p.env.WidthPx)
	}
	if !beside {
		return 0
	}
	return metric.Dp(34) + metric.Dp(8)
}

// plainSender is whose name and avatar a plain message shows: its sender's;
// in a chat with one person theirs, whom Telegram does not name in what they
// send there; the channel of a post; and in Saved Messages whoever m was
// forwarded from.
func (p *chatPage) plainSender(m *model.Message) (id int64, name string) {
	switch {
	case p.kind == model.KindSaved && (m.ForwardFromID != 0 || m.ForwardName != ""):
		id, name = m.ForwardFromID, m.ForwardName
		if name == "" {
			name = p.title
		}
		return id, name
	case p.kind == model.KindChannel && (m.SenderID == 0 || m.SenderName == ""):
		return m.Key.ChatID, p.title
	}
	id, name = p.quotedSender(*m)
	if id == 0 {
		id = m.Key.ChatID
	}
	if name == "" {
		name = p.title
	}
	return id, name
}

// peerKind is the kind of peer id, for its avatar.
func peerKind(id int64) model.ChatKind {
	if model.IsChannelID(id) {
		return model.KindChannel
	}
	return model.KindUser
}

// plainTold tells whether the line of a plain message's time has more to
// tell than the time, which a message that joins the one above it, with no
// name over it, then shows under it: Telegram Desktop drops it there.
func plainTold(m *model.Message) bool {
	return m.Streaming || m.Translated != 0 || m.Deleted || !m.EditedAt.IsZero() || m.Ephemeral != nil || !m.ExpiresAt.IsZero() || m.LocalStatus != ""
}

// plainRow draws a plain message, the one r shows, with the avatar's room
// beside it.
func (p *chatPage) plainRow(gtx layout.Context, r *messageRow, m *model.Message, join bubbleJoin, l localization.Catalog, animate bool) layout.Dimensions {
	slot := 0
	if p.plainBeside(m) && !plainNarrowIn(gtx.Metric, p.env.WidthPx) {
		slot = gtx.Dp(34) + gtx.Dp(8)
	}
	r.avatarTop = 0
	if tellsReply(m, p.threadRoot) {
		r.avatarTop = plainLine(gtx) + gtx.Dp(plainReplyGap)
	}
	if r.capture.on {
		_, bottom := p.plainInsets(m, join)
		r.capture.plain, r.capture.under = true, gtx.Dp(bottom)
		if p.plainBeside(m) {
			// As in a history wide enough for it.
			r.capture.slot = gtx.Dp(34) + gtx.Dp(8)
			if join&joinAbove == 0 {
				r.capture.avatar = r.avatarTop + gtx.Dp(34)
			}
		}
	}
	return r.resize.layout(gtx, animate && !p.snapshotting, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-slot)
		macro := op.Record(gtx.Ops)
		dims := p.plainBody(gtx, r, m, join, l, animate)
		call := macro.Stop()
		// A double click on it, where nothing over it takes clicks, reacts
		// to it, as one on a bubble does.
		at := op.Offset(image.Pt(slot, 0)).Push(gtx.Ops)
		area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
		r.quick.Add(gtx.Ops)
		area.Pop()
		call.Add(gtx.Ops)
		at.Pop()
		size := image.Pt(slot+dims.Size.X, dims.Size.Y)
		if slot > 0 && join&joinAbove == 0 {
			size.Y = max(size.Y, r.avatarTop+gtx.Dp(34))
		}
		return layout.Dimensions{Size: size}
	})
}

// plainBody draws what a plain message has: its head, over a sticker or a
// lone emoji, or with what its bubble would hold, and what goes under that.
func (p *chatPage) plainBody(gtx layout.Context, r *messageRow, m *model.Message, join bubbleJoin, l localization.Catalog, animate bool) layout.Dimensions {
	if p.unwrapped(*m) {
		size := image.Point{}
		for _, part := range p.headParts(nil, r, m, join, l) {
			dims := layout.Dimensions{Size: image.Pt(0, gtx.Dp(part.space))}
			if part.kind != partSpace {
				dims = offset(gtx, image.Pt(0, size.Y), part.widget)
			}
			size = image.Pt(max(size.X, dims.Size.X), size.Y+dims.Size.Y)
		}
		dims := offset(gtx, image.Pt(0, size.Y), func(gtx layout.Context) layout.Dimensions {
			return p.unwrappedBody(gtx, r, *m, join, l, animate)
		})
		return layout.Dimensions{Size: image.Pt(max(size.X, dims.Size.X), size.Y+dims.Size.Y)}
	}
	body := func(gtx layout.Context) layout.Dimensions {
		dims := p.bubbleBody(gtx, r, *m, join, 0, l, animate)
		if !p.showsComments(*m) {
			return dims
		}
		natural := commentsNatural(gtx, *m, l)
		width := min(gtx.Constraints.Max.X, natural)
		top := dims.Size.Y + gtx.Dp(plainInset)
		bar := offset(gtx, image.Pt(0, top), func(gtx layout.Context) layout.Dimensions {
			return p.commentsBar(gtx, r, *m, width, l)
		})
		if r.capture.on {
			r.capture.bar, r.capture.barNatural = gtx.Dp(plainInset)+bar.Size.Y, natural
		}
		return layout.Dimensions{Size: image.Pt(max(dims.Size.X, width), top+bar.Size.Y)}
	}
	if len(m.Buttons) > 0 {
		return p.withKeyboard(gtx, r, *m, join, l, body)
	}
	return body(gtx)
}

// plainHead puts in parts what is over a plain message that starts a group:
// the line of the message it replies to and the line of its sender's name.
func (p *chatPage) plainHead(parts []bubblePart, r *messageRow, msg *model.Message, join bubbleJoin, l localization.Catalog) []bubblePart {
	if join&joinAbove != 0 {
		return parts
	}
	if tellsReply(msg, p.threadRoot) {
		parts = append(parts, bubblePart{kind: partHead, widget: func(gtx layout.Context) layout.Dimensions {
			return p.plainReply(gtx, r, msg, l)
		}}, bubbleGap(plainReplyGap))
	}
	gap := plainNameGap
	if msg.Media != nil || len(msg.Attachments) > 0 || p.unwrapped(*msg) {
		gap = plainInset
	}
	return append(parts, bubblePart{kind: partHead, widget: func(gtx layout.Context) layout.Dimensions {
		return p.plainName(gtx, r, msg, l)
	}}, bubbleGap(gap))
}

// plainName is the line of the name over a group of plain messages: the
// avatar, where none is beside them, the name with its marks, and the line
// of the first message's time.
func (p *chatPage) plainName(gtx layout.Context, r *messageRow, msg *model.Message, l localization.Catalog) layout.Dimensions {
	id, name := p.plainSender(msg)
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if p.avatar == nil || p.avatarRoom(msg) > 0 {
				return layout.Dimensions{}
			}
			picture := func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return p.avatar(gtx, id, peerKind(id), name, plainAvatar)
			}
			return layout.Inset{Right: 5}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				if !p.senderOpens(*msg) || p.selectionCount() > 0 {
					return picture(gtx)
				}
				return clickTarget(gtx, &r.avatar, gtx.Dp(plainAvatar)/2, func(gtx layout.Context) layout.Dimensions {
					pointer.CursorPointer.Add(gtx.Ops)
					return picture(gtx)
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			most := gtx.Constraints.Max.X
			// The time is there whole, but for a signature that leaves the
			// name no room.
			fgtx := gtx
			fgtx.Constraints = layout.Constraints{Max: image.Pt(max(most/2, most-gtx.Dp(120)), gtx.Constraints.Max.Y)}
			macro := op.Record(gtx.Ops)
			foot := p.bubbleFooter(fgtx, r, l)
			call := macro.Stop()
			ngtx := gtx
			ngtx.Constraints = layout.Constraints{Max: image.Pt(max(0, most-foot.Size.X-gtx.Dp(6)), gtx.Constraints.Max.Y)}
			named := p.layoutSenderLine(ngtx, r, msg, id, name, l)
			// Down by the difference of the two lines' middles to their
			// baselines: a smaller text centered by a larger one looks high.
			y := (named.Size.Y-foot.Size.Y)/2 + gtx.Dp(1)
			offset(gtx, image.Pt(named.Size.X+gtx.Dp(6), y), func(gtx layout.Context) layout.Dimensions {
				call.Add(gtx.Ops)
				return foot
			})
			return layout.Dimensions{Size: image.Pt(named.Size.X+gtx.Dp(6)+foot.Size.X, max(named.Size.Y, y+foot.Size.Y))}
		}),
	)
}

// plainLine is how high the line of a reply is.
func plainLine(gtx layout.Context) int {
	return max(gtx.Dp(plainLineHeight), gtx.Sp(plainLineHeight))
}

// plainReply is the line of the message a plain one replies to, over the
// name: who wrote it and what, cut where the line ends, with a curve from it
// to the avatar under it, or an arrow where that is on the line of the name.
// A click shows the message.
func (p *chatPage) plainReply(gtx layout.Context, r *messageRow, m *model.Message, l localization.Catalog) layout.Dimensions {
	q := p.replied(gtx, r, *m, l, p.title)
	if q.found && q.sender == 0 && !q.own {
		// A channel's post: as the channel's name over its others.
		q.sender = m.Key.ChatID
		q.look = p.peerLook(gtx, q.sender)
	}
	grey := scheme(gtx).SurfaceVariant.OnColor
	height := plainLine(gtx)
	gtx.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, height)}
	room := p.avatarRoom(m)
	macro := op.Record(gtx.Ops)
	x := 0
	put := func(dims layout.Dimensions, call op.CallOp, gap unit.Dp) {
		if dims.Size.X <= 0 {
			return
		}
		at := op.Offset(image.Pt(x, (height-dims.Size.Y)/2)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		at.Pop()
		x += dims.Size.X + gtx.Dp(gap)
	}
	draw := func(most int, w layout.Widget) (layout.Dimensions, op.CallOp) {
		wgtx := gtx
		wgtx.Constraints.Max.X = max(0, most)
		macro := op.Record(gtx.Ops)
		dims := w(wgtx)
		return dims, macro.Stop()
	}
	if room == 0 {
		dims, call := draw(gtx.Constraints.Max.X, func(gtx layout.Context) layout.Dimensions {
			side := gtx.Dp(14)
			return exact(gtx, image.Pt(side, side), func(gtx layout.Context) layout.Dimensions { return iconReply(gtx, grey) })
		})
		put(dims, call, 4)
	}
	if q.found && p.avatar != nil {
		id := q.sender
		if q.own && p.me != nil {
			id = p.me().ID
		}
		dims, call := draw(gtx.Constraints.Max.X, func(gtx layout.Context) layout.Dimensions {
			return p.avatar(gtx, id, peerKind(id), q.name, plainReplyAvatar)
		})
		put(dims, call, 4)
	}
	// The text first, as wide as it is: the name has half of the line at
	// least, and what the text leaves.
	left := gtx.Constraints.Max.X - x
	text, textCall := draw(left, func(gtx layout.Context) layout.Dimensions {
		if len(q.runs) > 0 {
			return p.quoteLine(gtx, q.runs, grey)
		}
		if q.text == "" {
			return layout.Dimensions{}
		}
		return label(gtx, q.text, token.TypestyleBodySmall, grey, 1)
	})
	name, nameCall := draw(max(left/2, left-text.Size.X-gtx.Dp(5)), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, q.name, token.TypestyleLabelMediumEmphasized, q.look.accent, 1)
	})
	put(name, nameCall, 5)
	if rest := gtx.Constraints.Max.X - x; rest < text.Size.X {
		text, textCall = draw(rest, func(gtx layout.Context) layout.Dimensions {
			if len(q.runs) > 0 {
				return p.quoteLine(gtx, q.runs, grey)
			}
			return label(gtx, q.text, token.TypestyleBodySmall, grey, 1)
		})
	}
	put(text, textCall, 0)
	call := macro.Stop()
	size := image.Pt(min(x, gtx.Constraints.Max.X), height)
	if room > 0 {
		plainCurve(gtx, image.Pt(gtx.Dp(17)-room, height/2), image.Pt(-gtx.Dp(4), height+gtx.Dp(plainReplyGap)-gtx.Dp(3)), grey)
	}
	pad := gtx.Dp(4)
	style := surfaceStyle{area: image.Rect(-pad, 0, size.X+pad, size.Y), radius: gtx.Dp(6), content: q.look.accent, button: q.name}
	return r.reply.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
}

// plainCurve draws the line from the reply to the avatar under it: up from
// the avatar's middle, its top at to.Y, and round at corner to to.X, where
// the reply starts.
func plainCurve(gtx layout.Context, corner, to image.Point, col token.MatColor) {
	width := gtx.Metric.PxPerDp * float32(plainCurveWidth)
	from, end := layout.FPt(corner), layout.FPt(to)
	radius := min(gtx.Metric.PxPerDp*float32(plainCurveRadius), (end.Y-from.Y)*.75, end.X-from.X)
	if radius <= 0 {
		return
	}
	var path clip.Path
	path.Begin(gtx.Ops)
	path.MoveTo(f32.Pt(from.X, end.Y))
	path.LineTo(f32.Pt(from.X, from.Y+radius))
	path.QuadTo(from, f32.Pt(from.X+radius, from.Y))
	path.LineTo(f32.Pt(end.X, from.Y))
	paint.FillShape(gtx.Ops, col.SetOpacity(.35).AsNRGBA(), clip.Stroke{Path: path.End(), Width: float32(math.Max(1, float64(width)))}.Op())
}

// plainReset has the history laid out anew, as another layout of messages
// needs: nothing of the one before is saved, and the chat opens where the
// store says, which has let go of where it was.
func (p *chatPage) plainReset() {
	p.messages = nil
	clear(p.dirty)
	p.saved = time.Time{}
	if p.chat != 0 {
		p.forget()
	}
}

// plainAvatarBeside draws the avatar beside the line of the name over
// loaded message i, a plain one whose row is at top. It stays there, as
// Telegram Desktop's, rather than follow the view down its group.
func (p *chatPage) plainAvatarBeside(gtx layout.Context, i, top int) {
	msg := &p.messages[i]
	r := p.rows[msg.Key.MessageID]
	if r == nil || i < len(p.joins) && p.joins[i]&joinAbove != 0 || p.avatarRoom(msg) == 0 {
		return
	}
	size := gtx.Dp(34)
	y := top + r.avatarPoint.Y
	if y+size <= 0 || y >= gtx.Constraints.Max.Y {
		return
	}
	id, name := p.plainSender(msg)
	offset(gtx, image.Pt(r.avatarPoint.X, y), func(gtx layout.Context) layout.Dimensions {
		dims := p.avatar(gtx, id, peerKind(id), name, 34)
		if p.senderOpens(*msg) && p.selectionCount() == 0 {
			gtx.Constraints = layout.Exact(image.Pt(size, size))
			clickTarget(gtx, &r.avatar, size/2, func(gtx layout.Context) layout.Dimensions {
				pointer.CursorPointer.Add(gtx.Ops)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		}
		return dims
	})
}

// lookRevision is lookRevision of the look the page's messages are drawn in:
// one that keeps the bubbles keeps the heights of them.
func (p *chatPage) lookRevision(gtx layout.Context) uint32 {
	look := lookOf(gtx)
	look.Plain = p.plain
	return lookRevision(look)
}
