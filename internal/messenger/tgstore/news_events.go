// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"log"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// The feed's interaction events, batched through messages.reportFeedEvents
// as Telegram Desktop's and Telegram for Android's account-scoped outboxes
// do: what the user opened, forwarded and played of the feed, each with the
// recommendation that showed the post. The client reports them only when
// the user turned the reporting on in the News settings.

const (
	newsEventFlush  = 5 * time.Second
	newsEventMaxAge = time.Hour
	newsEventBatch  = 100
)

type newsEvent struct {
	message model.Message
	action  string
	kind    string
	surface string
	added   time.Time
}

type newsEvents struct {
	mu         sync.Mutex
	delay      time.Duration // newsEventFlush; the tests shorten it
	pending    []newsEvent
	flush      *time.Timer
	sending    bool
	floodUntil time.Time
}

// ReportNewsEvent queues a feed interaction event for its batch. Events
// older than an hour never reach Telegram, as Desktop prunes them.
func (s *Store) ReportNewsEvent(m model.Message, action, kind, surface string) {
	e := &s.newsEvents
	e.mu.Lock()
	defer e.mu.Unlock()
	e.pending = append(e.pending, newsEvent{message: m, action: action, kind: kind, surface: surface, added: time.Now()})
	if e.flush == nil && !e.sending {
		e.flush = time.AfterFunc(e.delay, s.sendNewsEvents)
	}
}

// sendNewsEvents tells one batch of the queued events and arms itself for
// the rest. A flood waits with its batch; a missing connection keeps it
// for the next report; anything else drops it: a lost batch is telemetry,
// not a feature.
func (s *Store) sendNewsEvents() {
	e := &s.newsEvents
	e.mu.Lock()
	e.flush = nil
	if wait := time.Until(e.floodUntil); wait > 0 {
		e.flush = time.AfterFunc(wait, s.sendNewsEvents)
		e.mu.Unlock()
		return
	}
	oldest := time.Now().Add(-newsEventMaxAge)
	kept := e.pending[:0]
	for _, ev := range e.pending {
		if ev.added.After(oldest) {
			kept = append(kept, ev)
		}
	}
	e.pending = kept
	if len(e.pending) == 0 {
		e.mu.Unlock()
		return
	}
	batch := e.pending
	if len(batch) > newsEventBatch {
		batch = batch[:newsEventBatch]
	}
	e.pending = e.pending[len(batch):]
	e.sending = true
	e.mu.Unlock()

	defer crash.Recover("news events", nil)
	events, err := s.tellNewsEvents(batch)

	e.mu.Lock()
	e.sending = false
	_, flood := tgerr.AsFloodWait(err)
	switch {
	case err == nil:
		if !events {
			log.Print("tgstore: news events: Telegram declined them")
		}
	case errors.Is(err, errNotConnected):
		e.pending = append(batch, e.pending...)
	case flood:
		if wait, _ := tgerr.AsFloodWait(err); wait > time.Until(e.floodUntil) {
			e.floodUntil = time.Now().Add(wait)
		}
		e.pending = append(batch, e.pending...)
	default:
		log.Printf("tgstore: news events: %v", err)
	}
	if len(e.pending) > 0 && e.flush == nil {
		e.flush = time.AfterFunc(e.delay, s.sendNewsEvents)
	}
	e.mu.Unlock()
}

// tellNewsEvents sends one batch, naming every event's peer and the
// recommendation that showed the post.
func (s *Store) tellNewsEvents(batch []newsEvent) (bool, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return false, err
	}
	defer done()
	events := make([]tg.InputFeedEvent, 0, len(batch))
	for _, queued := range batch {
		c := s.history
		c.mu.Lock()
		peer, ok := c.peers[queued.message.Key.ChatID]
		c.mu.Unlock()
		if !ok {
			continue
		}
		event := &tg.InputFeedEvent{
			Peer:    peer.input(),
			MsgID:   int(queued.message.Key.MessageID),
			Action:  queued.action,
			Surface: queued.surface,
		}
		event.SetEventTime(int(queued.added.Unix()))
		event.SetRandomID(newsEventRandomID())
		if queued.kind != "" {
			event.SetKind(queued.kind)
		}
		if queued.message.RecommendationID != 0 {
			event.SetRecommendationID(queued.message.RecommendationID)
			event.SetRecommendationRank(queued.message.RecommendationRank)
		}
		events = append(events, *event)
	}
	if len(events) == 0 {
		return true, nil
	}
	ok, err := api.MessagesReportFeedEvents(ctx, events)
	return ok && err == nil, err
}

func newsEventRandomID() int64 {
	var bytes [8]byte
	if _, err := rand.Read(bytes[:]); err != nil {
		return time.Now().UnixNano()
	}
	return int64(binary.LittleEndian.Uint64(bytes[:]))
}
