// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"log"
	"time"

	"komarugram/internal/messenger/model"
)

// What goes one after another for minutes, and far longer where Telegram asks
// to wait, is told with how far it got, for the user to call the rest off: the
// messages sent to several chats (outbox.go), and those pinned and unpinned
// (pin_queue.go).

var _ model.WorkQueue = (*Store)(nil)

// pacedTotalKey is where the cache keeps how many messages were sent to
// several chats since none was left: the queue itself has those left alone.
const pacedTotalKey = "paced-total"

// pacedLeft reports whether e is one of those on their way to several chats.
func (e *outgoingEntry) pacedLeft() bool {
	return e.Request.Paced && e.Error == "" && !e.waits()
}

// addPaced counts e among those sent to several chats, before it is queued.
// The caller holds the queue's lock.
func (s *Store) addPaced(e *outgoingEntry) {
	if !e.Request.Paced {
		return
	}
	q := &s.outbox
	if s.paced.Load() == nil {
		q.pacedTotal = 0
	}
	q.pacedTotal++
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Cache().Put(ctx, pacedTotalKey, q.pacedTotal); err != nil {
		log.Printf("outbox: %v", err)
	}
}

// notePaced tells of those left. It is kept apart for the frames, which cannot
// wait for the queue: its lock is held while it writes to the disk. The caller
// holds the lock.
func (s *Store) notePaced() {
	q := &s.outbox
	w := model.QueueWork{Kind: model.QueueForwards, Total: q.pacedTotal}
	for _, e := range q.entries {
		if e.pacedLeft() {
			w.Left++
		}
	}
	w.Total = max(w.Total, w.Left)
	w.Takes = time.Duration(w.Left) * outgoingPace
	if q.pacedFlood {
		w.Until = q.pacedAt
	}
	old := s.paced.Load()
	if w.Left == 0 {
		if old != nil {
			s.paced.Store(nil)
			s.changed()
		}
		return
	}
	if old == nil || *old != w {
		s.paced.Store(&w)
		s.changed()
	}
}

// cancelPaced calls off what is left to send to several chats.
func (s *Store) cancelPaced() (cancelled int) {
	q := &s.outbox
	q.mu.Lock()
	defer q.mu.Unlock()
	var drop []*outgoingEntry
	for _, e := range q.entries {
		switch {
		case !e.pacedLeft():
		case e == q.current:
			// Telegram may have it already: it goes unless it has to be asked
			// for again.
			e.calledOff = true
		default:
			drop = append(drop, e)
		}
	}
	for _, e := range drop {
		s.dropOutgoing(e)
	}
	s.notePaced()
	s.changed()
	return len(drop)
}

// QueuedWork implements model.WorkQueue.
func (s *Store) QueuedWork() []model.QueueWork {
	var out []model.QueueWork
	if w := s.paced.Load(); w != nil {
		out = append(out, *w)
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	q := &c.pinQueue
	if len(q.jobs) == 0 {
		return out
	}
	pins := model.QueueWork{Kind: model.QueuePins}
	unpins := model.QueueWork{Kind: model.QueueUnpins}
	batches := map[int]bool{}
	for _, j := range q.jobs {
		w := &pins
		if j.Unpin {
			w = &unpins
		}
		w.Left++
		if !batches[j.Batch] {
			batches[j.Batch] = true
			w.Total += j.Of
		}
	}
	for _, w := range []model.QueueWork{pins, unpins} {
		if w.Left == 0 {
			continue
		}
		w.Total = max(w.Total, w.Left)
		w.Takes = time.Duration(w.Left) * outgoingPace
		if q.flood {
			w.Until = q.at
		}
		out = append(out, w)
	}
	return out
}

// CancelQueued implements model.WorkQueue.
func (s *Store) CancelQueued(kind model.QueueKind) int {
	if kind == model.QueueForwards {
		return s.cancelPaced()
	}
	unpin := kind == model.QueueUnpins
	c := s.history
	c.mu.Lock()
	q := &c.pinQueue
	chats, before := map[int64]bool{}, len(q.jobs)
	q.drop(func(j *pinJob) bool {
		if j.Unpin != unpin {
			return false
		}
		chats[j.Chat] = true
		return true
	})
	cancelled := before - len(q.jobs)
	if j := q.current; j != nil && j.Unpin == unpin {
		j.calledOff = true
	}
	for chat := range chats {
		c.touchPinLists(chat)
	}
	c.mu.Unlock()
	s.savePins()
	s.changed()
	return cancelled
}
