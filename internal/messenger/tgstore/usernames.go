// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

var (
	_ model.ChatUsernameManager = (*Store)(nil)
	_ model.UsernameLinker      = (*Store)(nil)
)

// usernameError words Telegram's refusals of a username change, as Telegram
// Desktop's does: the limit of the active ones.
func usernameError(err error) error {
	if tgerr.Is(err, "USERNAMES_ACTIVE_TOO_MUCH") {
		return model.ErrUsernamesTooMany
	}
	return err
}

// ToggleChatUsername implements model.ChatUsernameManager: username of chat
// becomes active or not. Telegram tells the change of a channel itself over
// the connection, as an update the peers take.
func (s *Store) ToggleChatUsername(ctx context.Context, chat int64, username string, active bool) error {
	return s.changeUsernames(ctx, chat, func(ctx context.Context, api *tg.Client, peer tg.InputPeerClass) error {
		var err error
		switch p := peer.(type) {
		case *tg.InputPeerSelf:
			_, err = api.AccountToggleUsername(ctx, &tg.AccountToggleUsernameRequest{Username: username, Active: active})
		case *tg.InputPeerUser:
			_, err = api.BotsToggleUsername(ctx, &tg.BotsToggleUsernameRequest{Bot: &tg.InputUser{UserID: p.UserID, AccessHash: p.AccessHash}, Username: username, Active: active})
		case *tg.InputPeerChannel:
			_, err = api.ChannelsToggleUsername(ctx, &tg.ChannelsToggleUsernameRequest{Channel: &tg.InputChannel{ChannelID: p.ChannelID, AccessHash: p.AccessHash}, Username: username, Active: active})
		}
		return err
	})
}

// ReorderChatUsernames implements model.ChatUsernameManager: chat's active
// usernames take the order given.
func (s *Store) ReorderChatUsernames(ctx context.Context, chat int64, order []string) error {
	return s.changeUsernames(ctx, chat, func(ctx context.Context, api *tg.Client, peer tg.InputPeerClass) error {
		var err error
		switch p := peer.(type) {
		case *tg.InputPeerSelf:
			_, err = api.AccountReorderUsernames(ctx, order)
		case *tg.InputPeerUser:
			_, err = api.BotsReorderUsernames(ctx, &tg.BotsReorderUsernamesRequest{Bot: &tg.InputUser{UserID: p.UserID, AccessHash: p.AccessHash}, Order: order})
		case *tg.InputPeerChannel:
			_, err = api.ChannelsReorderUsernames(ctx, &tg.ChannelsReorderUsernamesRequest{Channel: &tg.InputChannel{ChannelID: p.ChannelID, AccessHash: p.AccessHash}, Order: order})
		}
		return err
	})
}

// changeUsernames changes the usernames of the account, a bot of its or a
// channel it owns by do, and forgets the profile kept of it.
func (s *Store) changeUsernames(ctx context.Context, chat int64, do func(context.Context, *tg.Client, tg.InputPeerClass) error) error {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	input, err := s.usernameHolder(chat, peer)
	if err != nil {
		return err
	}
	if err := do(ctx, api, input); err != nil {
		return usernameError(err)
	}
	s.usernamesChanged(ctx, api, chat)
	return nil
}

// usernameHolder is chat as the requests about its usernames name it.
// Whether a bot is the account's own Telegram decides.
func (s *Store) usernameHolder(chat int64, peer peerRecord) (tg.InputPeerClass, error) {
	switch {
	case chat == s.Me().ID:
		return &tg.InputPeerSelf{}, nil
	case peer.Kind == "user" && peer.Rights.Bot:
		return &tg.InputPeerUser{UserID: peer.ID, AccessHash: peer.Hash}, nil
	case peer.Kind != "channel":
		return nil, errors.New("the chat has no usernames to manage")
	case !peer.Rights.Creator:
		return nil, errors.New("only the channel owner can manage its usernames")
	}
	return &tg.InputPeerChannel{ChannelID: peer.ID, AccessHash: peer.Hash}, nil
}

// usernamesChanged forgets what was kept of the profiles of chats, and asks
// for the account's own usernames when it is one of them.
func (s *Store) usernamesChanged(ctx context.Context, api *tg.Client, chats ...int64) {
	cache := s.historyCache()
	for _, chat := range chats {
		s.fullChannels.drop(chat)
		if cache != nil {
			_ = cache.DeleteKey(ctx, profileKey(chat))
		}
		if chat != s.Me().ID {
			continue
		}
		users, err := api.UsersGetUsers(ctx, []tg.InputUserClass{&tg.InputUserSelf{}})
		if err != nil {
			// Told at the next start.
			continue
		}
		s.rememberPeers(users, nil)
		for _, raw := range users {
			if u, ok := raw.(*tg.User); ok && u.Self {
				s.setOwnUsernames(u)
			}
		}
	}
	s.changed()
}

// setOwnUsernames takes the account's usernames as Telegram has them.
func (s *Store) setOwnUsernames(u *tg.User) {
	if u.ID == s.Me().ID {
		s.publish(func() { s.me.Username, s.me.EditableUsername = userUsername(u), editableUsername(u) })
	}
}

// UsernameTargets implements model.UsernameLinker.
func (s *Store) UsernameTargets(ctx context.Context) ([]model.UsernameTarget, error) {
	// Any peer stands for the connection: the account is always known.
	ctx, api, _, _, done, err := s.peerOperation(ctx, s.Me().ID)
	if err != nil {
		return nil, err
	}
	defer done()
	list, err := api.ChannelsGetAdminedPublicChannels(ctx, &tg.ChannelsGetAdminedPublicChannelsRequest{})
	if err != nil {
		return nil, err
	}
	bots, err := api.BotsGetAdminedBots(ctx)
	if err != nil {
		return nil, err
	}
	s.rememberPeers(bots, list.GetChats())
	var out []model.UsernameTarget
	for _, raw := range list.GetChats() {
		if ch, ok := raw.(*tg.Channel); ok && !ch.Monoforum {
			out = append(out, model.UsernameTarget{Chat: s.usernameChat(peerID(&tg.PeerChannel{ChannelID: ch.ID})), Username: channelUsername(ch)})
		}
	}
	for _, raw := range bots {
		if u, ok := raw.(*tg.User); ok && u.BotCanEdit && !u.Deleted {
			out = append(out, model.UsernameTarget{Chat: s.usernameChat(u.ID), Username: userUsername(u)})
		}
	}
	return out, nil
}

// usernameChat is the chat id as the links of usernames show it.
func (s *Store) usernameChat(id int64) model.Chat {
	c := s.personChat(id)
	if s.managePeer(id).Rights.Bot {
		c.Kind = model.KindBot
	}
	return c
}

// LinkUsername implements model.UsernameLinker by fragment.assignUsername.
// Where Telegram answers with what the wallet has to send first, as it does
// for a bot whose fee was not paid, nothing is sent.
func (s *Store) LinkUsername(ctx context.Context, username string, chat int64) error {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	input, err := s.usernameHolder(chat, peer)
	if err != nil {
		return err
	}
	// Whom the name leaves is asked first: afterwards it is not told.
	changed := []int64{chat}
	if info, err := api.FragmentGetCollectibleInfo(ctx, &tg.InputCollectibleUsername{Username: username}); err == nil {
		if from, ok := info.GetAssignedTo(); ok && peerID(from) != chat {
			changed = append(changed, peerID(from))
		}
	}
	request := &tg.FragmentAssignUsernameRequest{Username: username}
	request.SetPeer(input)
	result, err := api.FragmentAssignUsername(ctx, request)
	switch {
	case tgerr.Is(err, "COLLECTIBLE_NFT_NOT_OWNED"):
		return model.ErrUsernameNotOwned
	case tgerr.Is(err, "WALLET_UNAVAILABLE"):
		return model.ErrUsernameNoWallet
	case err != nil:
		return usernameError(err)
	}
	if _, ok := result.(*tg.FragmentAssignUsernameResultAssigned); !ok {
		return model.ErrUsernameFee
	}
	s.usernamesChanged(ctx, api, changed...)
	return nil
}

// ownWalletAddress is the address of the account's wallet in Telegram, asked
// for while Money was not opened; empty without a wallet.
func (s *Store) ownWalletAddress(ctx context.Context, api *tg.Client) string {
	if !s.Wallet().Available {
		return ""
	}
	if address := s.WalletAccount().Address; address != "" {
		return address
	}
	state, err := api.WalletGetState(ctx)
	if w, ok := state.(*tg.WalletState); ok && err == nil {
		return w.Address
	}
	return ""
}
