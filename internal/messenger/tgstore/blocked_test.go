// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// The blocked peers load page after page on the first ask, and follow
// UpdatePeerBlocked.
func TestBlocked(t *testing.T) {
	s := testStore(t)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.ContactsGetBlockedRequest)
		if !ok {
			return nil, fmt.Errorf("unexpected %T", in)
		}
		var page []tg.PeerBlocked
		if r.Offset == 0 {
			for i := range blockedPage {
				page = append(page, tg.PeerBlocked{PeerID: &tg.PeerUser{UserID: int64(1000 + i)}})
			}
		} else {
			page = []tg.PeerBlocked{{PeerID: &tg.PeerUser{UserID: 7}}}
		}
		return &tg.ContactsBlockedSlice{Count: blockedPage + 1, Blocked: page}, nil
	})
	if s.Blocked(7) {
		t.Fatal("blocked before the list loaded")
	}
	deadline := time.Now().Add(5 * time.Second)
	for !s.Blocked(7) {
		if time.Now().After(deadline) {
			t.Fatal("the second page never came")
		}
		time.Sleep(time.Millisecond)
	}
	if !s.Blocked(1000) || s.Blocked(8) {
		t.Fatal("the list is wrong")
	}
	if err := s.Handle(context.Background(), &tg.UpdateShort{Update: &tg.UpdatePeerBlocked{PeerID: &tg.PeerUser{UserID: 7}}}); err != nil {
		t.Fatal(err)
	}
	if s.Blocked(7) {
		t.Fatal("unblocked still blocked")
	}
}

// Blocking and unblocking tell Telegram, and the list has the last blocked
// first; Telegram's own account cannot be blocked.
func TestSetBlocked(t *testing.T) {
	s := peersStore(t)
	s.rememberPeers([]tg.UserClass{&tg.User{ID: serviceUser, AccessHash: 7, FirstName: "Telegram"}}, nil)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch in.(type) {
		case *tg.ContactsGetBlockedRequest:
			return &tg.ContactsBlocked{Blocked: []tg.PeerBlocked{{PeerID: &tg.PeerUser{UserID: 6}}}, Users: []tg.UserClass{&tg.User{ID: 6, AccessHash: 66, FirstName: "Bot", Bot: true, Username: "a_bot"}}}, nil
		case *tg.ContactsBlockRequest, *tg.ContactsUnblockRequest:
			return &tg.BoolTrue{}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
	for deadline := time.Now().Add(5 * time.Second); !s.BlockedPeers().Loaded; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the list never came")
		}
	}
	if err := s.SetBlocked(t.Context(), 5, true); err != nil {
		t.Fatal(err)
	}
	list := s.BlockedPeers().Peers
	if len(list) != 2 || list[0].Chat.Title != "Ann" || list[1].Username != "a_bot" || list[1].Chat.Kind != model.KindBot {
		t.Fatalf("blocked %+v", list)
	}
	if r := s.BlockRights(5); !r.Can || !r.Blocked || r.Bot {
		t.Fatalf("rights %+v", r)
	}
	if err := s.SetBlocked(t.Context(), 6, false); err != nil {
		t.Fatal(err)
	}
	if s.Blocked(6) || len(s.BlockedPeers().Peers) != 1 {
		t.Fatal("unblocked still blocked")
	}
	for _, id := range []int64{1, 9, serviceUser, basicChat(7)} {
		if s.BlockRights(id).Can {
			t.Errorf("%d can be blocked", id)
		}
	}
}
