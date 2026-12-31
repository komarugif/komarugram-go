// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strings"

	"komarugram/internal/messenger/model"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
	"golang.org/x/image/math/fixed"
)

const (
	// composerBarSize is the height of the composer's bar with one line in
	// its field, and of what stands in the bar's place: a recording, the
	// notice of a chat that takes no messages, a bot's Start. The bar's
	// buttons stay in a row of it at the bottom of a taller bar.
	composerBarSize = unit.Dp(56)
	// composerGap is the space under a floating bar.
	composerGap = unit.Dp(12)
	// composerFieldMax is how tall the text of the field gets before it
	// scrolls, Telegram Desktop's historyComposeFieldMaxHeight. In a page
	// narrower than composerPhoneWidth, as a phone's, it has no more than
	// composerFieldLines lines either, as Telegram for Android's field.
	composerFieldMax   = unit.Dp(224)
	composerPhoneWidth = unit.Dp(480)
	composerFieldLines = 6
	// composerHistoryMin is what a tall field leaves of the history, as
	// HistoryWidget::computeMaxFieldHeight does.
	composerHistoryMin = unit.Dp(48)
	// composerFieldPad is the least space over and under the field's text.
	composerFieldPad = unit.Dp(6)
)

// composerBar is how tall the composer's bar is: as its text needs, up to a
// limit, over which the text scrolls.
type composerBar struct {
	chat   int64
	height heightTransition
	// value is the bar's height in this frame, target the one it goes to.
	value, target int
	// margin is what of the bar's height is not the text's.
	margin int
	text   fieldText
}

// fieldText is the field's text as it was measured last, and what it was
// measured with.
type fieldText struct {
	text   string
	width  int
	metric unit.Metric
	locale system.Locale
	shaper *text.Shaper
	style  token.TypeInfo
	valid  bool

	// one is the height of a line alone; grow, how much lower the last line
	// is than the first; pitch, how much lower a line is than the one
	// before, 0 while there is one.
	one, grow, pitch int
}

// measure lays s out as the field does. It stops at the lines below limit,
// which the bar never makes room for.
func (f *fieldText) measure(gtx layout.Context, s string, width, limit int) {
	theme := wdk.GetMaterialTheme(gtx)
	style := theme.Typescale[token.TypestyleBodyLarge]
	if f.valid && f.text == s && f.width == width && f.metric == gtx.Metric && f.locale == gtx.Locale && f.shaper == theme.TextShaper && f.style == style {
		return
	}
	*f = fieldText{text: s, width: width, metric: gtx.Metric, locale: gtx.Locale, shaper: theme.TextShaper, style: style, valid: true}
	// The parameters of flatEditor's editor: the shaper finds the lines it
	// laid out for the one ready for the other.
	theme.TextShaper.LayoutString(text.Parameters{
		Font:             style.AsRegularFont(),
		PxPerEm:          fixed.I(gtx.Sp(style.Size)),
		MinWidth:         width,
		MaxWidth:         width,
		Locale:           gtx.Locale,
		LineHeight:       fixed.I(gtx.Sp(style.LineHeight)),
		DisableSpaceTrim: true,
	}, s)
	first, last, top, bottom, seen := 0, 0, 0, 0, false
	for {
		g, ok := theme.TextShaper.NextGlyph()
		if !ok {
			break
		}
		y := int(g.Y)
		if !seen {
			first, last, seen = y, y, true
			top, bottom = y-g.Ascent.Ceil(), y+g.Descent.Ceil()
		}
		if y > last {
			if f.pitch == 0 {
				f.pitch = y - last
			}
			last = y
		}
		top, bottom = min(top, y-g.Ascent.Ceil()), max(bottom, y+g.Descent.Ceil())
		if last-first > limit {
			break
		}
	}
	f.grow = last - first
	f.one = bottom - top - f.grow
}

// farSlot is what the far slot of the composer's bar has.
type farSlot uint8

const (
	// farNone is no slot: the emoji button is at the bar's end.
	farNone farSlot = iota
	farSave
	farInline
	farStop
	farRecord
	farWrite
	farSlow
)

// farSlotOf is what the bar's far slot has for the draft d of chat.
func (c *messageComposer) farSlotOf(p *chatPage, chat int64, d *messageDraft) farSlot {
	if c.textOnly() {
		return farWrite
	}
	switch {
	case d.editing != nil:
		// An edit is saved by the check in Send's place.
		return farSave
	case c.inline.active() && !c.inline.implicit:
		return farInline
	case p.stoppableDraft() && !d.sending:
		// While a bot streams a draft the account may stop, Stop takes the
		// place of Send, as in Telegram Desktop.
		return farStop
	case c.slow.active && c.chat == chat && strings.TrimSpace(d.editor.Text()) == "" && d.pending == nil:
		return farSlow
	case c.canRecord(d) || p.templates == nil && !c.permissions(chat).Any(model.SendVoice|model.SendRoundVideo) && !d.sending && d.pending == nil && d.editor.Text() == "":
		// With nothing written, the microphone takes the far right, as in
		// Telegram Desktop, and the emoji button moves left of it.
		return farRecord
	case strings.TrimSpace(d.editor.Text()) != "" || d.sending || d.pending != nil:
		// Send takes the microphone's place, the emoji button stays left of
		// it.
		return farWrite
	}
	return farNone
}

// barSides are the left and the right edge of a bar in a page of width.
func barSides(gtx layout.Context, width int, classic bool) (left, right int) {
	if classic {
		return 0, width
	}
	pad := min(gtx.Dp(16), width/8)
	return pad, max(pad, width-pad)
}

// barSlot is the width of a slot of the buttons in a bar of size.
func barSlot(gtx layout.Context, size image.Point) int {
	return min(gtx.Dp(composerBarSize), size.Y, size.X/3)
}

// offersGift tells whether the field has the button of gifts, left of the
// emoji button: the chat's user or the account asked Telegram for it, or it
// is the user's birthday. As in Telegram Desktop, it leaves the field once
// something is written, for the text to have the room.
func (c *messageComposer) offersGift(p *chatPage, chat int64, d *messageDraft) bool {
	return d.editing == nil && d.editor.Len() == 0 && p.giftTaker(chat).Button
}

// fieldSides are the left and the right edge of the field in a bar of width,
// whose slots are slot wide, between its buttons.
func (c *messageComposer) fieldSides(gtx layout.Context, p *chatPage, chat int64, d *messageDraft, width, slot int) (left, right int) {
	if c.textOnly() {
		left = min(gtx.Dp(20), width/3)
		return left, max(left, width-slot)
	}
	// A chat with a bot's keyboard has the button that hides it and shows it
	// again left of the emoji button, as in Telegram Desktop.
	right = width - 2*slot
	if p.bot.offered {
		right -= slot
	}
	if p.scheduled.offered(chat, d) {
		right -= slot
	}
	if c.offersGift(p, chat, d) {
		right -= slot
	}
	left = slot + p.botMenuWidth(gtx, chat, right-slot)
	if c.farSlotOf(p, chat, d) == farNone {
		right += slot
	}
	return left, max(left, right)
}

// barTarget is the height the bar of chat is to have in a page of size, and
// what of it is not the text's.
func (c *messageComposer) barTarget(gtx layout.Context, p *chatPage, chat int64, size image.Point, classic bool) (height, margin int) {
	base := composerBarHeight(gtx, size)
	d := c.drafts[chat]
	if d == nil || c.recording != nil || p.frozen.Frozen() || p.bot.empty || !c.permissions(chat).Allows(model.SendText) {
		return base, 2 * gtx.Dp(composerFieldPad)
	}
	left, right := barSides(gtx, size.X, classic)
	width := right - left
	left, right = c.fieldSides(gtx, p, chat, d, width, barSlot(gtx, image.Pt(width, base)))
	limit := gtx.Dp(composerFieldMax)
	f := &c.bar.text
	f.measure(gtx, d.editor.Text(), right-left, limit)
	base = max(base, min(size.Y, f.one+2*gtx.Dp(composerFieldPad)))
	margin = base - f.one
	if f.pitch == 0 {
		return base, margin
	}
	// Whole lines only, so that none is cut in a field that scrolls.
	lines := (limit-f.one)/f.pitch + 1
	if size.X < gtx.Dp(composerPhoneWidth) {
		lines = min(lines, composerFieldLines)
	}
	room := size.Y - base - gtx.Dp(composerHistoryMin) - c.replies.height.target - p.bot.height.target
	if !classic {
		room -= gtx.Dp(composerGap)
	}
	lines = max(1, min(lines, room/f.pitch+1))
	return base + min(f.grow, (lines-1)*f.pitch), margin
}

// barHeight works out how tall the bar of chat is in this frame, in a page of
// size. The history asks it before it is laid out, over the bar; Layout draws
// the bar at the height it gave.
func (c *messageComposer) barHeight(gtx layout.Context, p *chatPage, chat int64, size image.Point, classic bool) int {
	b := &c.bar
	if b.chat != chat {
		// A chat opens with its bar as tall as its draft.
		b.chat, b.height = chat, heightTransition{}
		c.takeDraft(chat)
	}
	b.target, b.margin = c.barTarget(gtx, p, chat, size, classic)
	b.value = min(size.Y, b.height.Value(gtx, b.target, true))
	return b.value
}

// followText asks for another frame when what was typed, sent or taken in
// this one gives the bar another height than the frame was laid out for.
func (c *messageComposer) followText(gtx layout.Context, p *chatPage, chat int64, size image.Point, classic bool) {
	if target, _ := c.barTarget(gtx, p, chat, size, classic); target != c.bar.target {
		gtx.Execute(op.InvalidateCmd{})
	}
}
