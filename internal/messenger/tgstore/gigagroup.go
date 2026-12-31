// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func setGigagroupOffer(m *model.ChannelManage, ch *tg.Channel, f *tg.ChannelFull) {
	// Both counts are optional. Prefer the full snapshot when present.
	m.Members = f.ParticipantsCount
	if _, present := f.GetParticipantsCount(); !present && m.Members == 0 {
		m.Members = ch.ParticipantsCount
	}
	m.SuggestGigagroup = slices.Contains(f.PendingSuggestions, "convert_to_gigagroup") ||
		slices.Contains(f.PendingSuggestions, "CONVERT_GIGAGROUP")
}

// Check ownership and size against the same fresh response. A missing or
// partial peer must not authorize an irreversible change using cached rights.
func (s *Store) gigagroupState(ctx context.Context, api *tg.Client, id int64, input *tg.InputChannel) (model.ChannelManage, error) {
	res, err := api.ChannelsGetFullChannel(ctx, input)
	if err != nil {
		return model.ChannelManage{}, err
	}
	f, ok := res.FullChat.(*tg.ChannelFull)
	if !ok || f.ID != input.ChannelID {
		return model.ChannelManage{}, model.ErrChatInaccessible
	}
	s.rememberPeers(res.Users, res.Chats)
	for _, raw := range res.Chats {
		ch, ok := raw.(*tg.Channel)
		if !ok || ch.ID != f.ID || ch.Min || !ch.Megagroup || ch.Broadcast || ch.Monoforum || ch.Left || !ch.Creator {
			continue
		}
		m, ok := s.managePeer(id).management()
		if !ok || !m.Creator || m.Kind != model.Supergroup {
			break
		}
		m.Limits = s.manageLimits()
		setGigagroupOffer(&m, ch, f)
		return m, nil
	}
	return model.ChannelManage{}, model.ErrChatInaccessible
}

// ConvertToGigagroup keeps the peer, history and draft. A conversion from
// another device or a lost RPC reply is resolved by reading the same peer.
func (s *Store) ConvertToGigagroup(ctx context.Context, id int64) error {
	s.migrationMu.Lock()
	defer s.migrationMu.Unlock()
	m, ok := s.managePeer(id).management()
	if !ok || m.Kind != model.Supergroup || !m.Creator {
		return model.ErrChatInaccessible
	}
	if m.Gigagroup {
		return nil
	}
	ctx, api, p, _, done, err := s.peerOperation(ctx, id)
	if err != nil {
		return err
	}
	defer done()
	input := &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
	current, err := s.gigagroupState(ctx, api, id, input)
	if err != nil {
		return err
	}
	if !current.Gigagroup {
		if !current.CanConvertToGigagroup() {
			return model.ErrGroupTooSmall
		}
		updates, callErr := api.ChannelsConvertToGigagroup(ctx, input)
		err = s.channelChanged(ctx, id, updates, callErr)
		if !s.managePeer(id).Rights.Gigagroup {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			check, readErr := s.gigagroupState(ctx, api, id, input)
			if !check.Gigagroup {
				if err != nil {
					return err
				}
				if readErr != nil {
					return readErr
				}
				return model.ErrChatInaccessible
			}
		}
	}
	s.bumpManagement(id)
	s.keepLater()
	s.changed()
	return nil
}
