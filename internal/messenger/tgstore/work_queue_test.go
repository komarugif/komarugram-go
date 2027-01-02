// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// workOf is what is left of kind, the zero value for nothing.
func workOf(s *Store, kind model.QueueKind) model.QueueWork {
	for _, w := range s.QueuedWork() {
		if w.Kind == kind {
			return w
		}
	}
	return model.QueueWork{}
}

func waitWork(t *testing.T, s *Store, kind model.QueueKind, what string, done func(model.QueueWork) bool) model.QueueWork {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(time.Millisecond) {
		w := workOf(s, kind)
		if done(w) {
			return w
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %+v", what, w)
		}
	}
}

func flooded(w model.QueueWork) bool { return !w.Until.IsZero() }
func over(w model.QueueWork) bool    { return w == model.QueueWork{} }

// The forwards to several chats tell how far they got, and the rest is called
// off while Telegram has them wait: it leaves the chats, and the next ones
// still wait as long.
func TestForwardsCalledOff(t *testing.T) {
	s, asked := pacedStore(t, func(n int, _ int64) error {
		if n == 2 {
			return tgerr.New(420, "FLOOD_WAIT_600")
		}
		return nil
	})
	for chat := int64(11); chat <= 14; chat++ {
		s.history.histories[chat] = &model.History{}
	}
	forwardToAll(t, s)
	w := waitWork(t, s, model.QueueForwards, "the wait", flooded)
	if w.Left != 3 || w.Total != 4 || time.Until(w.Until) < 9*time.Minute {
		t.Fatalf("told %+v", w)
	}
	if n := s.CancelQueued(model.QueueForwards); n != 3 {
		t.Fatal("called off", n)
	}
	waitOutgoing(t, s, 0)
	if w := workOf(s, model.QueueForwards); !over(w) {
		t.Fatalf("left %+v", w)
	}
	for chat := int64(12); chat <= 14; chat++ {
		if ms := s.History(chat).Messages; len(ms) != 0 {
			t.Fatal("still in chat", chat, len(ms))
		}
	}
	if chats, _ := asked(); !slices.Equal(chats, []int64{11, 12}) {
		t.Fatal("asked for", chats)
	}
	forwardToAll(t, s)
	if w := workOf(s, model.QueueForwards); w.Left != 4 || w.Total != 4 || !flooded(w) {
		t.Fatalf("the next ones: %+v", w)
	}
}

// One asked of Telegram as the rest is called off is not asked for again, when
// it is told to wait.
func TestCalledOffOnItsWay(t *testing.T) {
	first, going := make(chan struct{}), make(chan struct{})
	s, asked := pacedStore(t, func(n int, _ int64) error {
		if n == 1 {
			close(going)
			<-first
			return tgerr.New(420, "FLOOD_WAIT_1")
		}
		return nil
	})
	forwardToAll(t, s)
	<-going
	if n := s.CancelQueued(model.QueueForwards); n != 3 {
		t.Fatal("called off", n)
	}
	close(first)
	waitOutgoing(t, s, 0)
	waitWork(t, s, model.QueueForwards, "the end", over)
	if chats, _ := asked(); len(chats) != 1 {
		t.Fatal("asked for", chats)
	}
}

// Pins are called off alike, and leave those pinned already, and what is to be
// unpinned.
func TestPinsCalledOff(t *testing.T) {
	s, p := queuedPinStore(t, func(n int, _ string) error {
		if n == 2 {
			return tgerr.New(420, "FLOOD_WAIT_600")
		}
		return nil
	}, 3, 4)
	if err := s.PinMessages(t.Context(), 5, []model.MessageID{10, 11, 12}, model.PinOptions{}); err != nil {
		t.Fatal(err)
	}
	w := waitWork(t, s, model.QueuePins, "the wait", flooded)
	if w.Left != 2 || w.Total != 3 {
		t.Fatalf("told %+v", w)
	}
	if err := s.UnpinMessages(t.Context(), 5, []model.MessageID{3, 4}); err != nil {
		t.Fatal(err)
	}
	s.pinsNow(t, 10, 11, 12)
	if n := s.CancelQueued(model.QueuePins); n != 2 {
		t.Fatal("called off", n)
	}
	s.pinsNow(t, 10)
	if w := workOf(s, model.QueueUnpins); w.Left != 2 || w.Total != 2 {
		t.Fatalf("what is to be unpinned: %+v", w)
	}
	// Not for the next start either.
	s.stopPins()
	s.history.pinQueue = pinQueue{}
	if err := s.restorePins(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w := workOf(s, model.QueueUnpins); !over(workOf(s, model.QueuePins)) || w.Left != 2 || w.Total != 2 {
		t.Fatalf("restored %+v", s.QueuedWork())
	}
	if n := s.CancelQueued(model.QueueUnpins); n != 2 {
		t.Fatal("called off", n)
	}
	s.pinsNow(t, 3, 4, 10)
	if got := p.log(); got != "+10 +11" {
		t.Fatal("asked", got)
	}
}
