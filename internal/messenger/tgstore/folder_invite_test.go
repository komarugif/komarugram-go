// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func TestFolderInviteRPC(t *testing.T) {
	s := testStore(t)
	s.me.ID = 1
	ctx := t.Context()
	published := make(chan struct{}, 1)
	s.changed = func() {
		select {
		case published <- struct{}{}:
		default:
		}
	}
	title := tg.TextWithEntities{Text: "Studio ⭐", Entities: []tg.MessageEntityClass{&tg.MessageEntityCustomEmoji{Offset: 7, Length: 1, DocumentID: 77}}}
	channel := &tg.PeerChannel{ChannelID: 42}
	channelID := peerID(channel)
	input := &tg.InputPeerChannel{ChannelID: 42, AccessHash: 812}
	chats := []tg.ChatClass{&tg.Channel{ID: 42, AccessHash: 812, Broadcast: true, Left: true, Title: "Design", ParticipantsCount: 125, Photo: &tg.ChatPhotoEmpty{}},
		&tg.ChatForbidden{ID: 3, Title: "Closed"}, &tg.Chat{ID: 5, Title: "Print", Photo: &tg.ChatPhotoEmpty{}}}
	filter := &tg.DialogFilterChatlist{ID: 7, Title: title, IncludePeers: []tg.InputPeerClass{input}}
	already := false
	var joins, checks, loads int
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch r := in.(type) {
		case *tg.ChatlistsCheckChatlistInviteRequest:
			checks++
			if r.Slug != "Studio" {
				return nil, tgerr.New(400, "INVITE_SLUG_EXPIRED")
			}
			if already {
				return &tg.ChatlistsChatlistInviteAlready{FilterID: 7, AlreadyPeers: []tg.PeerClass{channel}, MissingPeers: []tg.PeerClass{&tg.PeerChat{ChatID: 5}, &tg.PeerChat{ChatID: 3}}, Chats: chats}, nil
			}
			return &tg.ChatlistsChatlistInvite{Title: title, TitleNoanimate: true, Emoticon: "🎨", Peers: []tg.PeerClass{channel, &tg.PeerChat{ChatID: 3}, &tg.PeerChat{ChatID: 5}}, Chats: chats}, nil
		case *tg.ChatlistsJoinChatlistInviteRequest:
			joins++
			if len(r.Peers) != 1 || r.Slug != "Studio" {
				return nil, fmt.Errorf("unexpected join %+v", r)
			}
			if already {
				p, ok := r.Peers[0].(*tg.InputPeerChat)
				if !ok || p.ChatID != 5 {
					return nil, fmt.Errorf("existing folder join: %v", r.Peers)
				}
				filter.IncludePeers = append(filter.IncludePeers, p)
				return &tg.UpdatesTooLong{}, nil
			}
			p, ok := r.Peers[0].(*tg.InputPeerChannel)
			if !ok || *p != *input {
				return nil, fmt.Errorf("unexpected input peer %v", r.Peers)
			}
			already = true
			return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateDialogFilters{}}}, nil
		case *tg.MessagesGetDialogFiltersRequest:
			loads++
			return &tg.MessagesDialogFilters{Filters: []tg.DialogFilterClass{filter}}, nil
		case *tg.MessagesGetPeerDialogsRequest:
			switch p := r.Peers[0].(*tg.InputDialogPeer).Peer.(type) {
			case *tg.InputPeerChat:
				return &tg.MessagesPeerDialogs{Chats: []tg.ChatClass{&tg.Chat{ID: p.ChatID, Title: "Print", Photo: &tg.ChatPhotoEmpty{}}}, Dialogs: []tg.DialogClass{&tg.Dialog{Peer: &tg.PeerChat{ChatID: p.ChatID}}}}, nil
			case *tg.InputPeerChannel:
				return &tg.MessagesPeerDialogs{Chats: []tg.ChatClass{&tg.Channel{ID: 42, AccessHash: 812, Broadcast: true, Title: "Design", Photo: &tg.ChatPhotoEmpty{}}}, Dialogs: []tg.DialogClass{&tg.Dialog{Peer: channel}}}, nil
			}
			return nil, fmt.Errorf("unexpected dialog input %v", r.Peers)
		default:
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
	})
	if _, err := s.CheckFolderInvite(ctx, "Expired"); !errors.Is(err, model.ErrLinkNotFound) {
		t.Fatalf("expired: %v", err)
	}
	inv, err := s.CheckFolderInvite(ctx, "Studio")
	if err != nil || len(inv.Folder.TitleEntities) != 1 || inv.Folder.TitleEntities[0].DocumentID != 77 || !inv.Folder.TitleNoAnimate || inv.Folder.Emoticon != "🎨" || inv.Folder.Title != title.Text || len(inv.Peers) != 3 {
		t.Fatalf("preview %+v, %v", inv, err)
	}
	row := inv.Peers[0]
	if row.Member || !inv.Peers[2].Member || !inv.Peers[2].Selectable() || !row.Selectable() || row.Chat.Title != "Design" || row.Chat.Members != 125 || !inv.Peers[1].Unavailable || len(s.Chats()) != 0 {
		t.Fatalf("preview peers %+v, dialogs %+v", inv.Peers, s.Chats())
	}
	for _, ids := range [][]int64{nil, {inv.Peers[1].Chat.ID}} {
		if _, err := s.JoinFolderInvite(ctx, "Studio", 0, ids); err == nil {
			t.Fatalf("accepted %v", ids)
		}
	}
	id, err := s.JoinFolderInvite(ctx, "Studio", 0, []int64{channelID})
	if err != nil || id != 7 || joins != 1 || checks != 3 || loads != 1 {
		t.Fatalf("join %d, %v, calls %d/%d/%d", id, err, joins, checks, loads)
	}
	timeout := time.NewTimer(3 * time.Second)
	defer timeout.Stop()
	for len(s.Chats()) == 0 {
		select {
		case <-published:
		case <-timeout.C:
			t.Fatal("imported dialog was not published")
		}
	}
	if dialogs := s.Chats(); len(dialogs) != 1 || dialogs[0].ID != channelID {
		t.Fatalf("imported dialogs: %+v", dialogs)
	}
	// Another window may follow the link before it has a local folder snapshot.
	s.mu.Lock()
	s.folders = nil
	s.mu.Unlock()
	inv, err = s.CheckFolderInvite(ctx, "Studio")
	if err != nil || inv.Folder.ID != 7 || inv.Folder.Title != title.Text || len(inv.Peers) != 3 || !inv.Peers[0].Selectable() || !inv.Peers[2].Already || inv.Peers[2].Selectable() || loads != 2 {
		t.Fatalf("existing folder %+v, %v", inv, err)
	}
	id, err = s.JoinFolderInvite(ctx, "Studio", inv.Folder.ID, []int64{inv.Peers[0].Chat.ID})
	if err != nil || id != 7 || joins != 2 || loads != 3 {
		t.Fatalf("existing folder join: id %d, joins %d, loads %d, %v", id, joins, loads, err)
	}
}
