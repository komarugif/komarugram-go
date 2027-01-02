// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"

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
	// Read here, the message is read; the receipt waits for the connection.
	history, err = s.SecretMessages(ctx, id, secretchat.Operation{Kind: secretchat.MarkRead, MaxDate: 100})
	if err != nil || len(history) != 1 || !history[0].Read {
		t.Fatal("reading offline", err)
	}
	if chats, err := s.SecretAction(ctx, secretchat.List, 0, 0); err != nil || chats[0].Unread != 0 || s.SecretUnread() != 0 {
		t.Fatal("still unread", err)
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
	if _, err := s.TranslateMessages(ctx, id, []model.MessageID{2}, "en", false); err == nil {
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

func TestSecretActivityAndNotice(t *testing.T) {
	s := New(nil)
	s.history.ctx = t.Context()
	i, db := testInbox(t, filepath.Join(t.TempDir(), "private.db"))
	if err := s.UseSecretInbox(i); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO secret_exchanges(chat,payload) VALUES(7,?)", []byte(`{"ID":7,"Peer":9,"AccessHash":123,"State":"established","ReceivedNotify":true,"PeerLayer":151}`)); err != nil {
		t.Fatal(err)
	}
	dialog := model.SecretDialogID(7)
	s.secretConnected.Store(true)
	requests := make(chan bin.Encoder, 3)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) { requests <- in; return &tg.BoolTrue{}, nil })
	s.SetGhost(model.Ghost{})
	s.SendSecretTyping(dialog)
	s.history.wg.Wait()
	if len(requests) != 0 {
		t.Fatal("ghost mode leaked typing")
	}
	s.SetGhost(model.Ghost{SendTyping: true})
	s.SendSecretTyping(dialog)
	s.SendSecretTyping(dialog)
	s.history.wg.Wait()
	if len(requests) != 1 {
		t.Fatal("typing not rate limited", len(requests))
	}
	if r, ok := (<-requests).(*tg.MessagesSetEncryptedTypingRequest); !ok || !r.Typing || r.Peer.ChatID != 7 || r.Peer.AccessHash != 123 {
		t.Fatal("wrong typing RPC")
	}
	s.secretTyping(7)
	if a := s.Activities(dialog); len(a) != 1 || a[0].Action != model.ActionTyping || len(s.Activities(9)) != 0 {
		t.Fatal("typing escaped conversation")
	}
	var notes []model.MessageNotice
	s.SetNotices(func(n model.MessageNotice) { notes = append(notes, n) })
	s.secretNotice(7, int(time.Now().Unix()), true)
	if len(s.Activities(dialog)) != 0 || len(notes) != 1 || notes[0].Chat.ID != dialog || notes[0].Chat.Kind != model.KindSecret || !notes[0].Silent || notes[0].Message.Text != "" || notes[0].Chat.Title != "" {
		t.Fatal("private notification")
	}
}

func TestCloudHistoryTimer(t *testing.T) {
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.peers[-7] = peerRecord{Kind: "chat", ID: 7}
	if s.CanSetHistoryTimer(model.SecretDialogID(5)) || s.CanSetHistoryTimer(-7) {
		t.Fatal("unavailable timer offered")
	}
	var periods []int
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		r, ok := in.(*tg.MessagesSetHistoryTTLRequest)
		if !ok || r.Peer.(*tg.InputPeerUser).UserID != 5 {
			t.Fatal("wrong timer target")
		}
		periods = append(periods, r.Period)
		return &tg.Updates{}, nil
	})
	for _, p := range []int{86400, 0} {
		if err := s.SetHistoryTimer(t.Context(), 5, p); err != nil {
			t.Fatal(err)
		}
	}
	if len(periods) != 2 || periods[0] != 86400 || periods[1] != 0 {
		t.Fatal(periods)
	}
	s.SetReadOnly()
	if s.CanSetHistoryTimer(5) {
		t.Fatal("timer offered in read-only mode")
	}
}
