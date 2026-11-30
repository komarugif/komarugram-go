// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func TestLocalArchiveMuteIncoming(t *testing.T) {
	ctx := t.Context()
	path := filepath.Join(t.TempDir(), "history")
	s := New(nil)
	if err := s.Configure(ctx, "a", path, nil); err != nil {
		t.Fatal(err)
	}
	s.SetLocalPremium(model.LocalPremium{ArchiveMute: true})
	s.dialogsComplete.Store(true)
	s.chats = []model.Chat{{ID: 4, Kind: model.KindUser, Title: "Old"}}
	s.history.top[5] = 3
	var notices []model.MessageNotice
	s.SetNotices(func(n model.MessageNotice) { notices = append(notices, n) })
	send := func(id int64, msgID int, contact, bot, minimal, out bool) {
		t.Helper()
		m := &tg.Message{ID: msgID, PeerID: &tg.PeerUser{UserID: id}, FromID: &tg.PeerUser{UserID: id}, Out: out, Message: "hello", Date: int(time.Now().Unix())}
		u := &tg.Updates{Users: []tg.UserClass{&tg.User{ID: id, FirstName: "User", Contact: contact, Bot: bot, Min: minimal}}, Updates: []tg.UpdateClass{&tg.UpdateNewMessage{Message: m}}}
		if err := s.Handle(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	send(10, 9, false, false, false, false)
	if len(notices) != 1 || notices[0].Chat.Muted {
		t.Fatal("unlocking alone muted an incoming chat")
	}
	notices = nil
	s.SetLocalPremium(model.LocalPremium{ArchiveMute: true, ArchiveMuteEnabled: true})
	send(2, 10, false, false, false, false)
	send(2, 11, false, false, false, false)
	send(3, 12, true, false, false, false)
	send(4, 13, false, false, false, false)
	send(5, 14, false, false, false, false)
	send(6, 15, false, true, false, false)
	send(7, 16, false, false, true, false)
	send(8, 17, false, false, false, true)
	send(serviceNotifications, 18, false, false, false, false)
	for _, c := range s.FolderDialogs() {
		if c.Archived != (c.ID == 2) || c.Muted != (c.ID == 2) {
			t.Fatalf("wrong archive/mute: %+v", c)
		}
	}
	if len(notices) < 2 || !notices[0].Chat.Muted || !notices[1].Chat.Muted {
		t.Fatal("notification delivery lost the local mute")
	}
	s.SetLocalPremium(model.LocalPremium{})
	send(9, 19, false, false, false, false)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = New(nil)
	if err := s.Configure(ctx, "a", path, nil); err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	check := func(archived, muted bool) {
		t.Helper()
		if s.ChatMuted(2) != muted {
			t.Fatalf("notification setting did not reflect mute=%t", muted)
		}
		for _, c := range s.FolderDialogs() {
			if c.ID == 2 {
				if c.Archived != archived || c.Muted != muted {
					t.Fatalf("restored chat: %+v", c)
				}
				return
			}
		}
		t.Fatal("chat missing")
	}
	check(true, true)
	if err := s.SetChatArchived(ctx, 2, false); err != nil {
		t.Fatal(err)
	}
	check(false, true)
	if err := s.SetChatMuted(ctx, 2, false); err != nil {
		t.Fatal(err)
	}
	check(false, false)
	if len(s.localInbox.flags) != 0 {
		t.Fatal("cleared local overrides retained")
	}
}
