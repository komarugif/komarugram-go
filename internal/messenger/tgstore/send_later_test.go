// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// laterServer schedules what it is sent, as Telegram: with ids of the
// chat's scheduled messages, which count from 1. ahead is its clock minus
// the client's.
type laterServer struct {
	mu            sync.Mutex
	ahead         time.Duration
	next          int
	files         int64
	dates         []int
	forwardSilent bool
	atOnce        []string
	told          []string
	scheduled     map[int]bool
	// past has the messages due already, as those of a client long away.
	past bool
}

func (l *laterServer) client() *tg.Client {
	return composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		l.mu.Lock()
		defer l.mu.Unlock()
		take := func(date int, randoms ...int64) *tg.Updates {
			l.dates = append(l.dates, date)
			out := new(tg.Updates)
			for _, random := range randoms {
				l.next++
				if l.scheduled == nil {
					l.scheduled = map[int]bool{}
				}
				l.scheduled[l.next] = true
				due := date
				if l.past {
					due -= 3600
				}
				out.Updates = append(out.Updates, &tg.UpdateMessageID{ID: l.next, RandomID: random},
					&tg.UpdateNewScheduledMessage{Message: &tg.Message{ID: l.next, Out: true, PeerID: &tg.PeerUser{UserID: 5}, Date: due}})
			}
			return out
		}
		switch r := in.(type) {
		case *tg.MessagesSendMessageRequest:
			if date, ok := r.GetScheduleDate(); ok {
				return take(date, r.RandomID), nil
			}
			l.atOnce = append(l.atOnce, r.Message)
			return &tg.UpdateShortSentMessage{ID: 90, Out: true, Date: 10}, nil
		case *tg.MessagesForwardMessagesRequest:
			l.forwardSilent = r.Silent
			date, _ := r.GetScheduleDate()
			return take(date, r.RandomID...), nil
		case *tg.MessagesSendMediaRequest:
			date, _ := r.GetScheduleDate()
			return take(date, r.RandomID), nil
		case *tg.MessagesSendMultiMediaRequest:
			date, _ := r.GetScheduleDate()
			var randoms []int64
			for _, m := range r.MultiMedia {
				randoms = append(randoms, m.RandomID)
			}
			return take(date, randoms...), nil
		case *tg.UploadSaveFilePartRequest:
			return &tg.BoolTrue{}, nil
		case *tg.MessagesUploadMediaRequest:
			l.files++
			return &tg.MessageMediaDocument{Document: &tg.Document{ID: l.files, MimeType: "text/plain"}}, nil
		case *tg.MessagesGetScheduledMessagesRequest:
			out := new(tg.MessagesMessages)
			for _, id := range r.ID {
				if l.scheduled[id] {
					out.Messages = append(out.Messages, &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: 5}})
				} else {
					out.Messages = append(out.Messages, &tg.MessageEmpty{ID: id})
				}
			}
			l.told = append(l.told, "asked")
			return out, nil
		case *tg.MessagesReadHistoryRequest:
			l.told = append(l.told, "read")
			return &tg.MessagesAffectedMessages{}, nil
		}
		return nil, fmt.Errorf("unexpected %T", in)
	})
}

func laterStore(t *testing.T, path string, l *laterServer) *Store {
	t.Helper()
	s := New(nil)
	t.Cleanup(func() { s.Close() })
	if err := s.Configure(context.Background(), "a", path, nil); err != nil {
		t.Fatal(err)
	}
	s.rememberPeers([]tg.UserClass{&tg.User{ID: 1, Self: true, FirstName: "Me"}, &tg.User{ID: 5, AccessHash: 55, FirstName: "Ann"}}, nil)
	s.history.serverOffset = func() time.Duration { return l.ahead }
	// The chat has messages of the ids the scheduled ones get.
	h := &model.History{}
	for id := model.MessageID(1); id <= 9; id++ {
		h.Messages = append(h.Messages, model.Message{Key: model.MessageKey{AccountID: "a", ChatID: 5, MessageID: id}, Text: "old", Date: time.Unix(int64(id), 0)})
	}
	s.history.histories[5], s.history.top[5] = h, 9
	s.SetGhost(model.Ghost{ReadOnInteract: true, SendLater: true})
	s.history.api = l.client()
	return s
}

// onTheirWay are the texts of the messages the history shows as being sent.
func onTheirWay(s *Store) (out []string) {
	for _, m := range s.History(5).Messages {
		if m.Sending {
			out = append(out, m.Text)
		}
	}
	return out
}

func sentUpdate(id int, text string) *tg.UpdateNewMessage {
	return &tg.UpdateNewMessage{Message: &tg.Message{ID: id, Out: true, FromScheduled: true, PeerID: &tg.PeerUser{UserID: 5}, Message: text, Date: 100}}
}

func wantTexts(t *testing.T, what string, got []string, want ...string) {
	t.Helper()
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("%s: %q, want %q", what, got, want)
	}
}

// A message sent later stays in the history on its way until Telegram sends
// it, reads nothing, and gives its place to the message that comes, in
// whatever order the updates tell of it.
func TestSendLater(t *testing.T) {
	ctx := context.Background()
	l := &laterServer{ahead: time.Hour}
	s := laterStore(t, filepath.Join(t.TempDir(), "h"), l)
	before := time.Now().Add(l.ahead)
	for i, text := range []string{"one", "two"} {
		if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: int64(i + 1), Text: text}); err != nil {
			t.Fatal(err)
		}
	}
	wantTexts(t, "on their way", onTheirWay(s), "one", "two")
	l.mu.Lock()
	dates := append([]int(nil), l.dates...)
	l.mu.Unlock()
	if len(dates) != 2 || int64(dates[0]) < before.Add(10*time.Second).Unix() || dates[1] <= dates[0] {
		t.Fatalf("scheduled for %v, at %d by Telegram's clock", dates, before.Unix())
	}
	// Told that it was sent before the message itself comes, it stays.
	peer := &tg.PeerUser{UserID: 5}
	gone := &tg.UpdateDeleteScheduledMessages{Peer: peer, Messages: []int{1}}
	gone.SetSentMessages([]int{61})
	_ = s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{gone}})
	wantTexts(t, "told of", onTheirWay(s), "one", "two")
	_ = s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{sentUpdate(61, "one")}})
	wantTexts(t, "after it came", onTheirWay(s), "two")
	waitOutgoing(t, s, 1)
	// The other order, in one envelope.
	gone = &tg.UpdateDeleteScheduledMessages{Peer: peer, Messages: []int{2}}
	gone.SetSentMessages([]int{62})
	_ = s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{sentUpdate(62, "two"), gone}})
	wantTexts(t, "at the end", onTheirWay(s))
	waitOutgoing(t, s, 0)
	if ms := s.History(5).Messages; len(ms) != 11 || ms[10].Text != "two" || ms[9].Text != "one" {
		t.Fatalf("the history ends with %+v", ms[len(ms)-2:])
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	if len(l.told) != 0 || len(l.atOnce) != 0 {
		t.Fatalf("told %q, sent at once %q", l.told, l.atOnce)
	}
}

// A forward of several messages waits whole; one deleted from the scheduled
// elsewhere goes from the history.
func TestForwardLater(t *testing.T) {
	ctx := context.Background()
	l := &laterServer{}
	s := laterStore(t, filepath.Join(t.TempDir(), "h"), l)
	if err := s.queueForward(ctx, 5, []model.MessageID{3, 4}, 5, true, model.ForwardOptions{}); err != nil {
		t.Fatal(err)
	}
	wantTexts(t, "on their way", onTheirWay(s), "old", "old")
	_ = s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 5}, Messages: []int{1}}}})
	wantTexts(t, "one deleted", onTheirWay(s), "old")
	waitOutgoing(t, s, 1)
	gone := &tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 5}, Messages: []int{2}}
	gone.SetSentMessages([]int{61})
	_ = s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{gone, sentUpdate(61, "old")}})
	wantTexts(t, "sent", onTheirWay(s))
	waitOutgoing(t, s, 0)
}

// Files wait as messages do, alone and in an album, whose parts go together.
func TestFilesLater(t *testing.T) {
	ctx := context.Background()
	for _, n := range []int{1, 2} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			dir := t.TempDir()
			l := &laterServer{}
			s := laterStore(t, filepath.Join(dir, "h"), l)
			files := &model.OutgoingFiles{Documents: true, Group: true}
			for i := range n {
				path := filepath.Join(dir, fmt.Sprintf("%d.txt", i))
				if err := os.WriteFile(path, []byte("contents"), 0o600); err != nil {
					t.Fatal(err)
				}
				files.Paths = append(files.Paths, path)
			}
			if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 1, Files: files}); err != nil {
				t.Fatal(err)
			}
			if got := onTheirWay(s); len(got) != n {
				t.Fatalf("%d on their way, want %d", len(got), n)
			}
			l.mu.Lock()
			dates, told := append([]int(nil), l.dates...), len(l.told)
			l.mu.Unlock()
			if len(dates) != 1 || int64(dates[0]) < time.Now().Add(10*time.Second).Unix() || told != 0 {
				t.Fatalf("scheduled for %v, told %d", dates, told)
			}
			gone := &tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 5}}
			var sent []int
			updates := new(tg.Updates)
			for i := range n {
				gone.Messages, sent = append(gone.Messages, i+1), append(sent, 61+i)
				updates.Updates = append(updates.Updates, sentUpdate(61+i, "file"))
			}
			gone.SetSentMessages(sent)
			updates.Updates = append(updates.Updates, gone)
			_ = s.Handle(ctx, updates)
			waitOutgoing(t, s, 0)
			if ms := s.History(5).Messages; len(onTheirWay(s)) != 0 || len(ms) != 9+n {
				t.Fatalf("%d messages after they came, want %d", len(ms), 9+n)
			}
		})
	}
}

// What the outbox did not schedule is no message on its way.
func TestScheduledElsewhereIsNotShown(t *testing.T) {
	ctx := context.Background()
	s := laterStore(t, filepath.Join(t.TempDir(), "h"), &laterServer{})
	_ = s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateNewScheduledMessage{Message: &tg.Message{ID: 1, Out: true, PeerID: &tg.PeerUser{UserID: 5}, Message: "by hand", Date: int(time.Now().Add(time.Hour).Unix())}}}})
	if ms := s.History(5).Messages; len(ms) != 9 {
		t.Fatalf("%d messages, want the 9 there were", len(ms))
	}
}

// Closed before Telegram sent it, the client shows the message on its way
// again, and asks what became of it once its time has passed.
func TestSendLaterSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "h")
	l := &laterServer{past: true}
	s := laterStore(t, path, l)
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 1, Text: "one"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = laterStore(t, path, l)
	wantTexts(t, "restored", onTheirWay(s), "one")
	s.startOutgoing()
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(time.Millisecond) {
		l.mu.Lock()
		asked := len(l.told)
		l.mu.Unlock()
		if asked >= 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("Telegram is not asked about it")
		}
	}
	wantTexts(t, "still scheduled", onTheirWay(s), "one")
	l.mu.Lock()
	l.scheduled = nil
	l.mu.Unlock()
	waitOutgoing(t, s, 0)
	wantTexts(t, "no longer scheduled", onTheirWay(s))
}

// A message sent at once waits for those written before it.
func TestSendAtOnceAfterLater(t *testing.T) {
	ctx := context.Background()
	l := &laterServer{}
	s := laterStore(t, filepath.Join(t.TempDir(), "h"), l)
	if err := s.Send(ctx, 5, model.OutgoingMessage{RandomID: 1, Text: "one"}); err != nil {
		t.Fatal(err)
	}
	s.SetGhost(model.Ghost{})
	if err := s.QueueMessage(ctx, 5, model.OutgoingMessage{RandomID: 2, Text: "two"}); err != nil {
		t.Fatal(err)
	}
	time.Sleep(50 * time.Millisecond)
	wantTexts(t, "on their way", onTheirWay(s), "one", "two")
	gone := &tg.UpdateDeleteScheduledMessages{Peer: &tg.PeerUser{UserID: 5}, Messages: []int{1}}
	gone.SetSentMessages([]int{61})
	_ = s.Handle(ctx, &tg.Updates{Updates: []tg.UpdateClass{sentUpdate(61, "one"), gone}})
	waitOutgoing(t, s, 0)
	l.mu.Lock()
	defer l.mu.Unlock()
	wantTexts(t, "sent at once", l.atOnce, "two")
}
