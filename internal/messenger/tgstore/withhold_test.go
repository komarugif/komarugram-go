// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// A history cleared is empty before Telegram is asked, and the request takes
// no more than was there: the client itself drops no message that came
// meanwhile.
func TestWithheldClearing(t *testing.T) {
	s := peersStore(t)
	ctx := t.Context()
	message := func(id int) tg.MessageClass {
		return &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: 5}, Message: fmt.Sprint("m", id), Date: 10 + id}
	}
	s.history.histories[5] = &model.History{}
	ms, err := s.ingest(ctx, []tg.MessageClass{message(1), message(2), message(3)}, false, s.history.generation)
	if err != nil {
		t.Fatal(err)
	}
	s.finishPage(5, 0, ms, false, nil, 0)
	s.history.top[5] = 3
	s.chats = []model.Chat{{ID: 5, Kind: model.KindUser, Title: "Ann", Last: model.Preview{Text: "m3", ID: 3}, Unread: 2}}

	// One message first: the one before it is the last.
	back := s.WithholdMessages(5, []model.MessageID{3})
	if h := s.History(5); len(h.Messages) != 2 || s.Chats()[0].Last.Text != "m2" || !s.MessageErased(model.MessageKey{AccountID: ms[0].Key.AccountID, ChatID: 5, MessageID: 3}) {
		t.Fatalf("withheld: %+v, %+v", h.Messages, s.Chats()[0].Last)
	}
	h, _ := s.HistorySince(5, 0)
	if _, fresh := s.HistorySince(5, h.Revision); fresh {
		t.Fatal("the same history is told again")
	}
	back()
	if _, fresh := s.HistorySince(5, h.Revision); !fresh || len(s.History(5).Messages) != 3 || s.Chats()[0].Last.Text != "m3" {
		t.Fatal("the message is not back")
	}

	var asked *tg.MessagesDeleteHistoryRequest
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesDeleteHistoryRequest:
			asked = r
			return &tg.MessagesAffectedHistory{}, nil
		case *tg.MessagesGetHistoryRequest:
			return &tg.MessagesMessages{Messages: []tg.MessageClass{message(4)}, Users: []tg.UserClass{&tg.User{ID: 5, FirstName: "Ann"}}}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	plan, back := s.WithholdRemoval(model.RemovalPlan{ChatID: 5, Kind: model.KindUser, Clear: true})
	if h := s.History(5); plan.UpTo != 3 || len(h.Messages) != 0 || h.HasOlder || !s.Chats()[0].Last.IsZero() || s.chats[0].Last.IsZero() || asked != nil {
		t.Fatalf("withheld up to %d: %+v", plan.UpTo, h)
	}
	if err := s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: message(4)}}, Users: []tg.UserClass{&tg.User{ID: 5, FirstName: "Ann"}}}); err != nil {
		t.Fatal(err)
	}
	if err := s.RemoveChat(ctx, plan, model.RemovalChoice{}); err != nil {
		t.Fatal(err)
	}
	back()
	if asked == nil || asked.MaxID != 3 || !asked.JustClear {
		t.Fatalf("asked with %+v", asked)
	}
	if got := s.Chats()[0].Last; got.Text != "m4" {
		t.Fatalf("the message that came meanwhile is lost: %+v", got)
	}
	if _, ok, _ := s.Cache().Message(ctx, 5, 4); !ok {
		t.Fatal("the cache lost it")
	}
}

// Hidden pinned messages show again where they were hidden before.
func TestHidePinnedUndone(t *testing.T) {
	s := peersStore(t)
	p := &pinned{IDs: []model.MessageID{4, 8}, Hidden: 4, loaded: true}
	s.history.pinned = map[int64]*pinned{5: p}
	undo := s.HidePinned(5)
	if undo == nil || len(s.PinnedMessages(5)) != 0 {
		t.Fatal("not hidden")
	}
	undo()
	if len(s.PinnedMessages(5)) != 2 || p.Hidden != 4 {
		t.Fatalf("undone: %+v", p)
	}
	undo = s.HidePinned(5)
	p.IDs = append(p.IDs, 9)
	s.HidePinned(5)
	if undo(); p.Hidden != 9 {
		t.Fatal("a later hiding was undone")
	}
}

// A ban or a restriction is taken back only while it is the one this account
// gave, and what was there before is there again.
func TestRestoreRestrictions(t *testing.T) {
	ch := &tg.Channel{ID: 33, Megagroup: true, Creator: true, AccessHash: 77}
	var now tg.ChannelParticipantClass
	var given []tg.ChatBannedRights
	s, id := managedStore(t, ch, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetParticipantRequest:
			out.(*tg.ChannelsChannelParticipant).Participant = now
		case *tg.ChannelsEditBannedRequest:
			given = append(given, r.BannedRights)
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Errorf("unexpected %T", in)
		}
		return nil
	})
	s.me.ID = 9
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Ann", AccessHash: 55}}, nil)
	const past, future = 1000, 1<<31 - 2
	photos := func(until int) model.GroupRestrictions {
		return model.GroupRestrictions{Flags: model.RestrictPhotos, Until: until}
	}
	banned := func(by int64, rights tg.ChatBannedRights) tg.ChannelParticipantClass {
		return &tg.ChannelParticipantBanned{Peer: &tg.PeerUser{UserID: 5}, KickedBy: by, BannedRights: rights}
	}
	all := tg.ChatBannedRights{ViewMessages: true, SendMessages: true, SendMedia: true, UntilDate: 1<<31 - 1}
	polls := model.GroupRestrictions{Flags: model.RestrictPhotos | model.RestrictPolls}
	ban := model.GroupRestrictions{Flags: model.RestrictView}
	for _, tc := range []struct {
		name    string
		before  model.GroupRestrictions
		applied model.GroupRestrictions
		now     tg.ChannelParticipantClass
		err     error
		photos  bool
	}{
		{name: "ban", applied: ban, now: banned(9, all)},
		{name: "ban of one restricted", before: photos(future), applied: ban, now: banned(9, all), photos: true},
		{name: "restrictions that ran out", before: photos(past), applied: ban, now: banned(9, all)},
		{name: "restriction", before: photos(0), applied: polls, now: banned(9, tg.ChatBannedRights{SendPhotos: true, SendPolls: true, UntilDate: 1<<31 - 1}), photos: true},
		{name: "by another admin", applied: ban, now: banned(8, all), err: model.ErrRestrictionsChanged},
		{name: "lifted already", applied: ban, now: &tg.ChannelParticipantLeft{Peer: &tg.PeerUser{UserID: 5}}, err: model.ErrRestrictionsChanged},
		{name: "changed", before: photos(0), applied: polls, now: banned(9, tg.ChatBannedRights{SendPolls: true}), err: model.ErrRestrictionsChanged},
	} {
		t.Run(tc.name, func(t *testing.T) {
			given, now = nil, tc.now
			before := model.ChannelPerson{Member: true, Restricted: tc.before.Flags != 0, Restrictions: tc.before, Chat: model.Chat{ID: 5, Kind: model.KindUser}}
			err := s.RestoreRestrictions(t.Context(), id, before, tc.applied)
			if !errors.Is(err, tc.err) {
				t.Fatal(err)
			}
			if tc.err != nil {
				if len(given) != 0 {
					t.Fatal("changed all the same", given)
				}
				return
			}
			if len(given) != 1 || given[0].ViewMessages || given[0].SendPolls || given[0].SendPhotos != tc.photos {
				t.Fatalf("gave %+v", given)
			}
		})
	}
	admin := model.ChannelPerson{Member: true, Admin: true, Chat: model.Chat{ID: 5, Kind: model.KindUser}}
	if err := s.RestoreRestrictions(t.Context(), id, admin, ban); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
}
