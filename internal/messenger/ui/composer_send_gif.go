// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/pagevideo"
)

// A GIF of the picker sent with a caption, as Telegram Desktop's
// SendGifWithCaptionBox: the box of files shows it in place of files.

// canCaptionGIF tells whether item can be sent with a caption. What a bot found
// goes as the bot has it.
func (c *messageComposer) canCaptionGIF(p *chatPage, item model.PickerItem) bool {
	if c.tab != model.PickerGIF || c.pick != nil || c.chat == 0 || p.frozen.Frozen() || item.Inline != nil || item.Media.Media == nil {
		return false
	}
	d := c.draft(c.chat)
	return !d.sending && d.editing == nil && c.checkMessage(c.chat, model.OutgoingMessage{Item: &item}) == nil
}

// captionGIF opens the box for the caption of item.
func (c *messageComposer) captionGIF(p *chatPage, item model.PickerItem) {
	if !c.canCaptionGIF(p, item) {
		return
	}
	c.pickerOpen = false
	c.files.start(c, false)
	c.files.gif = &item
}

// submitGIF sends the GIF of the box with its caption.
func (c *messageComposer) submitGIF(l localization.Catalog, choice delivery) {
	b := &c.files
	item := *b.gif
	b.syncCaption()
	caption := (model.RichText{Text: b.captionText, Entities: b.captionEntities}).Trimmed()
	msg := model.OutgoingMessage{Item: &item, Schedule: choice.when, Silent: choice.silent, Text: caption.Text, Entities: caption.Entities}
	if err := c.checkMessage(c.chat, msg); err != nil {
		b.modal.Toast(composerErrorText(err, l))
		return
	}
	c.submitWith(c.chat, msg, true)
	b.modal.Close()
}

// gifPreview draws item in the width there is, playing, no taller than there is
// room for.
func (p *chatPage) gifPreview(gtx layout.Context, item model.PickerItem) layout.Dimensions {
	room := gtx.Constraints.Max
	w, h := item.Media.Media.Width, item.Media.Media.Height
	if w <= 0 || h <= 0 {
		w, h = 4, 3
	}
	size := image.Pt(room.X, max(1, room.X*h/w))
	if size.Y > room.Y {
		size = image.Pt(max(1, room.Y*w/h), room.Y)
	}
	offset(gtx, image.Pt((room.X-size.X)/2, 0), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, size, func(gtx layout.Context) layout.Dimensions {
			radius := gtx.Dp(boxTileRadius)
			defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
			if p.media != nil && p.images != nil {
				status := p.media.Status(item.Media, mediaAutoplays(gtx, item.Media, p.animate))
				im := status.Frame
				if im == nil {
					im = status.Preview
				}
				if im != nil {
					widget.Image{Src: p.images.Op(im), Fit: widget.Cover, Position: layout.Center}.Layout(gtx)
					status.Hole.Draw(gtx, size, pagevideo.Style{Above: true})
					return layout.Dimensions{Size: size}
				}
			}
			fillRounded(gtx, scheme(gtx).SurfaceContainerHighest, size, radius)
			return layout.Dimensions{Size: size}
		})
	})
	return layout.Dimensions{Size: image.Pt(room.X, size.Y)}
}
