// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"
)

// Open and close animations of dialogs, as the overlay of gio-mw has them:
// a dialog grows and fades in, and shrinks and fades out faster.
const (
	modalEnterDuration = token.DurationMedium2
	modalExitDuration  = token.DurationShort4
	modalEnterScale    = 0.9
)

// modalRadius is the corner radius of a dialog's card, which its shadow
// follows.
const modalRadius = unit.Dp(16)

// modal frames a modal dialog: a scrim over the area, which takes all the
// input under the dialog, and the dialog in the middle of it. Escape and a
// click on the scrim close it, and the dialog animates in and out.
//
// A dialog's owner keeps what the dialog shows until Layout reports that
// the dialog closed, so that it can animate out.
type modal struct {
	height         heightTransition
	shown, closing bool
	// focus takes the keyboard focus on the next frame, from whatever is
	// under the dialog, for field, or the dialog itself when field is nil.
	// The dialog holds it while nothing in it does, so that what is typed
	// does not go into the message field under it.
	focus      bool
	field      event.Tag
	visibility wdk.FloatTween
	scrim      wdk.ClickArea
	// panel takes the clicks on the dialog itself, which would otherwise
	// reach the scrim.
	panel struct{}
	// back, if set, handles Escape first: it reports whether it went back
	// within the dialog, which then stays open.
	back func() bool
	// enterKey is what Enter does while the keyboard is with the dialog and
	// not with another of its buttons. The owner names the buttons in every
	// frame, with confirms.
	enterKey keynav.Dialog
	// canClose lets the owner defer dismissal, including scrim clicks.
	canClose func() bool
	// toast tells the outcome of what was done in the dialog, at its
	// bottom.
	toast toast
	// shift moves the dialog from the middle of the area to a side, for what
	// is beside it.
	shift int
	// visible is how much the dialog showed in the frame drawn last.
	visible float32
	// top, if set, is how far from the top the dialog is, rather than in the
	// middle: one that grows as it is typed in stays where it is.
	top unit.Dp
}

// Entered tells whether the dialog has animated in: what animates in it
// on its own waits for that, not to move while the dialog grows.
func (m *modal) Entered() bool { return m.shown && !m.closing && m.visible >= 1 }

// Open shows the dialog, animating in.
func (m *modal) Open() {
	*m = modal{shown: true, focus: true, back: m.back, canClose: m.canClose, field: m.field, top: m.top}
}

// confirms names the button that Enter clicks in this frame, the dialog's
// main action: of several, the first that is laid out and enabled. A dialog
// that comes unasked, over what the user may be typing, names none, or one
// that does no harm.
func (m *modal) confirms(buttons ...*widget.Clickable) { m.enterKey.Main = buttons }

// confirmsPayment is confirms for what sends money: an Enter held since the
// step before does not count.
func (m *modal) confirmsPayment(buttons ...*widget.Clickable) {
	m.enterKey.Main, m.enterKey.Held = buttons, true
}

// enter clicks the main button, for an Enter in a field of the dialog.
func (m *modal) enter() { m.enterKey.Entered = true }

// Close animates the dialog out; Layout reports when it is done.
func (m *modal) Close() {
	if m.shown && !m.closing && (m.canClose == nil || m.canClose()) {
		m.closing = true
	}
}

// Toast shows text at the bottom of the dialog for a few seconds: an error,
// or the outcome of an action, which the dialog does not keep as text.
func (m *modal) Toast(text string) { m.toast.Show(text) }

// Hide removes the dialog at once, as when what it is about goes away.
func (m *modal) Hide() {
	m.shown, m.closing = false, false
}

// Shown reports whether the dialog is shown, animating out included.
func (m *modal) Shown() bool {
	return m.shown
}

// Update closes the dialog on Escape or a click on the scrim, unless it is
// locked, as while it waits for an operation. Layout calls it; a dialog
// shown over another is updated first, by the owner of both, to take the
// Escape before the one below.
func (m *modal) Update(gtx layout.Context, locked bool) {
	if !m.shown || m.closing {
		return
	}
	clicked := m.scrim.Clicked(gtx)
	for {
		ev, ok := gtx.Event(key.FocusFilter{Target: m}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press && !locked {
			if m.back == nil || !m.back() {
				m.Close()
			}
		}
	}
	if clicked && !locked {
		m.Close()
	}
}

// advanceVisibility also retires a closing dialog once its fade ends.
func (m *modal) advanceVisibility(gtx layout.Context) {
	m.visible = m.animate(gtx)
	if m.closing && m.visible == 0 {
		m.Hide()
		// What the dialog covered was laid out with no input in this frame,
		// and takes it from the next one.
		gtx.Execute(op.InvalidateCmd{})
	}
}

// Layout draws the dialog, content, in the middle of the area. It reports
// whether the dialog is still shown: false once it closed and animated out.
func (m *modal) Layout(gtx layout.Context, locked bool, content layout.Widget) bool {
	m.Update(gtx, locked)
	if !m.shown {
		return false
	}
	m.advanceVisibility(gtx)
	if !m.shown {
		return false
	}
	visibility := m.visible
	if m.closing {
		// A closing dialog takes no input.
		gtx = gtx.Disabled()
	}
	size := gtx.Constraints.Max
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	scrim := scheme(gtx).Scrim.SetOpacity(scrimOpacity(gtx))
	scrim.A = uint8(float32(scrim.A)*visibility + .5)
	paint.Fill(gtx.Ops, scrim.AsNRGBA())
	// The keyboard focus target lies under the scrim, which takes the clicks.
	event.Op(gtx.Ops, m)
	m.scrim.Layout(gtx, size)
	if m.focus {
		var tag event.Tag = m
		if m.field != nil {
			tag = m.field
		}
		gtx.Execute(key.FocusCmd{Tag: tag})
		m.focus = false
	} else if gtx.Focused(nil) {
		// What had the focus in the dialog is gone, or let go of it.
		gtx.Execute(key.FocusCmd{Tag: m})
	}

	macro := op.Record(gtx.Ops)
	inner := gtx
	inner.Constraints = layout.Constraints{Max: size}
	enterKey := m.enterKey
	m.enterKey, enterKey.Holder = keynav.Dialog{}, m
	if locked {
		enterKey.Main = nil
	}
	dims := enterKey.Layout(inner, content)
	call := macro.Stop()
	at := size.Sub(dims.Size).Div(2).Add(image.Pt(m.shift, 0))
	if m.top > 0 {
		at.Y = min(at.Y, gtx.Dp(m.top))
	}
	defer op.Offset(at).Push(gtx.Ops).Pop()
	area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
	event.Op(gtx.Ops, &m.panel)
	area.Pop()
	if visibility == 1 {
		drawShadow(gtx, image.Rectangle{Max: dims.Size}, gtx.Dp(modalRadius), dialogShadow)
		call.Add(gtx.Ops)
		m.layoutToast(gtx, size, dims.Size)
		return true
	}
	scale := modalEnterScale + (1-modalEnterScale)*visibility
	center := layout.FPt(dims.Size).Mul(.5)
	defer op.Affine(f32.AffineId().Scale(center, f32.Pt(scale, scale))).Push(gtx.Ops).Pop()
	defer paint.PushOpacity(gtx.Ops, visibility).Pop()
	drawShadow(gtx, image.Rectangle{Max: dims.Size}, gtx.Dp(modalRadius), dialogShadow)
	call.Add(gtx.Ops)
	m.layoutToast(gtx, size, dims.Size)
	return true
}

// layoutToast draws the toast under the dialog, which lies in the middle
// of area, so that it hides none of the dialog's buttons; over the
// dialog's bottom when there is no room under it.
func (m *modal) layoutToast(gtx layout.Context, area, dialog image.Point) {
	below := (area.Y - dialog.Y) / 2
	m.toast.LayoutBelow(gtx, image.Rectangle{Max: dialog}, image.Rect(0, dialog.Y, dialog.X, dialog.Y+below))
}

// animate returns how much the dialog shows, from 0 to 1.
func (m *modal) animate(gtx layout.Context) float32 {
	if m.visibility.Duration == 0 {
		// Start hidden, so that the dialog animates in on its first frame.
		m.visibility.AnimateFor(gtx, wdk.AnimationDialog, 0)
	}
	target := float32(1)
	m.visibility.Duration = modalEnterDuration
	m.visibility.Easing = &token.EasingEmphasizedDecelerate
	if m.closing {
		target = 0
		m.visibility.Duration = modalExitDuration
		m.visibility.Easing = &token.EasingEmphasizedAccelerate
	}
	return m.visibility.AnimateFor(gtx, wdk.AnimationDialog, target)
}

// Card animates content-driven changes independently of the dialog's entrance.
func (m *modal) Card(gtx layout.Context, content layout.Widget, padding unit.Dp) layout.Dimensions {
	return m.height.card(gtx, content, padding, dialogSurface(gtx))
}
