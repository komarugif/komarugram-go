// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"fmt"
	"slices"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/schedule"
	"komarugram/internal/terminal"
)

// Messages sent later wait with Telegram. What is written goes there by Ctrl+T,
// which asks when, and with nothing written the same key opens those of the chat:
// a history of their own over it, where whatever is sent is scheduled, and Enter
// on one tells what can be done with it.

// queueView is the messages of a chat sent later, drawn as a history. It reads
// media and all else from the account's store.
type queueView struct {
	Store
	chat    int64
	history model.History
	// over is the chat it was opened from.
	over *chatView
}

// scheduledRow is the first of the ids the rows of the queue have, for Telegram's
// own: those are another list, and would be taken for messages of the chat. A
// local request, whose id is below 0, is after them.
const scheduledRow = -1 << 30

func (q *queueView) OpenChat(int64)                                 {}
func (q *queueView) LoadOlder(int64)                                {}
func (q *queueView) LoadNewer(int64)                                {}
func (q *queueView) Viewport(int64) (model.Viewport, bool)          { return model.Viewport{}, false }
func (q *queueView) SaveView(model.Viewport, []model.MessageLayout) {}
func (q *queueView) History(int64) model.History                    { return q.history }

// show has the history be of items.
func (q *queueView) show(items []model.ScheduledMessage) {
	messages := make([]model.Message, len(items))
	for i := range items {
		item := &items[i]
		m := item.Message
		row := scheduledRow + 2*model.MessageID(item.ID)
		if item.ID < 0 {
			row = scheduledRow - 2*model.MessageID(item.ID) + 1
		}
		m.Key.ChatID, m.Key.MessageID = q.chat, row
		m.Date, m.Scheduled = item.Schedule.At, item
		messages[i] = m
	}
	q.history = model.History{Revision: q.history.Revision + 1, Messages: messages}
}

// queued are the messages sent later of the open chat.
type queued struct {
	chat     int64
	revision uint64
	items    []model.ScheduledMessage
}

// schedules is the store of the messages sent later of the open chat, false where
// there can be none.
func (a *App) schedules() (model.ScheduledMessagesStore, bool) {
	if a.chat == nil || a.chat.private != nil || a.ReadOnly {
		return nil, false
	}
	return storeAs[model.ScheduledMessagesStore](a)
}

// syncQueue takes the messages sent later of the open chat from the cache when
// they changed. The store asks Telegram for them as the chat is watched.
func (a *App) syncQueue() {
	store, ok := a.schedules()
	if !ok {
		a.queue = queued{}
		return
	}
	chat, revision := a.chat.chat.ID, store.ScheduledRevision()
	if a.queue.chat == chat && a.queue.revision == revision {
		return
	}
	if a.queue.chat != chat {
		a.queue = queued{chat: chat}
	}
	a.queue.revision = revision
	var items []model.ScheduledMessage
	a.sync("read the messages sent later", func(ctx context.Context) (err error) {
		items, err = store.ScheduledMessages(ctx, chat)
		return err
	}, func(err error) {
		// One asked for after it may be there already.
		if a.queue.chat != chat || a.queue.revision != revision {
			return
		}
		if err != nil {
			a.tell(a.catalog().T("schedule.failed"))
			return
		}
		a.queue.items = items
		if a.chat != nil && a.chat.queue != nil {
			a.chat.queue.show(items)
		}
	})
}

// openQueue shows the messages sent later of the open chat over it.
func (a *App) openQueue() {
	over := a.chat
	if over.queue != nil {
		return
	}
	q := &queueView{Store: a.session.Store, chat: over.chat.ID, over: over}
	q.show(a.queue.items)
	v := newChatView(over.chat)
	v.source, v.queue, v.restored, v.following = q, q, true, true
	a.closePicker()
	a.chat, a.inChat = v, true
}

// closeQueue goes back to the chat.
func (a *App) closeQueue() {
	a.closePicker()
	a.chat = a.chat.queue.over
}

// sendLater asks when to send what is written, and with nothing written shows
// what waits already.
func (a *App) sendLater() {
	if _, ok := a.schedules(); !ok {
		if a.chat != nil && a.chat.private != nil {
			a.tell(a.catalog().T("cli.later_secret"))
		}
		return
	}
	switch {
	case a.hasDraft():
		if msg, take, ok := a.prepared(); ok {
			a.askLater(msg, take)
		}
	case a.chat.queue == nil && len(a.queue.items) > 0:
		a.openQueue()
	case a.chat.queue == nil:
		a.tell(a.catalog().T("cli.later_none"))
	}
}

// askLater asks when to send msg, and does. take is as in dispatch.
func (a *App) askLater(msg model.OutgoingMessage, take func() func()) {
	v, l, store := a.chat, a.catalog(), a.session.Store
	reminder := v.chat.Kind == model.KindSaved
	w := &when{a: a, at: schedule.First(a.Now()).Local(), sound: !reminder}
	w.online = schedule.WhenOnline(store, v.chat.ID, v.chat.Kind)
	w.repeats = schedule.CanRepeat(store) && msg.InlineChoice() == nil && (msg.Files == nil || len(msg.Files.Paths) == 1)
	title, action := "schedule.title", "schedule.confirm"
	if reminder {
		title, action = "schedule.remind_title", "schedule.remind"
	}
	w.ask(l.T(title), l.T(action), func(s model.Schedule) {
		if a.chat != v {
			return
		}
		msg.Schedule, msg.Silent = s, w.silent
		var failed func()
		if take != nil {
			failed = take()
		}
		a.deliver(msg, failed)
	})
}

// when is the question of the time a message is to go at.
type when struct {
	a *App
	// at is the time asked for, in the local zone, and typed the digits of it
	// written so far.
	at    time.Time
	typed string
	// repeats has it ask how often, period being the one of schedule.Periods
	// and odd another, which it was set to elsewhere.
	repeats bool
	period  int
	odd     time.Duration
	// sound has it ask whether the message makes one, and online offers to wait
	// for the other to come online.
	sound, silent, online bool
}

// move has the time be by later, within what Telegram takes.
func (w *when) move(at time.Time) {
	first, last := schedule.Limits(w.a.Now())
	if at.Before(first) {
		// The minute after, for the seconds not to matter.
		at = first.Add(time.Minute)
	}
	if at.After(last) {
		at = last
	}
	w.at, w.typed = at.Local().Truncate(time.Minute), ""
}

// clock takes a digit of the time: the hours, then the minutes.
func (w *when) clock(digit rune) {
	if len(w.typed) >= 4 {
		w.typed = ""
	}
	w.typed += string(digit)
	var hour, minute int
	switch n := len(w.typed); {
	case n < 4:
		return
	default:
		fmt.Sscanf(w.typed, "%2d%2d", &hour, &minute)
	}
	if hour > 23 || minute > 59 {
		w.typed = ""
		return
	}
	y, m, d := w.at.Date()
	w.at, w.typed = time.Date(y, m, d, hour, minute, 0, 0, time.Local), ""
}

// clockText is the time, or what is written of it.
func (w *when) clockText() string {
	if w.typed == "" {
		return w.at.Format("15:04")
	}
	digits := []rune((w.typed + "____")[:4])
	return string(digits[:2]) + ":" + string(digits[2:])
}

// ask opens the question. done is called with the answer.
func (w *when) ask(title, action string, done func(model.Schedule)) {
	a := w.a
	l := a.catalog()
	d := &dialog{title: title}
	confirm := func() {
		s := model.Schedule{At: w.at, Repeat: schedule.Period(w.period)}
		if w.odd != 0 {
			s.Repeat = w.odd
		}
		if w.typed != "" || !schedule.Valid(s, a.Now()) {
			a.tell(l.T("schedule.invalid"))
			a.ask(d)
			return
		}
		done(s)
	}
	d.rows = []choice{{
		text: l.T("cli.later_day"), value: func() string { return l.DayOfMonth(w.at, a.Now(), true) },
		step: func(by int) { w.move(w.at.AddDate(0, 0, by)) }, leap: func(by int) { w.move(w.at.AddDate(0, 0, 7*by)) }, digit: w.clock,
	}, {
		text: l.T("cli.later_time"), value: w.clockText,
		step: func(by int) { w.move(w.at.Add(time.Duration(by) * time.Minute)) }, leap: func(by int) { w.move(w.at.Add(time.Duration(by) * time.Hour)) }, digit: w.clock,
	}}
	if w.repeats {
		n := len(schedule.Periods)
		d.rows = append(d.rows, choice{text: l.T("schedule.repeat"), value: func() string {
			if w.odd != 0 {
				return repeatText(w.odd, l)
			}
			return schedule.PeriodLabel(l, w.period)
		}, step: func(by int) { w.period, w.odd = (w.period+by+n)%n, 0 }})
	}
	if w.sound {
		d.rows = append(d.rows, choice{text: l.T("schedule.silent"), on: &w.silent})
	}
	d.main = len(d.rows)
	d.rows = append(d.rows, choice{text: action, act: confirm})
	if w.online {
		d.rows = append(d.rows, choice{text: l.T("schedule.online"), act: func() { done(model.Schedule{WhenOnline: true}) }})
	}
	d.rows = append(d.rows, choice{text: l.T("history.cancel")})
	a.ask(d)
}

// scheduleText tells when a message goes.
func (a *App) scheduleText(s model.Schedule, l localization.Catalog) string {
	if s.WhenOnline {
		return l.T("schedule.queued_online")
	}
	at := s.At.Local()
	return l.Format("schedule.queued", map[string]string{"date": l.DayOfMonth(at, a.Now(), true) + " " + at.Format("15:04")})
}

// dayText is the day m is of, over the first of it.
func (a *App) dayText(m model.Message, l localization.Catalog) string {
	day := l.DayOfMonth(m.Date.Local(), a.Now(), true)
	if m.Scheduled == nil {
		return day
	}
	if m.Scheduled.Schedule.WhenOnline {
		return l.T("schedule.queued_online")
	}
	return l.Format("schedule.queued", map[string]string{"date": day})
}

// repeatText names how often a message repeats.
func repeatText(every time.Duration, l localization.Catalog) string {
	for i := range schedule.Periods {
		if schedule.Period(i) == every {
			return schedule.PeriodLabel(l, i)
		}
	}
	if day := 24 * time.Hour; every >= day {
		return l.Count("duration.days", int(every/day), nil)
	}
	return l.Count("duration.seconds", int(every/time.Second), nil)
}

// askScheduled asks what to do with the message chosen among those sent later,
// with an album whole.
func (a *App) askScheduled() {
	v, l := a.chat, a.catalog()
	chosen, ok := v.part(v.selected)
	store, can := a.schedules()
	if !ok || !can || chosen.Scheduled == nil {
		return
	}
	parts := partsOf(v.messages[v.indexOf(v.selected)])
	ids := make([]model.ScheduledID, 0, len(parts))
	for _, part := range parts {
		if part.Scheduled == nil || part.Scheduled.ID == 0 {
			// One on its way to the album.
			return
		}
		ids = append(ids, part.Scheduled.ID)
	}
	item := *chosen.Scheduled
	local := item.ID < 0
	// change has the store change the queue, which tells of it by itself.
	change := func(work func(ctx context.Context) error) {
		a.request("change the messages sent later", work, func(err error) {
			if err != nil {
				a.tell(l.T("schedule.failed"))
			}
		})
	}
	d := &dialog{title: a.scheduleText(item.Schedule, l)}
	if words := a.oneLine(chosen.Text, chosen.Entities); words != "" {
		d.text = []line{styled(terminal.Cut(words, dialogWidth-6), plain)}
	}
	add := func(key string, act func()) { d.rows = append(d.rows, choice{text: l.T(key), act: act}) }
	if a.opens(chosen) {
		add("cli.later_open", func() { a.openMedia(chosen) })
	}
	reschedule := func() {
		w := &when{a: a, repeats: schedule.CanRepeat(a.session.Store) && len(parts) == 1, odd: item.Schedule.Repeat}
		for i := range schedule.Periods {
			if schedule.Period(i) == item.Schedule.Repeat {
				w.period, w.odd = i, 0
			}
		}
		if w.at = schedule.First(a.Now()).Local(); item.Schedule.At.After(a.Now()) {
			w.at = item.Schedule.At.Local()
		}
		w.ask(l.T("schedule.reschedule"), l.T("composer.save"), func(s model.Schedule) {
			change(func(ctx context.Context) error {
				return store.EditScheduledMessage(ctx, v.chat.ID, item.ID, model.ScheduledEdit{Schedule: s})
			})
		})
	}
	if outbox, ok := storeAs[model.OutboxStore](a); ok && local {
		// The outbox knows a request by the id it has in the queue.
		key := item.Message.Key
		key.MessageID = model.MessageID(item.ID)
		if item.Message.SendError != "" {
			add("composer.retry", func() { a.aside("retry a message", func() { outbox.RetryOutgoing(key) }) })
			add("schedule.reschedule", reschedule)
		}
		add("cli.later_cancel", func() { a.aside("cancel a message", func() { outbox.CancelOutgoing(key) }) })
	}
	if !local {
		add("schedule.send_now", func() {
			change(func(ctx context.Context) error { return store.SendScheduledMessages(ctx, v.chat.ID, ids) })
		})
		add("schedule.reschedule", reschedule)
		add("menu.delete", func() {
			a.ask(&dialog{title: l.Count("delete.sure", len(ids), nil), at: 1, rows: []choice{{text: l.T("menu.delete"), act: func() {
				change(func(ctx context.Context) error { return store.DeleteScheduledMessages(ctx, v.chat.ID, ids) })
			}}, {text: l.T("history.cancel")}}})
		})
	}
	d.rows = append(d.rows, choice{text: l.T("history.cancel")})
	a.ask(d)
}

// queueLine is the line over the field that tells how many messages wait.
func (a *App) queueLine() []line {
	if !a.arranged.queued {
		return nil
	}
	l := a.catalog()
	return []line{{{fmt.Sprintf(" ◷ %s: %d", l.T(schedule.Title(a.chat.chat.Kind)), countQueued(a.queue.items)), accent}, {" · Ctrl+T", dim}}}
}

// countQueued is how many messages items are, an album being one.
func countQueued(items []model.ScheduledMessage) int {
	var albums []int64
	n := 0
	for _, item := range items {
		if g := item.Message.GroupedID; g != 0 {
			if slices.Contains(albums, g) {
				continue
			}
			albums = append(albums, g)
		}
		n++
	}
	return n
}
