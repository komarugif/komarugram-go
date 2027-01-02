// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// laterHarness is the client on the demo, its clock that of the system: the demo
// tells when a message may go by that.
func laterHarness(t *testing.T) (restHarness, *mockstore.Store) {
	s := mockstore.New(time.Now(), 0)
	return restHarness{newHarness(t, s, func(o *Options) { o.Now = time.Now })}, s
}

func (p restHarness) queued(s *mockstore.Store, chat int64) []model.ScheduledMessage {
	p.t.Helper()
	items, err := s.ScheduledMessages(p.t.Context(), chat)
	if err != nil {
		p.t.Fatal(err)
	}
	return items
}

// What is written goes later by Ctrl+T, for the day and the time chosen; the chat
// tells that it waits, and the same key shows it.
func TestSendsLater(t *testing.T) {
	h, s := laterHarness(t)
	h.open("Мама")
	h.press("<ctrl+t>")
	h.want(h.draw(), "Отложенных сообщений здесь нет")
	h.press("с добрым утром", "<ctrl+t>")
	h.want(h.draw(), "День", "Время", "Отправить без звука", "Отложить")
	// Tomorrow, at 9:05, without a sound.
	h.press(right, down, "0905", down, down, space, down, enter)
	screen := h.rest()
	h.want(screen, "Отложенные сообщения: 1", "Запланировано на")
	h.wantNot(screen, "> с добрым")
	tomorrow := time.Now().AddDate(0, 0, 1)
	items := h.queued(s, 5)
	if len(items) != 1 || items[0].Message.Text != "с добрым утром" {
		t.Fatalf("scheduled %+v", items)
	}
	if at := items[0].Schedule.At.Local(); at.Day() != tomorrow.Day() || at.Format("15:04:05") != "09:05:00" {
		t.Errorf("scheduled for %v", at)
	}

	h.press("<ctrl+t>")
	screen = h.rest()
	h.want(screen, "‹ Отложенные сообщения · Мама", "с добрым утром", "09:05")
	// What is sent from there is scheduled too.
	h.press("и добрый вечер", enter)
	h.want(h.draw(), "Отправить сообщение")
	h.press(enter)
	h.want(h.rest(), "и добрый вечер")
	if n := len(h.queued(s, 5)); n != 2 {
		t.Errorf("%d are scheduled", n)
	}
	h.press(escape)
	if h.a.chat.queue != nil || !h.a.inChat {
		t.Error("Esc does not lead back to the chat")
	}
}

// One that waits is given another time, sent at once, or deleted.
func TestScheduledMessage(t *testing.T) {
	h, s := laterHarness(t)
	h.open("Мама")
	for _, text := range []string{"первое", "второе", "третье"} {
		h.press(text, "<ctrl+t>", right, enter)
		h.rest()
	}
	before := len(s.History(5).Messages)
	h.press("<ctrl+t>", up, enter)
	h.want(h.draw(), "Отправить сейчас", "Изменить время отправки", "Удалить")
	h.press(enter)
	h.rest()
	if n := len(s.History(5).Messages); n != before+1 || len(h.queued(s, 5)) != 2 {
		t.Fatalf("%d messages were sent, %d wait", n-before, len(h.queued(s, 5)))
	}
	was := h.queued(s, 5)[1]
	h.press(up, enter, down, enter, right, enter)
	h.rest()
	if now := h.queued(s, 5)[1]; now.ID != was.ID || now.Schedule.At.Sub(was.Schedule.At.Truncate(time.Minute)) != 24*time.Hour {
		t.Errorf("moved from %v to %v", was.Schedule.At, now.Schedule.At)
	}
	h.press(up, enter, down, down, enter)
	h.want(h.draw(), "Удалить 1 сообщение?")
	h.press(enter)
	h.rest()
	if n := len(h.queued(s, 5)); n != 2 {
		t.Error("deleted without being sure")
	}
	h.press(up, enter, down, down, enter, up, enter)
	h.rest()
	if n := len(h.queued(s, 5)); n != 1 {
		t.Errorf("%d wait after one was deleted", n)
	}
}

// The time asked for stays within what Telegram takes.
func TestWhen(t *testing.T) {
	now := time.Date(2026, 12, 27, 15, 0, 30, 0, time.Local)
	a := &App{Options: Options{Now: func() time.Time { return now }}}
	w := &when{a: a, at: now.Add(10 * time.Minute)}
	w.move(now.AddDate(0, 0, -1))
	if !w.at.After(now) || w.at.After(now.Add(2*time.Minute)) {
		t.Errorf("a day before is %v", w.at)
	}
	w.move(now.AddDate(3, 0, 0))
	if w.at.After(now.AddDate(1, 0, 0)) {
		t.Errorf("in three years is %v", w.at)
	}
	for _, r := range "2561" {
		w.clock(r)
	}
	if w.typed != "" || w.at.Format("15:04") == "25:61" {
		t.Errorf("there is no such time: %q, %v", w.typed, w.at)
	}
	w.clock('7')
	if !strings.HasPrefix(w.clockText(), "7") {
		t.Errorf("what is written shows as %q", w.clockText())
	}
}
