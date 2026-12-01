// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"maps"
	"slices"

	"komarugram/internal/messenger/model"
)

const localInboxKey = "local-archive-mute-v1"

type inboxFlags uint8

const (
	inboxArchived inboxFlags = 1 << iota
	inboxMuted
)

// The account's actual dialogs remain intact across reloads. Keep the two
// local decisions separate so restoring a chat need not unmute it.
type localInbox struct {
	flags      map[int64]inboxFlags
	from, view []model.Chat
}

// Called only for a first, newly delivered message with no existing dialog,
// under s.mu. On a partially loaded account absence cannot establish that.
func (s *Store) autoArchiveIncoming(m model.Message, p peerRecord) bool {
	parts := s.local()
	if !parts.ArchiveMute || !parts.ArchiveMuteEnabled || s.me.Premium || s.archiveMute.Enabled || !s.dialogsComplete.Load() {
		return false
	}
	if m.Outgoing || m.Kind == model.MessageService || p.Kind != "user" || !p.NonContact || p.Rights.Bot || p.Rights.Self {
		return false
	}
	return p.ID != serviceNotifications && p.ID != verificationCodes && !s.entries[m.Key.ChatID].contact
}

func (l *localInbox) mark(id int64) {
	if l.flags == nil {
		l.flags = map[int64]inboxFlags{}
	}
	l.flags[id] = inboxArchived | inboxMuted
	l.from, l.view = nil, nil
}
func (l *localInbox) apply(c model.Chat) model.Chat {
	flags := l.flags[c.ID]
	if flags&inboxArchived != 0 {
		c.Archived, c.Pinned, c.PinRank = true, false, 0
	}
	if flags&inboxMuted != 0 {
		c.Muted = true
	}
	return c
}
func (l *localInbox) dialogs(raw []model.Chat) []model.Chat {
	if len(l.flags) == 0 {
		return raw
	}
	if !sameSlice(raw, l.from) {
		chats := slices.Clone(raw)
		for i, c := range chats {
			chats[i] = l.apply(c)
		}
		l.view, l.from = chats, raw
	}
	return l.view
}

// Drop an override locally when the server already has the desired value;
// otherwise the normal archive or mute RPC must succeed first.
func (s *Store) clearLocalInbox(ctx context.Context, id int64, flag inboxFlags, confirmed bool) (bool, error) {
	if err := ctx.Err(); err != nil {
		return true, err
	}
	s.mu.RLock()
	has := s.localInbox.flags[id]&flag != 0
	s.mu.RUnlock()
	if !has {
		return false, nil
	}
	c := s.history
	c.persist.Lock()
	defer c.persist.Unlock()
	cache := s.Cache()
	s.mu.RLock()
	flags := s.localInbox.flags[id]
	if flags&flag == 0 {
		s.mu.RUnlock()
		return false, nil
	}
	if !confirmed {
		for _, chat := range s.chats {
			if chat.ID == id && (flag == inboxArchived && chat.Archived || flag == inboxMuted && chat.Muted) {
				s.mu.RUnlock()
				return false, nil
			}
		}
	}
	snapshot := maps.Clone(s.localInbox.flags)
	s.mu.RUnlock()
	snapshot[id] &^= flag
	if snapshot[id] == 0 {
		delete(snapshot, id)
	}
	if cache != nil {
		if err := cache.Put(ctx, localInboxKey, snapshot); err != nil {
			return true, err
		}
	}
	// Other incoming chats can have been classified while SQLite was writing.
	// Their update saves the next snapshot after releasing the persistence lock.
	s.mu.Lock()
	s.localInbox.flags[id] &^= flag
	if s.localInbox.flags[id] == 0 {
		delete(s.localInbox.flags, id)
	}
	s.localInbox.from, s.localInbox.view = nil, nil
	s.mu.Unlock()
	s.changed()
	return true, nil
}
