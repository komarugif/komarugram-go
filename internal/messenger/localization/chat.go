// SPDX-License-Identifier: Unlicense OR MIT

package localization

import (
	"fmt"
	"strconv"
	"time"

	"komarugram/internal/messenger/model"
)

// ChatTime is the time of the last message as chat lists show it: the time
// today, the weekday this week, the date before.
func (c Catalog) ChatTime(t, now time.Time) string {
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	switch {
	case y1 == y2 && m1 == m2 && d1 == d2:
		return t.Format("15:04")
	case now.Sub(t) < 6*24*time.Hour:
		return c.T(fmt.Sprintf("weekday.%d", t.Weekday()))
	default:
		return t.Format("02.01.06")
	}
}

// DayOfMonth is t's day and month, its month's name in full or short, and
// its year when it is far from now's, as Telegram Desktop's langDayOfMonth
// and langDayOfMonthFull write it.
func (c Catalog) DayOfMonth(t, now time.Time, full bool) string {
	month := c.T(fmt.Sprintf("date.month_short.%d", t.Month()))
	if full {
		month = c.T(fmt.Sprintf("date.month_of.%d", t.Month()))
	}
	key := "date.month_day"
	if farYear(t, now.Local()) {
		key = "date.month_day_year"
	}
	return c.Format(key, map[string]string{"month": month, "day": strconv.Itoa(t.Day()), "year": strconv.Itoa(t.Year())})
}

// farYear reports whether t is far enough from now for its year to show:
// another year, unless it is next to now's within three months.
func farYear(t, now time.Time) bool {
	y, m, ny, nm := t.Year(), int(t.Month()), now.Year(), int(now.Month())
	if y == ny {
		return false
	}
	return y > ny+1 || ny > y+1 || y == ny+1 && m+12 > nm+3 || ny == y+1 && nm+12 > m+3
}

// SendRestriction says why the account may not send k to a chat.
func (c Catalog) SendRestriction(p model.SendPermissions, k model.SendKind) string {
	if p.Unavailable {
		return c.T("composer.unsupported")
	}
	key := "restriction." + k.Key()
	if until := p.Expiry(k); !until.IsZero() {
		return c.Format(key+".until", map[string]string{"date": until.Local().Format("02.01.2006"), "time": until.Local().Format("15:04")})
	}
	if p.Default&k != 0 {
		return c.T(key + ".all")
	}
	return c.T(key)
}

// sessionEndedText is the keys of the title and the text that tell each
// reason.
var sessionEndedText = map[model.SessionEnd][2]string{
	model.SessionDuplicated:   {"session.title_ended", "session.ended_duplicated"},
	model.SessionRevoked:      {"session.title_ended", "session.ended_revoked"},
	model.SessionExpired:      {"session.title_ended", "session.ended_expired"},
	model.SessionUnregistered: {"session.title_ended", "session.ended_unregistered"},
	model.SessionDeleted:      {"session.title_deleted", "session.ended_deleted"},
	model.SessionBanned:       {"session.title_banned", "session.ended_banned"},
}

// SessionEnded says that Telegram ended the account's session, and why.
func (c Catalog) SessionEnded(why model.SessionEnd) (title, text string) {
	keys := sessionEndedText[why]
	return c.T(keys[0]), c.T(keys[1])
}
