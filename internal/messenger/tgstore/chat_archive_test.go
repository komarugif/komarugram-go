// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestSetChatArchived(t *testing.T) {
	s := testStore(t)
	s.chats = []model.Chat{{ID: 9, Pinned: true}}
	s.history.peers[9] = peerRecord{ID: 9, Kind: "user", Hash: 17}
	rejected := errors.New("archive rejected")
	folder, reject := 1, true
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.FoldersEditPeerFoldersRequest:
			if len(req.FolderPeers) != 1 {
				return nil, fmt.Errorf("wrong peers: %v", req.FolderPeers)
			}
			move := req.FolderPeers[0]
			peer, ok := move.Peer.(*tg.InputPeerUser)
			if move.FolderID != folder || !ok || peer.UserID != 9 || peer.AccessHash != 17 {
				return nil, fmt.Errorf("wrong archive move: %v", move)
			}
			if reject {
				return nil, rejected
			}
			return &tg.UpdateShort{Update: &tg.UpdateFolderPeers{FolderPeers: []tg.FolderPeer{{Peer: &tg.PeerUser{UserID: 9}, FolderID: folder}}}}, nil
		case *tg.MessagesGetPeerDialogsRequest:
			return &tg.MessagesPeerDialogs{}, nil
		default:
			return nil, fmt.Errorf("unexpected RPC %T", in)
		}
	})
	if err := s.SetChatArchived(t.Context(), 9, true); !errors.Is(err, rejected) || len(s.Chats()) != 1 {
		t.Fatalf("rejected move changed the list or lost the error: %v", err)
	}
	reject = false
	if err := s.SetChatArchived(t.Context(), 9, true); err != nil {
		t.Fatal(err)
	}
	if chats := s.FolderDialogs(); len(s.Chats()) != 0 || len(chats) != 1 || !chats[0].Archived || chats[0].Pinned {
		t.Fatalf("archived dialog: %v", chats)
	}
	folder = 0
	if err := s.SetChatArchived(t.Context(), 9, false); err != nil {
		t.Fatal(err)
	}
	if chats := s.Chats(); len(chats) != 1 || chats[0].ID != 9 || chats[0].Archived {
		t.Fatalf("restored dialog: %v", chats)
	}
}

func TestSetChatsArchived(t *testing.T) {
	s := testStore(t)
	s.chats = []model.Chat{{ID: 2}, {ID: 3}, {ID: 4}}
	for _, c := range s.chats {
		s.history.peers[c.ID] = peerRecord{ID: c.ID, Kind: "user", Hash: c.ID + 10}
	}
	calls := 0
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.FoldersEditPeerFoldersRequest)
		if !ok || len(r.FolderPeers) != 2 {
			return nil, fmt.Errorf("unexpected archive request %T", in)
		}
		calls++
		var peers []tg.FolderPeer
		for i, move := range r.FolderPeers {
			peer, ok := move.Peer.(*tg.InputPeerUser)
			if !ok || peer.UserID != int64(2+i*2) || move.FolderID != 1 {
				return nil, fmt.Errorf("wrong archive move: %v", move)
			}
			peers = append(peers, tg.FolderPeer{Peer: &tg.PeerUser{UserID: peer.UserID}, FolderID: 1})
		}
		return &tg.UpdateShort{Update: &tg.UpdateFolderPeers{FolderPeers: peers}}, nil
	})
	if err := s.SetChatsArchived(t.Context(), []int64{2, 4}, true); err != nil {
		t.Fatal(err)
	}
	if left := s.Chats(); calls != 1 || len(left) != 1 || left[0].ID != 3 {
		t.Fatalf("%d edits left %v", calls, left)
	}
}

func TestSetMarkedUnread(t *testing.T) {
	s := testStore(t)
	s.chats = []model.Chat{{ID: 2, ReadInbox: 7}}
	s.history.peers[2] = peerRecord{ID: 2, Kind: "user"}
	want := true
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.MessagesMarkDialogUnreadRequest)
		if !ok || r.Unread != want || inputPeerID(r.Peer.(*tg.InputDialogPeer).Peer, 1) != 2 {
			return nil, fmt.Errorf("wrong mark: %v", in)
		}
		return &tg.BoolTrue{}, nil
	})
	for _, mark := range []bool{true, false} {
		want = mark
		if err := s.SetMarkedUnread(t.Context(), 2, mark); err != nil {
			t.Fatal(err)
		}
		if s.MarkedUnread(2) != mark || s.Chats()[0].ReadInbox != 7 {
			t.Fatal("the manual mark changed the read position")
		}
	}
}
