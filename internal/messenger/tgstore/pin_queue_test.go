// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// pinQueueServer is chat 5, in which messages are pinned and unpinned: asked has
// each request, "+" or "-" before the message and "!" after one that notifies.
type pinQueueServer struct {
	mu     sync.Mutex
	asked  []string
	at     []time.Time
	answer func(n int, what string) error
}

func (p *pinQueueServer) client() *tg.Client {
	return composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		var what string
		var out bin.Encoder = &tg.Updates{}
		switch r := in.(type) {
		case *tg.MessagesUpdatePinnedMessageRequest:
			what = fmt.Sprintf("+%d", r.ID)
			if r.Unpin {
				what = fmt.Sprintf("-%d", r.ID)
			} else if !r.Silent {
				what += "!"
			}
		case *tg.MessagesUnpinAllMessagesRequest:
			what, out = "-all", &tg.MessagesAffectedHistory{}
		default:
			return nil, fmt.Errorf("unexpected %T", in)
		}
		p.mu.Lock()
		p.asked, p.at = append(p.asked, what), append(p.at, time.Now())
		n, answer := len(p.asked), p.answer
		p.mu.Unlock()
		if answer != nil {
			if err := answer(n, what); err != nil {
				return nil, err
			}
		}
		return out, nil
	})
}

func (p *pinQueueServer) log() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return strings.Join(p.asked, " ")
}

func queuedPinStore(t *testing.T, answer func(n int, what string) error, pinnedIDs ...model.MessageID) (*Store, *pinQueueServer) {
	s := testStore(t)
	s.history.peers[5] = peerRecord{Kind: "user", ID: 5, Hash: 55}
	s.history.pinned = map[int64]*pinned{5: {IDs: pinnedIDs, loaded: true}}
	p := &pinQueueServer{answer: answer}
	s.history.api = p.client()
	return s, p
}

func waitPins(t *testing.T, s *Store) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); s.PinsQueued(5) != (model.PinsLeft{}); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still in the queue: %+v", s.PinsQueued(5))
		}
	}
}

func (s *Store) pinsNow(t *testing.T, want ...model.MessageID) {
	t.Helper()
	if got := s.PinnedMessages(5); !slices.Equal(got, want) {
		t.Fatalf("pinned are %v, want %v", got, want)
	}
}

// Several messages are pinned one after another, a FLOOD_WAIT sat out, with
// one notification; they show pinned from the first.
func TestPinQueueFloodWait(t *testing.T) {
	s, p := queuedPinStore(t, func(n int, _ string) error {
		if n == 2 {
			return tgerr.New(420, "FLOOD_WAIT_1")
		}
		return nil
	}, 3)
	if err := s.PinMessages(t.Context(), 5, []model.MessageID{10, 11, 12}, model.PinOptions{}); err != nil {
		t.Fatal(err)
	}
	s.pinsNow(t, 3, 10, 11, 12)
	if s.CanPin(5, 12) || !s.CanUnpin(5, 12) {
		t.Fatal("a message in the queue is not taken for pinned")
	}
	for deadline := time.Now().Add(5 * time.Second); s.PinsQueued(5).Until.IsZero(); time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the wait is not told")
		}
	}
	if left := s.PinsQueued(5); left.Pin != 2 || left.Unpin != 0 {
		t.Fatalf("left %+v", left)
	}
	waitPins(t, s)
	if got := p.log(); got != "+10 +11 +11 +12!" {
		t.Fatal("asked", got)
	}
	if d := p.at[2].Sub(p.at[1]); d < time.Second {
		t.Fatal("asked again after", d)
	}
	apart(t, p.at, outgoingPace)
	s.pinsNow(t, 3, 10, 11, 12)
	if _, failed := s.TakeSendFailure(); failed {
		t.Fatal("a wait was told as a failure")
	}
}

// A refusal ends what was asked for with it, and is told where it was asked,
// or later; one of a message deleted is of it alone.
func TestPinQueueRefusals(t *testing.T) {
	refuse := ""
	s, p := queuedPinStore(t, func(_ int, what string) error {
		switch {
		case strings.HasPrefix(what, "+13"):
			return tgerr.New(400, "MESSAGE_ID_INVALID")
		case refuse != "" && strings.HasPrefix(what, refuse):
			return tgerr.New(400, "CHAT_ADMIN_REQUIRED")
		}
		return nil
	})
	refuse = "+10"
	if err := s.PinMessages(t.Context(), 5, []model.MessageID{10, 11}, model.PinOptions{}); !tgerr.Is(err, "CHAT_ADMIN_REQUIRED") {
		t.Fatal(err)
	}
	s.pinsNow(t)
	if _, failed := s.TakeSendFailure(); failed || p.log() != "+10" {
		t.Fatal("the refusal is told twice, or the rest was asked", p.log())
	}
	time.Sleep(2 * outgoingPace)
	refuse = "+11"
	if err := s.PinMessages(t.Context(), 5, []model.MessageID{10, 11, 12}, model.PinOptions{}); err != nil {
		t.Fatal(err)
	}
	waitPins(t, s)
	s.pinsNow(t, 10)
	if f, failed := s.TakeSendFailure(); !failed || !f.Pin {
		t.Fatalf("the refusal is not told: %+v", f)
	}
	time.Sleep(2 * outgoingPace)
	if err := s.PinMessages(t.Context(), 5, []model.MessageID{13, 14}, model.PinOptions{}); err != nil {
		t.Fatal(err)
	}
	waitPins(t, s)
	s.pinsNow(t, 10, 14)
	if f, failed := s.TakeSendFailure(); failed {
		t.Fatalf("a message deleted is told of: %+v", f)
	}
}

// What waits to be pinned is unpinned by leaving the queue, and all of it with
// all that is pinned.
func TestPinQueueTakenBack(t *testing.T) {
	first := make(chan struct{})
	s, p := queuedPinStore(t, func(n int, _ string) error {
		if n == 1 {
			<-first
		}
		return nil
	}, 3)
	pinned := make(chan error, 1)
	go func() {
		pinned <- s.PinMessages(context.Background(), 5, []model.MessageID{10, 11, 12}, model.PinOptions{})
	}()
	for p.log() == "" {
		time.Sleep(time.Millisecond)
	}
	if err := s.UnpinMessages(t.Context(), 5, []model.MessageID{11, 3}); err != nil {
		t.Fatal(err)
	}
	s.pinsNow(t, 10, 12)
	close(first)
	if err := <-pinned; err != nil {
		t.Fatal(err)
	}
	waitPins(t, s)
	if got := p.log(); got != "+10 +12! -3" {
		t.Fatal("asked", got)
	}
	s.pinsNow(t, 10, 12)

	if err := s.PinMessages(t.Context(), 5, []model.MessageID{20, 21, 22}, model.PinOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.UnpinMessages(t.Context(), 5, nil); err != nil {
		t.Fatal(err)
	}
	s.pinsNow(t)
	waitPins(t, s)
	s.pinsNow(t)
	if got := p.log(); !strings.HasSuffix(got, "-all") || strings.Contains(got, "+22") {
		t.Fatal("asked", got)
	}
}

// The queue outlives the client.
func TestPinQueueRestored(t *testing.T) {
	s, _ := queuedPinStore(t, nil)
	s.history.api = nil
	if err := s.PinMessages(t.Context(), 5, []model.MessageID{10, 11}, model.PinOptions{Silent: true}); err != nil {
		t.Fatal(err)
	}
	s.stopPins()
	// As it is read by the next one.
	s.history.pinQueue = pinQueue{}
	delete(s.history.peers, 5)
	if err := s.restorePins(t.Context()); err != nil {
		t.Fatal(err)
	}
	s.pinsNow(t, 10, 11)
	p := &pinQueueServer{}
	s.history.mu.Lock()
	s.history.api = p.client()
	s.history.mu.Unlock()
	s.startPins()
	waitPins(t, s)
	if got := p.log(); got != "+10 +11" {
		t.Fatal("asked", got)
	}
}

// A list open of the pinned messages has those in the queue.
func TestPinQueueInList(t *testing.T) {
	f := newPinnedForum(t, map[int]int{20: 7, 30: 7})
	s := f.s
	waitPinned(t, s, f.chat, 2)
	list := s.OpenPinnedList(f.chat, 0)
	waitList(t, s, list, 2, 20, 30)
	s.LookupMessage(f.chat, 25)
	for _, state := s.LookupMessage(f.chat, 25); state == model.LookupLoading; _, state = s.LookupMessage(f.chat, 25) {
		time.Sleep(time.Millisecond)
	}
	s.history.mu.Lock()
	api := s.history.api
	s.history.api = nil
	s.history.mu.Unlock()
	before := s.History(list).Revision
	if err := s.PinMessages(t.Context(), f.chat, []model.MessageID{25}, model.PinOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := s.UnpinMessages(t.Context(), f.chat, []model.MessageID{20}); err != nil {
		t.Fatal(err)
	}
	h := waitList(t, s, list, 2, 25, 30)
	if same, fresh := s.HistorySince(list, h.Revision); h.Revision == before || fresh || same.Count != 2 {
		t.Fatal("the list does not tell of the change", before, h.Revision, fresh, same.Count)
	}
	s.history.mu.Lock()
	s.history.api = api
	s.history.mu.Unlock()
	for s.PinsQueued(f.chat) != (model.PinsLeft{}) {
		time.Sleep(time.Millisecond)
	}
	waitList(t, s, list, 2, 25, 30)
}
