// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"image/color"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// likedRed is the colour of the heart put, as Telegram Desktop's.
var likedRed = token.NewMatColorFromHexRGB(0xff4d5e)

// viewerShare is what the viewer does with what it shows beyond keeping it:
// forwards it, a message or a story, to a chat the picker picks, and puts
// the account's heart on a story, as Telegram Desktop's media viewer and
// its stories have them.
type viewerShare struct {
	forwarder model.MessageForwarder
	rights    model.RightsSource
	// chats are those to forward to, nil for no forwarding; avatar draws
	// theirs, nil for plain ones.
	chats  func() []model.Chat
	avatar avatarLayout

	forward, like widget.Clickable
	picker        forwardPicker
	// item is what the picker forwards; picking is set while it is open.
	item    model.Message
	picking bool
	// failed brings what a heart failed with.
	failed chan error
	// loader turns while a peer's stories are asked for.
	loader loadingIndicator
}

// isStory reports whether m is a story: one of those a peer has now, or
// one kept on a profile, whose ids are below zero.
func (v *mediaViewer) isStory(m model.Message) bool {
	return v.gallery == galleryStories || m.Key.MessageID < 0 && !model.IsSecretDialog(m.Key.ChatID) && !model.IsProfilePhoto(m.Key.MessageID) && !m.Local() && m.Scheduled == nil
}

// canForward reports whether m may be forwarded from the viewer: a message
// of Telegram's, or a story, that does not protect its content.
func (v *mediaViewer) canForward(m model.Message) bool {
	if v.share.chats == nil || v.alone || v.gallery == galleryInline || m.NoForwards {
		return false
	}
	if v.isStory(m) {
		return v.stories != nil
	}
	return v.share.forwarder != nil && m.Key.MessageID > 0 && !m.Local()
}

// storyNow is m, a story, as the store knows it now: its heart changes
// while it is shown.
func (v *mediaViewer) storyNow(m model.Message) model.Message {
	if v.stories != nil && v.isStory(m) {
		own := v.realStory(m)
		if now, ok := v.stories.StoryNow(own.Key.ChatID, own.Key.MessageID); ok {
			// Kept as the viewer keys it.
			now.Key = m.Key
			return now
		}
	}
	return m
}

// updateShare takes the clicks on the buttons of m, the item shown, and
// what came of them, before anything is drawn.
func (v *mediaViewer) updateShare(gtx layout.Context, m model.Message, l localization.Catalog) {
	if v.gallery == galleryRounds {
		m.Kind = model.MessageRound
	}
	s := &v.share
	if s.forward.Clicked(gtx) && v.canForward(m) && s.picker.prepare(s.forwarder, m.Key.ChatID, []model.Message{m}) {
		s.picker.allowOptions = s.picker.allowOptions && !v.isStory(m)
		// The protocol of secret chats has no stories.
		s.picker.noSecret = v.isStory(m)
		s.item, s.picking = m, true
		s.picker.invalidate, s.picker.source = v.invalidate, v.source
		s.picker.origin = forwardSource(s.chats(), m.Key.ChatID)
		if v.isStory(m) {
			// As the store keys it: the viewer has keys of its own.
			s.picker.parts = []model.Message{v.realStory(v.storyNow(m))}
		}
		s.picker.open(gtx)
	}
	if s.like.Clicked(gtx) {
		v.toggleLike(m)
	}
	select {
	case err := <-s.failed:
		v.toast.Show(mediaErrorText(err))
	default:
	}
	if told, done := s.picker.result(l); done && told != "" {
		v.toast.Show(told)
		if s.picker.goToMessage && s.picker.navigate != nil && len(s.picker.chosen) == 1 {
			v.Close()
		}
	}
	if s.picking && !s.picker.modal.Shown() {
		// Closed: the keys are the viewer's again.
		s.picking, v.focus = false, true
	}
}

// toggleLike puts the account's heart on m, a story, or takes it away.
func (v *mediaViewer) toggleLike(m model.Message) {
	now := v.storyNow(m)
	if v.stories == nil || now.Story == nil {
		return
	}
	if v.share.failed == nil {
		v.share.failed = make(chan error, 1)
	}
	failed, stories, like := v.share.failed, v.stories, !now.Story.Liked
	m = v.realStory(m)
	go func() {
		defer crash.Recover("story heart", func(e *crash.Panic) { failed <- e; v.invalidate() })
		if err := stories.LikeStory(context.Background(), m.Key.ChatID, m.Key.MessageID, like); err != nil {
			select {
			case failed <- err:
			default:
			}
		}
		v.invalidate()
	}()
}

// layoutShare draws the picker over the viewer, when it is open, and
// forwards to the chat picked.
func (v *mediaViewer) layoutShare(gtx layout.Context, l localization.Catalog) {
	s := &v.share
	if !s.picker.modal.Shown() || s.chats == nil {
		return
	}
	targets := s.picker.recipients(gtx, s.chats(), s.rights, l)
	if !s.picker.layout(gtx, l, targets, s.avatar) {
		return
	}
	if !v.isStory(s.item) {
		s.picker.forwardTo(context.Background(), s.forwarder, v.invalidate)
		return
	}
	item, stories := v.realStory(v.storyNow(s.item)), v.stories
	queue, queued := v.source.(model.OutboxStore)
	queued = queued && len(s.picker.chosen) > 1
	s.picker.send(context.Background(), func(ctx context.Context, to int64) error {
		if queued {
			return queue.QueueMessage(ctx, to, model.OutgoingMessage{RandomID: randomMessageID(), Story: &item, Paced: true})
		}
		return stories.ShareStory(ctx, item.Key.ChatID, item.Key.MessageID, to)
	}, v.invalidate)
}

// layoutWaiting draws the viewer while the stories it opened on are asked
// for: the backdrop, the ring, and the button that closes it; for a story
// gone, the words that tell it in place of the ring.
func (v *mediaViewer) layoutWaiting(gtx layout.Context, l localization.Catalog, gone bool) {
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	v.backdrop.Layout(gtx, size)
	paint.Fill(gtx.Ops, v.backdropColor)
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if gone {
			gtx.Constraints.Min = image.Point{}
			return label(gtx, l.T("history.story_expired"), token.TypestyleBodyLarge, token.NewMatColorFromHexRGB(0xffffff), 0)
		}
		return v.share.loader.sized(gtx, l, 48)
	})
	d := gtx.Dp(40)
	offset(gtx, image.Pt(size.X-gtx.Dp(12)-d, (gtx.Dp(viewerBar)-d)/2), func(gtx layout.Context) layout.Dimensions {
		return viewerButton(gtx, &v.tips, &v.close, iconClear, d, l.T("viewer.close"))
	})
}

// layoutLike draws the heart of a story, red once the account put it, and
// how many put theirs.
func layoutLike(gtx layout.Context, tips *tooltips, c *widget.Clickable, story model.Story, d int, l localization.Catalog) layout.Dimensions {
	return clickTarget(gtx, c, d/2, func(gtx layout.Context) layout.Dimensions {
		tip := l.T("viewer.tip_like")
		if story.Liked {
			tip = l.T("viewer.tip_unlike")
		}
		wdk.Semantic{Class: semantic.Button, Label: tip}.Add(gtx.Ops)
		tips.target(gtx, c, tip)
		if gtx.Enabled() {
			pointer.CursorPointer.Add(gtx.Ops)
		}
		white := token.NewMatColorFromHexRGB(0xffffff)
		icon, col := iconReacted, white
		if story.Liked {
			icon, col = iconLiked, likedRed
		}
		var count layout.Dimensions
		var call op.CallOp
		if story.Likes > 0 {
			macro := op.Record(gtx.Ops)
			cgtx := gtx
			cgtx.Constraints.Min = image.Point{}
			count = label(cgtx, fmt.Sprint(story.Likes), token.TypestyleLabelLarge, white, 1)
			call = macro.Stop()
		}
		inner := d * 3 / 5
		width := d
		if count.Size.X > 0 {
			width = (d-inner)/2 + inner + gtx.Dp(6) + count.Size.X + (d-inner)/2
		}
		size := image.Pt(width, d)
		alpha := uint8(110)
		if c.Hovered() {
			alpha = 170
		}
		paint.FillShape(gtx.Ops, color.NRGBA{R: 40, G: 44, B: 52, A: alpha}, clip.UniformRRect(image.Rectangle{Max: size}, d/2).Op(gtx.Ops))
		offset(gtx, image.Pt((d-inner)/2, (d-inner)/2), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(inner, inner))
			return icon(gtx, col)
		})
		if count.Size.X > 0 {
			offset(gtx, image.Pt((d-inner)/2+inner+gtx.Dp(6), (d-count.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
				call.Add(gtx.Ops)
				return count
			})
		}
		return layout.Dimensions{Size: size}
	})
}
