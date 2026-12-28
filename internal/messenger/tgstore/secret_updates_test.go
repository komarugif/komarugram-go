// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/secretchat"
)

// Each request is a barrier: the test can inspect disk before Telegram
// releases the next slice, without sleeps or a real account.
type secretServer struct {
	t          *testing.T
	manager    *secretchat.Manager
	requests   chan int
	replies    chan tg.UpdatesDifferenceClass
	acks       chan int
	channelPts chan int
	done       chan struct{}
	cancel     context.CancelFunc
	err        error
}

func (v *secretServer) UpdatesGetState(context.Context) (*tg.UpdatesState, error) {
	return &tg.UpdatesState{Pts: 10, Date: 100, Qts: 99}, nil
}

func (v *secretServer) UpdatesGetDifference(ctx context.Context, r *tg.UpdatesGetDifferenceRequest) (tg.UpdatesDifferenceClass, error) {
	select {
	case v.requests <- r.Qts:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	select {
	case d := <-v.replies:
		if d == nil {
			return nil, tgerr.New(400, "PERSISTENT_TIMESTAMP_INVALID")
		}
		return d, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (v *secretServer) UpdatesGetChannelDifference(ctx context.Context, r *tg.UpdatesGetChannelDifferenceRequest) (tg.UpdatesChannelDifferenceClass, error) {
	select {
	case v.channelPts <- r.Pts:
		return &tg.UpdatesChannelDifferenceEmpty{Final: true, Pts: r.Pts}, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (v *secretServer) MessagesReceivedQueue(ctx context.Context, qts int) ([]int64, error) {
	select {
	case v.acks <- qts:
		return nil, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func startSecretServer(t *testing.T, s *Store, i *secretchat.Inbox, early ...tg.UpdatesClass) *secretServer {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	v := &secretServer{
		t: t, manager: s.UpdatesWithInbox(i), cancel: cancel, done: make(chan struct{}),
		requests: make(chan int, 8), replies: make(chan tg.UpdatesDifferenceClass, 8), acks: make(chan int, 8),
		channelPts: make(chan int, 8),
	}
	for _, u := range early {
		v.push(u)
	}
	go func() {
		defer close(v.done)
		defer crash.Recover("test secret updates", func(p *crash.Panic) { v.err = p })
		v.err = v.manager.Run(ctx, v, 1, updates.AuthOptions{})
	}()
	t.Cleanup(v.stop)
	return v
}

func (v *secretServer) stop() {
	v.cancel()
	<-v.done
}

func (v *secretServer) push(u tg.UpdatesClass) {
	v.t.Helper()
	if err := v.manager.Handle(v.t.Context(), u); err != nil {
		v.t.Fatal(err)
	}
}

func (v *secretServer) want(ch chan int, want int) {
	v.t.Helper()
	select {
	case q := <-ch:
		if q != want {
			v.t.Fatalf("queue position %d, want %d", q, want)
		}
	case <-v.done:
		v.t.Fatalf("manager stopped: %v", v.err)
	}
}

func testInbox(t *testing.T, path string) (*secretchat.Inbox, *sql.DB) {
	t.Helper()
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	i, err := secretchat.Open(t.Context(), db, 1, "test-key")
	if err != nil {
		t.Fatal(err)
	}
	return i, db
}

func secretMessage(id int64) *tg.EncryptedMessageService {
	return &tg.EncryptedMessageService{ChatID: 7, RandomID: id, Date: 100, Bytes: []byte{1, 2, 3}}
}

func secretPush(qts int, id int64) *tg.UpdateShort {
	return &tg.UpdateShort{Date: 101, Update: &tg.UpdateNewEncryptedMessage{Qts: qts, Message: secretMessage(id)}}
}

func secretPending(t *testing.T, i *secretchat.Inbox, n int) []secretchat.Event {
	t.Helper()
	events, err := i.Pending(t.Context(), 7, 0, 20)
	if err != nil || len(events) != n {
		t.Fatalf("pending: %d, want %d: %v", len(events), n, err)
	}
	return events
}

func TestSecretQueueRecovery(t *testing.T) {
	path := filepath.Join(t.TempDir(), "inbox.db")
	i, db := testInbox(t, path)
	v := startSecretServer(t, testStore(t), i)
	v.want(v.requests, 0) // getState's 99 must never be acknowledged.
	v.replies <- &tg.UpdatesDifferenceTooLong{Pts: 12}
	v.want(v.requests, 0)
	v.replies <- &tg.UpdatesDifferenceSlice{
		OtherUpdates:         []tg.UpdateClass{&tg.UpdateEncryption{Chat: &tg.EncryptedChat{ID: 7}, Date: 100}},
		NewEncryptedMessages: []tg.EncryptedMessageClass{secretMessage(42)},
		IntermediateState:    tg.UpdatesState{Pts: 13, Date: 101, Qts: 5},
	}
	v.want(v.requests, 5)
	events := secretPending(t, i, 2)
	if _, ok := events[0].Update.(*tg.UpdateEncryption); !ok {
		t.Fatal("missing lifecycle prelude")
	}
	if m := events[1].Update.(*tg.UpdateNewEncryptedMessage); m.Message.GetRandomID() != 42 || m.Qts != 0 {
		t.Fatal("unexpected message or synthetic qts")
	}
	v.replies <- &tg.UpdatesDifference{State: tg.UpdatesState{Pts: 14, Date: 102, Qts: 6},
		NewEncryptedMessages: []tg.EncryptedMessageClass{secretMessage(42)},
		OtherUpdates:         []tg.UpdateClass{&tg.UpdateEncryptedMessagesRead{ChatID: 7, MaxDate: 100, Date: 102}}}
	v.push(secretPush(8, 44))
	v.push(secretPush(7, 43))
	v.want(v.acks, 8)
	v.push(secretPush(8, 44))
	v.push(&tg.UpdatesTooLong{})
	v.want(v.requests, 8)
	events = secretPending(t, i, 5)
	for j, id := range []int64{43, 44} {
		if events[j+3].Update.(*tg.UpdateNewEncryptedMessage).Message.GetRandomID() != id {
			t.Fatal("out of order live delivery")
		}
	}
	v.stop()
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	// New account store, empty cloud cache and reopened durable inbox.
	i, _ = testInbox(t, path)
	if chats, err := i.PendingChats(t.Context()); err != nil || len(chats) != 1 || chats[0] != 7 {
		t.Fatalf("cannot discover pending chats after restart: %v, %v", chats, err)
	}
	s := testStore(t)
	v = startSecretServer(t, s, i)
	v.want(v.requests, 8)
	v.replies <- nil // A timestamp reset must not adopt getState's qts.
	v.push(&tg.UpdatesTooLong{})
	v.want(v.requests, 8)
	v.replies <- &tg.UpdatesDifference{State: tg.UpdatesState{Pts: 15, Date: 103, Qts: 8},
		NewEncryptedMessages: []tg.EncryptedMessageClass{secretMessage(44)},
		NewMessages:          []tg.MessageClass{&tg.Message{ID: 17, PeerID: &tg.PeerUser{UserID: 5}, Date: 103, Message: "cloud"}}}
	v.push(&tg.UpdatesTooLong{})
	v.want(v.requests, 8)
	if msg, found, err := s.Cache().Message(t.Context(), 5, 17); err != nil || !found || msg.Text != "cloud" {
		t.Fatalf("ordinary message lost: %v", err)
	}
	secretPending(t, i, 5)
	if err := s.Cache().SetChannelPts(t.Context(), 1, 7, 150); err != nil {
		t.Fatal(err)
	}
	v.replies <- &tg.UpdatesDifferenceEmpty{Date: 103}
	channel := &tg.Channel{ID: 7, Title: "channel"}
	channel.SetAccessHash(77)
	peer := &tg.PeerChannel{ChannelID: 7}
	v.push(&tg.Updates{Chats: []tg.ChatClass{channel}, Date: 104, Updates: []tg.UpdateClass{
		&tg.UpdateNewChannelMessage{Pts: 151, PtsCount: 1, Message: &tg.Message{ID: 5, PeerID: peer, Date: 104, Message: "post"}},
	}})
	v.want(v.channelPts, 150)
	v.push(&tg.UpdateShort{Date: 105, Update: &tg.UpdateChannelTooLong{ChannelID: 7}})
	v.want(v.channelPts, 151)
	if msg, found, err := s.Cache().Message(t.Context(), peerID(peer), 5); err != nil || !found || msg.Text != "post" {
		t.Fatalf("channel message lost: %v", err)
	}
}

func TestSecretQueueQuarantine(t *testing.T) {
	i, db := testInbox(t, filepath.Join(t.TempDir(), "inbox.db"))
	v := startSecretServer(t, testStore(t), i)
	v.want(v.requests, 0)
	conflict := secretMessage(42)
	conflict.Bytes = []byte{4, 5, 6}
	invalid := secretMessage(43)
	invalid.Bytes = nil
	other := secretMessage(42)
	other.ChatID = 8
	invalid.ChatID = 9
	v.replies <- &tg.UpdatesDifferenceSlice{
		NewEncryptedMessages: []tg.EncryptedMessageClass{secretMessage(42), conflict, invalid, other, secretMessage(44)},
		IntermediateState:    tg.UpdatesState{Pts: 10, Date: 100, Qts: 5},
	}
	v.want(v.requests, 5)
	if chats, err := i.PendingChats(t.Context()); err != nil || len(chats) != 2 || chats[0] != 7 || chats[1] != 8 {
		t.Fatalf("pending chat list: %v, %v", chats, err)
	}
	events := secretPending(t, i, 2)
	if events[0].Update.(*tg.UpdateNewEncryptedMessage).Message.GetBytes()[0] != 1 {
		t.Fatal("conflicting replay replaced the first message")
	}
	if page, err := i.Pending(t.Context(), 7, events[0].ID, 1); err != nil || len(page) != 1 || page[0].ID != events[1].ID {
		t.Fatalf("could not resume past quarantined rows: %v", err)
	}
	if events, err := i.Pending(t.Context(), 8, 0, 10); err != nil || len(events) != 1 {
		t.Fatalf("another chat lost its message: %v", err)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM secret_inbox WHERE quarantine=1").Scan(&n); err != nil || n != 2 {
		t.Fatalf("quarantined %d events: %v", n, err)
	}
}

func TestSecretQueueWriteFailure(t *testing.T) {
	for _, tc := range []struct {
		name, trigger string
		pending       int
	}{
		{"batch", `BEFORE INSERT ON secret_inbox WHEN NEW.identity='message/42'`, 0},
		{"afterCommit", `BEFORE UPDATE ON secret_state WHEN NEW.qts=1`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "inbox.db")
			i, db := testInbox(t, path)
			s := testStore(t)
			if err := s.Cache().SetState(t.Context(), 1, updates.State{Pts: 10, Date: 100, Qts: 55}); err != nil {
				t.Fatal(err)
			}
			if _, err := db.Exec("CREATE TRIGGER broken " + tc.trigger + " BEGIN SELECT RAISE(ABORT,'write failure'); END"); err != nil {
				t.Fatal(err)
			}
			v := startSecretServer(t, s, i)
			v.want(v.requests, 0)
			d := &tg.UpdatesDifferenceSlice{
				IntermediateState:    tg.UpdatesState{Pts: 11, Date: 101, Qts: 1},
				OtherUpdates:         []tg.UpdateClass{&tg.UpdateEncryption{Chat: &tg.EncryptedChat{ID: 7}, Date: 100}},
				NewEncryptedMessages: []tg.EncryptedMessageClass{secretMessage(42)},
			}
			v.replies <- d
			<-v.done
			if v.err == nil || !strings.Contains(v.err.Error(), "write failure") || len(v.acks)+len(v.requests) != 0 {
				t.Fatalf("failed write advanced the queue or did not stop: %v", v.err)
			}
			secretPending(t, i, tc.pending)
			if _, err := db.Exec("DROP TRIGGER broken"); err != nil {
				t.Fatal(err)
			}
			if err := db.Close(); err != nil {
				t.Fatal(err)
			}
			i, _ = testInbox(t, path)
			v = startSecretServer(t, s, i)
			v.want(v.requests, 0)
			v.replies <- d
			v.want(v.requests, 1)
			secretPending(t, i, 2)
		})
	}
}

func TestSecretQueueEarlyAndReadOnly(t *testing.T) {
	i, db := testInbox(t, filepath.Join(t.TempDir(), "inbox.db"))
	if _, err := secretchat.Open(t.Context(), db, 1, "other-key"); err == nil {
		t.Fatal("another authorization opened the inbox")
	}
	s := testStore(t)
	v := startSecretServer(t, s, i, secretPush(1, 42))
	v.want(v.requests, 0)
	v.replies <- &tg.UpdatesDifferenceEmpty{Date: 100}
	v.want(v.acks, 1)
	v.stop()
	s.SetReadOnly()
	v = startSecretServer(t, s, i)
	v.want(v.requests, 0)
	v.replies <- &tg.UpdatesDifferenceEmpty{Date: 101}
	v.push(secretPush(2, 43))
	v.push(&tg.UpdatesTooLong{})
	v.want(v.requests, 0)
	v.stop()
	if len(v.acks) != 0 || !errors.Is(v.err, context.Canceled) {
		t.Fatalf("read-only acknowledgements: %d, %v", len(v.acks), v.err)
	}
	secretPending(t, i, 2)
}

func TestSecretQueueLiveWriteFailure(t *testing.T) {
	i, db := testInbox(t, filepath.Join(t.TempDir(), "inbox.db"))
	if _, err := db.Exec(`CREATE TRIGGER broken BEFORE UPDATE ON secret_state
		WHEN NEW.qts=1 BEGIN SELECT RAISE(ABORT,'write failure'); END`); err != nil {
		t.Fatal(err)
	}
	s := testStore(t)
	v := startSecretServer(t, s, i, secretPush(1, 42))
	v.want(v.requests, 0)
	v.replies <- &tg.UpdatesDifferenceEmpty{Date: 100}
	<-v.done
	if v.err == nil || !strings.Contains(v.err.Error(), "write failure") || len(v.acks)+len(v.requests) != 0 {
		t.Fatalf("live checkpoint failed without stopping delivery: %v", v.err)
	}
	secretPending(t, i, 1)
	if _, err := db.Exec("DROP TRIGGER broken"); err != nil {
		t.Fatal(err)
	}
	v = startSecretServer(t, s, i)
	v.want(v.requests, 0)
	v.replies <- &tg.UpdatesDifferenceSlice{
		IntermediateState:    tg.UpdatesState{Pts: 10, Date: 101, Qts: 1},
		NewEncryptedMessages: []tg.EncryptedMessageClass{secretMessage(42)},
	}
	v.want(v.requests, 1)
	secretPending(t, i, 1)
}
