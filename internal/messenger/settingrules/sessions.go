// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"slices"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// SessionPlace is the line under a session: where it is and when it was
// active, or that it is this one, online.
func SessionPlace(s model.Session, now time.Time, l localization.Catalog) string {
	place := s.Country
	if place == "" {
		place = s.IP
	}
	when := l.ChatTime(s.Active, now)
	if s.Current {
		when = l.T("sessions.online")
	}
	if place == "" {
		return when
	}
	return place + " · " + when
}

// SplitSessions are the sessions as the settings group them: this device, the
// others and the logins that stopped at the password, the last active first.
func SplitSessions(list []model.Session) (current *model.Session, others, incomplete []model.Session) {
	for _, s := range list {
		switch {
		case s.Current:
			current = &s
		case s.Incomplete:
			incomplete = append(incomplete, s)
		default:
			others = append(others, s)
		}
	}
	for _, group := range [][]model.Session{others, incomplete} {
		slices.SortStableFunc(group, func(a, b model.Session) int { return b.Active.Compare(a.Active) })
	}
	return current, others, incomplete
}
