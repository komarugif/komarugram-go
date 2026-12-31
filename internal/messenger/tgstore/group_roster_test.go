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

func TestGroupRosterMember(t *testing.T) {
	ch := &tg.Channel{ID: 91, Megagroup: true, Username: "public"}
	ch.SetDefaultBannedRights(tg.ChatBannedRights{ChangeInfo: true})
	full := &tg.ChannelFull{ID: 91, CanViewParticipants: true, ParticipantsCount: 99}
	me := &tg.User{ID: 5, Self: true, FirstName: "Tim"}
	other := &tg.User{ID: 6, FirstName: "Ann"}
	lists, writes := 0, 0
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.ChannelsGetFullChannelRequest:
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, FullChat: full}
		case *tg.ChannelsGetParticipantRequest:
			if _, ok := r.Participant.(*tg.InputPeerSelf); !ok {
				t.Fatal(r)
			}
			*out.(*tg.ChannelsChannelParticipant) = tg.ChannelsChannelParticipant{Participant: &tg.ChannelParticipantSelf{UserID: 5, Rank: "Reader"}, Users: []tg.UserClass{me}}
		case *tg.ChannelsGetParticipantsRequest:
			lists++
			if q, ok := r.Filter.(*tg.ChannelParticipantsSearch); !ok || q.Q != "Ann" {
				t.Fatal(r)
			}
			out.(*tg.ChannelsChannelParticipantsBox).ChannelParticipants = &tg.ChannelsChannelParticipants{Users: []tg.UserClass{other}, Participants: []tg.ChannelParticipantClass{&tg.ChannelParticipant{UserID: 6}}}
		case *tg.MessagesEditChatParticipantRankRequest:
			if _, ok := r.Participant.(*tg.InputPeerSelf); !ok || r.Rank != "Writer" {
				t.Fatal(r)
			}
			writes++
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected %T", in)
		}
		return nil
	})
	s.me.ID = 5
	ctx := t.Context()
	if s.CanManage(id) || !s.HasGroupRoster(id) {
		t.Fatal("member access")
	}
	if _, err := s.ChannelManage(ctx, id); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
	r, err := s.GroupRoster(ctx, id)
	if err != nil || !r.Group.CanList(model.Subscribers) || r.Self.Rank != "Reader" {
		t.Fatal(r, err)
	}
	page, err := s.People(ctx, id, model.Subscribers, "Ann", 0)
	if err != nil || len(page.People) != 1 || page.People[0].Chat.ID != 6 {
		t.Fatal(page, err)
	}
	for _, k := range []model.PeopleKind{model.Administrators, model.Blacklist, model.Promote, model.Invite, model.Exceptions} {
		if _, err = s.People(ctx, id, k, "", 0); !errors.Is(err, model.ErrChatInaccessible) {
			t.Fatal(k, err)
		}
	}
	for _, self := range []bool{false, true} {
		a := page.People[0]
		a.Self = self
		if err = s.SetMemberTag(ctx, id, a, "Writer"); !errors.Is(err, model.ErrChatInaccessible) {
			t.Fatal(err)
		}
	}
	full.ParticipantsHidden = true
	r, err = s.GroupRoster(ctx, id)
	if err != nil || r.Group.CanList(model.Subscribers) {
		t.Fatal(r, err)
	}
	if _, err = s.People(ctx, id, model.Subscribers, "Ann", 0); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
	if err = s.SetMemberTag(ctx, id, r.Self, "Writer"); err != nil {
		t.Fatal(err)
	}
	full.CanViewParticipants, full.ParticipantsHidden = false, false
	ch.SetDefaultBannedRights(tg.ChatBannedRights{ChangeInfo: true, EditRank: true})
	r, err = s.GroupRoster(ctx, id)
	if err != nil || r.Group.CanList(model.Subscribers) || r.Group.CanEditTag(r.Self) {
		t.Fatal(r, err)
	}
	full.BoostsUnrestrict, full.BoostsApplied = 2, 2
	r, err = s.GroupRoster(ctx, id)
	if err != nil || !r.Group.CanEditTag(r.Self) {
		t.Fatal(r, err)
	}
	ch.SetBannedRights(tg.ChatBannedRights{EditRank: true})
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if err = s.SetMemberTag(ctx, id, r.Self, "Writer"); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
	ch.Left = true
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if s.HasGroupRoster(id) || lists != 1 || writes != 1 {
		t.Fatal(lists, writes)
	}
}

func TestBasicGroupRosterMember(t *testing.T) {
	ch := &tg.Chat{ID: 33, DefaultBannedRights: tg.ChatBannedRights{ChangeInfo: true}}
	me := &tg.ChatParticipant{UserID: 5}
	full := &tg.ChatFull{ID: 33, Participants: &tg.ChatParticipants{ChatID: 33, Participants: []tg.ChatParticipantClass{me, &tg.ChatParticipant{UserID: 6}}}}
	reads, writes := 0, 0
	s, _ := managedStore(t, &tg.Channel{ID: 91}, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		switch r := in.(type) {
		case *tg.MessagesGetFullChatRequest:
			reads++
			*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, Users: []tg.UserClass{&tg.User{ID: 5, Self: true, FirstName: "Tim"}, &tg.User{ID: 6, FirstName: "Ann"}}, FullChat: full}
		case *tg.MessagesEditChatParticipantRankRequest:
			if _, ok := r.Participant.(*tg.InputPeerSelf); !ok || r.Peer.(*tg.InputPeerChat).ChatID != 33 {
				t.Fatal(r)
			}
			writes++
			me.Rank = r.Rank
			out.(*tg.UpdatesBox).Updates = &tg.Updates{}
		default:
			t.Fatalf("unexpected %T", in)
		}
		return nil
	})
	s.me.ID = 5
	s.rememberPeers(nil, []tg.ChatClass{ch})
	ctx, id := t.Context(), basicChat(33)
	r, err := s.GroupRoster(ctx, id)
	if err != nil || s.CanManage(id) || !r.Self.Self || !r.Group.CanList(model.Subscribers) {
		t.Fatal(r, err)
	}
	page, err := s.People(ctx, id, model.Subscribers, "Ann", 0)
	if err != nil || reads != 1 || len(page.People) != 1 || page.People[0].Chat.ID != 6 {
		t.Fatal(page, err, reads)
	}
	if err = s.SetMemberTag(ctx, id, r.Self, "Artist"); err != nil {
		t.Fatal(err)
	}
	full.Participants = &tg.ChatParticipantsForbidden{ChatID: 33, SelfParticipant: me}
	r, err = s.GroupRoster(ctx, id)
	if err != nil || r.Group.CanList(model.Subscribers) || r.Self.Rank != "Artist" {
		t.Fatal(r, err)
	}
	if _, err = s.People(ctx, id, model.Subscribers, "", 0); !errors.Is(err, model.ErrChatInaccessible) {
		t.Fatal(err)
	}
	if err = s.SetMemberTag(ctx, id, r.Self, ""); err != nil {
		t.Fatal(err)
	}
	ch.DefaultBannedRights.EditRank = true
	if err = s.SetMemberTag(ctx, id, r.Self, "late"); !errors.Is(err, model.ErrChatInaccessible) || writes != 2 {
		t.Fatal(err, writes)
	}
}
