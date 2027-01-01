// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"time"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// The peers of a gift's table are their avatars and names, and a click on
// one opens their info in the gift's place (info_steps.go), as Telegram Desktop's MakePeerTableValue does: who
// sent the gift, who owns or hosts a unique one, and, which Telegram Desktop
// shows of a channel's gift only, who got a gift the account sent.

// giftPeer is a peer of a gift's table.
type giftPeer struct {
	id   int64
	name string
}

// kind is what the peer is, as much as its ID tells.
func (p giftPeer) kind() model.ChatKind {
	if model.IsChannelID(p.id) {
		return model.KindChannel
	}
	return model.KindUser
}

// openGift opens the dialog of the gift of m, a message of the open chat.
// Telegram names the sender of a gift only where the chat does not tell it:
// in a private chat it is one of the two.
func (p *chatPage) openGift(m model.Message) {
	shown := giftShown(m)
	var to giftPeer
	if g := *m.Gift; !g.Unique {
		outgoing := giftOutgoing(m)
		if g.SenderID == 0 && (p.kind == model.KindUser || outgoing) {
			g.SenderHidden = false
			g.SenderID, g.SenderName = p.chat, p.title
			if outgoing && p.me != nil {
				me := p.me()
				g.SenderID, g.SenderName = me.ID, me.Name()
			}
			shown.Gift = &g
		}
		if p.kind == model.KindChannel || p.kind == model.KindUser && outgoing {
			to = giftPeer{p.chat, p.title}
		}
	}
	p.gift = newGiftDialog(shown)
	p.gift.to = to
	p.gift.convert.manage = p.giftManager(shown.Gift)
}

// linkPeers makes the rows of a table that name a peer open its info.
func (d *giftDialog) linkPeers(page *chatPage, rows []infoRow) {
	if page.openGiftPeer == nil {
		return
	}
	for i := range rows {
		peer := rows[i].peer
		if peer.id == 0 {
			continue
		}
		if d.peers == nil {
			d.peers = map[int64]*surface{}
		}
		if d.peers[peer.id] == nil {
			d.peers[peer.id] = &surface{}
		}
		rows[i].open = d.peers[peer.id]
		rows[i].avatar = page.avatar
		if rows[i].avatar == nil {
			rows[i].avatar = avatar
		}
	}
}

// updatePeers takes the clicks on the peers of the table drawn last.
func (d *giftDialog) updatePeers(gtx layout.Context, page *chatPage, rows []infoRow) {
	for _, row := range rows {
		if row.open != nil && row.open.Clicked(gtx) && page.openGiftPeer != nil {
			page.openGiftPeer(d, row.peer)
		}
	}
}

// infoPeer draws a peer of an infoTable: its avatar and its name, which take
// the clicks together.
func infoPeer(gtx layout.Context, row infoRow) layout.Dimensions {
	sc := scheme(gtx)
	const avatarSize = unit.Dp(28)
	gtx.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Left: 4, Right: 10, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return row.avatar(gtx, row.peer.id, row.peer.kind(), row.peer.name, avatarSize)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, row.value, token.TypestyleBodyMedium, sc.Primary.Color, 2)
			}),
		)
	})
	call := macro.Stop()
	style := surfaceStyle{radius: dims.Size.Y / 2, background: sc.Primary.Color.SetOpacity(0), content: sc.Primary.Color, button: row.value}
	return row.open.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
}

// giftPeerResult is the chat of a peer of the gift of dialog, asked for from
// the chat from.
type giftPeerResult struct {
	dialog *giftDialog
	from   int64
	peer   giftPeer
	chat   model.Chat
	err    error
}

// openGiftPeer opens the info of a peer of the gift that dialog shows: the
// account's own is its profile page. One the store does not have is asked
// for by the gift's message, one at a time.
func (a *App) openGiftPeer(dialog *giftDialog, peer giftPeer) {
	// While the gift is shown or hidden, its dialog waits for what became
	// of it.
	if a.giftPeers.busy || a.info == nil || dialog.manage.busy() {
		return
	}
	if me := a.store.Me(); peer.id == me.ID {
		// The page is a section of the window, not a step of the info: the
		// gift goes at once, for the page under it is not drawn any more.
		a.giftStep(dialog)
		a.info.Close()
		if own := a.profile.info; a.section.kind == sectionProfile && own != nil {
			if own.section != "" {
				own.goBack()
			}
		} else {
			a.section = section{kind: sectionProfile}
			a.profile.open(me)
		}
		a.window.Invalidate()
		return
	}
	if chat, ok := chatByID(a.store.Chats(), peer.id); ok {
		a.showGiftPeer(dialog, chat)
		return
	}
	source, ok := a.store.(model.SenderChatSource)
	if !ok {
		return
	}
	if a.giftPeers.results == nil {
		a.giftPeers.results = make(chan giftPeerResult, 1)
	}
	a.giftPeers.busy = true
	r := giftPeerResult{dialog: dialog, from: a.selected, peer: peer}
	m := model.Message{Key: dialog.message.Key, SenderID: peer.id, SenderName: peer.name}
	results, invalidate := a.giftPeers.results, a.window.Invalidate
	go func() {
		defer crash.Recover("gift peer", func(e *crash.Panic) {
			r.err = e
			results <- r
			invalidate()
		})
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		r.chat, r.err = source.SenderChat(ctx, m)
		results <- r
		invalidate()
	}()
}

// takeGiftPeer opens the info that came, unless its gift was closed
// meanwhile; a failure is told in the gift's dialog.
func (a *App) takeGiftPeer() {
	var r giftPeerResult
	select {
	case r = <-a.giftPeers.results:
	default:
		return
	}
	a.giftPeers.busy = false
	if a.selected != r.from || !r.dialog.modal.Shown() || r.dialog.modal.closing {
		return
	}
	l := a.catalog()
	switch {
	case errors.Is(r.err, model.ErrChatInaccessible) && r.chat.ID != 0:
		if from, ok := a.giftStep(r.dialog); ok {
			a.info.openStep(from, func() { a.info.OpenClosed(r.chat, l.T("links.channel_not_accessible")) })
		}
	case errors.Is(r.err, model.ErrLinkNotFound) && r.peer.kind() == model.KindChannel:
		r.dialog.modal.Toast(l.T("links.channel_not_accessible"))
	case errors.Is(r.err, model.ErrLinkNotFound):
		r.dialog.modal.Toast(l.Format("links.username_not_found", map[string]string{"user": r.peer.name}))
	case r.err != nil:
		r.dialog.modal.Toast(mediaErrorText(r.err))
	default:
		a.showGiftPeer(r.dialog, r.chat)
	}
}

// showGiftPeer opens the info of chat in place of the gift of dialog, with a
// step back to it, and with the way to the chat unless it is the one open.
// The profile the gift was opened from is there already: the gift leaves it.
func (a *App) showGiftPeer(dialog *giftDialog, chat model.Chat) {
	defer a.window.Invalidate()
	if a.info.visible && a.info.gift == dialog && a.info.chat.ID == chat.ID {
		a.info.gift = nil
		if a.info.section != "" {
			a.info.goBack()
		}
		return
	}
	from, ok := a.giftStep(dialog)
	if !ok {
		return
	}
	a.info.openStep(from, func() {
		if chat.ID == a.selected {
			a.info.Open(chat)
			return
		}
		a.info.OpenOver(chat, func() { a.openFromHere(chatPick{ID: chat.ID, Chat: &chat}) })
	})
}
