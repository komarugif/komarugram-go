// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
)

func (s *Store) Membership(chat int64) model.ChatMembership {
	s.history.mu.Lock()
	p, ok := s.history.peers[chat]
	s.history.mu.Unlock()
	return model.ChatMembership{
		Known: ok && p.Rights.Known && (p.Kind == "channel" || p.Kind == "chat"), Left: p.Rights.Left, Creator: p.Rights.Creator, Broadcast: p.Rights.Broadcast,
		InNews: p.Rights.InNews, Channel: p.Kind == "channel", Request: p.Rights.JoinRequest && !p.Rights.Creator && !p.Rights.Broadcast,
	}
}

// joinError words Telegram's refusals of a join, as Telegram Desktop does.
func joinError(err error) error {
	switch {
	case tgerr.Is(err, "INVITE_REQUEST_SENT"):
		return model.ErrJoinRequested
	case tgerr.Is(err, "USERS_TOO_MUCH"):
		return model.ErrJoinFull
	case tgerr.Is(err, "CHANNEL_PRIVATE", "CHANNEL_PUBLIC_GROUP_NA", "USER_BANNED_IN_CHANNEL"):
		return model.ErrChatInaccessible
	}
	return err
}

func (s *Store) JoinChat(ctx context.Context, chat int64) error {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	if (peer.Kind != "channel" && peer.Kind != "chat") || !peer.Rights.Known {
		return errors.New("channel is unavailable")
	}
	if !peer.Rights.Left {
		return nil
	}
	if peer.Kind == "chat" {
		res, err := api.MessagesAddChatUser(ctx, &tg.MessagesAddChatUserRequest{ChatID: peer.ID, UserID: &tg.InputUserSelf{}})
		if err != nil && !tgerr.Is(err, "USER_ALREADY_PARTICIPANT") {
			return joinError(err)
		}
		if err == nil {
			if len(res.MissingInvitees) > 0 {
				return model.ErrChatInaccessible
			}
			_ = s.Handle(ctx, res.Updates)
		}
		s.setMembership(ctx, chat, false, false)
		return nil
	}
	return s.joinChannel(ctx, api, chat, peer, false)
}

// SetNewsMembership changes news-only participation without creating a chat dialog.
func (s *Store) SetNewsMembership(ctx context.Context, chat int64, add bool) error {
	if !s.NewsAvailable() {
		return model.ErrChatInaccessible
	}
	if !add {
		// leaveChannel also ends ordinary subscriptions. Recheck in case the
		// channel moved to Chats on another device while the menu was open.
		if err := s.refreshPermissions(ctx, chat, true); err != nil {
			return err
		}
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	r := peer.Rights
	if peer.Kind != "channel" || !r.Known || !r.Broadcast || !r.Left || r.Creator {
		return model.ErrChatInaccessible
	}
	if r.InNews == add {
		return nil
	}
	if add {
		return s.joinChannel(ctx, api, chat, peer, true)
	}
	updates, err := api.ChannelsLeaveChannel(ctx, &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash})
	if err != nil {
		return err
	}
	_ = s.Handle(ctx, updates)
	s.setMembership(ctx, chat, true, false)
	return nil
}

// MoveChatToNews moves a joined broadcast channel's subscription into
// News (channels.editChannelNews): its dialog leaves the chat list, and
// its posts stay in the Added feed. Telegram for Android uses the same
// call for this direction; Telegram Desktop's channel menu calls it
// "Remove from Chats".
func (s *Store) MoveChatToNews(ctx context.Context, chat int64) error {
	if !s.NewsAvailable() {
		return model.ErrChatInaccessible
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	r := peer.Rights
	if peer.Kind != "channel" || !r.Known || !r.Broadcast || r.Left || r.Creator || r.InNews {
		return model.ErrChatInaccessible
	}
	updates, err := api.ChannelsEditChannelNews(ctx, &tg.ChannelsEditChannelNewsRequest{
		Channel: &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash},
		News:    true,
	})
	if err != nil {
		return err
	}
	_ = s.Handle(ctx, updates)
	// The answer can carry the channel still saying it is in Chats; its
	// word of the move is the request's own: news-only is left and in the
	// news at once.
	s.setMembership(ctx, chat, true, true)
	return nil
}

func (s *Store) joinChannel(ctx context.Context, api *tg.Client, chat int64, peer peerRecord, forNews bool) error {
	result, err := api.ChannelsJoinChannel(ctx, &tg.ChannelsJoinChannelRequest{
		ForNews: forNews, Channel: &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash},
	})
	if tgerr.Is(err, "USER_ALREADY_PARTICIPANT") {
		if forNews || peer.Rights.InNews {
			if refreshErr := s.refreshPermissions(ctx, chat, true); refreshErr != nil {
				return refreshErr
			}
			m := s.Membership(chat)
			if !m.Known || m.Left && !(forNews && m.InNews) {
				return err
			}
			s.setMembership(ctx, chat, m.Left, m.InNews)
			return nil
		}
		s.setMembership(ctx, chat, false, false)
		return nil
	}
	if err != nil {
		return joinError(err)
	}
	joined, ok := result.(*tg.MessagesChatInviteJoinResultOk)
	if !ok {
		return model.ErrJoinVerification
	}
	// The RPC succeeded: a local cache failure must not invite another join.
	_ = s.Handle(ctx, joined.Updates)
	s.setMembership(ctx, chat, forNews, forNews)
	return nil
}

func (s *Store) PrepareLeave(ctx context.Context, chat int64) (model.LeavePlan, error) {
	// Refresh creator status before deciding whether the ownership warning is needed.
	if err := s.refreshPermissions(ctx, chat, true); err != nil {
		return model.LeavePlan{}, err
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return model.LeavePlan{}, err
	}
	defer done()
	if !peer.Rights.Known || peer.Rights.Left || (peer.Kind != "chat" && peer.Kind != "channel") {
		return model.LeavePlan{}, errors.New("not a member of this chat")
	}
	plan := model.LeavePlan{ChatID: chat, Creator: peer.Rights.Creator, BasicGroup: peer.Kind == "chat"}
	if !plan.Creator {
		return plan, nil
	}
	user, err := api.MessagesGetFutureChatCreatorAfterLeave(ctx, peer.input())
	if err != nil {
		// Telegram documents RPC errors as permission to use the ordinary leave flow.
		// Transport failures are not such a response and must not hide the warning.
		if _, rpc := tgerr.As(err); rpc {
			return plan, nil
		}
		return model.LeavePlan{}, err
	}
	if u, ok := user.(*tg.User); ok && !u.Deleted {
		plan.SuccessorID, plan.SuccessorName = u.ID, personName(u)
	} else {
		return model.LeavePlan{}, errors.New("Telegram did not identify the future owner")
	}
	return plan, nil
}

func (s *Store) LeaveChat(ctx context.Context, chat int64, confirmed model.LeavePlan) error {
	// A modal may have been open while another device changed ownership.
	current, err := s.PrepareLeave(ctx, chat)
	if err != nil {
		return err
	}
	if confirmed.ChatID != chat || current.Creator != confirmed.Creator || current.BasicGroup != confirmed.BasicGroup || current.SuccessorID != confirmed.SuccessorID {
		return model.ErrLeavePlanChanged
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	var result tg.UpdatesClass
	switch peer.Kind {
	case "channel":
		result, err = api.ChannelsLeaveChannel(ctx, &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash})
	case "chat":
		result, err = api.MessagesDeleteChatUser(ctx, &tg.MessagesDeleteChatUserRequest{ChatID: peer.ID, UserID: &tg.InputUserSelf{}})
	default:
		return errors.New("not a group or channel")
	}
	if tgerr.Is(err, "USER_CREATOR") {
		return model.ErrOwnerCannotLeave
	}
	if err != nil {
		return err
	}
	_ = s.Handle(ctx, result)
	s.setMembership(ctx, chat, true, false)
	return nil
}

// setMembership updates the local list only after server acceptance. History stays cached.
func (s *Store) setMembership(ctx context.Context, chat int64, left, inNews bool) {
	s.history.mu.Lock()
	peer := s.history.peers[chat]
	peer.Rights.Left, peer.Rights.InNews = left, inNews
	peer.Rights.Muted = left || peer.Rights.Broadcast && !peer.Rights.Post
	s.history.setPeer(chat, peer)
	added := peer.withMetadata(model.Chat{ID: chat})
	if h := s.history.histories[chat]; h != nil && !h.HasNewer {
		if items := lastAlbum(h.Messages); items != nil {
			added.Last, added.LastTime = albumPreview(items, added.Kind == model.KindGroup), items[len(items)-1].Date
		}
	}
	s.history.mu.Unlock()
	s.publish(func() {
		if left {
			s.journal.removed(s.chats, chat)
			s.chats = slices.DeleteFunc(slices.Clone(s.chats), func(c model.Chat) bool { return c.ID == chat })
			return
		}
		for i, c := range s.chats {
			if c.ID == chat {
				s.chats = slices.Clone(s.chats)
				s.chats[i] = peer.withMetadata(c)
				return
			}
		}
		s.journal.chat(added, model.JournalChatNew, true)
		s.chats = append(slices.Clone(s.chats), added)
		model.SortChats(s.chats)
	})
	_ = s.persistDialogs(ctx)
}
