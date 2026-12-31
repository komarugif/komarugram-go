// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"math"
	"strconv"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The timer owns its clicks: a press during the wait cannot become a send
// if the deadline passes before release. It never disables the editor.
type slowModeButton struct {
	button                surface
	chat                  int64
	now, until, hintUntil time.Time
	active                bool
	seconds, interval     int
	text                  string
	drawn                 bool
}

func (b *slowModeButton) update(gtx layout.Context, chat int64, p model.SendPermissions, scheduled bool, l localization.Catalog) {
	b.now = gtx.Now
	b.drawn = false
	b.active = !scheduled && !p.Unavailable && (p.SlowModePending || p.SlowModeUntil.After(gtx.Now))
	if !b.active || b.chat != chat {
		b.hintUntil = time.Time{}
	}
	b.chat = chat
	clicked := b.button.Clicked(gtx)
	if !b.active {
		return
	}
	if clicked {
		b.block()
	}
	if p.SlowModePending {
		b.until = time.Time{}
		b.seconds, b.interval = 0, 0
		b.text = l.T("composer.slowmode_pending")
		return
	}
	b.until = p.SlowModeUntil
	b.seconds = int(math.Ceil(b.until.Sub(gtx.Now).Seconds()))
	b.interval = max(b.seconds, p.SlowModeSeconds)
	left := waitText(time.Duration(b.seconds)*time.Second, l)
	if b.seconds >= 60 {
		left = countdownText(l, b.seconds)
	}
	b.text = l.Format("composer.slowmode", map[string]string{"left": left})
}

func (b *slowModeButton) block() bool {
	if !b.active {
		return false
	}
	b.hintUntil = b.now.Add(3 * time.Second)
	return true
}

func (b *slowModeButton) layout(gtx layout.Context, tips *tooltips) layout.Dimensions {
	size := gtx.Constraints.Max
	d := min(gtx.Dp(40), size.X, size.Y)
	if d <= 0 {
		return layout.Dimensions{}
	}
	center := size.Div(2)
	pos := center.Sub(image.Pt(d/2, d/2))
	b.drawn = true
	sc := scheme(gtx)
	ink := sc.Primary.Color
	style := surfaceStyle{area: image.Rectangle{Min: pos, Max: pos.Add(image.Pt(d, d))}, radius: d / 2, content: ink, background: ink.SetOpacity(0), button: b.text, tips: tips}
	if b.until.IsZero() {
		// The queue will invalidate the frame when the send succeeds or fails.
		return b.button.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(size)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return sendStateMark(gtx, model.SendSending, 32, ink)
			})
		})
	}
	left := b.until.Sub(gtx.Now)
	next := b.until.Add(-time.Duration(b.seconds-1) * time.Second)
	if step := gtx.Now.Add(100 * time.Millisecond); b.interval <= 60 && step.Before(next) {
		next = step
	}
	gtx.Execute(op.InvalidateCmd{At: next})
	return b.button.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return offset(gtx, pos, func(gtx layout.Context) layout.Dimensions {
			// The same arc as the self-destruct countdown, without particles.
			w := float32(gtx.Dp(2))
			inset := float32(gtx.Dp(1))
			arc(gtx, d, inset, w, 0, 2*math.Pi, ink.SetOpacity(.18).AsNRGBA())
			arc(gtx, d, inset, w, -math.Pi/2, 2*math.Pi*min(1, left.Seconds()/float64(b.interval)), ink.AsNRGBA())
			gtx.Constraints = layout.Exact(image.Pt(d, d))
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				txt := strconv.Itoa(b.seconds)
				style := token.TypestyleLabelLarge
				if b.seconds >= 60 {
					txt = fmt.Sprintf("%d:%02d", b.seconds/60, b.seconds%60)
					style = token.TypestyleLabelSmall
				}
				return label(gtx, txt, style, ink, 1)
			})
		})
	})
}

// Keep the explanation above even a multiline draft and clear of the
// buttons for unread mentions and reactions in the bottom right corner.
func (b *slowModeButton) hint(gtx layout.Context, top int, tips *tooltips) {
	if !b.drawn {
		tips.layout(gtx)
		return
	}
	hover := tips.visible(gtx)
	manual := gtx.Now.Before(b.hintUntil)
	if !gtx.Enabled() || !hover && !manual {
		return
	}
	if manual {
		gtx.Execute(op.InvalidateCmd{At: b.hintUntil})
	}
	size := image.Pt(gtx.Constraints.Max.X-gtx.Dp(jumpMargin+jumpButtonSize+8), top-gtx.Dp(8))
	if size.X <= gtx.Dp(32) || size.Y <= 0 {
		return
	}
	tip := tooltips{size: size, pos: layout.FPt(size), text: b.text}
	tip.draw(gtx, min(gtx.Dp(400), size.X-gtx.Dp(8)))
}
