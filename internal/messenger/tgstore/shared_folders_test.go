// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func TestSharedFolderUpdatesAndLeave(t *testing.T) {
	for _, mode := range []string{"join", "hide", "leave selected", "keep all"} {
		t.Run(mode, func(t *testing.T) {
			s := testStore(t)
			s.me.ID = 1
			s.folderUpdatePeriod = 3 * time.Hour
			pin := &tg.InputPeerChannel{ChannelID: 41, AccessHash: 810}
			existing := &tg.InputPeerChat{ChatID: 2}
			f := &tg.DialogFilterChatlist{ID: 7, Title: tg.TextWithEntities{Text: "Studio"}, PinnedPeers: []tg.InputPeerClass{pin}, IncludePeers: []tg.InputPeerClass{existing, &tg.InputPeerUser{UserID: 3, AccessHash: 33}}}
			filters := &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{&tg.DialogFilterDefault{}, f}}
			candidate := &tg.PeerChannel{ChannelID: 42}
			joinedID := peerID(candidate)
			pinID := inputPeerID(pin, 1)
			s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 41, AccessHash: 810, Title: "Pinned", Broadcast: true, Photo: &tg.ChatPhotoEmpty{}}, &tg.Chat{ID: 2, Title: "Existing", Photo: &tg.ChatPhotoEmpty{}}})
			s.chats = []model.Chat{{ID: pinID, Kind: model.KindChannel}, {ID: -2, Kind: model.KindGroup}, {ID: joinedID, Kind: model.KindChannel}}
			checks, mutations := 0, 0
			refuse := true
			s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
				switch r := in.(type) {
				case *tg.MessagesGetDialogFiltersRequest:
					return filters, nil
				case *tg.ChatlistsGetChatlistUpdatesRequest:
					if r.Chatlist.FilterID != 7 {
						return nil, errors.New("wrong filter")
					}
					checks++
					return &tg.ChatlistsChatlistUpdates{MissingPeers: []tg.PeerClass{candidate, &tg.PeerChat{ChatID: 17}}, Chats: []tg.ChatClass{&tg.Channel{ID: 42, AccessHash: 812, Title: "Design", Left: true, Broadcast: true, Photo: &tg.ChatPhotoEmpty{}}, &tg.ChatForbidden{ID: 17, Title: "Closed"}}}, nil
				case *tg.ChatlistsHideChatlistUpdatesRequest:
					if mode != "hide" || r.Chatlist.FilterID != 7 {
						return nil, errors.New("unexpected hide")
					}
					mutations++
					return &tg.BoolTrue{}, nil
				case *tg.ChatlistsJoinChatlistUpdatesRequest:
					if mode != "join" || r.Chatlist.FilterID != 7 || len(r.Peers) != 1 {
						return nil, errors.New("unexpected join")
					}
					p, ok := r.Peers[0].(*tg.InputPeerChannel)
					if !ok || p.ChannelID != 42 || p.AccessHash != 812 {
						return nil, errors.New("wrong selected peer")
					}
					if refuse {
						return nil, errors.New("offline")
					}
					mutations++
					f.IncludePeers = append(f.IncludePeers, p)
					return &tg.UpdateShort{Update: &tg.UpdateDialogFilters{}}, nil
				case *tg.ChatlistsGetLeaveChatlistSuggestionsRequest:
					return &tg.PeerClassVector{Elems: []tg.PeerClass{&tg.PeerChannel{ChannelID: 41}, &tg.PeerUser{UserID: 3}}}, nil
				case *tg.ChatlistsLeaveChatlistRequest:
					if r.Chatlist.FilterID != 7 {
						return nil, errors.New("wrong folder")
					}
					if mode == "keep all" && len(r.Peers) != 0 {
						return nil, errors.New("unexpected departure")
					}
					if mode == "leave selected" && (len(r.Peers) != 1 || inputPeerID(r.Peers[0], 1) != pinID) {
						return nil, errors.New("wrong departure")
					}
					mutations++
					filters.Filters = filters.Filters[:1]
					return &tg.UpdateShort{Update: &tg.UpdateDialogFilters{}}, nil
				default:
					return nil, fmt.Errorf("unexpected RPC %T", r)
				}
			})
			ctx := t.Context()
			if err := s.loadDialogFilters(ctx, s.api(), 1); err != nil {
				t.Fatal(err)
			}
			folder := s.Folders()[1]
			switch mode {
			case "join", "hide":
				for range 2 {
					u, err := s.CheckFolderUpdates(ctx, folder)
					if err != nil || u.CheckAfter < 2*time.Hour || len(u.Peers) != 2 || u.Peers[0].Chat.Title != "Design" || !u.Peers[1].Unavailable {
						t.Fatalf("update %+v, %v", u, err)
					}
				}
				if checks != 1 {
					t.Fatalf("polled %d times", checks)
				}
				var ids []int64
				if mode == "join" {
					ids = []int64{joinedID}
					if err := s.ApplyFolderUpdates(ctx, folder, ids); err == nil {
						t.Fatal("lost join error")
					}
					refuse = false
				}
				if err := s.ApplyFolderUpdates(ctx, folder, ids); err != nil {
					t.Fatal(err)
				}
				if s.Folders()[1].Contains(model.Chat{ID: joinedID}) != (mode == "join") {
					t.Fatal("wrong filter state")
				}
				u, err := s.CheckFolderUpdates(ctx, s.Folders()[1])
				if err != nil || len(u.Peers) != 0 || checks != 1 {
					t.Fatalf("stale offer after acceptance: %+v, %v", u, err)
				}
			default:
				choices, err := s.FolderLeaveChoices(ctx, folder)
				if err != nil || len(choices.Peers) != 2 || !slices.Equal(choices.Suggested, []int64{pinID}) {
					t.Fatalf("choices %+v, %v", choices, err)
				}
				if err = s.LeaveSharedFolder(ctx, folder, []int64{joinedID}); !errors.Is(err, model.ErrFolderConflict) {
					t.Fatalf("off-folder peer: %v", err)
				}
				var ids []int64
				if mode == "leave selected" {
					ids = choices.Suggested
				}
				if err = s.LeaveSharedFolder(ctx, folder, ids); err != nil {
					t.Fatal(err)
				}
				if slices.Contains(model.FolderIDs(s.Folders()), folder.ID) || slices.ContainsFunc(s.Chats(), func(c model.Chat) bool { return c.ID == pinID }) != (mode == "keep all") {
					t.Fatal("wrong folder or membership after deleting")
				}
			}
			if mutations != 1 {
				t.Fatalf("server mutations: %d", mutations)
			}
		})
	}
}

func TestCheckedFolderInviteWakesBanner(t *testing.T) {
	s := testStore(t)
	s.me.ID = 1
	ctx := t.Context()
	var polls int
	missing := []tg.PeerClass{&tg.PeerChat{ChatID: 10}}
	var already []tg.PeerClass
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch in.(type) {
		case *tg.MessagesGetDialogFiltersRequest:
			return &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{&tg.DialogFilterDefault{}, &tg.DialogFilterChatlist{ID: 7, Title: tg.TextWithEntities{Text: "Studio"}}}}, nil
		case *tg.ChatlistsGetChatlistUpdatesRequest:
			polls++
			return &tg.ChatlistsChatlistUpdates{}, nil
		case *tg.ChatlistsCheckChatlistInviteRequest:
			return &tg.ChatlistsChatlistInviteAlready{FilterID: 7, MissingPeers: missing, AlreadyPeers: already, Chats: []tg.ChatClass{
				&tg.Chat{ID: 10, Title: "One", Photo: &tg.ChatPhotoEmpty{}}, &tg.Chat{ID: 11, Title: "Two", Photo: &tg.ChatPhotoEmpty{}}}}, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
	})
	if err := s.loadDialogFilters(ctx, s.api(), 1); err != nil {
		t.Fatal(err)
	}
	f := s.Folders()[1]
	first, err := s.CheckFolderUpdates(ctx, f)
	if err != nil || len(first.Peers) != 0 {
		t.Fatalf("initial poll %+v: %v", first, err)
	}
	check := func(slug string, want ...int64) {
		t.Helper()
		if _, err := s.CheckFolderInvite(ctx, slug); err != nil {
			t.Fatal(err)
		}
		u, err := s.CheckFolderUpdates(ctx, f)
		if err != nil {
			t.Fatal(err)
		}
		var ids []int64
		for _, p := range u.Peers {
			ids = append(ids, p.Chat.ID)
		}
		if !slices.Equal(ids, want) || polls != 1 || u.CheckAfter > first.CheckAfter {
			t.Fatalf("banner %v, polls %d, delay %v", ids, polls, u.CheckAfter)
		}
	}
	check("one", -10)
	select {
	case <-first.Changed:
	default:
		t.Fatal("open folder still waiting for the polling deadline")
	}
	missing = []tg.PeerClass{&tg.PeerChat{ChatID: 11}}
	check("two", -10, -11)
	missing = nil
	already = []tg.PeerClass{&tg.PeerChat{ChatID: 10}}
	check("one", -11)
}
