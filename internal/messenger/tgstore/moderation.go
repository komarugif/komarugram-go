// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

var _ model.MessageModerator = (*Store)(nil)

// Moderation implements model.MessageModerator, by Telegram Desktop's rules
// (CalculateModerateOptions).
func (s *Store) Moderation(chat int64, msgs []model.Message) model.Moderation {
	if model.IsSecretDialog(chat) {
		return model.Moderation{}
	}
	chat = s.realChat(chat)
	peer := s.managePeer(chat)
	group, ok := peer.management()
	if !ok || group.Kind != model.Supergroup {
		return model.Moderation{}
	}
	out := model.Moderation{DeleteAll: peer.Rights.Delete, Restrict: group.Can(model.AdminBlock), Group: group}
	for _, m := range msgs {
		if m.Local() || m.Deleted || m.Outgoing || m.Post || m.Key.ChatID != chat || m.Key.MessageID <= 0 ||
			m.SenderID == 0 || m.SenderID == chat || m.SenderID == peer.Rights.DiscussionID || m.SenderID == s.Me().ID {
			return model.Moderation{}
		}
		if slices.ContainsFunc(out.Senders, func(c model.Chat) bool { return c.ID == m.SenderID }) {
			continue
		}
		sender := s.personChat(m.SenderID)
		if sender.Title == "" {
			sender.Title = m.SenderName
		}
		out.Senders = append(out.Senders, sender)
	}
	return out
}

func (s *Store) ModeratedSender(ctx context.Context, m model.Message) (model.ChannelPerson, error) {
	group, ok := s.managePeer(m.Key.ChatID).management()
	if !ok || group.Kind != model.Supergroup {
		return model.ChannelPerson{}, model.ErrChatInaccessible
	}
	// The group may have brought the sender without an access hash.
	c, err := s.SenderChat(ctx, m)
	if err != nil {
		return model.ChannelPerson{}, err
	}
	return s.lookupParticipant(ctx, m.Key.ChatID, c, group)
}

// moderate runs do on the supergroup and a sender, for an account with right.
func (s *Store) moderate(ctx context.Context, chat, sender int64, allowed func(peerRights) bool, do func(ctx context.Context, api *tg.Client, chat int64, group *tg.InputChannel, from tg.InputPeerClass) error) error {
	chat = s.realChat(chat)
	from := s.managePeer(sender)
	ctx, api, p, _, done, err := s.peerWork(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if m, ok := p.management(); !ok || m.Kind != model.Supergroup || !allowed(p.Rights) || from.ID == 0 || from.Rights.Self {
		return model.ErrChatInaccessible
	}
	return do(ctx, api, chat, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, from.input())
}

func mayDeleteAll(r peerRights) bool { return r.Delete }

func (s *Store) MessagesFrom(ctx context.Context, chat, sender int64) (n int, err error) {
	err = s.moderate(ctx, chat, sender, mayDeleteAll, func(ctx context.Context, api *tg.Client, _ int64, group *tg.InputChannel, from tg.InputPeerClass) error {
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		req := &tg.MessagesSearchRequest{Peer: &tg.InputPeerChannel{ChannelID: group.ChannelID, AccessHash: group.AccessHash}, Filter: &tg.InputMessagesFilterEmpty{}, Limit: 1}
		req.SetFromID(from)
		res, err := api.MessagesSearch(ctx, req)
		if err == nil {
			n = searchTotal(res)
		}
		return err
	})
	return n, err
}

func (s *Store) ReportSender(ctx context.Context, chat, sender int64, ids []model.MessageID) error {
	may := func(r peerRights) bool { return r.Delete || r.Creator || r.Management&model.AdminBlock != 0 }
	return s.moderate(ctx, chat, sender, may, func(ctx context.Context, api *tg.Client, _ int64, group *tg.InputChannel, from tg.InputPeerClass) error {
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		req := &tg.ChannelsReportSpamRequest{Channel: group, Participant: from}
		for _, id := range ids {
			req.ID = append(req.ID, int(id))
		}
		_, err := api.ChannelsReportSpam(ctx, req)
		return err
	})
}

// DeleteMessagesFrom implements model.MessageModerator. Telegram deletes a
// part at a time and tells whether to ask again; it sends this session no
// update of them, so they are taken out here.
func (s *Store) DeleteMessagesFrom(ctx context.Context, chat, sender int64) error {
	return s.moderate(ctx, chat, sender, mayDeleteAll, func(ctx context.Context, api *tg.Client, chat int64, group *tg.InputChannel, from tg.InputPeerClass) error {
		part := func() (int, error) {
			ctx, cancel := context.WithTimeout(ctx, requestTimeout)
			defer cancel()
			res, err := api.ChannelsDeleteParticipantHistory(ctx, &tg.ChannelsDeleteParticipantHistoryRequest{Channel: group, Participant: from})
			if err != nil {
				return 0, err
			}
			return res.Offset, nil
		}
		for {
			left, err := part()
			if err != nil {
				return err
			}
			if left <= 0 {
				break
			}
		}
		ids, err := s.messagesKeptFrom(ctx, chat, sender)
		if err != nil {
			return err
		}
		for batch := range slices.Chunk(ids, 100) {
			tops, err := s.deleteMessages(ctx, chat, batch)
			if err != nil {
				return err
			}
			s.replaceDeletedPreviews(ctx, tops)
			s.marksGone(chat, batch)
		}
		s.changed()
		return ifRoom(s.persistDialogs(ctx))
	})
}

// messagesKeptFrom are the messages of sender in chat that the cache or an
// open history has. Those kept after they were deleted are not among them.
func (s *Store) messagesKeptFrom(ctx context.Context, chat, sender int64) ([]int, error) {
	c := s.history
	var ids []int
	c.mu.Lock()
	cache := c.cache
	for _, shown := range append([]int64{chat}, c.threadsOf(chat)...) {
		if h := c.histories[shown]; h != nil {
			for _, m := range h.Messages {
				if m.SenderID == sender && !m.Deleted && m.Key.MessageID > 0 {
					ids = append(ids, int(m.Key.MessageID))
				}
			}
		}
	}
	c.mu.Unlock()
	if cache != nil {
		kept, err := cache.MessagesFrom(ctx, chat, sender)
		if err != nil {
			return nil, err
		}
		ids = append(ids, kept...)
	}
	slices.Sort(ids)
	return slices.Compact(ids), nil
}

func (s *Store) DeleteReactionsFrom(ctx context.Context, chat, sender int64) error {
	return s.moderate(ctx, chat, sender, mayDeleteAll, func(ctx context.Context, api *tg.Client, chat int64, group *tg.InputChannel, from tg.InputPeerClass) error {
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		peer := &tg.InputPeerChannel{ChannelID: group.ChannelID, AccessHash: group.AccessHash}
		if _, err := api.MessagesDeleteParticipantReactions(ctx, &tg.MessagesDeleteParticipantReactionsRequest{Peer: peer, Participant: from}); err != nil {
			return err
		}
		// A message does not tell whose its reactions are: those loaded are
		// asked for again. A failure leaves them for the next update.
		for batch := range slices.Chunk(s.reactedLoaded(chat), 100) {
			updates, err := api.MessagesGetMessagesReactions(ctx, &tg.MessagesGetMessagesReactionsRequest{Peer: peer, ID: batch})
			if err != nil || s.Handle(ctx, updates) != nil {
				break
			}
		}
		return nil
	})
}

// reactedLoaded are the messages of chat's open histories with reactions.
func (s *Store) reactedLoaded(chat int64) []int {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	var ids []int
	for _, shown := range append([]int64{chat}, c.threadsOf(chat)...) {
		if h := c.histories[shown]; h != nil {
			for _, m := range h.Messages {
				if len(m.Reactions) > 0 && !m.Deleted && m.Key.MessageID > 0 {
					ids = append(ids, int(m.Key.MessageID))
				}
			}
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func (s *Store) RestrictSender(ctx context.Context, chat int64, a model.ChannelPerson, next model.GroupRestrictions) error {
	may := func(r peerRights) bool { return r.Creator || r.Management&model.AdminBlock != 0 }
	return s.moderate(ctx, chat, a.Chat.ID, may, func(ctx context.Context, api *tg.Client, chat int64, group *tg.InputChannel, from tg.InputPeerClass) error {
		m, _ := s.managePeer(chat).management()
		if !m.CanRestrictSender(a) || a.Chat.ID == s.Me().ID {
			return model.ErrChatInaccessible
		}
		if a.Banned {
			return nil
		}
		r := model.GroupRestrictions{Flags: a.Restrictions.Flags | model.RestrictView}
		if next.Flags&model.RestrictView == 0 {
			var ok bool
			if r, ok = m.MergePermissions(a.Restrictions, next, true); !ok || m.Gigagroup {
				return model.ErrChatInaccessible
			}
		}
		ctx, cancel := context.WithTimeout(ctx, requestTimeout)
		defer cancel()
		if a.Admin {
			req := &tg.ChannelsEditAdminRequest{Channel: group, UserID: s.managePeer(a.Chat.ID).inputUser()}
			req.SetRank("")
			updates, err := api.ChannelsEditAdmin(ctx, req)
			if err = s.channelChanged(ctx, chat, updates, err); err != nil {
				return err
			}
		}
		updates, err := api.ChannelsEditBanned(ctx, &tg.ChannelsEditBannedRequest{Channel: group, Participant: from, BannedRights: telegramRestrictions(r)})
		if err = s.channelChanged(ctx, chat, updates, err); err != nil {
			return err
		}
		s.bumpManagement(chat)
		return nil
	})
}

var _ model.RestrictionRestorer = (*Store)(nil)

// RestoreRestrictions implements model.RestrictionRestorer, as Telegram
// Desktop's RestorePermissions: only over what this account gave, asked for
// just before.
func (s *Store) RestoreRestrictions(ctx context.Context, chat int64, before model.ChannelPerson, applied model.GroupRestrictions) error {
	chat = s.realChat(chat)
	from := s.managePeer(before.Chat.ID)
	m, ok := s.managePeer(chat).management()
	if !ok || m.Kind == model.BasicGroup || !m.Can(model.AdminBlock) || from.ID == 0 || from.Rights.Self || !before.Restorable(applied) {
		return model.ErrChatInaccessible
	}
	banned := applied.Flags&model.RestrictView != 0
	if !banned {
		// What was asked for went with what the switches do not show.
		if applied, ok = m.MergePermissions(before.Restrictions, applied, true); !ok {
			return model.ErrChatInaccessible
		}
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	group := &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	var now model.GroupRestrictions
	own := false
	res, err := api.ChannelsGetParticipant(ctx, &tg.ChannelsGetParticipantRequest{Channel: group, Participant: from.input()})
	switch {
	case tgerr.Is(err, "USER_NOT_PARTICIPANT"):
	case err != nil:
		return err
	default:
		s.rememberPeers(res.Users, res.Chats)
		if x, ok := res.Participant.(*tg.ChannelParticipantBanned); ok {
			now, own = groupRestrictions(x.BannedRights), x.KickedBy == s.Me().ID
		}
	}
	// A ban is told back with all that it forbids.
	if !own || banned != (now.Flags&model.RestrictView != 0) || !banned && !now.Same(applied) {
		return model.ErrRestrictionsChanged
	}
	r := before.Restrictions
	if r.Until != 0 && int64(r.Until) <= time.Now().Unix() {
		r = model.GroupRestrictions{}
	}
	updates, err := api.ChannelsEditBanned(ctx, &tg.ChannelsEditBannedRequest{Channel: group, Participant: from.input(), BannedRights: telegramRestrictions(r)})
	if err = s.channelChanged(ctx, chat, updates, err); err != nil {
		return err
	}
	s.bumpManagement(chat)
	return nil
}
