// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"path/filepath"
	"testing"

	"github.com/gotd/td/constant"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

func TestSecretHistoryWithoutConnection(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	i, db := testInbox(t, filepath.Join(t.TempDir(), "private.db"))
	if err := s.UseSecretInbox(i); err != nil {
		t.Fatal(err)
	}
	if _, online, _ := s.SecretStatus(); online {
		t.Fatal("unexpected connection")
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO secret_exchanges(chat,payload) VALUES(7,?)`, []byte(`{"ID":7,"Peer":9,"State":"established","ReceivedNotify":true,"PeerLayer":151}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO secret_messages(chat,random,outgoing,position,seq,date,ttl,payload,media) VALUES(7,123,0,2,1,100,0,?,0)`, []byte(`"local text"`)); err != nil {
		t.Fatal(err)
	}
	chats, err := s.SecretAction(ctx, secretchat.List, 0, 0)
	if err != nil || len(chats) != 1 || !chats[0].Ready || chats[0].Unread != 1 {
		t.Fatal("private list", err)
	}
	id := model.SecretDialogID(7)
	history, err := s.SecretMessages(ctx, id, secretchat.Operation{})
	if err != nil || len(history) != 1 || history[0].Text != "local text" || history[0].Read {
		t.Fatal("private history", err)
	}
	for _, kind := range []secretchat.OperationKind{secretchat.MarkRead, secretchat.SendText, secretchat.Delete} {
		if _, err := s.SecretMessages(ctx, id, secretchat.Operation{Kind: kind, Text: "text", RandomID: 123}); err == nil {
			t.Fatal("mutated offline", kind)
		}
	}
	if err := s.UseSecretInbox(nil); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SecretMessages(ctx, id, secretchat.Operation{}); err == nil {
		t.Fatal("retained offline history")
	}
}

func TestSecretDialogRange(t *testing.T) {
	for _, wire := range []int{-1 << 31, -17, 1, 1<<31 - 1} {
		id := model.SecretDialogID(wire)
		if !model.IsSecretDialog(id) || model.SecretChatID(id) != wire || isThread(id) {
			t.Fatal(id)
		}
	}
	for _, id := range []int64{0, 7, -9, constant.ZeroTDLibChannelID - constant.MaxTDLibChannelID, constant.MinBotAPIMonoforumID, constant.MaxBotAPIMonoforumID, threadBase} {
		if model.IsSecretDialog(id) || model.SecretChatID(id) != 0 {
			t.Fatal(id)
		}
	}
}

func TestSecretCloudBoundary(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()
	id := model.SecretDialogID(39)
	if s.CanSend(id) {
		t.Fatal("cloud sending available")
	}
	if err := s.Send(ctx, id, model.OutgoingMessage{Text: "private"}); err == nil {
		t.Fatal("entered cloud outbox")
	}
	if err := s.DeleteMessages(ctx, id, []model.MessageID{2}, true); err == nil {
		t.Fatal("cloud delete")
	}
	if _, err := s.SearchChat(ctx, id, "private", "", 1); err == nil {
		t.Fatal("cloud search")
	}
	if _, err := s.TranslateMessages(ctx, id, []model.MessageID{2}, "en"); err == nil {
		t.Fatal("translation")
	}
	if _, err := s.InlineBot(ctx, id, "bot"); err == nil {
		t.Fatal("bot lookup")
	}
	if _, err := s.InlineResults(ctx, model.InlineQuery{Chat: id, Query: "private"}); err == nil {
		t.Fatal("inline lookup")
	}
	for _, pair := range [][2]int64{{1, id}, {id, 1}} {
		if err := s.ForwardMessages(ctx, pair[0], []model.MessageID{2}, pair[1]); err == nil {
			t.Fatal("cloud forward")
		}
	}
	s.SaveDraft(id, &model.Draft{Text: "private"})
	s.MarkRead(id, 2, true)
	if s.draft(id) != nil {
		t.Fatal("secret text in cloud drafts")
	}
	if _, err := s.SecretMessages(ctx, 1, secretchat.Operation{Kind: secretchat.SendText, Text: "private"}); err == nil {
		t.Fatal("accepted cloud ID")
	}
	s.SetReadOnly()
	if enabled, _, _ := s.SecretStatus(); enabled {
		t.Fatal("enabled in read-only session")
	}
}
