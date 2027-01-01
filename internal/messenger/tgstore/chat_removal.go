// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"maps"
	"math"
	"slices"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// Chats are cleared, deleted and left as Telegram Desktop does it
// (window_peer_menu.cpp, DeleteChatBox, ApiWrap::deleteHistory): what each
// kind of chat offers, which of it can be for everyone, and the requests.

// clearedHistory is a history that was cleared: what was asked for before at
// brings back no message up to upTo.
type clearedHistory struct {
	upTo int
	at   uint64
}

// revokeAlways is the time limit of Telegram's config that is none.
const revokeAlways = 0x7FFFFFFF

// Removals implements model.ChatRemover, with the rules of Telegram Desktop's
// addClearHistory, addDeleteChat and addLeaveChat.
func (s *Store) Removals(chat int64) model.ChatRemovals {
	if isThread(chat) {
		return model.ChatRemovals{}
	}
	c := s.history
	c.mu.Lock()
	p, ok := c.peers[chat]
	c.mu.Unlock()
	if !ok {
		return model.ChatRemovals{}
	}
	switch p.Kind {
	case "user", "chat":
		return model.ChatRemovals{Clear: true, Delete: true}
	case "channel":
		if !p.Rights.Known || p.Rights.Left {
			return model.ChatRemovals{}
		}
		// A public group's members share one history, and so do those of a
		// forum: only who deletes in it for all may clear it.
		clear := p.Rights.Delete || !p.Rights.Broadcast && p.Username == "" && !p.Metadata.Forum
		return model.ChatRemovals{Clear: clear && !p.Rights.Monoforum, Leave: true}
	}
	return model.ChatRemovals{}
}

// PlanRemoval implements model.ChatRemover.
func (s *Store) PlanRemoval(ctx context.Context, chat int64, clear bool) (model.RemovalPlan, error) {
	can := s.Removals(chat)
	if clear && !can.Clear || !clear && !can.Delete && !can.Leave {
		return model.RemovalPlan{}, model.ErrChatInaccessible
	}
	c := s.history
	c.mu.Lock()
	p := c.peers[chat]
	c.mu.Unlock()
	plan := model.RemovalPlan{ChatID: chat, Clear: clear, Leave: model.LeavePlan{ChatID: chat}}
	switch {
	case p.Rights.Self:
		plan.Kind = model.KindSaved
		return plan, nil
	case p.Rights.Bot:
		plan.Kind, plan.Bot = model.KindBot, true
		return plan, nil
	case p.Kind == "user":
		plan.Kind = model.KindUser
		// Rights.Muted is a deleted account's.
		if p.Rights.Muted {
			return plan, nil
		}
		both, err := s.canRevokePrivate(ctx)
		plan.ForAll = both
		return plan, err
	}
	plan.Kind = model.KindGroup
	if p.Rights.Broadcast {
		plan.Kind = model.KindChannel
	}
	if clear {
		plan.OnlyForAll = p.Rights.Broadcast
		plan.ForAll = p.Rights.Creator && !p.Rights.Broadcast && !p.Rights.Monoforum
		return plan, nil
	}
	if p.Kind == "chat" && (!p.Rights.Known || p.Rights.Left) {
		// Left already, or thrown out: there is only the history to delete.
		return plan, nil
	}
	leave, err := s.PrepareLeave(ctx, chat)
	plan.Leave = leave
	plan.ForAll = leave.Creator && !p.Rights.Monoforum
	return plan, err
}

// canRevokePrivate asks Telegram's config whether a private chat may be
// cleared for the other side whole, as it has let since 2019.
func (s *Store) canRevokePrivate(ctx context.Context) (bool, error) {
	if known := s.revokePrivate.Load(); known != 0 {
		return known == 1, nil
	}
	c := s.history
	c.mu.Lock()
	api := c.api
	c.mu.Unlock()
	if api == nil {
		return false, errNotConnected
	}
	cfg, err := api.HelpGetConfig(ctx)
	if err != nil {
		return false, err
	}
	can := cfg.RevokePmInbox && cfg.RevokePmTimeLimit == revokeAlways
	if can {
		s.revokePrivate.Store(1)
	} else {
		s.revokePrivate.Store(2)
	}
	return can, nil
}

// RemoveChat implements model.ChatRemover.
func (s *Store) RemoveChat(ctx context.Context, plan model.RemovalPlan, choice model.RemovalChoice) error {
	chat := plan.ChatID
	can := s.Removals(chat)
	if plan.Clear && !can.Clear || !plan.Clear && !can.Delete && !can.Leave {
		return model.ErrChatInaccessible
	}
	all := plan.OnlyForAll || plan.ForAll && choice.ForAll
	if plan.Clear {
		return s.clearHistory(ctx, chat, all, int(plan.UpTo))
	}
	if plan.Kind == model.KindGroup || plan.Kind == model.KindChannel {
		if all {
			if err := s.deleteForAll(ctx, chat); err != nil {
				return err
			}
			return s.chatDeleted(ctx, chat)
		}
		if can.Leave {
			return s.LeaveChat(ctx, chat, plan.Leave)
		}
		// A basic group is left first, for its successor to have it at once.
		if m := s.Membership(chat); m.Known && !m.Left {
			if err := s.LeaveChat(ctx, chat, plan.Leave); err != nil {
				return err
			}
		}
		all = false
	}
	if plan.Bot && choice.Block {
		if err := s.SetBlocked(ctx, chat, true); err != nil {
			return err
		}
	}
	if err := s.deleteHistory(ctx, chat, false, all, 0); err != nil {
		return err
	}
	return s.chatDeleted(ctx, chat)
}

// deleteForAll deletes the group or the channel the account created.
func (s *Store) deleteForAll(ctx context.Context, chat int64) error {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if !peer.Rights.Creator {
		return model.ErrLeavePlanChanged
	}
	if peer.Kind == "chat" {
		ok, err := api.MessagesDeleteChat(ctx, peer.ID)
		if err == nil && !ok {
			return errors.New("deleting the group was refused")
		}
		return err
	}
	updates, err := api.ChannelsDeleteChannel(ctx, &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash})
	if err != nil {
		return err
	}
	_ = s.Handle(ctx, updates)
	return nil
}

// clearHistory deletes the messages of chat up to upTo, 0 for all, and chat
// stays in the list.
func (s *Store) clearHistory(ctx context.Context, chat int64, all bool, upTo int) error {
	top := s.newest(chat)
	if top == 0 {
		return nil // Empty already.
	}
	if upTo > 0 {
		top = min(top, upTo)
	}
	if err := s.deleteHistory(ctx, chat, true, all, upTo); err != nil {
		return err
	}
	return s.historyCleared(ctx, chat, top)
}

// newest is the last message of chat, 0 for none.
func (s *Store) newest(chat int64) int {
	c := s.history
	c.mu.Lock()
	top := c.top[chat]
	c.mu.Unlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.chats {
		if s.chats[i].ID == chat {
			top = max(top, int(s.chats[i].Last.ID))
		}
	}
	return top
}

// deleteHistory asks Telegram to delete the history of chat, a part at a time
// as it answers there is more: up to the message upTo, 0 for all.
func (s *Store) deleteHistory(ctx context.Context, chat int64, clear, all bool, upTo int) error {
	for {
		more, err := s.deleteHistoryPart(ctx, chat, clear, all, upTo)
		if err != nil || !more {
			return err
		}
	}
}

func (s *Store) deleteHistoryPart(ctx context.Context, chat int64, clear, all bool, upTo int) (more bool, err error) {
	top := upTo
	if top == 0 {
		top = s.newest(chat)
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return false, err
	}
	defer done()
	if peer.Kind == "channel" {
		updates, err := api.ChannelsDeleteHistory(ctx, &tg.ChannelsDeleteHistoryRequest{ForEveryone: all,
			Channel: &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash}, MaxID: top})
		if err != nil {
			return false, err
		}
		_ = s.Handle(ctx, updates)
		return false, nil
	}
	res, err := api.MessagesDeleteHistory(ctx, &tg.MessagesDeleteHistoryRequest{JustClear: clear, Revoke: all, Peer: peer.input(), MaxID: upTo})
	if err != nil {
		// A basic group the account is thrown out of has no history there.
		if !clear && peer.Kind == "chat" && tgerr.Is(err, "PEER_ID_INVALID", "CHAT_ID_INVALID") {
			return false, nil
		}
		return false, err
	}
	return res.Offset > 0, nil
}

// historyCleared takes the messages of chat up to upTo out of what is shown
// and kept here, those kept deleted too, and reads the history again.
func (s *Store) historyCleared(ctx context.Context, chat int64, upTo int) error {
	return s.clearJournalHistory(ctx, chat, upTo, true)
}
func (s *Store) clearJournalHistory(ctx context.Context, chat int64, upTo int, own bool) error {
	if upTo <= 0 {
		return nil
	}
	s.dropHistory(chat, upTo)
	s.marks.forget(chat)
	s.clearDialogThrough(chat, upTo, own)
	s.Reload(chat)
	s.changed()
	return ifRoom(s.persistDialogs(ctx))
}

// clearDialogThrough resets a dialog only when the deletion reaches
// its latest message. A newer preview and its counters must survive.
func (s *Store) clearDialogThrough(chat int64, upTo int, own bool) {
	s.mu.Lock()
	chats := slices.Clone(s.chats)
	for i := range chats {
		ch := &chats[i]
		if ch.ID != chat {
			continue
		}
		hint, hinted := s.liftHint(ch)
		if int(ch.Last.ID) <= upTo && (own || ch.Last.ID != 0 || ch.ReadInbox < model.MessageID(upTo)) {
			s.journal.chat(*ch, model.JournalChatCleared, own)
			// The time keeps the chat's place in the list.
			ch.Last = model.Preview{}
			ch.Unread, ch.UnreadMentions, ch.UnreadReactions = 0, 0, 0
			ch.ReadInbox = max(ch.ReadInbox, model.MessageID(upTo))
		}
		if hinted && int(hint.id) > upTo {
			s.layHint(ch, hint)
		}
	}
	s.chats = chats
	s.mu.Unlock()
}

// chatDeleted takes chat out of the list and out of what is kept.
func (s *Store) chatDeleted(ctx context.Context, chat int64) error {
	// An id of a message is 32 bits.
	s.dropHistory(chat, math.MaxInt32)
	s.marks.forget(chat)
	c := s.history
	c.mu.Lock()
	delete(c.top, chat)
	delete(c.histories, chat)
	delete(c.unrevealed, chat)
	p := c.peers[chat]
	if p.Kind == "chat" || p.Kind == "channel" {
		p.Rights.Left, p.Rights.Muted = true, true
		c.setPeer(chat, p)
	}
	c.mu.Unlock()
	s.publish(func() {
		s.journal.removed(s.chats, chat)
		s.chats = slices.DeleteFunc(slices.Clone(s.chats), func(c model.Chat) bool { return c.ID == chat })
		if e, ok := s.entries[chat]; ok && e.unreadMark {
			entries := maps.Clone(s.entries)
			e.unreadMark = false
			entries[chat] = e
			s.entries = entries
		}
	})
	return ifRoom(s.persistDialogs(ctx))
}

// dropHistory takes the messages of chat up to upTo out of its history, its
// threads, and the cache. Pages asked for before bring none of them back.
func (s *Store) dropHistory(chat int64, upTo int) {
	c := s.history
	c.apply.Lock()
	c.mu.Lock()
	c.generation++
	if c.cleared == nil {
		c.cleared = map[int64]clearedHistory{}
	}
	c.cleared[chat] = clearedHistory{upTo: upTo, at: c.generation}
	delete(c.ephemeral.byChat, chat)
	for origin := range c.ephemeral.callbackTopic {
		if origin.chat == chat {
			delete(c.ephemeral.callbackTopic, origin)
		}
	}
	c.epochs[chat]++
	delete(c.live, chat)
	delete(c.firsts, chat)
	delete(c.views, chat)
	delete(c.reveals, chat)
	delete(c.unrevealed, chat)
	for of := range c.pinned {
		if c.pinsOf(of).chat == chat {
			delete(c.pinned, of)
		}
	}
	for key, l := range c.lookups {
		if key.ChatID == chat && int(key.MessageID) <= upTo {
			l.state, l.msg = model.LookupGone, model.Message{}
		}
	}
	for _, id := range append(c.threadsOf(chat), chat) {
		h := c.histories[id]
		if h == nil {
			continue
		}
		var left []model.Message
		for _, m := range h.Messages {
			if int(m.Key.MessageID) > upTo {
				left = append(left, m)
			}
		}
		h.Messages = left
		h.LoadingOlder, h.LoadingNewer = false, false
		h.HasOlder, h.HasNewer, h.Err = false, false, nil
		h.Revision++
	}
	cache, ctx := c.cache, c.ctx
	c.mu.Unlock()
	// The cache takes its time over a long history: updates do not wait.
	c.apply.Unlock()
	if cache == nil {
		return
	}
	// Telegram has deleted them already, and the reading of the history
	// again finds what is left here gone: a failure is told, not returned.
	_ = s.unkept("forget a history", cache.ForgetChat(ctx, chat, upTo))
}

var _ model.ChatRemover = (*Store)(nil)
