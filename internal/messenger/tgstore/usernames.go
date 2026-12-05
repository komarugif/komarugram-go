// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

var _ model.ChatUsernameManager = (*Store)(nil)

// usernameError words Telegram's refusals of a username change, as Telegram
// Desktop's does: the limit of the active ones.
func usernameError(err error) error {
	if tgerr.Is(err, "USERNAMES_ACTIVE_TOO_MUCH") {
		return model.ErrUsernamesTooMany
	}
	return err
}

// ToggleChatUsername implements model.ChatUsernameManager: username of chat
// becomes active or not, as channels.toggleUsername does. Telegram tells the
// change itself over the connection, as an update the peers take.
func (s *Store) ToggleChatUsername(ctx context.Context, chat int64, username string, active bool) error {
	err := s.changeUsernames(ctx, chat, func(api *tg.Client, channel *tg.InputChannel) error {
		_, e := api.ChannelsToggleUsername(ctx, &tg.ChannelsToggleUsernameRequest{
			Channel:  channel,
			Username: username,
			Active:   active,
		})
		return e
	})
	return usernameError(err)
}

// ReorderChatUsernames implements model.ChatUsernameManager: chat's active
// usernames take the order given, as channels.reorderUsernames does.
func (s *Store) ReorderChatUsernames(ctx context.Context, chat int64, order []string) error {
	err := s.changeUsernames(ctx, chat, func(api *tg.Client, channel *tg.InputChannel) error {
		_, e := api.ChannelsReorderUsernames(ctx, &tg.ChannelsReorderUsernamesRequest{
			Channel: channel,
			Order:   order,
		})
		return e
	})
	return usernameError(err)
}

// changeUsernames asks Telegram of chat, a channel whose info the account
// may change — its creator, or an admin with the right to, as Telegram
// Desktop's Links order has it — what do does of it. The profile the info
// shows is dropped from the cache, so the next one comes from Telegram with
// the usernames as they are now.
func (s *Store) changeUsernames(ctx context.Context, chat int64, do func(api *tg.Client, channel *tg.InputChannel) error) error {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if peer.Kind != "channel" {
		return errors.New("the chat is not a channel")
	}
	if !peer.Rights.Creator && !peer.Rights.ChangeInfo {
		return errors.New("the account cannot edit the channel")
	}
	if err := do(api, &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash}); err != nil {
		return err
	}
	if cache := s.historyCache(); cache != nil {
		_ = cache.DeleteKey(ctx, profileKey(chat))
	}
	s.changed()
	return nil
}
