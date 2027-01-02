// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sort"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// The load of the dialogs stops at the first page that tells nothing new
// (loadDialogs): the list is in the order of the chats' last messages, so
// the pages after it are of chats that changed no more than it did, which
// this client keeps from the load before. What changes a chat deeper in the
// list without moving it comes as an update: a read, a move to the archive,
// a mark as unread. The chats the pages do not bring that are older than
// the oldest they did stay too: Telegram stops handing out the oldest chats
// of a long list, which exist all the same, and Telegram for Android keeps
// them as well.

// keptEntry is an entry as the cache keeps it.
type keptEntry struct {
	Contact    bool `json:",omitempty"`
	UnreadMark bool `json:",omitempty"`
}

func keepEntries(entries map[int64]entry) map[int64]keptEntry {
	kept := make(map[int64]keptEntry, len(entries))
	for id, e := range entries {
		if e != (entry{}) {
			kept[id] = keptEntry{Contact: e.contact, UnreadMark: e.unreadMark}
		}
	}
	return kept
}

func readEntries(kept map[int64]keptEntry) map[int64]entry {
	entries := make(map[int64]entry, len(kept))
	for id, e := range kept {
		entries[id] = entry{contact: e.Contact, unreadMark: e.UnreadMark}
	}
	return entries
}

// sameChat reports whether a chat as a page of dialogs tells it (c, e) is
// the one kept (k, ke), as far as the list shows.
func sameChat(c model.Chat, e entry, k model.Chat, ke entry) bool {
	return c.Archived == k.Archived && c.UnreadMentions == k.UnreadMentions && c.UnreadReactions == k.UnreadReactions && c.Unread == k.Unread && c.ReadInbox == k.ReadInbox && c.ReadOutbox == k.ReadOutbox &&
		c.Pinned == k.Pinned && c.Muted == k.Muted && c.Last.ID == k.Last.ID && c.Last.Sent == k.Last.Sent && e == ke &&
		c.Community == k.Community && c.Collapsed == k.Collapsed
}

// pageUnchanged reports whether each chat of page, which l read last, is
// the one kept now. The caller holds s.mu.
func (s *Store) pageUnchanged(page []model.Chat, l *list) bool {
	if len(page) == 0 {
		return false
	}
	kept := make(map[int64]model.Chat, len(s.chats))
	for _, c := range s.chats {
		kept[c.ID] = c
	}
	for _, c := range page {
		k, ok := kept[c.ID]
		if !ok || !sameChat(c, l.entries[c.ID], k, s.entries[c.ID]) {
			return false
		}
	}
	return true
}

// horizon is the time of the oldest last message of the chats l read, but
// the pinned, which come first whatever their age, and communities, which
// have no messages of their own; ok is false for none.
func (l *list) horizon() (oldest time.Time, ok bool) {
	for _, c := range l.chats {
		if c.Pinned || c.Kind == model.KindCommunity {
			continue
		}
		if !ok || c.LastTime.Before(oldest) {
			oldest, ok = c.LastTime, true
		}
	}
	return oldest, ok
}

// withKept is the chats l read, followed by the chats kept now that its
// pages did not bring and whose last message is no newer than theirs, the
// newest first: the chats of the pages not read, and those Telegram no
// longer hands out. A chat not brought and newer is gone: deleted, left or
// archived meanwhile. Kept chats are not pinned, as the pinned come in the
// first page. The caller holds s.mu.
func (s *Store) withKept(l *list, archive, complete bool) ([]model.Chat, map[int64]entry) {
	chats := slices.Clone(l.chats)
	entries := maps.Clone(l.entries)
	horizon, bounded := l.horizon()
	var kept []model.Chat
	for _, c := range s.chats {
		if l.seen[c.ID] {
			continue
		}
		if c.Archived != archive {
			chats = append(chats, c)
			if e, ok := s.entries[c.ID]; ok {
				entries[c.ID] = e
			}
			continue
		}
		if archive && complete || !archive && bounded && c.LastTime.After(horizon) {
			continue
		}
		c.Pinned, c.PinRank = false, 0
		kept = append(kept, c)
		if e, ok := s.entries[c.ID]; ok {
			entries[c.ID] = e
		}
	}
	sort.SliceStable(kept, func(i, j int) bool { return kept[i].LastTime.After(kept[j].LastTime) })
	// News-only dialogs still count towards the server page and its cursor.
	// Omit them from the published folders after merging the full page.
	chats = slices.DeleteFunc(append(chats, kept...), func(c model.Chat) bool {
		p, ok := chatPeer(c.ID).(*tg.PeerChannel)
		if !ok {
			return false
		}
		ch := l.channels[p.ChannelID]
		if ch == nil || !ch.Left || !ch.InNews {
			return false
		}
		delete(entries, c.ID)
		return true

	})
	return s.migratedDialogs(chats, entries, l), entries
}

// folderList is the folders filters make, over chats whose entries are
// entries.
func folderList(self int64, filters []tg.DialogFilterClass, entries map[int64]entry) []model.Folder {
	var folders []model.Folder
	hasAll := false
	for _, raw := range filters {
		f, ok := dialogFolder(self, raw, entries)
		if ok {
			folders = append(folders, f)
			hasAll = hasAll || f.ID == 0
		}
	}
	if !hasAll {
		folders = append([]model.Folder{{}}, folders...)
	}
	return folders
}

// applyUnreadMark keeps a chat's mark as unread, which the folders that
// leave read chats out look at.
func (s *Store) applyUnreadMark(u *tg.UpdateDialogUnreadMark) {
	p, ok := u.Peer.(*tg.DialogPeer)
	if !ok {
		return
	}
	id := peerID(p.Peer)
	s.setUnreadMark(id, u.Unread)
}

func (s *Store) MarkedUnread(chat int64) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.entries[chat].unreadMark
}

func (s *Store) SetMarkedUnread(ctx context.Context, chat int64, unread bool) error {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	ok, err := api.MessagesMarkDialogUnread(ctx, &tg.MessagesMarkDialogUnreadRequest{Peer: peer.dialogPeer(), Unread: unread})
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("changing unread mark refused")
	}
	s.setUnreadMark(chat, unread)
	return ifRoom(s.persistDialogs(ctx))
}

func (s *Store) setUnreadMark(id int64, unread bool) {
	s.publish(func() {
		entries := maps.Clone(s.entries)
		if entries == nil {
			entries = map[int64]entry{}
		}
		e := entries[id]
		e.unreadMark = unread
		entries[id] = e
		s.entries = entries
		s.folders = folderList(s.filterSelf, s.filters.Filters, entries)
	})
}

// applyFolderPeers immediately moves known chats between views. Fetch unknown
// dialogs and the current state of chats brought back to the main list.
func (s *Store) applyFolderPeers(u *tg.UpdateFolderPeers) {
	moves := make(map[int64]bool, len(u.FolderPeers))
	for _, p := range u.FolderPeers {
		moves[peerID(p.Peer)] = p.FolderID == 1
	}
	var fetch []int64
	s.publish(func() {
		s.archiveRevision++
		chats := slices.Clone(s.chats)
		for i, c := range chats {
			archived, ok := moves[c.ID]
			if !ok {
				continue
			}
			chats[i].Archived = archived
			if c.Archived != archived {
				chats[i].Pinned, chats[i].PinRank = false, 0
			}
			if !archived {
				fetch = append(fetch, c.ID)
			}
			delete(moves, c.ID)
		}
		model.SortChats(chats)
		s.chats = chats
	})
	for id := range moves {
		fetch = append(fetch, id)
	}
	if len(fetch) > 0 {
		s.addDialogs(fetch)
	}
	s.syncPins()
	s.goPersistDialogs()
}

// addDialogs asks Telegram for the dialogs of chats, and puts them in the
// list.
func (s *Store) addDialogs(chats []int64) {
	c := s.history
	c.mu.Lock()
	api, ctx := c.api, c.ctx
	var peers []tg.InputDialogPeerClass
	for _, id := range chats {
		if p := c.peers[id]; p.ID != 0 {
			peers = append(peers, &tg.InputDialogPeer{Peer: p.input()})
		}
	}
	defer c.mu.Unlock()
	if api == nil || c.closing || len(peers) == 0 {
		return
	}
	c.wg.Go(func() {
		defer crash.Recover("dialogs added", nil)
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		s.mu.RLock()
		revision := s.archiveRevision
		self := s.filterSelf
		s.mu.RUnlock()
		res, err := api.MessagesGetPeerDialogs(ctx, peers)
		if err != nil {
			return
		}
		s.rememberPeers(res.Users, res.Chats)
		l := newList(self)
		l.add(&tg.MessagesDialogs{Dialogs: res.Dialogs, Messages: res.Messages, Chats: res.Chats, Users: res.Users})
		moved := false
		s.publish(func() {
			if s.archiveRevision != revision {
				moved = true
				return
			}
			chats := slices.Clone(s.chats)
			entries := maps.Clone(s.entries)
			if entries == nil {
				entries = map[int64]entry{}
			}
			for _, added := range l.chats {
				if i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == added.ID }); i >= 0 {
					chats[i] = added
				} else {
					s.journal.chat(added, model.JournalChatNew, false)
					chats = append(chats, added)
				}
				entries[added.ID] = l.entries[added.ID]
			}
			model.SortChats(chats)
			s.chats, s.entries = s.migratedDialogs(chats, entries, l), entries
			s.folders = folderList(s.filterSelf, s.filters.Filters, entries)
		})
		if moved {
			s.addDialogs(chats)
			return
		}
		_ = s.persistDialogs(ctx)
	})
}

// goPersistDialogs keeps the dialogs off the caller's goroutine.
func (s *Store) goPersistDialogs() {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing || c.cache == nil {
		return
	}
	ctx := c.ctx
	c.wg.Go(func() {
		defer crash.Recover("dialogs kept", nil)
		_ = s.persistDialogs(ctx)
	})
}
