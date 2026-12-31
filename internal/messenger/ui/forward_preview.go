// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"

	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// forwardPreviewMost is how high the messages of the dialog that forwards
// are at most; more of them scroll.
const forwardPreviewMost = unit.Dp(320)

// forwardPreview shows, in the dialog that forwards, the messages as they
// come to the chats: outgoing, with whom they are from or without. A page of
// its own draws them, as the chat would, but takes no input: only the list
// scrolls. It is made when first drawn and let go of with the dialog.
type forwardPreview struct {
	page   *chatPage
	images imageOps
	list   scroll.List
	// msgs are the messages, albums as one, made with options, and joins
	// how each fits its neighbours.
	msgs    []model.Message
	joins   []bubbleJoin
	options model.ForwardOptions
}

// forwardedMessages are parts, messages of the chat from, as they come to
// the one they are forwarded to.
func forwardedMessages(parts []model.Message, from model.ForwardSource, options model.ForwardOptions) []model.Message {
	out := make([]model.Message, 0, len(parts))
	for _, m := range parts {
		var f model.Message
		switch {
		case m.Playlist:
			// Sent anew, as a file of the account's own.
			options := options
			options.DropAuthor = true
			f = m.Forwarded(from, options)
		case m.Key.MessageID < 0 && m.Ephemeral == nil: // a story
			f = m.Forwarded(from, model.ForwardOptions{DropAuthor: true})
			f.StoryOf = model.StoryOf(m, m.SenderName)
		default:
			f = m.Forwarded(from, options)
		}
		f.Outgoing = true
		f.ContentRevision = model.Revision(f)
		out = append(out, f)
	}
	return model.GroupAlbums(out)
}

func (p *forwardPreview) close() {
	if p.page != nil {
		p.page.Close()
	}
	*p = forwardPreview{}
}

// make lays f's messages out anew when there is no page yet, or when what
// the forward leaves out has changed.
func (p *forwardPreview) make(f *forwardPicker, source model.ConversationStore) {
	options := f.options
	options.DropAlbumCaptions = f.omitAlbumCaptions
	if p.page == nil {
		p.page = newChatPage(source, f.invalidate)
		p.page.composer.cancel()
		p.page.composer = nil
		p.page.media.Close()
		p.page.media = chatmedia.NewShared(source, f.invalidate)
		p.page.images = &p.images
		p.page.rows = map[model.MessageID]*messageRow{}
		p.page.kind = model.KindUser
		p.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	} else if p.options.DropAuthor == options.DropAuthor && p.options.DropCaptions == options.DropCaptions {
		return
	}
	p.options = options
	p.msgs = forwardedMessages(f.parts, f.origin, options)
	p.joins = messageJoins(p.msgs, false)
}

// layout draws the messages as high as they are, up to the room there is.
func (p *forwardPreview) layout(gtx layout.Context, f *forwardPicker, l localization.Catalog, avatar avatarLayout) layout.Dimensions {
	source, ok := f.source.(model.ConversationStore)
	if !ok || f.invalidate == nil || len(f.parts) == 0 {
		return layout.Dimensions{}
	}
	p.make(f, source)
	p.page.avatar = avatar
	p.images.BeginFrame()
	defer p.images.EndFrame()
	defer mediaFrame(gtx, p.page.media)()
	width := gtx.Constraints.Max.X
	pad := gtx.Dp(8)
	gtx.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, max(0, min(gtx.Constraints.Max.Y, gtx.Dp(forwardPreviewMost))-2*pad))}
	animate := wdk.AnimationsEnabled(gtx)
	macro := op.Record(gtx.Ops)
	dims := p.list.Layout(gtx, len(p.msgs), func(gtx layout.Context, i int) layout.Dimensions {
		// What the dialog shows is only to look at.
		return p.page.row(gtx.Disabled(), p.msgs[i], false, p.joins[i], l, animate)
	})
	call := macro.Stop()
	size := image.Pt(width, dims.Size.Y+2*pad)
	fillRounded(gtx, scheme(gtx).SurfaceContainerLow, size, gtx.Dp(12))
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(12)).Push(gtx.Ops).Pop()
	return offset(gtx, image.Pt(0, pad), func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return layout.Dimensions{Size: size}
	})
}

// forwardSource is the chat id, called as it is among chats.
func forwardSource(chats []model.Chat, id int64) model.ForwardSource {
	from := model.ForwardSource{Chat: id}
	if i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == id }); i >= 0 {
		from.Name, from.Saved = chats[i].Title, chats[i].Kind == model.KindSaved
	}
	return from
}
