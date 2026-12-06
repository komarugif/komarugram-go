// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"reflect"
	"slices"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestPrivacyChangesFromTelegram(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdatePrivacy{Key: &tg.PrivacyKeyAddedByPhone{}}}); err != nil {
		t.Fatal(err)
	}
	revision, keys := s.PrivacyChanges(0)
	if !slices.Equal(keys, []model.PrivacyKey{model.PrivacyPhone}) {
		t.Fatalf("phone discovery should refresh the phone dialog: %v", keys)
	}
	var server tg.GlobalPrivacySettings
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		if _, ok := in.(*tg.AccountGetGlobalPrivacySettingsRequest); !ok {
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
		return &server, nil
	})
	if err := s.RefreshGlobalPrivacy(ctx); err != nil {
		t.Fatal(err)
	}
	server.SetHideReadMarks(true)
	server.SetNoncontactPeersPaidStars(35)
	server.SetDisplayGiftsButton(true)
	if err := s.RefreshGlobalPrivacy(ctx); err != nil {
		t.Fatal(err)
	}
	latest, keys := s.PrivacyChanges(revision)
	slices.Sort(keys)
	if want := []model.PrivacyKey{model.PrivacyGifts, model.PrivacyLastSeen, model.PrivacyMessages}; !slices.Equal(keys, want) {
		t.Fatalf("got changes %v, want %v", keys, want)
	}
	if err := s.RefreshGlobalPrivacy(ctx); err != nil {
		t.Fatal(err)
	}
	if next, keys := s.PrivacyChanges(latest); next != latest || len(keys) != 0 {
		t.Fatalf("unchanged settings published again: %d, %v", next, keys)
	}
}

func TestPhonePrivacyKeepsUserAndGroupExceptions(t *testing.T) {
	s := testStore(t)
	group := peerID(&tg.PeerChannel{ChannelID: 22})
	var reads []tg.InputPrivacyKeyClass
	var writes []tg.InputPrivacyKeyClass
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.AccountGetPrivacyRequest:
			reads = append(reads, req.Key)
			switch req.Key.(type) {
			case *tg.InputPrivacyKeyPhoneNumber:
				return &tg.AccountPrivacyRules{
					Rules: []tg.PrivacyRuleClass{
						&tg.PrivacyValueAllowUsers{Users: []int64{9}},
						&tg.PrivacyValueAllowChatParticipants{Chats: []int64{22}},
						&tg.PrivacyValueDisallowAll{},
					},
					Users: []tg.UserClass{&tg.User{ID: 9, AccessHash: 90, FirstName: "Ada"}},
					Chats: []tg.ChatClass{&tg.Channel{ID: 22, AccessHash: 220, Megagroup: true, Title: "Team", Photo: &tg.ChatPhotoEmpty{}}},
				}, nil
			case *tg.InputPrivacyKeyAddedByPhone:
				return &tg.AccountPrivacyRules{Rules: []tg.PrivacyRuleClass{&tg.PrivacyValueAllowAll{}}}, nil
			}
		case *tg.AccountSetPrivacyRequest:
			writes = append(writes, req.Key)
			var want []tg.InputPrivacyRuleClass
			switch req.Key.(type) {
			case *tg.InputPrivacyKeyPhoneNumber:
				want = []tg.InputPrivacyRuleClass{
					&tg.InputPrivacyValueAllowUsers{Users: []tg.InputUserClass{&tg.InputUser{UserID: 9, AccessHash: 90}}},
					&tg.InputPrivacyValueAllowChatParticipants{Chats: []int64{22, 7}},
					&tg.InputPrivacyValueDisallowAll{},
				}
			case *tg.InputPrivacyKeyAddedByPhone:
				want = []tg.InputPrivacyRuleClass{&tg.InputPrivacyValueAllowContacts{}}
			}
			if !reflect.DeepEqual(req.Rules, want) {
				return nil, fmt.Errorf("%T: rules %v, want %v", req.Key, req.Rules, want)
			}
			return &tg.AccountPrivacyRules{}, nil
		}
		return nil, fmt.Errorf("unexpected RPC %T", in)
	})
	want := model.PrivacyRule{Audience: model.PrivacyNobody, Allow: []int64{9, group}}
	summary, err := s.ReadPrivacySummary(t.Context(), model.PrivacyPhone)
	if err != nil || !summary.Equal(want) || !reflect.DeepEqual(reads, []tg.InputPrivacyKeyClass{&tg.InputPrivacyKeyPhoneNumber{}}) {
		t.Fatalf("phone summary: %+v, requests %v, error %v", summary, reads, err)
	}
	before, err := s.ReadPrivacy(t.Context(), model.PrivacyPhone)
	if err != nil || !before.Rule.Equal(want) || before.Discovery != model.PrivacyEveryone {
		t.Fatalf("read: %+v, %v", before, err)
	}
	if len(before.Peers) != 2 || before.Peers[0].Title != "Ada" || before.Peers[1].Title != "Team" {
		t.Fatalf("exception names: %+v", before.Peers)
	}
	after := before
	after.Rule.Allow = []int64{9, group, -7}
	after.Discovery = model.PrivacyContacts
	if err := s.SavePrivacy(t.Context(), model.PrivacyPhone, before, after); err != nil || len(writes) != 2 {
		t.Fatalf("save: %v, %v", writes, err)
	}
}

func TestLastSeenReadTimePreservesGlobalPrivacy(t *testing.T) {
	s := testStore(t)
	var server tg.GlobalPrivacySettings
	server.SetNoncontactPeersPaidStars(35)
	server.SetArchiveAndMuteNewNoncontactPeers(true)
	server.SetDisallowedGifts(tg.DisallowedGiftsSettings{DisallowUniqueStargifts: true})
	var writes int
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.AccountGetPrivacyRequest:
			if _, ok := req.Key.(*tg.InputPrivacyKeyStatusTimestamp); !ok {
				return nil, fmt.Errorf("unexpected privacy key %T", req.Key)
			}
			return &tg.AccountPrivacyRules{Rules: []tg.PrivacyRuleClass{&tg.PrivacyValueAllowContacts{}}}, nil
		case *tg.AccountGetGlobalPrivacySettingsRequest:
			return &server, nil
		case *tg.AccountSetGlobalPrivacySettingsRequest:
			writes++
			want := server
			want.SetHideReadMarks(true)
			if !reflect.DeepEqual(req.Settings, want) {
				return nil, fmt.Errorf("unrelated field changed: got %+v, want %+v", req.Settings, want)
			}
			server = req.Settings
			return &server, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
	})
	before, err := s.ReadPrivacy(t.Context(), model.PrivacyLastSeen)
	if err != nil || before.HideReadTime || before.Rule.Audience != model.PrivacyContacts {
		t.Fatalf("read: %+v, %v", before, err)
	}
	// A second client changes the fee after the dialog opens.
	server.SetNoncontactPeersPaidStars(72)
	after := before
	after.HideReadTime = true
	if err := s.SavePrivacy(t.Context(), model.PrivacyLastSeen, before, after); err != nil || writes != 1 {
		t.Fatalf("save: %d writes, %v", writes, err)
	}
}
