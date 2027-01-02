// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
)

// How long a toast shows, and how long it takes to fade in and out.
const (
	toastDuration = 4 * time.Second
	toastFade     = 180 * time.Millisecond
)

// A toast is a grey plate with light text, as Telegram Desktop's: dark
// grey over a light theme, and a lighter grey over a dark one, where the
// dark grey would merge with the bubbles.
var (
	toastColor     = token.NewMatColorFromHexRGBA(0x3c3c40eb)
	toastDarkColor = token.NewMatColorFromHexRGBA(0x5a5a60f2)
	toastTextColor = token.NewMatColorFromHexRGB(0xf2f2f4)
	// toastActionColor is a toast's button, light on its grey plate as
	// Telegram Desktop's historyPremiumViewSet.
	toastActionColor = token.NewMatColorFromHexRGB(0x8ccbff)
)

// toastMinOpacity is the least opaque a blurring toast is, whatever the
// overlays' transparency: its light text reads only as long as most of its
// dark plate is there.
const toastMinOpacity = token.OpacityLevel(0.8)

// toast is a short notice, an error or the outcome of an action, on a grey
// plate at the bottom of the list or dialog it is about. It goes by itself
// after toastDuration; a new one replaces it. Every list that can have
// something to say owns one and draws it last, over its content.
type toast struct {
	text string
	// start is when it was first drawn; zero until then.
	start time.Time
	// bd is what the toast blurs behind it, nil for an opaque plate; its
	// owner sets it before each layout.
	bd *blurBackdrop
	// action is the text of the toast's button, "" for none; button is
	// the button.
	action string
	button surface
	// undo: the button undoes what the toast tells, for undoDuration; counts
	// has the seconds left beside it (undo.go).
	undo, counts bool
	// height is what the toast takes of its area's bottom in the last frame,
	// with the margin under it: what is over it, and nothing when hidden.
	height int
	// raise lifts the toast over another at the bottom of its area.
	raise int
}

// duration is how long the toast shows.
func (t *toast) duration() time.Duration {
	if t.undo {
		return undoDuration
	}
	return toastDuration
}

// Show shows text, replacing what the toast showed.
func (t *toast) Show(text string) {
	t.text, t.action, t.start = text, "", time.Time{}
	t.undo, t.counts = false, false
}

// ShowAction shows text with a button at its end, as Telegram Desktop's
// toasts with Undo or Settings: ActionClicked tells the press. Such a
// toast takes the clicks over its plate.
func (t *toast) ShowAction(text, action string) {
	t.text, t.action, t.start = text, action, time.Time{}
	t.undo, t.counts = false, false
}

// showUndo shows text with the button action, which undoes it: counts for what
// is done only once it can no longer be undone.
func (t *toast) showUndo(text, action string, counts bool) {
	t.ShowAction(text, action)
	t.undo, t.counts = true, counts
}

// ActionClicked reports a press of the toast's button, which takes the
// toast away.
func (t *toast) ActionClicked(gtx layout.Context) bool {
	if t.text == "" || t.action == "" || !t.button.Clicked(gtx) {
		return false
	}
	t.text, t.action = "", ""
	return true
}

// ShowsAction reports whether the toast shows a button.
func (t *toast) ShowsAction() bool { return t.text != "" && t.action != "" }

// Hide takes the toast away at once.
func (t *toast) Hide() { t.text, t.action = "", "" }

// Text is what the toast shows, "" when nothing.
func (t *toast) Text() string { return t.text }

// Layout draws the toast at the bottom of area, in the middle, and takes no
// input: what is under it stays usable.
func (t *toast) Layout(gtx layout.Context, area image.Rectangle) {
	t.layout(gtx, area, image.Rectangle{})
}

// LayoutBelow draws the toast at the top of below, in the middle, when it
// fits there: under a dialog, whose buttons it would hide at the dialog's
// bottom. Otherwise it draws at the bottom of area, the dialog.
func (t *toast) LayoutBelow(gtx layout.Context, area, below image.Rectangle) {
	t.layout(gtx, area, below)
}

func (t *toast) layout(gtx layout.Context, area, below image.Rectangle) {
	t.height = 0
	if t.text == "" || area.Empty() {
		return
	}
	duration := t.duration()
	if t.start.IsZero() {
		t.start = gtx.Now
	}
	age := gtx.Now.Sub(t.start)
	if age >= duration {
		t.text = ""
		return
	}
	opacity := float32(1)
	switch {
	case age < toastFade:
		opacity = float32(age) / float32(toastFade)
		gtx.Execute(op.InvalidateCmd{})
	case age > duration-toastFade:
		opacity = float32(duration-age) / float32(toastFade)
		gtx.Execute(op.InvalidateCmd{})
	default:
		gtx.Execute(op.InvalidateCmd{At: t.start.Add(duration - toastFade)})
		if t.counts {
			// As often as the ring gets shorter by a pixel.
			gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(duration / time.Duration(max(1, gtx.Dp(60))))})
		}
	}

	margin := gtx.Dp(12)
	gtx.Constraints = layout.Constraints{Max: image.Pt(max(0, min(area.Dx()-2*margin, gtx.Dp(420))), max(0, area.Dy()-2*margin))}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 8, Bottom: 8, Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if t.action == "" {
			return centeredLabel(gtx, t.text, token.TypestyleBodyMedium, toastTextColor, 4)
		}
		// The button takes its width first; the plate is no wider than what
		// it says.
		macro := op.Record(gtx.Ops)
		buttons := layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return textButtonColor(gtx, &t.button, t.action, toastActionColor)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !t.counts {
					return layout.Dimensions{}
				}
				return undoRing(gtx, duration-age, duration, toastActionColor)
			}))
		call := macro.Stop()
		text := gtx
		text.Constraints = layout.Constraints{Max: image.Pt(max(0, gtx.Constraints.Max.X-buttons.Size.X-gtx.Dp(8)), gtx.Constraints.Max.Y)}
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(layout.Context) layout.Dimensions {
				return label(text, t.text, token.TypestyleBodyMedium, toastTextColor, 4)
			}),
			layout.Rigid(layout.Spacer{Width: 8}.Layout),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				call.Add(gtx.Ops)
				return buttons
			}))
	})
	call := macro.Stop()
	at := image.Pt(area.Min.X+(area.Dx()-dims.Size.X)/2, area.Max.Y-t.raise-margin-dims.Size.Y)
	if dims.Size.Y+margin <= below.Dy() {
		at.Y = below.Min.Y + margin
	} else {
		t.height = dims.Size.Y + margin
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	defer paint.PushOpacity(gtx.Ops, opacity).Pop()
	plate := toastColor
	if s := scheme(gtx).Surface.Color; int(s.R)+int(s.G)+int(s.B) < 3*128 {
		plate = toastDarkColor
	}
	overlayPlate(gtx, t.backdrop(), dims.Size, at, plate, gtx.Dp(12))
	call.Add(gtx.Ops)
}

// backdrop is what the toast blurs, no more transparent than toastMinOpacity.
func (t *toast) backdrop() *blurBackdrop {
	if t.bd == nil || t.bd.opacity >= toastMinOpacity {
		return t.bd
	}
	b := *t.bd
	b.opacity = toastMinOpacity
	return &b
}
