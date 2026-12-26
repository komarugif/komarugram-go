// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"komarugram/internal/messenger/model"
)

// joinVisits is events, newest first, with the online sessions of one user
// that follow one another within a day as one event that lists them all
// (JournalEvent.Visits). Anything between them, another user's session too,
// parts them: the list tells what happened in its order.
func joinVisits(events []model.JournalEvent) []model.JournalEvent {
	var out []model.JournalEvent
	for _, e := range events {
		if n := len(out); n > 0 && e.Kind == model.JournalOnline {
			if last := &out[n-1]; last.Kind == e.Kind && last.ChatID == e.ChatID && sameDay(last.At, e.At) {
				if len(last.Visits) == 0 {
					last.Visits = []model.JournalEvent{*last}
				}
				last.Visits = append(last.Visits, e)
				continue
			}
		}
		out = append(out, e)
	}
	return out
}

// firstVisit is the id of the oldest session of e, which joinVisits made, or
// its own: newer ones that join them leave it be.
func firstVisit(e model.JournalEvent) int64 {
	if n := len(e.Visits); n > 0 {
		return e.Visits[n-1].ID
	}
	return e.ID
}
