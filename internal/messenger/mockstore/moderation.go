// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

var _ model.MessageModerator = (*Store)(nil)

// moderatedGroup is the group chat is, or is a topic of.
func moderatedGroup(chat int64) int64 {
	if chat <= forumThreadBase {
		return (forumThreadBase - chat) / 1000
	}
	return chat
}

func (s *Store) Moderation(chat int64, msgs []model.Message) model.Moderation {
	group, err := s.ChannelManage(context.Background(), moderatedGroup(chat))
	if err != nil || group.Kind != model.Supergroup {
		return model.Moderation{}
	}
	out := model.Moderation{DeleteAll: group.Can(model.AdminDeletePosts), Restrict: group.Can(model.AdminBlock), Group: group}
	for _, m := range msgs {
		if m.Local() || m.Outgoing || m.Post || m.SenderID == 0 || m.SenderID == group.Discussion.Chat.ID || m.SenderID == s.me.ID {
			return model.Moderation{}
		}
		if !slices.ContainsFunc(out.Senders, func(c model.Chat) bool { return c.ID == m.SenderID }) {
			out.Senders = append(out.Senders, model.Chat{ID: m.SenderID, Kind: model.KindUser, Title: m.SenderName})
		}
	}
	return out
}

// ModeratedSender puts the sender on the group's roster: those who write in
// the demo's groups are made up apart from it.
func (s *Store) ModeratedSender(ctx context.Context, m model.Message) (model.ChannelPerson, error) {
	id := moderatedGroup(m.Key.ChatID)
	if _, err := s.ChannelManage(ctx, id); err != nil {
		return model.ChannelPerson{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	s.initRoster(state)
	for _, p := range state.roster {
		if p.Chat.ID == m.SenderID {
			return p, ctx.Err()
		}
	}
	p := model.ChannelPerson{Member: true, Chat: model.Chat{ID: m.SenderID, Kind: model.KindUser, Title: m.SenderName}}
	state.roster = append(state.roster, p)
	return p, ctx.Err()
}

// eachFrom calls f with the histories of the group, its topics' too, that
// have messages of sender. The caller holds s.mu.
func (s *Store) eachFrom(chat, sender int64, f func(chat int64, h model.History)) {
	group := moderatedGroup(chat)
	for id, h := range s.histories {
		if moderatedGroup(id) == group && slices.ContainsFunc(h.Messages, func(m model.Message) bool { return m.SenderID == sender }) {
			f(id, h)
		}
	}
}

func (s *Store) MessagesFrom(ctx context.Context, chat, sender int64) (n int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.eachFrom(chat, sender, func(_ int64, h model.History) {
		for _, m := range h.Messages {
			if m.SenderID == sender {
				n++
			}
		}
	})
	return n, ctx.Err()
}

func (s *Store) ReportSender(ctx context.Context, _, _ int64, _ []model.MessageID) error {
	return ctx.Err()
}

func (s *Store) DeleteMessagesFrom(ctx context.Context, chat, sender int64) error {
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.erased == nil {
		s.erased = map[model.MessageKey]bool{}
	}
	s.eachFrom(chat, sender, func(id int64, h model.History) {
		h.Messages = slices.DeleteFunc(slices.Clone(h.Messages), func(m model.Message) bool {
			if m.SenderID == sender {
				s.erased[m.Key] = true
			}
			return m.SenderID == sender
		})
		h.Revision++
		s.histories[id] = h
		s.setLast(id, h.Messages)
	})
	return ctx.Err()
}

// DeleteReactionsFrom takes one of each reaction the account did not choose:
// the demo does not keep whose they are.
func (s *Store) DeleteReactionsFrom(ctx context.Context, chat, sender int64) error {
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.eachFrom(chat, sender, func(id int64, h model.History) {
		h.Messages = slices.Clone(h.Messages)
		for i := range h.Messages {
			m := &h.Messages[i]
			if len(m.Reactions) == 0 {
				continue
			}
			m.Reactions = slices.Clone(m.Reactions)
			for j := range m.Reactions {
				if !m.Reactions[j].Chosen {
					m.Reactions[j].Count--
				}
			}
			m.Reactions = slices.DeleteFunc(m.Reactions, func(r model.Reaction) bool { return r.Count <= 0 })
			m.ContentRevision++
		}
		h.Revision++
		s.histories[id] = h
	})
	return ctx.Err()
}

func (s *Store) RestrictSender(ctx context.Context, chat int64, a model.ChannelPerson, r model.GroupRestrictions) error {
	id := moderatedGroup(chat)
	if a.Banned {
		return nil
	}
	if a.Admin {
		if err := s.ChangePerson(ctx, id, a, model.RemoveAdmin, 0); err != nil {
			return err
		}
		a.Admin, a.Rights, a.Rank = false, 0, ""
	}
	if r.Flags&model.RestrictView != 0 {
		return s.ChangePerson(ctx, id, a, model.BanSubscriber, 0)
	}
	return s.SetMemberRestrictions(ctx, id, a, r)
}

var _ model.RestrictionRestorer = (*Store)(nil)

func (s *Store) RestoreRestrictions(ctx context.Context, chat int64, before model.ChannelPerson, applied model.GroupRestrictions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[moderatedGroup(chat)]
	if state == nil || !state.Can(model.AdminBlock) {
		return model.ErrChatInaccessible
	}
	for i := range state.roster {
		p := &state.roster[i]
		if p.Chat.ID != before.Chat.ID {
			continue
		}
		if banned := applied.Flags&model.RestrictView != 0; p.Banned != banned || !banned && !p.Restrictions.Same(applied) {
			return model.ErrRestrictionsChanged
		}
		if p.Banned {
			state.Kicked--
		}
		if p.Restricted {
			state.Restricted--
		}
		p.Banned, p.Restrictions, p.Restricted, p.By = false, before.Restrictions, before.Restricted, before.By
		if p.Restricted {
			state.Restricted++
		}
		return nil
	}
	return model.ErrRestrictionsChanged
}
