// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestWelcomeEmpty(t *testing.T) {
	s, id := managedStore(t, &tg.Channel{ID: 33, Megagroup: true, Creator: true, AccessHash: 77}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		if in.(*tg.EphemeralGetWelcomeMessagesRequest).Hash != 0 {
			t.Fatal("unexpected hash")
		}
		out.(*tg.EphemeralWelcomeMessagesBox).WelcomeMessages = &tg.EphemeralWelcomeMessagesNotModified{}
		return nil
	})
	list, err := s.WelcomeMessages(t.Context(), id)
	if err != nil || list.Limit != 5 || len(list.Messages) != 0 {
		t.Fatal(list, err)
	}
}

func TestWelcomeRPC(t *testing.T) {
	ch := &tg.Channel{ID: 33, Broadcast: true, AccessHash: 77}
	ch.SetAdminRights(tg.ChatAdminRights{ManageWelcomeMessages: true})
	d := privateUpdate(7, "hello")
	d.WelcomeTemplate = true
	d.PeerID = nil // Optional in a list already scoped to a peer.
	var calls int
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		calls++
		switch r := in.(type) {
		case *tg.EphemeralGetWelcomeMessagesRequest:
			if r.Peer.(*tg.InputPeerChannel).ChannelID != 33 {
				t.Fatal(r)
			}
			out.(*tg.EphemeralWelcomeMessagesBox).WelcomeMessages = &tg.EphemeralWelcomeMessages{Messages: []tg.EphemeralMessage{d, d}}
		case *tg.EphemeralSendMessageRequest:
			if _, ok := r.ReceiverID.(*tg.InputUserEmpty); !ok || !r.Welcome || r.RandomID != 123 || r.Message != "hello" || r.Peer.(*tg.InputPeerChannel).ChannelID != 33 || r.ReplyTo != nil {
				t.Fatal(r)
			}
			out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewEphemeralMessage{Message: d}}}
		case *tg.EphemeralEditMessageRequest:
			if _, ok := r.ReceiverID.(*tg.InputUserEmpty); !ok || !r.Welcome || r.ID != 7 || r.Message != "new" || len(r.Entities) != 1 {
				t.Fatal(r)
			}
			d.Message = r.Message
			out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateEditEphemeralMessage{Message: d}}}
		case *tg.EphemeralDeleteWelcomeMessageRequest:
			if r.ID != 7 {
				t.Fatal(r)
			}
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.EphemeralDeleteAllWelcomeMessagesRequest:
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		default:
			t.Fatalf("unexpected request %T", in)
		}
		return nil
	})
	ctx := t.Context()
	before := s.WelcomeRevision(id)
	msg := model.OutgoingMessage{RandomID: 123, Text: "hello"}
	if err := s.SendWelcome(ctx, id, msg); err != nil {
		t.Fatal(err)
	}
	list, err := s.WelcomeMessages(ctx, id)
	if err != nil || list.Limit != 5 || len(list.Messages) != 1 || list.Messages[0].WelcomeID != 7 || list.Messages[0].Text != "hello" || before == s.WelcomeRevision(id) {
		t.Fatal(err, list)
	}
	if err := s.EditWelcome(ctx, id, 7, "new", []model.Entity{{Kind: model.EntityBold, Length: 3}}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWelcome(ctx, id, []int{7}, false); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWelcome(ctx, id, nil, true); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteWelcome(ctx, id, nil, false); err == nil {
		t.Fatal("empty selection deleted everything")
	}
	if calls != 5 || s.history.histories[id] != nil && len(s.history.histories[id].Messages) != 0 || len(s.history.ephemeral.byChat[id]) != 0 || len(s.outbox.entries) != 0 {
		t.Fatal("template reached the chat", calls)
	}
	ch.SetAdminRights(tg.ChatAdminRights{ChangeInfo: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if err := s.SendWelcome(ctx, id, msg); !errors.Is(err, model.ErrChatInaccessible) || calls != 5 {
		t.Fatal("rights not rechecked", err)
	}
	if limit := channelLimits(map[string]any{"ephemeral_welcome_messages_max": float64(3)}).WelcomeMax; limit != 3 {
		t.Fatal(limit)
	}
}
