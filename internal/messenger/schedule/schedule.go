// SPDX-License-Identifier: Unlicense OR MIT

// Package schedule is what the clients with windows and in a terminal share of
// sending messages later: the dates to choose from, and how they are worded.
package schedule

import (
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// Periods are how often a message may repeat, in days, as Telegram Desktop's
// ChooseDateTime has them: fixed even for months.
var Periods = [...]int{0, 1, 7, 14, 30, 91, 182, 365}

// Period is the i-th of Periods.
func Period(i int) time.Duration { return time.Duration(Periods[i]) * 24 * time.Hour }

// PeriodLabel names the i-th of Periods.
func PeriodLabel(l localization.Catalog, i int) string {
	switch Periods[i] {
	case 91:
		return l.Count("schedule.repeat_months", 3, nil)
	case 182:
		return l.Count("schedule.repeat_months", 6, nil)
	}
	return l.T(map[int]string{0: "schedule.repeat_never", 1: "schedule.repeat_daily", 7: "schedule.repeat_weekly", 14: "schedule.repeat_biweekly", 30: "schedule.repeat_monthly", 365: "schedule.repeat_yearly"}[Periods[i]])
}

// Limits are the first and the last moment a message may be scheduled for.
func Limits(now time.Time) (first, last time.Time) {
	return now.Add(model.MinScheduleDelay), now.AddDate(1, 0, 0).Add(-time.Second)
}

// First is the moment offered at first.
func First(now time.Time) time.Time { return now.Add(10 * time.Minute) }

// Valid reports whether a message may be scheduled for when.
func Valid(when model.Schedule, now time.Time) bool {
	first, last := Limits(now)
	return when.WhenOnline && when.Validate(1) == nil || !when.At.Before(first) && !when.At.After(last) && when.Validate(1) == nil
}

// Action is the key of what scheduling a message of the chat is called, and
// Title that of the page of those scheduled: to oneself it is a reminder.
func Action(kind model.ChatKind) string {
	if kind == model.KindSaved {
		return "schedule.reminder"
	}
	return "schedule.message"
}

func Title(kind model.ChatKind) string {
	if kind == model.KindSaved {
		return "schedule.reminders"
	}
	return "schedule.messages"
}

// CanRepeat reports whether the account may have messages repeat, which takes
// Premium.
func CanRepeat(source any) bool {
	premium, ok := source.(model.PremiumSource)
	return ok && premium.Premium().Active
}

// WhenOnline reports whether a message may wait for the other one to come online.
// Telegram Desktop's CanScheduleUntilOnline requires a visible last seen and
// excludes bots, Saved Messages, paid chats and service notifications.
func WhenOnline(source any, chat int64, kind model.ChatKind) bool {
	if chat == 0 || kind != model.KindUser || chat == 777000 {
		return false
	}
	if source, ok := source.(model.GiftSender); ok && source.GiftTaker(chat).NoMessage {
		return false
	}
	p, ok := source.(model.PresenceSource)
	if !ok {
		return false
	}
	presence, known := p.Presence(chat)
	return known && presence.Seen == model.SeenAt
}
