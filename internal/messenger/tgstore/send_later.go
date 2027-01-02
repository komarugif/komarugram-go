// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"log"
	"slices"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// With Ghost.SendLater a message is scheduled for a few seconds ahead
// instead of sent, as AyuGram's "Schedule Messages": Telegram sends it by
// itself, and does not show the account online for it. The outbox keeps
// such a message, and the history shows it on its way, until Telegram says
// it sent it. Only what the outbox scheduled is kept so: a message scheduled
// by hand, or from another device, is no message on its way.

const (
	// sendLaterAfter is how far ahead a message is scheduled. Telegram sends
	// at once what is due in less than 10 seconds, which would show the
	// account online: the rest is for the request to get there.
	sendLaterAfter = 15 * time.Second
	// sendLaterFileAfter is the same for a file, which Telegram takes longer
	// to take.
	sendLaterFileAfter = 20 * time.Second
)

var (
	// sendLaterGrace is how long after its time a message is asked for, when
	// Telegram did not say it was sent; sendLaterCheck, how long before it
	// is asked for again.
	sendLaterGrace = 5 * time.Second
	sendLaterCheck = 10 * time.Second
)

// laterDate is the time, by Telegram's clock, to schedule e's next request
// for, after from now; 0 when it goes at once. It is later than that of what
// waits in the chat already: they come in the order they were written.
func (s *Store) laterDate(e *outgoingEntry, after time.Duration) int {
	if !s.ghostSettings().SendLater {
		return 0
	}
	date := int(s.serverNow().Add(after).Unix())
	q := &s.outbox
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, other := range q.entries {
		if other.Peer.key() == e.Peer.key() {
			date = max(date, other.Due+1)
		}
	}
	return date
}

// serverNow is the time by Telegram's clock.
func (s *Store) serverNow() time.Time { return time.Now().Add(s.serverOffset()) }

// serverOffset is Telegram's clock minus this device's.
func (s *Store) serverOffset() time.Duration {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	if s.history.serverOffset == nil {
		return 0
	}
	return s.history.serverOffset()
}

// scheduledMessages are the messages res says were scheduled, by their ids
// among the scheduled, with the times they are due.
func scheduledMessages(res tg.UpdatesClass, chat int64) map[int]int {
	var all []tg.UpdateClass
	switch u := res.(type) {
	case *tg.Updates:
		all = u.Updates
	case *tg.UpdatesCombined:
		all = u.Updates
	case *tg.UpdateShort:
		all = []tg.UpdateClass{u.Update}
	}
	var out map[int]int
	for _, u := range all {
		if u, ok := u.(*tg.UpdateNewScheduledMessage); ok {
			if m, ok := u.Message.(*tg.Message); ok && peerID(m.PeerID) == chat {
				if out == nil {
					out = map[int]int{}
				}
				out[m.ID] = m.Date
			}
		}
	}
	return out
}

// part is what Telegram gave the message sent as random: whether it took
// it, and its id, 0 while unknown.
func (s *Store) part(e *outgoingEntry, random int64) (id int, done bool) {
	s.outbox.mu.Lock()
	defer s.outbox.mu.Unlock()
	id, done = e.Done[random]
	return id, done
}

// waits reports whether Telegram has all of e, and is to send it at its
// time. The caller holds the queue's lock.
func (e *outgoingEntry) waits() bool {
	if e.Due == 0 {
		return false
	}
	for i := range e.pending {
		if !e.Cancelled[i] && !e.fileDone(i) {
			return false
		}
	}
	return true
}

// arrived reports whether Telegram sent all of e, which waits, and the
// history had it. The caller holds the queue's lock.
func (s *Store) arrived(e *outgoingEntry) bool {
	if len(e.Scheduled) > 0 {
		return false
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, id := range e.Done {
		// The messages of a chat come in order: a newer one says it came.
		if id > c.top[e.Peer.key()] {
			return false
		}
	}
	return true
}

// sentLater takes from updates what Telegram sent, or another device
// deleted, of the messages scheduled. It goes before the updates are
// applied: the messages they bring then take the places of those on their
// way.
func (s *Store) sentLater(ctx context.Context, all []tg.UpdateClass) {
	for _, u := range all {
		u, ok := u.(*tg.UpdateDeleteScheduledMessages)
		if !ok {
			continue
		}
		sent, _ := u.GetSentMessages()
		s.takeLater(ctx, peerID(u.Peer), func(id int) (int, bool) {
			at := slices.Index(u.Messages, id)
			if at < 0 || at >= len(sent) {
				return 0, at >= 0
			}
			return sent[at], true
		})
	}
}

// takeLater ends the wait of chat's scheduled messages that gone says are
// no longer scheduled, with the id each was sent as, 0 for none: then its
// row goes at once.
func (s *Store) takeLater(ctx context.Context, chat int64, gone func(id int) (sent int, ok bool)) {
	type part struct {
		pending  *pendingMessage
		id       int
		text     string
		entities []model.Entity
		emoji    bool
	}
	var parts []part
	q := &s.outbox
	func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, e := range q.entries {
			if len(e.Scheduled) == 0 || e.Peer.key() != chat {
				continue
			}
			before := len(e.Scheduled)
			for i, p := range e.pending {
				random := outgoingRandomID(e.Request.RandomID, i)
				scheduled, ok := e.Scheduled[random]
				if !ok {
					continue
				}
				id, ok := gone(scheduled)
				if !ok {
					continue
				}
				delete(e.Scheduled, random)
				e.Done[random] = id
				taken := part{pending: p, id: id}
				if e.LocalEmoji && id > 0 {
					m := e.Messages[i]
					taken.text, taken.entities, taken.emoji = m.Text, e.localEmojiEntities(m.Entities), true
				}
				parts = append(parts, taken)
			}
			if len(e.Scheduled) != before {
				s.keepOutgoing(e)
			}
		}
	}()
	for _, p := range parts {
		if p.emoji {
			if err := s.keepLocalEmoji(ctx, chat, p.id, p.text, p.entities); err != nil {
				log.Printf("outbox: %v", err)
			}
		}
		if p.id == 0 {
			s.dropPending(p.pending)
			continue
		}
		c := s.history
		c.mu.Lock()
		c.sentPending(p.pending, p.id)
		c.mu.Unlock()
	}
}

// keepOutgoing saves e as it is. The caller holds the queue's lock.
func (s *Store) keepOutgoing(e *outgoingEntry) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.Cache().PutOutgoing(ctx, e.Request.RandomID, e, nil); err != nil {
		log.Printf("outbox: %v", err)
	}
}

// settleLater ends the messages that waited and came. It goes after updates
// are applied: until the history has a message, the one on its way stands
// for it.
func (s *Store) settleLater() {
	q := &s.outbox
	settled := false
	func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, e := range slices.Clone(q.entries) {
			// The worker ends the one it has in hand.
			if e != q.current && e.Error == "" && e.waits() && s.arrived(e) {
				s.dropOutgoing(e)
				settled = true
			}
		}
	}()
	if settled {
		// What waited for them to go first may go.
		s.startOutgoing()
	}
}

// awaitLater has e, which Telegram is to send, wait for it. The caller
// holds the queue's lock.
func (s *Store) awaitLater(e *outgoingEntry) {
	e.Attempts = 0
	e.RetryAt = time.Unix(int64(e.Due), 0).Add(-s.serverOffset()).Add(sendLaterGrace)
	if now := time.Now(); now.After(e.RetryAt) {
		e.RetryAt = now.Add(sendLaterCheck)
	}
	s.keepOutgoing(e)
}

// checkLater asks Telegram for the messages of e it did not say were sent,
// past their time: the word of it is lost when the client was not connected
// then. What is no longer scheduled was sent, or deleted, and comes with the
// updates missed, if at all.
func (s *Store) checkLater(ctx context.Context, e *outgoingEntry) error {
	s.history.mu.Lock()
	api := s.history.api
	s.history.mu.Unlock()
	if api == nil {
		return errNotConnected
	}
	var ids []int
	s.outbox.mu.Lock()
	for _, id := range e.Scheduled {
		ids = append(ids, id)
	}
	s.outbox.mu.Unlock()
	still := map[int]bool{}
	if len(ids) > 0 {
		slices.Sort(ids)
		res, err := api.MessagesGetScheduledMessages(ctx, &tg.MessagesGetScheduledMessagesRequest{Peer: e.Peer.input(), ID: ids})
		if err != nil {
			if _, again := outgoingRetry(err, 0); again {
				// It is with Telegram, whatever becomes of the question.
				log.Printf("outbox: scheduled messages: %v", err)
				return nil
			}
		} else if found, ok := res.AsModified(); ok {
			for _, m := range found.GetMessages() {
				if _, empty := m.(*tg.MessageEmpty); !empty {
					still[m.GetID()] = true
				}
			}
		}
		// Invalidate older schedule reads before releasing the ghost IDs.
		// Offline delivery has no delete update to do this for us.
		gone := slices.DeleteFunc(ids, func(id int) bool { return still[id] })
		if len(gone) > 0 {
			if err := s.applyScheduledUpdate(ctx, &tg.UpdateDeleteScheduledMessages{Peer: outgoingPeer(e.Peer), Messages: gone}); err != nil {
				log.Printf("outbox: remove delivered schedules: %v", err)
			}
			s.takeLater(ctx, e.Peer.key(), func(id int) (int, bool) { return 0, slices.Contains(gone, id) })
		}
	}
	if len(still) == 0 {
		// Nothing is left to wait for.
		s.outbox.mu.Lock()
		e.Due = 0
		s.outbox.mu.Unlock()
	}
	return nil
}
