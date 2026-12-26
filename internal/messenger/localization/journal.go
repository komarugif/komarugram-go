// SPDX-License-Identifier: Unlicense OR MIT

package localization

import (
	"komarugram/internal/messenger/model"
	"time"
)

// Journal words both a line of the account journal and the service
// message above the corresponding messages in a chat.
func (c Catalog) Journal(e model.JournalEvent) string {
	switch e.Kind {
	case model.JournalOnline:
		args := map[string]string{"start": e.At.Local().Format("15:04"), "name": e.Name}
		if e.Until.IsZero() {
			return c.Format("journal.since", args)
		}
		if !e.Until.After(e.At) {
			return c.Format("journal.seen", args)
		}
		args["end"] = e.Until.Local().Format("15:04")
		args["duration"] = c.Count("journal.minutes", int(e.Until.Sub(e.At)/time.Minute), nil)
		if e.Until.Sub(e.At) < time.Minute {
			args["duration"] = c.T("journal.short")
		}
		return c.Format("journal.session", args)
	case model.JournalMention:
		if e.Message != nil {
			return c.Format("journal.mentioned", map[string]string{"name": e.Message.SenderName})
		}
	case model.JournalEdit:
		if e.Message != nil {
			return c.Format("journal.edited", map[string]string{"name": e.Message.SenderName})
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
