// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func managedReactions(f *tg.ChannelFull, maximum int) model.AllowedReactions {
	a := model.AllowedReactions{Limit: f.ReactionsLimit, Paid: f.PaidReactionsAvailable}
	if a.Limit <= 0 {
		a.Limit = maximum
	}
	switch r := f.AvailableReactions.(type) {
	case *tg.ChatReactionsAll:
		a.Enabled, a.All = true, true
	case *tg.ChatReactionsSome:
		a.Enabled = true
		for _, raw := range r.Reactions {
			if v, ok := convertReaction(raw); ok {
				if v.Paid {
					a.Paid = true
				} else {
					a.Selected = append(a.Selected, v)
				}
			}
		}
	}
	return a
}

func (s *Store) AllowedReactions(ctx context.Context, id int64) (a model.AllowedReactions, err error) {
	if !s.canEditChannel(id, model.AdminInfo) {
		return a, model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return a, err
	}
	defer done()
	var data *tg.MessagesChatFull
	if p.Kind == "chat" {
		data, err = api.MessagesGetFullChat(ctx, p.ID)
	} else {
		data, err = api.ChannelsGetFullChannel(ctx, &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash})
	}
	if err != nil {
		return a, err
	}
	s.rememberPeers(data.Users, data.Chats)
	if !s.canEditChannel(id, model.AdminInfo) {
		return a, model.ErrChatInaccessible
	}
	switch f := data.FullChat.(type) {
	case *tg.ChatFull:
		a = basicReactions(f, s.manageLimits().ReactionMax)
	case *tg.ChannelFull:
		a = managedReactions(f, s.manageLimits().ReactionMax)
		if !p.Rights.Broadcast {
			s.history.rememberGroupInfo(id, f)
			a.Paid = false
		}
	default:
		return a, model.ErrChatInaccessible
	}
	res, err := api.MessagesGetAvailableReactions(ctx, 0)
	if err != nil {
		return a, err
	}
	if list, ok := res.(*tg.MessagesAvailableReactions); ok {
		for _, item := range list.Reactions {
			if !item.Inactive {
				a.Standard = append(a.Standard, model.Reaction{Emoji: item.Reaction})
			}
		}
	}
	if a.All && p.Rights.Broadcast {
		a.Selected = slices.Clone(a.Standard)
	}
	return a, nil
}

func allowedRequest(peer tg.InputPeerClass, a model.AllowedReactions, group bool) *tg.MessagesSetChatAvailableReactionsRequest {
	r := &tg.MessagesSetChatAvailableReactionsRequest{Peer: peer}
	if !group {
		r.SetReactionsLimit(a.Limit)
		r.SetPaidEnabled(a.Enabled && a.Paid)
	}
	switch {
	case !a.Enabled:
		r.AvailableReactions = &tg.ChatReactionsNone{}
	case group && a.All:
		r.AvailableReactions = &tg.ChatReactionsAll{AllowCustom: true}
	case !group && a.OnlyStandard() && !a.Paid:
		r.AvailableReactions = &tg.ChatReactionsAll{}
	default:
		some := &tg.ChatReactionsSome{}
		for _, v := range a.Selected {
			some.Reactions = append(some.Reactions, inputReaction(v))
		}
		if a.Paid {
			some.Reactions = append(some.Reactions, &tg.ReactionPaid{})
		}
		r.AvailableReactions = some
	}
	return r
}

func (s *Store) SetAllowedReactions(ctx context.Context, id int64, a model.AllowedReactions) error {
	if !s.canEditChannel(id, model.AdminInfo) {
		return model.ErrChatInaccessible
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	group := !p.Rights.Broadcast
	if group && (a.Paid || slices.ContainsFunc(a.Selected, func(r model.Reaction) bool { return r.Paid })) {
		return model.ErrChatInaccessible
	}
	if n := a.CustomCount(); !group && n > 0 && a.Enabled {
		if err = requireChannelLevel(ctx, api, p, n); err != nil {
			return err
		}
	}
	updates, err := api.MessagesSetChatAvailableReactions(ctx, allowedRequest(p.input(), a, group))
	if tgerr.Is(err, "REACTION_INVALID") {
		return model.ErrReactionInvalid
	}
	if err = s.channelChanged(ctx, id, updates, err); err != nil {
		return err
	}
	s.reactions.mu.Lock()
	delete(s.reactions.chats, id)
	s.reactions.mu.Unlock()
	return nil
}
