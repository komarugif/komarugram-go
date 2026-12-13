// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func TestFolderLinkManagement(t *testing.T) {
	s := testStore(t)
	s.me.ID = 1
	title := tg.TextWithEntities{Text: "Studio"}
	inputs := []tg.InputPeerClass{&tg.InputPeerChannel{ChannelID: 2, AccessHash: 9}, &tg.InputPeerChat{ChatID: 5}, &tg.InputPeerChannel{ChannelID: 7, AccessHash: 11}, &tg.InputPeerUser{UserID: 8, AccessHash: 13}}
	filters := &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{&tg.DialogFilterDefault{}, &tg.DialogFilter{ID: 3, Title: title, IncludePeers: inputs}}}
	links := []tg.ExportedChatlistInvite{}
	var renamed, changedPeers bool
	reject := false
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.MessagesGetDialogFiltersRequest:
			return filters, nil
		case *tg.MessagesGetChatsRequest:
			return &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Chat{ID: 5, Title: "Group", Creator: true, Photo: &tg.ChatPhotoEmpty{}}}}, nil
		case *tg.ChannelsGetChannelsRequest:
			return &tg.MessagesChats{Chats: []tg.ChatClass{&tg.Channel{ID: 2, AccessHash: 9, Title: "Public", Username: "public", Broadcast: true, Photo: &tg.ChatPhotoEmpty{}}, &tg.Channel{ID: 7, AccessHash: 11, Title: "Approval", Username: "approval", JoinRequest: true, Photo: &tg.ChatPhotoEmpty{}}}}, nil
		case *tg.ChatlistsExportChatlistInviteRequest:
			if r.Chatlist.FilterID != 3 || len(r.Peers) != 1 {
				return nil, fmt.Errorf("unexpected export %+v", r)
			}
			if ch, ok := r.Peers[0].(*tg.InputPeerChannel); ok && ch.AccessHash != 9 {
				return nil, errors.New("lost access hash")
			}
			l := tg.ExportedChatlistInvite{Title: r.Title, URL: fmt.Sprintf("https://t.me/addlist/Studio%d", len(links)), Peers: []tg.PeerClass{chatPeer(inputPeerID(r.Peers[0], 1))}}
			links = append(links, l)
			filters.Filters[1] = &tg.DialogFilterChatlist{ID: 3, Title: title, HasMyInvites: true, IncludePeers: inputs}
			return &tg.ChatlistsExportedChatlistInvite{Filter: filters.Filters[1], Invite: l}, nil
		case *tg.ChatlistsGetExportedInvitesRequest:
			return &tg.ChatlistsExportedInvites{Invites: links}, nil
		case *tg.ChatlistsEditExportedInviteRequest:
			if reject {
				return nil, errors.New("offline")
			}
			if r.Slug != "Studio0" {
				return nil, errors.New("wrong link edited")
			}
			name, hasName := r.GetTitle()
			peers, hasPeers := r.GetPeers()
			if hasName == hasPeers {
				return nil, errors.New("edit should change one field")
			}
			if hasName {
				links[0].Title = name
				renamed = true
			}
			if hasPeers {
				links[0].Peers = nil
				for _, p := range peers {
					links[0].Peers = append(links[0].Peers, chatPeer(inputPeerID(p, 1)))
				}
				changedPeers = true
			}
			return &links[0], nil
		case *tg.ChatlistsDeleteExportedInviteRequest:
			if r.Slug != "Studio0" || r.Chatlist.FilterID != 3 {
				return nil, errors.New("wrong link revoked")
			}
			links = links[1:]
			return &tg.BoolTrue{}, nil
		default:
			return nil, fmt.Errorf("unexpected request %T", r)
		}
	})
	ctx := t.Context()
	if err := s.loadDialogFilters(ctx, s.api(), 1); err != nil {
		t.Fatal(err)
	}
	f := s.Folders()[1]
	list, err := s.FolderLinks(ctx, f)
	if err != nil || len(list.Peers) != 4 || !list.Peers[0].CanInvite || !list.Peers[1].CanInvite || list.Peers[2].CanInvite || list.Peers[3].CanInvite {
		t.Fatalf("eligibility %+v: %v", list, err)
	}
	a, err := s.SaveFolderLink(ctx, f, nil, model.FolderLink{Title: "A", Peers: []int64{list.Peers[0].Chat.ID}})
	if err != nil {
		t.Fatal(err)
	}
	f = s.Folders()[1]
	if !f.Shared || !f.HasMyInvites {
		t.Fatalf("exported filter not applied: %+v", f)
	}
	b, err := s.SaveFolderLink(ctx, f, nil, model.FolderLink{Title: "B", Peers: []int64{-5}})
	if err != nil || a.URL == b.URL {
		t.Fatalf("second export %+v: %v", b, err)
	}
	draft := a
	draft.Title = ""
	reject = true
	if _, err = s.SaveFolderLink(ctx, f, &a, draft); err == nil {
		t.Fatal("lost edit failure")
	}
	reject = false
	a, err = s.SaveFolderLink(ctx, f, &a, draft)
	if err != nil || a.Title != "" || !renamed {
		t.Fatalf("rename %+v: %v", a, err)
	}
	draft = a
	draft.Peers = append(slices.Clone(a.Peers), -5)
	a, err = s.SaveFolderLink(ctx, f, &a, draft)
	if err != nil || !changedPeers || !slices.Equal(a.Peers, draft.Peers) {
		t.Fatalf("edit peers %+v: %v", a, err)
	}
	if err = s.RevokeFolderLink(ctx, f, a.URL); err != nil {
		t.Fatal(err)
	}
	list, err = s.FolderLinks(ctx, s.Folders()[1])
	if err != nil || len(list.Links) != 1 || list.Links[0].URL != b.URL || list.Links[0].Title != b.Title || !slices.Equal(list.Links[0].Peers, b.Peers) {
		t.Fatalf("sibling changed %+v: %v", list, err)
	}
}
