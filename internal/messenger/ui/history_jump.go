// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
)

const (
	jumpButtonSize = 40
	jumpIconSize   = 24
	jumpMargin     = 16
	jumpGap        = 12
	// jumpReserve is how far from an end of the history, in dp, the buttons
	// still take it to be there, as Telegram Desktop's is
	// (historyToDownShownAfter).
	jumpReserve = 480
)

// atStart reports whether the history is at the very first message of the
// chat, or within reserve px of it: none is left to scroll to, loaded or not.
func (p *chatPage) atStart(history model.History, reserve int) bool {
	if history.HasOlder {
		return false
	}
	pos := p.list.Position
	if pos.First == 0 && pos.Offset <= 0 {
		return true
	}
	return p.heights != nil && p.heights.Prefix(pos.First)+int64(pos.Offset) <= int64(reserve)
}

// atEnd reports whether the history shows the newest message at its bottom,
// or within reserve px of it, for a viewport of the height.
func (p *chatPage) atEnd(history model.History, viewport, reserve int) bool {
	if history.HasNewer {
		return false
	}
	if !p.list.Position.BeforeEnd {
		return true
	}
	if p.heights == nil {
		return false
	}
	pos := p.list.Position
	below := p.heights.Total() - (p.heights.Prefix(pos.First) + int64(pos.Offset) + int64(viewport))
	return below <= int64(reserve)
}

// jump is where the history is to be put once a load that the store started
// for a jump has come.
type jump uint8

const (
	jumpNone jump = iota
	jumpStart
	jumpEnd
)

// revealed follows a store's start of a jump to an end of the history. A
// chat's history is opened again where the store says, and a thread's, which
// the store does not keep a viewport of, is put there when its load is over.
func (p *chatPage) revealed(to jump) {
	if p.threadRoot != 0 || p.pins != nil {
		p.jump = to
	} else {
		p.forget()
	}
	p.invalidate()
}

// finishJump puts the history at the end that a jump asked for, once what
// the store loads for it has come.
func (p *chatPage) finishJump(history model.History) {
	if p.jump == jumpNone || history.LoadingOlder || history.LoadingNewer {
		return
	}
	to := p.jump
	p.jump = jumpNone
	if history.Err != nil || len(p.messages) == 0 {
		return
	}
	if to == jumpStart {
		p.list.Position.First, p.list.Position.Offset = 0, 0
		p.list.Position.BeforeEnd = true
	} else {
		p.list.Position.BeforeEnd = false
	}
	p.invalidate()
}

// scrollToStart shows the chat's first message. When older messages are not
// loaded, the store loads the history again from the oldest one; a chat it
// cannot do that for, or one offline, scrolls to the top of what is loaded,
// and the loading of older messages goes on from there.
func (p *chatPage) scrollToStart(history model.History) {
	p.glide = nil
	if history.HasOlder && !history.Offline {
		if r, ok := p.source.(model.HistoryEnds); ok && r.RevealFirst(p.chat) {
			p.revealed(jumpStart)
			return
		}
	}
	p.glide = &historyGlide{chat: p.chat, to: jumpStart}
	p.invalidate()
}

// scrollToEnd shows the chat's newest message, loading the history again
// from it when the loaded part ends before it.
func (p *chatPage) scrollToEnd(history model.History) {
	p.glide = nil
	if history.HasNewer && !history.Offline {
		if r, ok := p.source.(model.HistoryEnds); ok && r.RevealLast(p.chat) {
			p.revealed(jumpEnd)
			return
		}
	}
	if p.list.Position.BeforeEnd {
		p.glide = &historyGlide{chat: p.chat, to: jumpEnd}
	}
	p.invalidate()
}

// jumpButtons draws over the bottom right corner of the history, above
// end, the round buttons that scroll to its end and, in the journal, to its
// start, go to its unread mentions and reactions, and retry a failed load, each there only when it has
// something to do, and above them the ring of a load on its way, of the size
// of a button: of a jump's too, while the history it empties is loaded again.
func (p *chatPage) jumpButtons(gtx layout.Context, size image.Point, end, viewport int, history model.History, l localization.Catalog) {
	p.retryShown = false
	if !p.jumping && history.Err == nil && (!p.restored || len(p.messages) == 0) {
		// A history that failed has its retry, empty or not: without it a
		// history that came with nothing could not be asked for again.
		return
	}
	if c := p.composer; c != nil && (c.pickerOpen || c.pickerDrawn) {
		return // the picker is over the corner they are in
	}
	type button struct {
		s      *surface
		icon   wdk.IconWidget
		label  string
		show   bool
		motion *cornerMotion
	}
	// At the bottom, or near it, the ones that scroll are not there: they
	// would be over the message that has just come. A failure still has its
	// retry.
	reserve := gtx.Dp(jumpReserve)
	nearEnd := p.atEnd(history, viewport, reserve)
	p.retryShown = history.Err != nil
	// What a button does is told by which it is, not a closure of each: the
	// closures, over the history, were made in every frame.
	do := func(s *surface) {
		switch s {
		case &p.toEnd:
			p.scrollToEnd(history)
		case &p.toStart:
			p.scrollToStart(history)
		case &p.retry:
			if s, ok := p.source.(interface{ Reload(int64) }); ok {
				chat := p.chat
				if p.previous.failed {
					chat = p.previous.chat
				}
				s.Reload(chat)
			} else {
				p.source.LoadOlder(p.olderChat())
			}
		}
	}
	sc := scheme(gtx)
	btn := gtx.Dp(jumpButtonSize)
	x := size.X - gtx.Dp(jumpMargin) - btn
	y := end - gtx.Dp(jumpMargin) - btn
	busy := p.loadRing(gtx, history.LoadingOlder || history.LoadingNewer)
	defer func() {
		if !busy || len(p.messages) == 0 && !p.jumping {
			return // the empty history shows its own ring, but on a jump
		}
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, sc.SurfaceContainerHigh, image.Pt(btn, btn), btn/2)
			px := gtx.Dp(jumpIconSize)
			return offset(gtx, image.Pt((btn-px)/2, (btn-px)/2), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return p.loader.sized(gtx, l, jumpIconSize) })
			})
		})
	}()
	base, step := y, btn+gtx.Dp(jumpGap)
	snap := !p.marks.seen.next(gtx)
	draw := func(b button) {
		gtx := gtx
		if b.show && b.s.Clicked(gtx) {
			do(b.s)
		}
		opacity, lift, drawn := b.motion.step(gtx, b.show, snap, base-y, step)
		if !drawn {
			return
		}
		at := image.Pt(x, base-lift)
		if b.show {
			y -= step
		} else {
			// On its way out it takes no clicks.
			gtx = gtx.Disabled()
		}
		if opacity < 1 {
			defer paint.PushOpacity(gtx.Ops, opacity).Pop()
		}
		offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			style := surfaceStyle{radius: btn / 2, background: sc.SurfaceContainerHigh, content: sc.SurfaceVariant.OnColor, button: b.label}
			return b.s.Layout(gtx, image.Pt(btn, btn), style, func(gtx layout.Context) layout.Dimensions {
				px := gtx.Dp(jumpIconSize)
				return offset(gtx, image.Pt((btn-px)/2, (btn-px)/2), func(gtx layout.Context) layout.Dimensions {
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
						return b.icon(gtx, sc.SurfaceVariant.OnColor)
					})
				})
			})
		})
	}
	draw(button{&p.toEnd, iconToBottom, l.T("history.to_end"), len(p.messages) > 0 && !nearEnd, &p.jumpMotion[0]})
	draw(button{&p.toStart, iconToTop, l.T("history.to_top"), len(p.messages) > 0 && !nearEnd && p.showsToStart(history, reserve), &p.jumpMotion[1]})
	// Over them those to the unread mentions and reactions, at the end of the
	// history too, and the retry, which comes and goes.
	y = p.layoutMarkButtons(gtx, image.Pt(x, base), image.Pt(x, y), btn, step, snap, l)
	draw(button{&p.retry, iconRefresh, l.T("history.retry"), history.Err != nil, &p.jumpMotion[2]})
}

// showsToStart tells whether the button to the start shows, out of the end's
// reach: over the journal, which has no menu to ask for it in, while there is a
// start to go to and the history is not on its way there. Pages of older
// events that load leave it be.
func (p *chatPage) showsToStart(history model.History, reserve int) bool {
	return p.startButton && !p.atStart(history, reserve) && !p.jumping && (p.glide == nil || p.glide.to != jumpStart)
}

// cornerMotion brings a button of the history's corner and takes it away, as
// WebK's come and go: it fades in on its way up to its place, those over it
// make room, and it fades out on its way down.
type cornerMotion struct {
	shown wdk.FloatTween
	// lift is how far over the place of the lowest button it is.
	lift wdk.FloatTween
}

// step tells how opaque the button is and how far it is over the lowest one's
// place, where place is the one it has or would have, and the buttons are step
// apart; drawn is false for one that is not there. snap has it there, or not,
// at once.
func (m *cornerMotion) step(gtx layout.Context, on, snap bool, place, step int) (opacity float32, lift int, drawn bool) {
	if snap {
		*m = cornerMotion{}
	}
	opacity = m.shown.AnimateFor(gtx, wdk.AnimationCounter, boolFloat(on))
	if opacity <= 0 && !on {
		m.lift = wdk.FloatTween{}
		return 0, 0, false
	}
	to, under := float32(place), float32(step)/2
	if opacity <= 0 {
		// It rises from under its place.
		m.lift = wdk.FloatTween{}
		m.lift.AnimateFor(gtx, wdk.AnimationCounter, to-under)
	}
	if !on {
		to -= under
	}
	return opacity, int(math.Round(float64(m.lift.AnimateFor(gtx, wdk.AnimationCounter, to)))), true
}

const (
	// ringDelay is how long loads go on before the ring shows: pages from
	// the cache come within it, and a ring for each blinked.
	ringDelay = 300 * time.Millisecond
	// ringGap is how long the history may load nothing between loads that
	// the ring shows as one.
	ringGap = 250 * time.Millisecond
)

// loadRing tells whether the ring of a load shows: once loads went on for
// ringDelay, with no gap of ringGap between them, and until there is one. It
// comes only while something loads: a load shorter than the delay is over
// before the ring would tell of it.
// A jump, which empties the history, shows it at once.
func (p *chatPage) loadRing(gtx layout.Context, loading bool) bool {
	now := gtx.Now
	if loading {
		if p.loadLast.IsZero() || now.Sub(p.loadLast) > ringGap {
			p.loadStart = now
		}
		p.loadLast = now
	}
	if p.loadLast.IsZero() || now.Sub(p.loadLast) > ringGap {
		p.loadShown = false
		return false
	}
	shown := p.jumping || p.loadShown || loading && now.Sub(p.loadStart) >= ringDelay
	p.loadShown = shown
	// The frame the ring shows or goes in.
	if !shown && loading {
		gtx.Execute(op.InvalidateCmd{At: p.loadStart.Add(ringDelay)})
	} else if shown && !loading {
		gtx.Execute(op.InvalidateCmd{At: p.loadLast.Add(ringGap + time.Millisecond)})
	}
	return shown
}
