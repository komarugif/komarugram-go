// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"unicode/utf16"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// boxEmoji is the composer's picker beside the box of files, for its caption:
// emoji alone, as Telegram Desktop's SendFilesBox has it. A sticker or a GIF
// is a message of its own.
type boxEmoji struct {
	toggle surface
	shown  bool
	picker *messageComposer
	menu   contextMenu
	drawn  bool
	// keyed gives the keyboard to the search once the picker is drawn.
	keyed bool
	// aside moves the box to make room beside it, from 0 to 1.
	aside wdk.FloatTween
}

const (
	boxEmojiWidth  = unit.Dp(372)
	boxEmojiHeight = unit.Dp(488)
	boxEmojiGap    = unit.Dp(8)
	boxEmojiMargin = unit.Dp(16)
)

// insertEmoji puts item, an emoji, in the place of what is selected in editor,
// whose text and formatting were text and entities, and returns what they are.
func insertEmoji(editor *widget.Editor, entities []model.Entity, item model.PickerItem) (string, []model.Entity) {
	text := item.Emoji
	if text == "" {
		text = "🙂"
	}
	old := editor.Text()
	a, b := editor.Selection()
	pos := min(a, b)
	editor.Insert(text)
	next := editor.Text()
	entities = shiftEntities(old, next, entities, -1)
	if item.Custom {
		entities = append(entities, model.Entity{Kind: "emoji", Offset: len(utf16.Encode([]rune(old)[:pos])), Length: len(utf16.Encode([]rune(text))), DocumentID: item.DocumentID})
	}
	return next, entities
}

// setCaption makes text, formatted with entities, the caption, the caret after
// it.
func (b *filesBox) setCaption(text string, entities []model.Entity) {
	b.caption.SetText(text)
	end := b.caption.Len()
	b.caption.SetCaret(end, end)
	b.captionText, b.captionEntities = text, entities
}

// syncCaption keeps the formatting of the caption under what was typed.
func (b *filesBox) syncCaption() {
	if text := b.caption.Text(); text != b.captionText {
		caret, _ := b.caption.Selection()
		b.captionEntities = shiftEntities(b.captionText, text, b.captionEntities, caret)
		b.captionText = text
	}
}

// openBoxEmoji shows the picker.
func (c *messageComposer) openBoxEmoji(l localization.Catalog) {
	e := &c.files.emoji
	if e.picker == nil {
		s := newMessageComposer(nil, c.invalidate)
		s.cancel()
		s.ctx, s.cancel = context.WithCancel(c.ctx)
		s.source, s.tab, s.pickerOpen, s.emojiOnly = c.source, model.PickerEmoji, true, true
		s.pick = func(item model.PickerItem) { c.pickBoxEmoji(item) }
		e.picker = s
	}
	s := e.picker
	s.touch, s.recent = c.touch, c.recent
	if s.source != nil && (!s.pageLoaded || s.chat != c.chat || s.hidingPaid != c.hidingPaid) {
		s.chat, s.hidingPaid = c.chat, c.hidingPaid
		s.request(l, false)
	}
	e.shown = true
}

// pickBoxEmoji puts item in the caption.
func (c *messageComposer) pickBoxEmoji(item model.PickerItem) {
	b := &c.files
	if !b.modal.Shown() || b.modal.closing {
		return
	}
	b.syncCaption()
	b.captionText, b.captionEntities = insertEmoji(&b.caption, b.captionEntities, item)
	b.emoji.picker.rememberPicked(model.PickerEmoji, item)
	c.recent = b.emoji.picker.recent
	if !c.fingerKeepsFocus() {
		b.modal.focus = true
	}
}

// updateBoxEmoji takes the clicks on the picker's button and what closes it,
// before the box does, which Escape and a click beside it close otherwise.
func (c *messageComposer) updateBoxEmoji(gtx layout.Context, l localization.Catalog) {
	b := &c.files
	e := &b.emoji
	if e.picker != nil {
		e.picker.updatePick(gtx, l)
	}
	if b.modal.closing || b.viewing || b.convert.modal.Shown() || b.sendMenu.open || b.sendMenu.dialog.modal.Shown() || b.edit != nil && b.edit.add != nil {
		e.shown = false
		return
	}
	if e.toggle.Clicked(gtx) {
		if e.shown {
			e.shown = false
		} else {
			c.openBoxEmoji(l)
			// Opened by a key, it takes the keyboard; by the pointer, the
			// caption keeps it, to go on typing.
			e.keyed = gtx.Focused(&e.toggle.click)
		}
		gtx.Execute(op.InvalidateCmd{})
	}
	if !e.shown {
		return
	}
	away := b.modal.scrim.Clicked(gtx)
	for {
		ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if k, ok := ev.(key.Event); ok && k.State == key.Press {
			away = true
		}
	}
	if away {
		e.shown, b.modal.focus = false, true
		gtx.Execute(op.InvalidateCmd{})
	}
}

// placeBoxEmoji is where the picker is in size, and how far the box moves for
// it: beside the box when both fit, and otherwise over it, above the caption.
func (b *filesBox) placeBoxEmoji(gtx layout.Context, size image.Point) (image.Rectangle, int) {
	card := image.Pt(b.modal.height.width, b.modal.height.value)
	gap, margin := gtx.Dp(boxEmojiGap), gtx.Dp(boxEmojiMargin)
	w := min(gtx.Dp(boxEmojiWidth), max(0, size.X-2*margin))
	h := min(gtx.Dp(boxEmojiHeight), max(0, size.Y-2*margin))
	at := size.Sub(card).Div(2)
	if size.X >= card.X+gap+w+2*margin {
		shift := -(gap + w) / 2
		x := at.X + shift + card.X + gap
		y := min(max(margin, at.Y+card.Y-h), size.Y-margin-h)
		return image.Rect(x, y, x+w, y+h), shift
	}
	bottom := max(margin, at.Y+b.captionTop-gap)
	x := min(max(margin, at.X+card.X-w), size.X-margin-w)
	return image.Rect(x, max(margin, bottom-h), x+w, bottom), 0
}

// boxAside is how far the box stands aside in this frame.
func (b *filesBox) boxAside(gtx layout.Context, size image.Point) int {
	t := &b.emoji.aside
	_, shift := b.placeBoxEmoji(gtx, size)
	t.Duration = token.DurationMedium2
	t.Easing = &token.EasingEmphasizedDecelerate
	return int(float32(shift) * t.AnimateFor(gtx, wdk.AnimationDialog, boolFloat(b.emoji.shown && b.modal.height.width > 0)))
}

// layoutBoxEmoji draws the picker, open or closing.
func (c *messageComposer) layoutBoxEmoji(gtx layout.Context, p *chatPage, l localization.Catalog) {
	b := &c.files
	e := &b.emoji
	if e.picker == nil || !e.shown && e.menu.bounds.Empty() {
		return
	}
	rect, shift := b.placeBoxEmoji(gtx, gtx.Constraints.Max)
	corner := menuFromBottomRight
	if shift != 0 {
		corner = menuFromBottomLeft
	}
	drawn := false
	e.menu.Layout(gtx, e.shown, rect, corner, gtx.Dp(16), func(gtx layout.Context) layout.Dimensions {
		drawn = true
		// Beside the box, it is of the box for the keyboard: Tab goes over
		// both.
		return keynav.Dialog{Holder: &b.modal}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return e.picker.pickerLayout(gtx, l, p, p.animate, e.menu.bounds.Min)
		})
	})
	if e.keyed && drawn {
		e.keyed = false
		gtx.Execute(key.FocusCmd{Tag: &e.picker.search})
	}
	if e.drawn && !drawn {
		p.dropStickerLoops()
	}
	if drawn && !e.drawn {
		p.stickerViewShown()
	}
	e.drawn = drawn
}

// layoutCaption draws the caption's field with the button of the picker.
func (c *messageComposer) layoutCaption(gtx layout.Context, p *chatPage, l localization.Catalog) layout.Dimensions {
	b := &c.files
	field := fieldEmojiMedia{media: p.media, images: p.images, animate: p.animate}
	if filter, ok := c.source.(model.LocalEmojiFilter); ok {
		chat := c.chat
		field.hidden = func(document int64) bool { return filter.HidesCustomEmoji(chat, document) }
	}
	return layout.Flex{Alignment: layout.End}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 10, Bottom: 10, Left: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				gtx.Constraints.Max.Y = gtx.Dp(112)
				return formattedEditor(gtx, &b.caption, l.T("files.caption"), b.captionEntities, field)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			size := image.Pt(gtx.Dp(44), gtx.Dp(44))
			content := sc.SurfaceVariant.OnColor
			if b.emoji.shown {
				content = sc.Primary.Color
			}
			d := gtx.Dp(36)
			circle := image.Rectangle{Max: image.Pt(d, d)}.Add(size.Sub(image.Pt(d, d)).Div(2))
			style := surfaceStyle{area: circle, radius: d / 2, background: content.SetOpacity(0), content: content, button: l.T("composer.emoji"), checkable: true, selected: b.emoji.shown}
			gtx.Constraints = layout.Exact(size)
			return b.emoji.toggle.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return iconEmoji(gtx, content) })
			})
		}),
	)
}
