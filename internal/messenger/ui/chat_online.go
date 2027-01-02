// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// onlineRefresh is how often a group's members online are asked again
// while it is shown.
const onlineRefresh = time.Minute

// groupOnline is how many members of the open group are online, which the
// header tells as Telegram Desktop's does. Telegram counts them all, not
// only the members loaded, so big groups get a count too, as in
// materialgram.
type groupOnline struct {
	mu    sync.Mutex
	chat  int64
	count int
	// asked is when the count was last asked for, zero never.
	asked time.Time
}

// chatStatusLine is the line under the chat's name in its header, or in
// its profile when full: chatStatusOnline, or when a user was online, as
// Telegram Desktop tells it. active is set while the user is online, which
// the line shows in the accent color. Hiding who is online leaves a user's
// line as it was before Telegram told it: last seen recently.
func (p *chatPage) chatStatusLine(gtx layout.Context, c model.Chat, full bool, l localization.Catalog) (line string, active bool) {
	source, ok := p.source.(model.PresenceSource)
	if c.Kind != model.KindUser || !ok || calmOf(gtx)&calmOnline != 0 {
		return p.chatStatusOnline(c, gtx.Now, l), false
	}
	source.RefreshPresence(c.ID)
	return cachedPresenceLine(gtx, source, c, full, l)
}

// Lists already receive users and status updates from Telegram. Drawing a
// page should not start a separate users.getUsers request for every row.
func cachedPresenceLine(gtx layout.Context, source model.PresenceSource, c model.Chat, full bool, l localization.Catalog) (string, bool) {
	if c.Kind != model.KindUser || source == nil || calmOf(gtx)&calmOnline != 0 {
		return chatStatus(c, l), false
	}
	presence, known := source.Presence(c.ID)
	if !known {
		return chatStatus(c, l), false
	}
	if at := presenceChange(presence, gtx.Now); !at.IsZero() {
		gtx.Execute(op.InvalidateCmd{At: at})
	}
	return presenceText(presence, gtx.Now, full, l), presence.Online(gtx.Now)
}

// chatStatusOnline is chatStatus with the members online, when more than
// the account is.
func (p *chatPage) chatStatusOnline(c model.Chat, now time.Time, l localization.Catalog) string {
	details, ok := p.source.(model.ChatDetailer)
	if c.Kind == model.KindChannel || c.Kind == model.KindGroup {
		// A chat opened from a link may stay outside the dialog list. Its
		// header must use peer details as they arrive after it has opened.
		known := c.Members > 0
		if ok {
			if live := details.ChatDetails(c.ID); live.MembersKnown {
				c.Members, known = live.Members, true
			}
		}
		if c.Kind == model.KindChannel && !known {
			return l.T("status.channel")
		}
	}
	status := chatStatus(c, l)
	if !ok || c.Kind != model.KindGroup || c.Members <= 0 {
		return status
	}
	o := &p.online
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.chat != c.ID {
		o.chat, o.count, o.asked = c.ID, 0, time.Time{}
	}
	if o.asked.IsZero() || now.Sub(o.asked) >= onlineRefresh {
		o.asked = now
		chat := c.ID
		go func() {
			defer crash.Recover("online count", nil)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			n, err := details.Online(ctx, chat)
			if err != nil {
				return
			}
			o.mu.Lock()
			changed := o.chat == chat && o.count != n
			if changed {
				o.count = n
			}
			o.mu.Unlock()
			if changed {
				p.invalidate()
			}
		}()
	}
	// The account itself may be the one online.
	if o.count <= 1 {
		return status
	}
	online := l.Count("status.online", o.count, map[string]string{"count": settingrules.GroupDigits(o.count)})
	return l.Format("status.members_online", map[string]string{"members_count": status, "online_count": online})
}
