// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"

	"gio-mw/wdk"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

type avatarLayout func(layout.Context, int64, model.ChatKind, string, unit.Dp) layout.Dimensions
type avatarSource interface {
	Avatar(int64) (model.Message, bool)
}
type avatarImages struct {
	source avatarSource
	media  *chatmedia.Manager
	// whole leaves the blurred previews out: the letters show until the
	// photo itself is there.
	whole bool
}

func newAvatarImages(source model.ConversationStore, changed func()) *avatarImages {
	s, ok := source.(avatarSource)
	if !ok {
		return nil
	}
	return &avatarImages{source: s, media: chatmedia.NewAvatars(source, changed)}
}

// avatarPhoto is the picture of id's avatar as it shows now, a frame of
// its video when it plays; nil without one, or until it has loaded.
func (a *App) avatarPhoto(id int64) image.Image {
	return a.avatars.photo(id, a.window.Motion.AnimationEnabled(wdk.AnimationAvatar))
}

func (a *App) layoutAvatar(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions {
	return a.avatars.layout(gtx, &a.images, a.window.Motion.AnimationEnabled(wdk.AnimationAvatar), id, kind, title, size)
}

// photo is the picture of id's avatar as it shows now, a frame of its
// video when it plays and animate is set; nil without one, or until it has
// loaded.
func (s *avatarImages) photo(id int64, animate bool) image.Image {
	im, _ := s.picture(id, animate)
	return im
}

// picture is photo, and what shows the video over it where the page plays it.
func (s *avatarImages) picture(id int64, animate bool) (image.Image, pagevideo.Hole) {
	msg, ok := s.source.Avatar(id)
	if !ok {
		return nil, pagevideo.Hole{}
	}
	status := s.media.Status(msg, false)
	im := status.Frame
	if im == nil && !s.whole {
		im = status.Preview
	}
	if msg.Media.Thumbnail != nil && animate {
		video := model.Message{Kind: model.MessageGIF, Media: msg.Media.Thumbnail}
		if playing := s.media.Status(video, true); playing.Frame != nil {
			return playing.Frame, playing.Hole
		}
	}
	return im, pagevideo.Hole{}
}

// layout draws id's avatar of size, its picture through images once it
// has loaded, and the letters of title on a colour before, as for no
// avatars at all (s nil) and for Saved Messages.
func (s *avatarImages) layout(gtx layout.Context, images *imageOps, animate bool, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions {
	dims := layout.Dimensions{Size: image.Pt(gtx.Dp(size), gtx.Dp(size))}
	if s == nil || kind == model.KindSaved {
		return avatar(gtx, id, kind, title, size)
	}
	im, hole := s.picture(id, animate)
	if im == nil {
		return avatar(gtx, id, kind, title, size)
	}
	bounds := image.Rectangle{Max: dims.Size}
	defer avatarShape(gtx, bounds.Max).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(dims.Size)
	widget.Image{Src: images.Op(im), Fit: widget.Cover}.Layout(gtx)
	hole.Draw(gtx, dims.Size, pagevideo.Style{Radius: avatarRadius(gtx, dims.Size.X)})
	return dims
}

func senderAvatar(kind model.ChatKind, m model.Message) int64 {
	if m.Kind == model.MessageService {
		return 0
	}
	switch kind {
	case model.KindGroup:
		if m.SenderID != 0 {
			return m.SenderID
		}
		return m.Key.ChatID
	case model.KindChannel:
		// A channel's posts are its own: no avatar, as Telegram shows them.
		return 0
	case model.KindSaved:
		// Whom a forward came from, a channel or a user, when Telegram told
		// it: one whose privacy hides them has only a name.
		return m.ForwardFromID
	}
	return 0
}

// senderAvatar is senderAvatar for the open chat, none in a channel's
// direct messages. A snapshot shows the
// avatar of the other side of a private chat too, as Telegram Desktop's
// does, although the history leaves it out.
func (p *chatPage) senderAvatar(m model.Message) int64 {
	if p.direct {
		// A channel's direct messages read as a private chat with it.
		return 0
	}
	if id := senderAvatar(p.kind, m); id != 0 {
		return id
	}
	if p.snapshotting && !m.Outgoing && m.Kind != model.MessageService && (p.kind == model.KindUser || p.kind == model.KindBot) {
		return m.Key.ChatID
	}
	return 0
}

// senderOpens tells whether a click on the avatar of m's sender opens
// their chat: a member's in a group or a channel's that posted there, not
// the account's own or an anonymous admin's, which is the group itself;
// in Saved Messages, whom a forward came from.
func (p *chatPage) senderOpens(m model.Message) bool {
	if p.kind == model.KindSaved {
		return p.forwardOpens(m)
	}
	sender := m.SenderID > 0 || model.IsChannelID(m.SenderID) && m.SenderID != m.Key.ChatID
	return p.openSender != nil && !p.snapshotting && p.kind == model.KindGroup &&
		!m.Outgoing && sender && m.Kind != model.MessageService
}

// avatarSender is the message whose sender the avatar of m's group opens:
// m, or in Saved Messages its forward's, as forwardSender makes it.
func (p *chatPage) avatarSender(m model.Message) model.Message {
	if p.kind == model.KindSaved {
		return forwardSender(m)
	}
	return m
}

// forwardOpens tells whether whom m was forwarded from opens, clicked: one
// Telegram told the peer of, not one whose privacy leaves only a name, nor
// the chat it is in.
func (p *chatPage) forwardOpens(m model.Message) bool {
	return p.openSender != nil && !p.snapshotting && m.ForwardFromID != 0 && m.ForwardFromID != m.Key.ChatID &&
		m.StoryOf == nil && m.Kind != model.MessageService
}

// forwardSender is m as sent by whom it was forwarded from, which the
// store's SenderChat asks for by m, as a group member's: the way a message
// forwarded goes to its sender's chat.
func forwardSender(m model.Message) model.Message {
	m.SenderID, m.SenderName = m.ForwardFromID, m.ForwardName
	m.Outgoing = false
	return m
}

// avatarName is the name whose initials stand for the sender of m.
func (p *chatPage) avatarName(m model.Message) string {
	if p.kind == model.KindSaved && m.ForwardName != "" {
		return m.ForwardName
	}
	if m.SenderName != "" {
		return m.SenderName
	}
	return p.title
}

func (p *chatPage) withSenderAvatar(gtx layout.Context, m model.Message, bubble layout.Widget) layout.Dimensions {
	id := p.senderAvatar(m)
	if id == 0 || p.avatar == nil {
		return bubble(gtx)
	}
	if r := p.rows[m.Key.MessageID]; r != nil && r.capture.on {
		r.capture.slot, r.capture.avatar = gtx.Dp(34)+gtx.Dp(8), gtx.Dp(34)
	}
	avatar := layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Dimensions{Size: image.Pt(gtx.Dp(34), gtx.Dp(34))}
	})
	gap := layout.Rigid(func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(gtx.Dp(8), 0)} })
	body := layout.Rigid(bubble)
	if m.Outgoing {
		// On the side the message is on, as a sent one is on the right.
		// The avatar's place is kept first: a flex lays its children out
		// in order, and a bubble before it took the whole width, which a
		// long message filled, the avatar then drawn over its end.
		slot := gtx.Dp(34) + gtx.Dp(8)
		bodyGtx := gtx
		bodyGtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-slot)
		macro := op.Record(gtx.Ops)
		bd := bubble(bodyGtx)
		call := macro.Stop()
		size := image.Pt(bd.Size.X+slot, max(bd.Size.Y, gtx.Dp(34)))
		offset(gtx, image.Pt(0, size.Y-bd.Size.Y), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return bd
		})
		p.rows[m.Key.MessageID].bodySize = size
		return layout.Dimensions{Size: size}
	}
	dims := layout.Flex{Alignment: layout.End}.Layout(gtx, avatar, gap, body)
	p.rows[m.Key.MessageID].bodySize = dims.Size
	return dims
}

// stickyAvatarY stays inside its own message while following the viewport's
// bottom edge. Once the message exits, its avatar exits with it.
func stickyAvatarY(bodyTop, bodyBottom, viewport, height, margin int) int {
	return max(bodyTop, min(bodyBottom-height, viewport-height-margin))
}

// stickyAvatars draws the senders' avatars, one for each group of a
// sender's messages in a row, which sticks to the bottom of the history
// above cover, the height a floating composer hides, while its group is in
// view.
func (p *chatPage) stickyAvatars(gtx layout.Context, cover int) {
	if p.avatar == nil || p.heights == nil {
		return
	}
	above := len(p.above)
	first := max(0, p.list.Position.First-above)
	if first >= len(p.messages) {
		return
	}
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	visible := max(0, gtx.Constraints.Max.Y-cover)
	size := gtx.Dp(34)
	top := func(i int) int {
		// Where the row is drawn, on its way to its place or in it.
		return int(p.heights.Prefix(above+i)-p.heights.Prefix(p.list.Position.First)) - p.list.Position.Offset + p.moveShift(gtx, p.messages[i].Key.MessageID)
	}
	joined := func(i int, flag bubbleJoin) bool { return i < len(p.joins) && p.joins[i]&flag != 0 }
	for i := first; i < len(p.messages) && top(i) < gtx.Constraints.Max.Y; i++ {
		msg := p.messages[i]
		if p.bubbleless(&msg) {
			p.plainAvatarBeside(gtx, i, top(i))
			continue
		}
		id := p.senderAvatar(msg)
		if id == 0 {
			continue
		}
		// The group's last message draws its avatar; the last one in
		// view does when the group goes on below.
		last := !joined(i, joinBelow)
		inView := i+1 < len(p.messages) && top(i+1) < gtx.Constraints.Max.Y
		if !last && inView {
			continue
		}
		r := p.rows[msg.Key.MessageID]
		if r == nil {
			continue
		}
		start := i
		for start > 0 && joined(start, joinAbove) {
			start--
		}
		groupTop := top(start) + r.bodyTop
		if s := p.rows[p.messages[start].Key.MessageID]; s != nil {
			groupTop = top(start) + s.bodyTop
		}
		groupBottom := top(i) + r.bodyTop + r.bodySize.Y
		if !last {
			groupBottom = gtx.Constraints.Max.Y + size
		}
		y := stickyAvatarY(groupTop, groupBottom, visible, size, gtx.Dp(4))
		if y+size > 0 && y < gtx.Constraints.Max.Y {
			offset(gtx, image.Pt(r.avatarPoint.X, y), func(gtx layout.Context) layout.Dimensions {
				dims := p.avatar(gtx, id, model.KindUser, p.avatarName(msg), 34)
				if p.senderOpens(msg) && p.selectionCount() == 0 {
					gtx.Constraints = layout.Exact(image.Pt(size, size))
					clickTarget(gtx, &r.avatar, size/2, func(gtx layout.Context) layout.Dimensions {
						pointer.CursorPointer.Add(gtx.Ops)
						return layout.Dimensions{Size: gtx.Constraints.Max}
					})
				}
				return dims
			})
		}
	}
}

// cachedSource reads media from what the account keeps on the disk.
type cachedSource interface {
	model.MediaActivitySource
	CachedMedia(context.Context, model.Message) ([]byte, error)
}

// cachedOnly is a source of media which downloads nothing.
type cachedOnly struct{ cachedSource }

func (s cachedOnly) Media(ctx context.Context, m model.Message) ([]byte, error) {
	return s.CachedMedia(ctx, m)
}

// newCachedAvatars are the avatars source keeps, nil for a store that does
// not tell them from those it would download.
func newCachedAvatars(source model.ConversationStore, changed func()) *avatarImages {
	s, ok := source.(avatarSource)
	cached, local := source.(cachedSource)
	if !ok || !local {
		return nil
	}
	return &avatarImages{source: s, media: chatmedia.NewAvatars(cachedOnly{cached}, changed), whole: true}
}

// cachedAvatar draws the avatars of Storage Usage: those in the cache, and
// the letters of the rest. A blurred preview would stay blurred there, as
// nothing is on its way to replace it. Listing the chats must not
// fill the cache they are listed to clear.
func (a *App) cachedAvatar(gtx layout.Context, id int64, kind model.ChatKind, title string, size unit.Dp) layout.Dimensions {
	avatars := a.cachedAvatars
	if avatars == nil {
		avatars = a.avatars
	}
	return avatars.layout(gtx, &a.images, false, id, kind, title, size)
}
