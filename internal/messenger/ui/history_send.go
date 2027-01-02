// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"
	"komarugram/internal/messenger/localization"
	"time"

	"komarugram/internal/messenger/model"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// sentNoteLife is how long the composer's note of a message sent waits for
// the message to show in the history: a send that failed leaves its note.
const sentNoteLife = 20 * time.Second

// sentNote is what the composer keeps of a message it sent, for the history
// to fly it up from the composer once it shows there.
type sentNote struct {
	chat int64
	at   time.Time
}

// noteSent notes that a message was sent to chat, and has its history go
// to its end, as the button at its corner does: the message shows there.
func (c *messageComposer) noteSent(chat int64) {
	c.sentNotes = append(c.sentNotes, sentNote{chat, time.Now()})
	c.sentJump = chat
	c.invalidate()
}

// takeSentJump reports whether a message was just sent to chat, whose
// history goes to its end, and forgets it.
func (c *messageComposer) takeSentJump(chat int64) bool {
	if c.sentJump != chat {
		return false
	}
	c.sentJump = 0
	return true
}

// forgetSent drops the note of a message to chat that was not sent.
func (c *messageComposer) forgetSent(chat int64) {
	for i, n := range c.sentNotes {
		if n.chat == chat {
			c.sentNotes = append(c.sentNotes[:i], c.sentNotes[i+1:]...)
			return
		}
	}
}

// takeSent reports whether a message was sent to chat, and drops its note.
func (c *messageComposer) takeSent(chat int64) bool {
	live := c.sentNotes[:0]
	for _, n := range c.sentNotes {
		if time.Since(n.at) < sentNoteLife {
			live = append(live, n)
		}
	}
	c.sentNotes = live
	for i, n := range c.sentNotes {
		if n.chat == chat {
			c.sentNotes = append(c.sentNotes[:i], c.sentNotes[i+1:]...)
			return true
		}
	}
	return false
}

// sendFlight is the flight of a message just sent, from the composer to its
// place in the history, or of one that came, which rises a little to its
// place: arrival.
type sendFlight struct {
	tween   wdk.FloatTween
	arrival bool
	// height is how high the message's row is: the history over it goes up
	// by its height meanwhile, as lift tells (historyLift). That is a scroll
	// of the history, with a switch of its own: either goes without the
	// other.
	height int
	lift   wdk.FloatTween
}

// sendEasing is the curve Telegram Desktop raises the history by as a message
// is sent (MessageSendingTextFlight's RiseProgress): it starts and ends softly.
var sendEasing = token.Easing{X1: .25, Y1: .1, X2: .25, Y2: 1}

// arrivalRise is how far below its place a message that came starts.
const arrivalRise = unit.Dp(24)

// arrivalAge is how old a message that comes at the end of the history may
// be and still rise to its place: older ones come with pages loaded, not as
// they are sent.
const arrivalAge = 2 * time.Minute

// newFlight starts a flight, at the composer or below the place.
func newFlight(gtx layout.Context, arrival bool) *sendFlight {
	f := &sendFlight{arrival: arrival}
	f.tween.Duration = token.DurationMedium2
	f.tween.Easing = &sendEasing
	f.tween.Animate(gtx, 0) // starts at the start
	f.lift = f.tween
	return f
}

// sentByUser reports whether the message is one that the user's own composer
// sent: an outgoing one, or any in Saved Messages, where Telegram does not
// mark the user's messages as outgoing.
func (p *chatPage) sentByUser(m model.Message) bool {
	return m.Outgoing || p.kind == model.KindSaved
}

// startFlights sets flying the messages that came at the end of the history
// after prev, the messages shown before: from the composer, one for each
// message it sent, and the others, of other users and of the account's
// other devices, rising to their places. A message on its way flies; the
// message Telegram makes of it, which takes its place, flies on from where
// it is. It does nothing with animations off, or when prev did not show the
// history's end.
func (p *chatPage) startFlights(gtx layout.Context, prev []model.Message, animate bool) {
	flies := wdk.AnimationEnabled(gtx, wdk.AnimationMessageSend)
	if !animate || !flies && !wdk.AnimationEnabled(gtx, wdk.AnimationListScroll) {
		return
	}
	if p.overChat != nil {
		p.flyVersions(gtx, prev)
		return
	}
	if p.composer == nil {
		return
	}
	a := &p.composer.control.departure
	launch := flies && a.chat == p.chat && a.flight == nil && gtx.Now.Before(a.until)
	if len(prev) == 0 && !(launch && len(p.messages) == 1 && p.messages[0].Kind == model.MessageRound) {
		return
	}
	private := p.kind == model.KindSecret
	var prevIncoming, prevLast model.MessageID
	was := map[model.MessageID]bool{}
	var gone []model.MessageID
	waiting := 0
	for _, m := range prev {
		if private {
			// Secret chats have two independent sequences. Incoming IDs
			// decrease and outgoing IDs increase. Acknowledgements keep
			// the same ID. An album can lose its first part to a timer.
			prevIncoming = min(prevIncoming, m.Key.MessageID)
			prevLast = max(prevLast, m.Key.MessageID)
			for _, part := range m.Attachments {
				prevIncoming = min(prevIncoming, part.Key.MessageID)
				prevLast = max(prevLast, part.Key.MessageID)
			}
			continue
		}
		if m.Local() {
			was[m.Key.MessageID] = true
		} else {
			prevLast = m.Key.MessageID
		}
		// In cloud chats Telegram replaces pending IDs. Match those
		// gone oldest first, and count those still waiting in case the
		// server's message arrives before its pending copy disappears.
		if m.Sending && p.sentByUser(m) {
			if p.hasMessage(m.Key.MessageID) {
				waiting++
			} else {
				gone = append(gone, m.Key.MessageID)
			}
		}
	}
	defer func() {
		for id := range p.flights {
			if (private || id < 0) && !p.hasMessage(id) {
				delete(p.flights, id)
			}
		}
	}()
	for _, m := range p.messages {
		var fresh bool
		if private {
			fresh = m.Key.MessageID < prevIncoming || m.Key.MessageID > prevLast
		} else {
			// A pending message may also be acknowledged in place.
			fresh = !was[m.Key.MessageID] && (m.Sending || !m.Local() && m.Key.MessageID > prevLast)
		}
		if !fresh {
			continue
		}
		mine := p.sentByUser(m)
		var f *sendFlight
		switch {
		case mine && !m.Sending && len(gone) > 0:
			// The flight of the message it was; none, once it landed.
			f = p.flights[gone[0]]
			gone = gone[1:]
			if f == nil {
				continue
			}
		case mine && !m.Sending && waiting > 0:
			// It came before the message on its way went: it is where that
			// one stands.
			waiting--
			continue
		case mine && p.composer.takeSent(p.chat):
			f = newFlight(gtx, false)
			if launch && m.Kind == model.MessageRound {
				launch = false
				// Move and shrink together with the round strip's timing.
				f.tween.Easing = nil
				a.flight = f
				a.until = gtx.Now.Add(f.tween.Duration)
			}
		case gtx.Now.Sub(m.Date) < arrivalAge:
			f = newFlight(gtx, true)
		default:
			continue
		}
		if p.flights == nil {
			p.flights = map[model.MessageID]*sendFlight{}
		}
		p.flights[m.Key.MessageID] = f
	}
}

// flyVersions sets flying the versions that came to the history of a
// message's edits after prev, those shown before, as a message sent flies:
// with no composer there, from the bottom of the page. The versions read as
// the history opens are in their places at once.
func (p *chatPage) flyVersions(gtx layout.Context, prev []model.Message) {
	if len(prev) == 0 || p.queue != nil {
		// A scheduled message Telegram took is another row in its place.
		return
	}
	last := prev[len(prev)-1].Key.MessageID
	for _, m := range p.messages {
		if m.Key.MessageID <= last {
			continue
		}
		if p.flights == nil {
			p.flights = map[model.MessageID]*sendFlight{}
		}
		p.flights[m.Key.MessageID] = newFlight(gtx, false)
	}
}

// flyingRow draws row i with draw, a message that flies from the composer,
// or came, if it does: it rises to its place while it fades in. composer is
// where the composer's middle is, or the bottom of a page without one, down
// from the top of the history's view, and end the room after the row, the
// history's tail after its last, in px; a message that came rises
// arrivalRise.
//
// lift is how far under its place the list has the row, as it has the others:
// see historyLift. A message that came moves with them, and one sent is never
// over them.
func (p *chatPage) flyingRow(gtx layout.Context, i, composer, end, lift int, draw func(layout.Context) layout.Dimensions) layout.Dimensions {
	f := p.flights[p.messages[i].Key.MessageID]
	if f == nil {
		return draw(gtx)
	}
	record := op.Record(gtx.Ops)
	dims := draw(gtx)
	call := record.Stop()
	f.height = dims.Size.Y
	t := f.step(gtx)
	if t >= 1 {
		if f.rise(gtx) >= 1 {
			delete(p.flights, p.messages[i].Key.MessageID)
		}
		call.Add(gtx.Ops)
		return dims
	}
	if p.composer != nil {
		a := &p.composer.control.departure
		if a.flight == f && gtx.Now.Before(a.until) {
			a.index, a.progress = i, t
			if alpha := a.reveal(); alpha > 0 {
				defer paint.PushOpacity(gtx.Ops, alpha).Pop()
				call.Add(gtx.Ops)
			}
			return dims
		}
	}
	rise := gtx.Dp(arrivalRise)
	if !f.arrival {
		rise = composer - (p.endTop(i, dims.Size.Y+end) + dims.Size.Y/2)
	}
	shift := max(0, int(float32(rise)*(1-t))-lift)
	defer op.Offset(image.Pt(0, shift)).Push(gtx.Ops).Pop()
	defer paint.PushOpacity(gtx.Ops, t).Pop()
	call.Add(gtx.Ops)
	return dims
}

// step moves the flight on to the frame's time.
func (f *sendFlight) step(gtx layout.Context) float32 {
	return f.tween.AnimateFor(gtx, wdk.AnimationMessageSend, 1)
}

// rise is how much of the message's height the history has gone up by.
func (f *sendFlight) rise(gtx layout.Context) float32 {
	return f.lift.AnimateFor(gtx, wdk.AnimationListScroll, 1)
}

// historyLift is how far under their places the rows of a history at its end
// are in this frame: the height of the messages that come at the end of it, or
// what is left of it. The history so goes up by the messages as they come, as
// in Telegram Desktop (HistoryWidget::revealItemsCallback), where it would jump
// by all of their height at once.
func (p *chatPage) historyLift(gtx layout.Context, l localization.Catalog) int {
	if len(p.flights) == 0 || p.heights == nil {
		return 0
	}
	lift := float32(0)
	for i := len(p.messages) - 1; i >= 0; i-- {
		m := p.messages[i]
		f := p.flights[m.Key.MessageID]
		if f == nil {
			continue
		}
		if f.height == 0 {
			// Not laid out yet: the list is to have room for it now.
			if known, ok := p.measures[m.Key.MessageID]; ok && known.ContentRevision == m.ContentRevision {
				f.height = known.HeightPx
			} else {
				f.height = p.measureNow(gtx, i, l)
			}
		}
		lift += float32(f.height) * (1 - f.rise(gtx))
	}
	if p.list.Position.BeforeEnd {
		// Scrolled away from the end meanwhile: the rows stay where the
		// list has them.
		return 0
	}
	return int(lift + .5)
}

// endTop is where row i, h high, lies down from the top of the history's
// view at its end: the rows end at the view's bottom, those too few to fill
// it too. Its own height is h, which its measure may not be yet.
func (p *chatPage) endTop(i, h int) int {
	if p.heights == nil || p.list.Position.BeforeEnd {
		// As the last row at the bottom of the view.
		return p.viewHeight - h
	}
	return p.viewHeight - h - int(p.heights.Total()-p.heights.Prefix(len(p.above)+i+1))
}

// tellSendFailure tells of a message that failed, in what toast shows: the
// composer is long done with it, and elsewhere it has only a mark.
func tellSendFailure(source any, toast func(string), l localization.Catalog) {
	s, ok := source.(model.SendFailureSource)
	if !ok {
		return
	}
	f, ok := s.TakeSendFailure()
	switch {
	case !ok:
	case f.NoFFprobe:
		toast(l.T("composer.send_no_ffprobe"))
	case f.InlineExpired:
		toast(l.T("inline.expired"))
	case f.TooSoon:
		toast(l.T("schedule.invalid"))
	case f.Secret:
		toast(l.T("history.forward_secret_failed") + ". " + mediaErrorText(errors.New(f.Text)))
	case f.Pin:
		toast(l.Format("pinned.failed", map[string]string{"error": mediaErrorText(errors.New(f.Text))}))
	case f.Unpin:
		toast(l.Format("undo.unpin_failed", map[string]string{"error": mediaErrorText(errors.New(f.Text))}))
	case f.AsFile:
		toast(l.T("composer.sent_as_file"))
	default:
		toast(l.T("composer.send_failed") + ": " + mediaErrorText(errors.New(f.Text)))
	}
}
