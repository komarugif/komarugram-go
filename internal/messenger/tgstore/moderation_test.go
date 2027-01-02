// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func moderatedMessage(id int, from tg.PeerClass) *tg.Message {
	return &tg.Message{ID: id, PeerID: &tg.PeerChannel{ChannelID: 33}, FromID: from, Date: 1000 + id, Message: fmt.Sprint("message ", id)}
}

func TestModerationOffer(t *testing.T) {
	ch := &tg.Channel{ID: 33, Megagroup: true, AccessHash: 77}
	ch.SetAdminRights(tg.ChatAdminRights{DeleteMessages: true, BanUsers: true})
	s, id := managedStore(t, ch, func(_ context.Context, in bin.Encoder, _ bin.Decoder) error { return fmt.Errorf("unexpected %T", in) })
	s.me.ID = 9
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Ann", AccessHash: 55}}, nil)
	message := func(sender int64) model.Message {
		return model.Message{Key: model.MessageKey{ChatID: id, MessageID: 4}, SenderID: sender, SenderName: "Bob"}
	}
	got := s.Moderation(id, []model.Message{message(5), message(6), message(5)})
	if !got.Offered() || !got.DeleteAll || !got.Restrict || len(got.Senders) != 2 || got.Senders[0].Title != "Ann" || got.Senders[1].Title != "Bob" {
		t.Fatalf("%+v", got)
	}
	own, group := message(9), message(id)
	own.Outgoing = true
	for name, m := range map[string]model.Message{"own": own, "anonymous": group, "unknown": message(0)} {
		if s.Moderation(id, []model.Message{message(5), m}).Offered() {
			t.Error("offered for", name)
		}
	}
	for _, rights := range []tg.ChatAdminRights{{DeleteMessages: true}, {BanUsers: true}, {ChangeInfo: true}} {
		ch.SetAdminRights(rights)
		s.rememberPeers(nil, []tg.ChatClass{ch})
		if got := s.Moderation(id, []model.Message{message(5)}); got.DeleteAll != rights.DeleteMessages || got.Restrict != rights.BanUsers || got.Offered() == rights.ChangeInfo {
			t.Errorf("%+v: %+v", rights, got)
		}
	}
	basic := basicChat(34)
	s.rememberPeers(nil, []tg.ChatClass{&tg.Chat{ID: 34, Creator: true}})
	m := message(5)
	m.Key.ChatID = basic
	if s.Moderation(basic, []model.Message{m}).Offered() {
		t.Error("offered in a basic group")
	}
}

func TestModerationRequests(t *testing.T) {
	ch := &tg.Channel{ID: 33, Megagroup: true, Creator: true, AccessHash: 77}
	var log []string
	participant := tg.ChannelParticipantClass(&tg.ChannelParticipantAdmin{UserID: 5, CanEdit: true})
	s, id := managedStore(t, ch, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		user := func(p tg.InputPeerClass) int64 { return p.(*tg.InputPeerUser).UserID }
		switch r := in.(type) {
		case *tg.ChannelsGetParticipantRequest:
			out.(*tg.ChannelsChannelParticipant).Participant = participant
		case *tg.MessagesSearchRequest:
			from, ok := r.GetFromID()
			if !ok || user(from) != 5 || r.Q != "" {
				t.Error(r)
			}
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesChannelMessages{Count: 12}
		case *tg.ChannelsReportSpamRequest:
			log = append(log, fmt.Sprint("report ", user(r.Participant), r.ID))
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.ChannelsDeleteParticipantHistoryRequest:
			log = append(log, fmt.Sprint("history ", user(r.Participant)))
			if len(log) == 2 {
				out.(*tg.MessagesAffectedHistory).Offset = 3
			}
		case *tg.MessagesDeleteParticipantReactionsRequest:
			log = append(log, fmt.Sprint("reactions ", user(r.Participant)))
			out.(*tg.BoolBox).Bool = &tg.BoolTrue{}
		case *tg.MessagesGetMessagesReactionsRequest:
			log = append(log, fmt.Sprint("reload ", r.ID))
			out.(*tg.UpdatesBox).Updates = &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateMessageReactions{Peer: &tg.PeerChannel{ChannelID: 33}, MsgID: r.ID[0]}}}
		case *tg.ChannelsEditAdminRequest:
			log = append(log, fmt.Sprint("dismiss ", !r.AdminRights.BanUsers))
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		case *tg.ChannelsEditBannedRequest:
			log = append(log, fmt.Sprint("ban ", r.BannedRights.ViewMessages, r.BannedRights.SendPhotos, r.BannedRights.SendPolls))
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		case *tg.MessagesGetHistoryRequest, *tg.MessagesGetPeerDialogsRequest:
			return fmt.Errorf("offline")
		default:
			t.Errorf("unexpected %T", in)
		}
		return nil
	})
	s.me.ID = 9
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Ann", AccessHash: 55}, &tg.User{ID: 6, FirstName: "Bob", AccessHash: 66}}, nil)
	ctx := t.Context()
	ann, bob := &tg.PeerUser{UserID: 5}, &tg.PeerUser{UserID: 6}
	// Two of Ann's are in the cache alone.
	if _, err := s.ingest(ctx, []tg.MessageClass{moderatedMessage(2, ann), moderatedMessage(3, bob), moderatedMessage(4, ann), moderatedMessage(5, ann), moderatedMessage(6, bob)}, false, 0); err != nil {
		t.Fatal(err)
	}
	key := func(n int) model.MessageKey {
		return model.MessageKey{AccountID: "a", ChatID: id, MessageID: model.MessageID(n)}
	}
	s.history.histories[id] = &model.History{Messages: []model.Message{{Key: key(5), SenderID: 5}, {Key: key(6), SenderID: 6, Reactions: []model.Reaction{{Emoji: "👍", Count: 1}}}}}

	if n, err := s.MessagesFrom(ctx, id, 5); n != 12 || err != nil {
		t.Fatal(n, err)
	}
	if err := s.ReportSender(ctx, id, 5, []model.MessageID{5}); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteMessagesFrom(ctx, id, 5); err != nil {
		t.Fatal(err)
	}
	if left, err := s.Cache().Around(ctx, id, 0, 20); err != nil || !slices.EqualFunc(left, []model.MessageID{3, 6}, func(m model.Message, n model.MessageID) bool { return m.Key.MessageID == n }) {
		t.Fatal("wrong messages left", left, err)
	}
	if h := s.History(id); len(h.Messages) != 1 || !s.MessageErased(key(5)) {
		t.Fatal("still in the open history", h.Messages)
	}
	if err := s.DeleteReactionsFrom(ctx, id, 5); err != nil {
		t.Fatal(err)
	}
	if h := s.History(id); len(h.Messages[0].Reactions) != 0 {
		t.Fatal("stale reactions")
	}
	person, err := s.ModeratedSender(ctx, model.Message{Key: key(5), SenderID: 5})
	if err != nil || !person.Admin {
		t.Fatal(person, err)
	}
	if err := s.RestrictSender(ctx, id, person, model.GroupRestrictions{Flags: model.RestrictView}); err != nil {
		t.Fatal(err)
	}
	person = model.ChannelPerson{Chat: person.Chat, Member: true, Restrictions: model.GroupRestrictions{Flags: model.RestrictPhotos}}
	if err := s.RestrictSender(ctx, id, person, model.GroupRestrictions{Flags: model.RestrictPhotos | model.RestrictPolls}); err != nil {
		t.Fatal(err)
	}
	want := []string{"report 5 [5]", "history 5", "history 5", "reactions 5", "reload [6]", "dismiss true", "ban true false false", "ban false true true"}
	if !slices.Equal(log, want) {
		t.Fatalf("got %q\nwant %q", log, want)
	}
	// Banned already, they are not let in with less, and the owner is not touched.
	person.Banned = true
	if err := s.RestrictSender(ctx, id, person, model.GroupRestrictions{}); err != nil || len(log) != len(want) {
		t.Fatal(err, log)
	}
	if err := s.RestrictSender(ctx, id, model.ChannelPerson{Chat: person.Chat, Owner: true, Admin: true}, model.GroupRestrictions{Flags: model.RestrictView}); err != model.ErrChatInaccessible {
		t.Fatal(err)
	}
}
