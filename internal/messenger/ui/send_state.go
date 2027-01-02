// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/unit"

	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/messenger/model"
)

// The marks of how far a message the account sent has gone: a clock while
// it is on its way, a check once Telegram has it, two once it was read.
var (
	iconSending    = wdk.RequireIconWidget(icons.DeviceAccessTime)
	iconSentMark   = wdk.RequireIconWidget(icons.ActionDone)
	iconReadMark   = wdk.RequireIconWidget(icons.ActionDoneAll)
	iconSendFailed = wdk.RequireIconWidget(icons.AlertErrorOutline)
)

// onlineColor is the dot on the avatar of a user online, Telegram
// Desktop's dialogsOnlineBadgeFg.
var onlineColor = token.NewMatColorFromHexRGB(0x4DC920)

// sendStateMarkSize is how large the marks are beside a message's time.
const sendStateMarkSize = unit.Dp(16)

// sendStateMark draws the mark of state in a square of size, in col;
// nothing for SendNone. Every mark takes the whole square, the clock
// drawn smaller in it too, so that a message does not change its width
// as it goes from one state to the next.
func sendStateMark(gtx layout.Context, state model.SendState, size unit.Dp, col token.MatColor) layout.Dimensions {
	var icon wdk.IconWidget
	switch state {
	case model.SendSending:
		icon = iconSending
	case model.SendSent:
		icon = iconSentMark
	case model.SendRead:
		icon = iconReadMark
	case model.SendFailed:
		icon = iconSendFailed
		col = scheme(gtx).Error.Color
	default:
		return layout.Dimensions{}
	}
	px := gtx.Dp(size)
	return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
		if state == model.SendSending {
			// The clock is drawn smaller, as the checks fill less of their
			// box than it does.
			inset := px / 8
			small := gtx
			small.Constraints = layout.Exact(image.Pt(px-2*inset, px-2*inset))
			offset(small, image.Pt(inset, inset), func(gtx layout.Context) layout.Dimensions { return icon(gtx, col) })
		} else {
			icon(gtx, col)
		}
		return layout.Dimensions{Size: image.Pt(px, px)}
	})
}

// sendState is the state the history marks m with: while the checks are
// hidden, only the clock of a message on its way, which always shows.
func (p *chatPage) sendState(gtx layout.Context, m model.Message) model.SendState {
	state := model.MessageSendState(m, p.kind, p.readOutbox)
	if calmOf(gtx)&calmRead != 0 && state != model.SendSending && state != model.SendFailed {
		return model.SendNone
	}
	return state
}

// markedTime draws the time of a list's row, text, after the mark of how far
// its last message has gone, in accent; while the checks are hidden, only
// that of one on its way or failed.
func markedTime(gtx layout.Context, state model.SendState, text string, color, accent token.MatColor) layout.Dimensions {
	if calmOf(gtx)&calmRead != 0 && state != model.SendSending && state != model.SendFailed {
		state = model.SendNone
	}
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if state == model.SendNone {
				return layout.Dimensions{}
			}
			return layout.Inset{Right: 3}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return sendStateMark(gtx, state, sendStateMarkSize, accent)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleLabelSmall, color, 1)
		}),
	)
}

// previewSendState is the mark of a message of the previews of the
// settings: read, for one of the account's.
func previewSendState(gtx layout.Context, m model.Message) model.SendState {
	if calmOf(gtx)&calmRead != 0 || !m.Outgoing {
		return model.SendNone
	}
	return model.SendRead
}

// drawOnlineDot marks the avatar of size at at as a user's who is online:
// a dot at its lower right, in a ring of ring, the color around it.
func drawOnlineDot(gtx layout.Context, at image.Point, size int, ring token.MatColor) {
	outer, border := gtx.Dp(14), gtx.Dp(2)
	corner := at.Add(image.Pt(size-outer+gtx.Dp(1), size-outer+gtx.Dp(1)))
	offset(gtx, corner, func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, ring, image.Pt(outer, outer), outer/2)
		inner := outer - 2*border
		return offset(gtx, image.Pt(border, border), func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, onlineColor, image.Pt(inner, inner), inner/2)
			return layout.Dimensions{}
		})
	})
}

// rendererRevision is the RendererRevision of the history's layouts: the
// checks beside the time of the account's messages change where their text
// wraps. 17 and 18 were those of the layouts made before bubbles fit what
// they hold (bubbleBody) and their media came to their edges; 19 and 20,
// before media that end a bubble took its time on them; 21 and 22, before
// a video message's circle had room around it (roundPad); 23 and 24,
// before the time went off the reactions' row where it widened the bubble;
// 25 and 26, before the layouts of the history were once more not to be
// trusted by the heights kept; 27 and 28, before revised messages kept
// their final heights separately from their animated heights; 29 and 30
// predate the GRAM transfer card in the history; 31 and 32, the line
// "via @bot" of messages sent through an inline bot; 33 and 34, the cards
// of locations, contacts and gifts; 35 and 36, a contact's card before it
// was a quote with its buttons; 37 and 38, replies on two lines and parts
// quoted on one. 39 and 40 had read-only labels on switch-inline keys;
// 41 and 42, the space after an emoji, which go-text v0.3.4 shaped 0 wide
// and the text now takes its width. 43 and 44 were that change on a branch
// without the cards above. 45 and 46, reaction chips as high as their
// emoji's font made them: one of a fallback font of a taller line (Haiku,
// without an emoji font) made its row of chips taller than the others. 47
// and 48, the line of a gift sent to a channel, which did not name it.
// 49 and 50 predate attached voice and video message transcripts.
// 51 and 52 included a collapsed text preview below the recording.
// 53 and 54 predate server transcription controls.
func rendererRevision(gtx layout.Context) uint32 {
	if calmOf(gtx)&calmRead != 0 {
		return 55
	}
	return 56
}
