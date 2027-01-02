// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The history goes to a message as Telegram Desktop has it go
// (HistoryWidget::animatedScrollToY): it scrolls until the message is in the
// middle of the view, and from a message further than a view away only the
// last view of the way. So it goes to its start and its end. The message is then tinted, and the tint fades
// (ElementHighlighter).

const (
	glideTime = 240 * time.Millisecond
	// The tint comes in tintIn and goes in tintOut, activeFadeInDuration and
	// activeFadeOutDuration; with animations off it is there for tintOut.
	tintIn  = 500 * time.Millisecond
	tintOut = 3 * time.Second
	// tintOpacity is the tint at its most.
	tintOpacity = .2
	// tintStep is how often it is drawn as it goes: a few levels of so
	// faint a color a second.
	tintStep = time.Second / 30
)

// glideEasing is the sine in and out of Telegram Desktop.
var glideEasing = token.Easing{X1: .37, Y1: 0, X2: .63, Y2: 1}

// historyGlide is the history's way to a message, or to its start or end. A
// row is put where it is to be in each frame, not the list where its top would
// be: the heights of rows not laid out yet, and pages that come meanwhile, do
// not move it.
type historyGlide struct {
	chat int64
	// to is the end of the history it goes to; the message id for jumpNone.
	// On the way to an end, id is the last message there.
	to jump
	id model.MessageID
	// placed has it there at once: its history was loaded for it.
	placed bool
	// start is when it set out, zero before. at is where the top of its row is
	// in the view in this frame, down from the view's top: base, where a
	// message's is to be, and what is left of away, how far from there it
	// was. done is set in the last frame.
	start          time.Time
	base, away, at int
	done           bool
	// more is set at the start of what is loaded while older messages are to
	// come: the glide waits there for them, and goes on.
	more bool
}

// jumpTo goes to the message with the id, and tints it: scrolled to when it
// is loaded, loaded around otherwise.
func (p *chatPage) jumpTo(id model.MessageID) {
	p.tint = messageTint{chat: p.chat, id: id}
	if _, ok := p.messageByID(id); ok {
		p.glide = &historyGlide{chat: p.chat, id: id}
		p.invalidate()
		return
	}
	// A quote from the previous group can only jump within loaded
	// rows. Never ask Telegram for its view-local number.
	if id < 0 && p.previous.chat != 0 {
		return
	}
	if r, ok := p.source.(model.MessageRevealer); ok {
		p.reveal(r, p.chat, id)
	}
}

// reveal loads the history of chat around the message, which it opens at.
func (p *chatPage) reveal(r model.MessageRevealer, chat int64, id model.MessageID) {
	r.Reveal(chat, id)
	p.glide = &historyGlide{chat: chat, id: id, placed: true}
	p.forget()
	p.invalidate()
}

// openAt opens the history of chat at the message, tinted: what is loaded of
// it, if it is the chat shown.
func (p *chatPage) openAt(chat int64, id model.MessageID) {
	if p.chat == chat {
		p.jumpTo(id)
		return
	}
	if r, ok := p.source.(model.MessageRevealer); ok {
		p.tint = messageTint{chat: chat, id: id}
		p.reveal(r, chat, id)
	}
}

// messageIndex is where the message is in those loaded, an album's part in
// its album; -1 for none.
func (p *chatPage) messageIndex(id model.MessageID) int {
	for i, m := range p.messages {
		if isMessage(m, id) {
			return i
		}
	}
	return -1
}

// isMessage tells whether id is m's, or that of a part of it.
func isMessage(m model.Message, id model.MessageID) bool {
	if m.Key.MessageID == id {
		return true
	}
	for _, part := range m.Attachments {
		if part.Key.MessageID == id {
			return true
		}
	}
	return false
}

// glideRow is the row the glide is held by: that of its message, or the first
// or the last of all; -1 when it is gone.
func (p *chatPage) glideRow(g *historyGlide) int {
	switch g.to {
	case jumpStart:
		return 0
	case jumpEnd:
		return len(p.above) + len(p.messages) + len(p.below) - 1
	}
	if i := p.messageIndex(g.id); i >= 0 {
		return len(p.above) + i
	}
	return -1
}

// glideBase is where the top of the glide's row, row, is to be in the view.
func (p *chatPage) glideBase(g *historyGlide, row int) int {
	switch g.to {
	case jumpStart:
		return 0
	case jumpEnd:
		return p.viewHeight - int(p.heights.Prefix(row+1)-p.heights.Prefix(row))
	}
	return g.base
}

// startGlide puts the list where the glide has it in this frame; call it
// right before the list is laid out. covered is how much of the view's bottom
// the composer hides.
func (p *chatPage) startGlide(gtx layout.Context, history model.History, covered int, l localization.Catalog) {
	g := p.glide
	if g == nil || !p.restored {
		return
	}
	if g.chat != p.chat || p.heights == nil || p.glideRow(g) < 0 {
		// Deleted, or hidden: the history is where it was opened.
		p.glide = nil
		return
	}
	row := p.glideRow(g)
	g.more = g.to == jumpStart && history.HasOlder && history.Err == nil
	edge := p.messages[0].Key.MessageID
	if g.to == jumpEnd {
		edge = p.messages[len(p.messages)-1].Key.MessageID
	}
	if g.start.IsZero() || g.to != jumpNone && g.id != edge {
		if g.to != jumpNone {
			// Messages came meanwhile, as the one just sent or a page of
			// older ones: the end is further, and the way to it goes on from
			// here. Over the pages between it is at once.
			if g.to == jumpStart && !g.start.IsZero() {
				g.placed = g.more
			}
			g.id = edge
		}
		g.start = gtx.Now
		p.aimGlide(gtx, g, row, covered, l)
		p.list.StopWheel()
	}
	t := float64(gtx.Now.Sub(g.start)) / float64(glideTime)
	g.done = t >= 1 || g.placed || g.away == 0 || !p.animate || !wdk.AnimationEnabled(gtx, wdk.AnimationListScroll)
	if g.done && g.to == jumpEnd {
		// The list follows its end from here on.
		p.list.Position.BeforeEnd = false
		return
	}
	g.at = p.glideBase(g, row)
	if !g.done {
		g.at += int(math.Round(float64(g.away) * (1 - glideEasing.Ease(t))))
		gtx.Execute(op.InvalidateCmd{})
	}
	p.list.Position.First, p.list.Position.Offset = row, -g.at
	p.list.Position.BeforeEnd = true
}

// endGlide ends the glide once it is there, or the list is not where it put
// it: the user scrolls, and the history is theirs. Call it after the list is
// laid out.
func (p *chatPage) endGlide() {
	g := p.glide
	if g == nil || g.start.IsZero() {
		return
	}
	row := p.glideRow(g)
	if g.done && !g.more || row < 0 {
		p.glide = nil
		return
	}
	pos := p.list.Position
	if y := int(p.heights.Prefix(row)-p.heights.Prefix(pos.First)) - pos.Offset; y != g.at {
		p.glide = nil
	}
}

// aimGlide works out where the glide, held by row, starts and ends.
func (p *chatPage) aimGlide(gtx layout.Context, g *historyGlide, row, covered int, l localization.Catalog) {
	view := int64(p.viewHeight)
	top := func() int64 {
		pos := p.list.Position
		if !pos.BeforeEnd {
			return max(0, p.heights.Total()-view)
		}
		return p.heights.Prefix(pos.First) + int64(pos.Offset)
	}
	// The rows on the way, and those that fill the view around the row, are
	// laid out first: their heights may be guesses.
	newest := len(p.messages) - 1
	i, first := max(0, min(row-len(p.above), newest)), p.list.Position.First-len(p.above)
	if !p.list.Position.BeforeEnd {
		first = newest
	}
	p.measureAround(gtx, i, l)
	if way := p.heights.Prefix(row) - top(); max(way, -way) < 2*view {
		for k := max(0, min(i, first)); k <= min(max(i, first), newest); k++ {
			p.heightOf(gtx, k, l)
		}
	}
	if g.to == jumpNone {
		height := int(p.heights.Prefix(row+1) - p.heights.Prefix(row))
		if row == len(p.above)+len(p.messages)+len(p.below)-1 {
			height -= p.tail
		}
		// In the middle of what is seen of the view, or from its top when it
		// is higher than that; no further than the ends of the history let
		// it.
		target := p.heights.Prefix(row) - int64(max(0, (p.viewHeight-covered-height)/2))
		target = max(0, min(target, p.heights.Total()-view))
		g.base = int(p.heights.Prefix(row) - target)
	}
	if p.heights.Total() <= view {
		// All of it is seen.
		g.away = 0
		return
	}
	away := p.heights.Prefix(row) - top() - int64(p.glideBase(g, row))
	g.away = int(max(-view, min(away, view)))
}

// measureAround lays out off screen the rows not laid out yet within a view
// of message i.
func (p *chatPage) measureAround(gtx layout.Context, i int, l localization.Catalog) {
	p.heightOf(gtx, i, l)
	for _, step := range []int{-1, 1} {
		for k, room := i+step, p.viewHeight; k >= 0 && k < len(p.messages) && room > 0; k += step {
			room -= p.heightOf(gtx, k, l)
		}
	}
}

// heightOf is the height of loaded message i, laid out now if it was not
// before.
func (p *chatPage) heightOf(gtx layout.Context, i int, l localization.Catalog) int {
	m := p.messages[i]
	if known, ok := p.measures[m.Key.MessageID]; ok && known.ContentRevision == m.ContentRevision {
		return known.HeightPx
	}
	return p.measureNow(gtx, i, l)
}

// messageTint is the tint of the message the history went to.
type messageTint struct {
	chat int64
	id   model.MessageID
	// expandTranscript is consumed once, when a search hit is drawn.
	expandTranscript bool
	// since is when it began: once the message is loaded, zero before.
	since time.Time
}

// updateTint begins the tint once its message is there, and forgets it once
// it is gone, or the message is not coming.
func (p *chatPage) updateTint(gtx layout.Context, loading bool) {
	t := &p.tint
	if t.id == 0 || t.chat != p.chat || !p.restored {
		return
	}
	switch {
	case !t.since.IsZero():
		if gtx.Now.Sub(t.since) >= tintIn+tintOut {
			*t = messageTint{}
		}
	case p.messageIndex(t.id) >= 0:
		t.since = gtx.Now
	case !loading:
		*t = messageTint{}
	}
}

// layoutTint draws the tint under the row of m, of size, as far as the
// selection's color, selected of it, leaves it.
func (p *chatPage) layoutTint(gtx layout.Context, m model.Message, selected float32, size image.Point) {
	t := p.tint
	if t.id == 0 || t.since.IsZero() || t.chat != p.chat || p.measuring || !isMessage(m, t.id) {
		return
	}
	since := gtx.Now.Sub(t.since)
	opacity := float32(0)
	switch {
	case !p.animate || !wdk.AnimationsEnabled(gtx):
		if since < tintOut {
			opacity = 1
			gtx.Execute(op.InvalidateCmd{At: t.since.Add(tintOut)})
		}
	case since < tintIn:
		opacity = float32(since) / float32(tintIn)
		gtx.Execute(op.InvalidateCmd{})
	case since < tintIn+tintOut:
		opacity = 1 - float32(since-tintIn)/float32(tintOut)
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(tintStep)})
	}
	if opacity *= 1 - selected; opacity > 0 {
		fillRect(gtx, scheme(gtx).Primary.Color.SetOpacity(token.OpacityLevel(tintOpacity*opacity)), size)
	}
}
