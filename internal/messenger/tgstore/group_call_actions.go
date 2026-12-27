// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// CallSession implements model.GroupCalls: no way into a call yet.
func (s *Store) CallSession() model.CallSession { return nil }

// callAction sends a request about the call of chat, and takes the updates it
// brings.
func (s *Store) callAction(ctx context.Context, chat int64, do func(context.Context, *tg.Client, *tg.InputGroupCall) (tg.UpdatesClass, error)) error {
	ctx, api, input, done, err := s.callOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	updates, err := do(ctx, api, &input)
	if err != nil {
		return s.callError(chat, input.ID, err)
	}
	return s.Handle(ctx, updates)
}

func (s *Store) RemindOfCall(ctx context.Context, chat int64, on bool) error {
	return s.callAction(ctx, chat, func(ctx context.Context, api *tg.Client, call *tg.InputGroupCall) (tg.UpdatesClass, error) {
		return api.PhoneToggleGroupCallStartSubscription(ctx, &tg.PhoneToggleGroupCallStartSubscriptionRequest{Call: call, Subscribed: on})
	})
}

func (s *Store) EditCallMember(ctx context.Context, chat, member int64, edit model.CallEdit) error {
	return s.callAction(ctx, chat, func(ctx context.Context, api *tg.Client, call *tg.InputGroupCall) (tg.UpdatesClass, error) {
		req := &tg.PhoneEditGroupCallParticipantRequest{Call: call, Participant: s.managePeer(member).input()}
		if edit.Muted != nil {
			req.SetMuted(*edit.Muted)
		}
		if edit.Volume != nil {
			req.SetVolume(min(max(*edit.Volume, 1), model.CallVolumeMost))
		}
		if edit.Hand != nil {
			req.SetRaiseHand(*edit.Hand)
		}
		return api.PhoneEditGroupCallParticipant(ctx, req)
	})
}

func (s *Store) RemoveCallMember(ctx context.Context, chat, member int64) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	who := s.managePeer(member)
	var updates tg.UpdatesClass
	if p.Kind == "channel" {
		updates, err = api.ChannelsEditBanned(ctx, &tg.ChannelsEditBannedRequest{
			Channel: &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}, Participant: who.input(),
			BannedRights: tg.ChatBannedRights{ViewMessages: true},
		})
	} else {
		updates, err = api.MessagesDeleteChatUser(ctx, &tg.MessagesDeleteChatUserRequest{ChatID: p.ID, UserID: who.inputUser()})
	}
	if err != nil {
		return err
	}
	return s.Handle(ctx, updates)
}

func (s *Store) EndCall(ctx context.Context, chat int64) error {
	return s.callAction(ctx, chat, func(ctx context.Context, api *tg.Client, call *tg.InputGroupCall) (tg.UpdatesClass, error) {
		return api.PhoneDiscardGroupCall(ctx, call)
	})
}
