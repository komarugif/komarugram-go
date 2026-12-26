// SPDX-License-Identifier: Unlicense OR MIT

package localization

import (
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

// Journal words both a line of the account journal and the service
// message above the corresponding messages in a chat.
func (c Catalog) Journal(e model.JournalEvent) string {
	switch e.Kind {
	case model.JournalOnline:
		suffix := ""
		if e.Name == "" {
			suffix = "_row"
		}
		if e.Part == model.VisitTime {
			return c.visit(e, "_line")
		}
		if len(e.Visits) < 2 {
			return c.visit(e, suffix)
		}
		lines := []string{c.Format("journal.visits"+suffix, map[string]string{"name": e.Name})}
		if e.Part == model.VisitName {
			return lines[0]
		}
		for _, v := range e.Visits {
			lines = append(lines, c.visit(v, "_line"))
		}
		return strings.Join(lines, "\n")
	case model.JournalMention:
		if e.Message != nil {
			name := e.Message.SenderName
			if name == "" && e.ChatKind == model.KindUser {
				name = e.Name
			}
			if name == "" {
				return c.T("journal.mention_other")
			}
			return c.Format("journal.mentioned", map[string]string{"name": name})
		}
	case model.JournalEdit:
		if e.Message != nil {
			name := e.Message.SenderName
			if name == "" && e.ChatKind == model.KindUser {
				name = e.Name
			}
			if name == "" {
				return c.T("journal.edit_other")
			}
			return c.Format("journal.edited", map[string]string{"name": name})
		}
	case model.JournalChatNew:
		return c.T("journal.new")
	case model.JournalChatDeleted:
		if e.Own {
			return c.T("journal.deleted_own")
		}
		return c.T("journal.deleted")
	case model.JournalChatCleared:
		if e.Own {
			return c.T("journal.cleared_own")
		}
		return c.T("journal.cleared")
	case model.JournalAdmin:
		if a := e.Admin; a != nil && a.Kind != model.AdminUnknown {
			key := "journal.admin." + a.Action
			if text := c.T(key); text != "" && text != key {
				return c.Format(key, map[string]string{"name": a.Actor, "target": a.Target, "old": a.Old, "new": a.New})
			}
		}
	}
	return c.T("journal.unknown")
}

// visit words one session, by the strings that end with suffix.
func (c Catalog) visit(e model.JournalEvent, suffix string) string {
	args := map[string]string{"start": e.At.Local().Format(time.TimeOnly), "name": e.Name}
	switch {
	case e.Until.IsZero():
		return c.Format("journal.since"+suffix, args)
	case !e.Until.After(e.At):
		return c.Format("journal.seen"+suffix, args)
	}
	args["end"] = e.Until.Local().Format(time.TimeOnly)
	args["duration"] = c.span(e.Until.Sub(e.At))
	return c.Format("journal.session"+suffix, args)
}

// span is d to the second, in short units, those of zero left out.
func (c Catalog) span(d time.Duration) string {
	left := int(d / time.Second)
	var parts []string
	for _, unit := range []struct {
		key     string
		seconds int
	}{{"journal.hours", 3600}, {"journal.minutes", 60}, {"journal.seconds", 1}} {
		if n := left / unit.seconds; n > 0 {
			parts = append(parts, c.Format(unit.key, map[string]string{"count": strconv.Itoa(n)}))
			left %= unit.seconds
		}
	}
	return strings.Join(parts, " ")
}
