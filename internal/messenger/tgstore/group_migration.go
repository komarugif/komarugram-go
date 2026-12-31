// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"strings"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// The two histories keep separate message ids. Only the dialog moves.
// Draft and Muted fill gaps until the new peer supplies its own settings.
type groupMigration struct {
	To    int64
	Draft *model.Draft `json:",omitempty"`
	Muted bool         `json:",omitempty"`
}

type groupMove struct {
	from, channel, hash int64
	title               string
}

// MigratedFrom returns the basic group whose history precedes id's, for a
// member of id alone: Telegram gives nobody else the basic group's history.
func (s *Store) MigratedFrom(id int64) int64 {
	if s.managePeer(id).Rights.Left {
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for from, move := range s.migrations {
		if move.To == id {
			return from
		}
	}
	return 0
}

// On a fresh installation the old chat may never appear in the dialogs.
func (s *Store) rememberPredecessor(peer peerRecord, full *tg.ChannelFull) {
	if full.MigratedFromChatID > 0 && full.ID == peer.ID {
		s.moveGroup(groupMove{-full.MigratedFromChatID, peer.ID, peer.Hash, peer.Name})
	}
}

func (s *Store) MigratedGroup(id int64) int64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.migrations[id].To
}

func (s *Store) moveGroup(move groupMove) {
	from := move.from
	to := peerID(&tg.PeerChannel{ChannelID: move.channel})
	c := s.history
	c.mu.Lock()
	old, next := c.peers[from], c.peers[to]
	if old.ID == 0 {
		peer, ok := chatPeer(from).(*tg.PeerChat)
		if !ok {
			c.mu.Unlock()
			return
		}
		old = peerRecord{ID: peer.ChatID, Kind: "chat", Name: move.title}
	}
	old.Migrated, old.Rights.Left, old.Rights.Muted, old.Rights.ChangeInfo = true, true, true, false
	c.setPeer(from, old)
	if next.ID == 0 {
		next = peerRecord{ID: move.channel, Kind: "channel", Name: move.title}
	}
	if next.Hash == 0 {
		next.Hash = move.hash
	}
	c.setPeer(to, next)
	// A peer without rights is one just learned of; a forbidden one is muted.
	outside := next.Rights.Left || !next.Rights.Known && next.Rights.Muted
	c.mu.Unlock()

	s.mu.Lock()
	if s.migrations == nil {
		s.migrations = make(map[int64]groupMigration)
	}
	if s.migrations[from].To != 0 {
		s.mu.Unlock()
		return
	}
	m := groupMigration{To: to}
	i := slices.IndexFunc(s.chats, func(c model.Chat) bool { return c.ID == from })
	if i >= 0 {
		rows := slices.Clone(s.chats)
		previous := rows[i]
		j := slices.IndexFunc(rows, func(c model.Chat) bool { return c.ID == to })
		// A supergroup the account left has no place in the list.
		if j < 0 && !outside {
			j = i
			rows[j] = next.withMetadata(model.Chat{ID: to, Archived: previous.Archived, Pinned: previous.Pinned, PinRank: previous.PinRank, LastTime: previous.LastTime})
		}
		if j >= 0 {
			if previous.Muted && !rows[j].Muted {
				rows[j].Muted, m.Muted = true, true
			}
			if d := previous.Draft; d != nil && strings.TrimSpace(d.Text) != "" && rows[j].Draft == nil {
				copy := *d
				copy.ReplyTo = 0
				rows[j].Draft = &copy
				m.Draft = &copy
			}
		}
		if j != i {
			rows = slices.Delete(rows, i, i+1)
		}
		delete(s.entries, from)
		model.SortChats(rows)
		s.chats = rows
		s.archiveRevision++
	}
	s.migrations[from] = m
	s.mu.Unlock()
	s.bumpManagement(from)
	s.bumpManagement(to)
	s.keepLater()
	s.changed()
}

// A late page may still list the basic group. Keep the pagination cursor
// intact and filter only the published list. The caller holds s.mu.
func (s *Store) migratedDialogs(chats []model.Chat, entries map[int64]entry, l *list) []model.Chat {
	if len(s.migrations) == 0 {
		return chats
	}
	chats = slices.DeleteFunc(chats, func(c model.Chat) bool {
		if _, old := s.migrations[c.ID]; old {
			delete(entries, c.ID)
			return true
		}
		return false
	})
	for from, move := range s.migrations {
		if !l.seen[move.To] || move.Draft == nil && !move.Muted {
			continue
		}
		i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == move.To })
		if i < 0 {
			continue
		}
		if chats[i].Draft != nil {
			move.Draft = nil
		} else {
			chats[i].Draft = move.Draft
		}
		if l.notifyKnown[move.To] {
			move.Muted = false
		} else if move.Muted {
			chats[i].Muted = true
		}
		s.migrations[from] = move
	}
	return chats
}

// migrateChat is shared by the confirmed group editor and channel linking.
// A lost response can be recovered from the original chat's migrated_to.
func (s *Store) migrateChat(ctx context.Context, api *tg.Client, id int64, p peerRecord) (model.DiscussionGroup, error) {
	s.migrationMu.Lock()
	defer s.migrationMu.Unlock()
	if to := s.MigratedGroup(id); to != 0 {
		return s.upgradedGroup(to), nil
	}
	if current := s.managePeer(id); current.Kind != "chat" || !current.Rights.Creator || current.Rights.Left {
		return model.DiscussionGroup{}, model.ErrChatInaccessible
	}
	updates, err := api.MessagesMigrateChat(ctx, p.ID)
	err = s.channelChanged(ctx, id, updates, err)
	if to := s.MigratedGroup(id); to != 0 {
		return s.upgradedGroup(to), nil
	}
	if err == nil {
		var chats []tg.ChatClass
		switch u := updates.(type) {
		case *tg.Updates:
			chats = u.Chats
		case *tg.UpdatesCombined:
			chats = u.Chats
		}
		for _, raw := range chats {
			if ch, ok := raw.(*tg.Channel); ok && ch.Megagroup {
				s.moveGroup(groupMove{id, ch.ID, ch.AccessHash, ch.Title})
				return s.upgradedGroup(s.MigratedGroup(id)), nil
			}
		}
		err = model.ErrChatInaccessible
	}
	if ctx.Err() == nil {
		if full, e := api.MessagesGetFullChat(ctx, p.ID); e == nil {
			s.rememberPeers(full.Users, full.Chats)
			if to := s.MigratedGroup(id); to != 0 {
				return s.upgradedGroup(to), nil
			}
		}
	}
	return model.DiscussionGroup{}, err
}

// MigrateGroup is only called after confirmation. Check for an earlier
// conversion before sending the irreversible request, even after a timeout.
func (s *Store) MigrateGroup(ctx context.Context, id int64) (int64, error) {
	if to := s.MigratedGroup(id); to != 0 {
		return to, nil
	}
	p := s.managePeer(id)
	if p.Kind != "chat" || !p.Rights.Creator || p.Rights.Left {
		return 0, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return 0, err
	}
	defer done()
	full, err := api.MessagesGetFullChat(ctx, p.ID)
	if err != nil {
		return 0, err
	}
	s.rememberPeers(full.Users, full.Chats)
	if to := s.MigratedGroup(id); to != 0 {
		return to, nil
	}
	if !slices.ContainsFunc(full.Chats, func(raw tg.ChatClass) bool {
		chat, ok := raw.(*tg.Chat)
		return ok && chat.ID == p.ID && chat.Creator && !chat.Left && !chat.Deactivated
	}) {
		return 0, model.ErrChatInaccessible
	}
	g, err := s.migrateChat(ctx, api, id, p)
	return g.Chat.ID, err
}

func (s *Store) upgradedGroup(id int64) model.DiscussionGroup {
	return model.DiscussionGroup{Chat: s.managePeer(id).withMetadata(model.Chat{ID: id, Kind: model.KindGroup}), Hidden: true}
}
