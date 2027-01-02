// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"log"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

var _ model.ScheduledMessagesStore = (*Store)(nil)

const scheduledWhenOnline = 0x7ffffffe

// Keep only the IDs changed during a read. A late reply must neither
// resurrect a deletion nor lose the other messages it brings. No lock
// spans a network request.
type scheduledState struct {
	revision atomic.Uint64
	mu       sync.Mutex
	reads    map[*scheduledRead]bool
	// The single outbox worker has at most one ghost RPC in flight.
	// New IDs for that peer are ambiguous until its acknowledgement.
	awaiting int64
	held     map[model.ScheduledID]model.ScheduledMessage
}

type scheduledRead struct {
	chat     int64
	changed  map[model.ScheduledID]bool
	replaced bool
}

func (q *scheduledState) start(chat int64) *scheduledRead {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.reads == nil {
		q.reads = make(map[*scheduledRead]bool)
	}
	r := &scheduledRead{chat: chat, changed: make(map[model.ScheduledID]bool)}
	q.reads[r] = true
	return r
}

func (q *scheduledState) end(r *scheduledRead) {
	q.mu.Lock()
	defer q.mu.Unlock()
	delete(q.reads, r)
}

func (s *Store) ScheduledRevision() uint64 { return s.scheduled.revision.Load() }

// The caller holds q.mu through the cache write.
func (q *scheduledState) changed(chat int64, replaced bool, items []model.ScheduledMessage, removed []model.ScheduledID) {
	q.revision.Add(1)
	for r := range q.reads {
		if r.chat != chat {
			continue
		}
		if replaced {
			r.replaced = true
			continue
		}
		for _, m := range items {
			r.changed[m.ID] = true
		}
		for _, id := range removed {
			r.changed[id] = true
		}
	}
}

// ScheduledMessages reads the peer queue without needing a connection.
// Thread IDs are local to the session, so only filter after reading it.
func (s *Store) ScheduledMessages(ctx context.Context, chat int64) ([]model.ScheduledMessage, error) {
	c := s.history
	c.mu.Lock()
	peer, top := c.threadChat(chat)
	topic, cache := c.isTopic(chat), c.cache
	c.mu.Unlock()
	if cache == nil || peer == 0 {
		return nil, nil
	}
	messages, err := cache.ScheduledMessages(ctx, peer)
	if err != nil {
		return nil, err
	}
	if top != 0 {
		messages = slices.DeleteFunc(messages, func(m model.ScheduledMessage) bool {
			return !inThread(m.Message, top, topic)
		})
	}
	for i := range messages {
		messages[i].Message = s.applyScheduledEmoji(ctx, peer, messages[i])
	}
	// Local requests, on their way or failed, have no server queue ID. Keep
	// their outbox key for retry/cancel and never write them to the server
	// snapshot or its hash.
	s.outbox.mu.Lock()
	defer s.outbox.mu.Unlock()
	// An older cache may contain a push saved just before a restart.
	messages = slices.DeleteFunc(messages, func(m model.ScheduledMessage) bool {
		return s.outbox.ghostScheduled(peer, int(m.ID))
	})
	n := len(messages)
	me := s.Me()
	for _, e := range s.outbox.entries {
		if e.Chat != chat || e.Request.Schedule.IsZero() {
			continue
		}
		for i, m := range e.Messages {
			if e.Cancelled[i] || e.fileDone(i) {
				continue
			}
			id := model.ScheduledID(m.Key.MessageID)
			m.Key.MessageID = 0
			m.Sending, m.SendError = true, e.Error
			if e.Peer.Rights.Self || s.savedChat(peer) {
				// Telegram has a reminder as the account's own until it
				// comes, and what is on its way must not change sides.
				m.Outgoing, m.SenderID, m.SenderName = true, me.ID, me.Name()
			}
			m.ContentRevision = model.Revision(m)
			messages = append(messages, model.ScheduledMessage{ID: id, Schedule: e.Request.Schedule, Message: m})
		}
	}
	if len(messages) != n {
		model.SortScheduled(messages)
	}
	return messages, nil
}

func scheduleDate(when model.Schedule) int {
	if when.WhenOnline {
		return scheduledWhenOnline
	}
	return int(when.At.Unix())
}

// scheduledHash follows Telegram Desktop's ScheduledMessages::countListHash.
// In reverse delivery order each ID is followed by both dates, even
// when the edit date is absent.
func scheduledHash(queue []model.ScheduledMessage) int64 {
	var h uint64
	for _, item := range slices.Backward(queue) {
		edit := item.Message.EditedAt
		if edit.IsZero() {
			edit = item.Message.HiddenEditAt
		}
		h = telegramHash(h, int64(item.ID))
		var edited int64
		if !edit.IsZero() {
			edited = edit.Unix()
		}
		h = telegramHash(h, edited)
		h = telegramHash(h, int64(scheduleDate(item.Schedule)))
	}
	return int64(h)
}

// A push or a history read can beat the random ID mapping in the send
// reply. Hold new rows in memory only, without hiding existing schedules
// or locking across the RPC. The caller holds scheduled.mu.
func (s *Store) holdNew(ctx context.Context, chat int64, items []model.ScheduledMessage, removed []model.ScheduledID, full *scheduledRead) ([]model.ScheduledMessage, error) {
	q := &s.scheduled
	if chat != q.awaiting {
		return items, nil
	}
	var known map[model.ScheduledID]bool
	if len(items) > 0 {
		current, err := s.Cache().ScheduledMessages(ctx, chat)
		if err != nil {
			return nil, err
		}
		known = make(map[model.ScheduledID]bool, len(current))
		for _, m := range current {
			known[m.ID] = true
		}
	}
	if full != nil {
		for id := range q.held {
			if !full.changed[id] {
				delete(q.held, id)
			}
		}
	}
	for _, id := range removed {
		delete(q.held, id)
	}
	var visible []model.ScheduledMessage
	for _, m := range items {
		if known[m.ID] {
			visible = append(visible, m)
		} else {
			if q.held == nil {
				q.held = make(map[model.ScheduledID]model.ScheduledMessage)
			}
			q.held[m.ID] = m
		}
	}
	return visible, nil
}

// Publish concurrent schedules from other devices once the outbox knows
// its own IDs. Called on acknowledgement and on every exit from delivery.
func (s *Store) finishGhostRequest() {
	q := &s.scheduled
	q.mu.Lock()
	chat, held := q.awaiting, q.held
	q.awaiting, q.held = 0, nil
	var items []model.ScheduledMessage
	for id, m := range held {
		if !s.ghostScheduled(chat, int(id)) {
			items = append(items, m)
		}
	}
	if len(items) == 0 {
		q.mu.Unlock()
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := s.Cache().UpdateScheduledMessages(ctx, chat, items, nil)
	if err == nil {
		q.changed(chat, false, items, nil)
	}
	q.mu.Unlock()
	if err != nil {
		log.Printf("outbox: concurrent schedules: %v", err)
		return
	}
	s.changed()
}

// Compare identities, never a guess at the delay: the user too may
// schedule for a few seconds ahead. The caller holds scheduled.mu.
func (s *Store) ghostScheduled(chat int64, id int) bool {
	q := &s.outbox
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.ghostScheduled(chat, id)
}

// The caller holds the outbox lock.
func (q *outgoingQueue) ghostScheduled(chat int64, id int) bool {
	for _, e := range q.entries {
		if e.Peer.key() == chat {
			for _, scheduled := range e.Scheduled {
				if scheduled == id {
					return true
				}
			}
		}
	}
	return false
}

// A channel video awaiting conversion has a processing estimate in date.
// Neither that nor a ghost send belongs in the user's schedule.
func (s *Store) scheduledItem(ctx context.Context, chat int64, raw *tg.Message) (model.ScheduledMessage, bool, error) {
	if raw.ID <= 0 || raw.Date <= 0 || peerID(raw.PeerID) != chat || chat == 0 {
		return model.ScheduledMessage{}, false, errors.New("invalid scheduled message")
	}
	if raw.VideoProcessingPending || s.ghostScheduled(chat, raw.ID) {
		return model.ScheduledMessage{}, false, nil
	}
	m, err := s.detachedContent(ctx, raw, true)
	if err != nil {
		return model.ScheduledMessage{}, false, err
	}
	m.Key.MessageID = 0
	when := model.Schedule{At: m.Date, Repeat: time.Duration(raw.ScheduleRepeatPeriod) * time.Second}
	if raw.Date == scheduledWhenOnline {
		when = model.Schedule{WhenOnline: true}
		m.Date = time.Time{}
	}
	m.ContentRevision = model.Revision(m)
	return model.ScheduledMessage{ID: model.ScheduledID(raw.ID), Schedule: when, Message: m}, true, nil
}

func (s *Store) applyScheduledUpdate(ctx context.Context, update tg.UpdateClass) error {
	cache := s.Cache()
	if cache == nil {
		return nil
	}
	q := &s.scheduled
	q.mu.Lock()
	defer q.mu.Unlock()
	var chat int64
	var items []model.ScheduledMessage
	var removed []model.ScheduledID
	switch u := update.(type) {
	case *tg.UpdateNewScheduledMessage:
		raw, ok := u.Message.(*tg.Message)
		if !ok {
			return nil
		}
		chat = peerID(raw.PeerID)
		item, show, err := s.scheduledItem(ctx, chat, raw)
		if err != nil {
			return err
		}
		if show {
			items = append(items, item)
		} else {
			removed = append(removed, model.ScheduledID(raw.ID))
		}
	case *tg.UpdateDeleteScheduledMessages:
		chat = peerID(u.Peer)
		for _, id := range u.Messages {
			removed = append(removed, model.ScheduledID(id))
		}
	}
	visible, err := s.holdNew(ctx, chat, items, removed, nil)
	if err != nil {
		return err
	}
	if err := cache.UpdateScheduledMessages(ctx, chat, visible, removed); err != nil {
		return err
	}
	q.changed(chat, false, items, removed)
	return nil
}

func scheduledIDs(ids []model.ScheduledID) ([]int, error) {
	var result []int
	for _, id := range ids {
		if id <= 0 || id > 0x7fffffff {
			return nil, errors.New("invalid scheduled ID")
		}
		result = append(result, int(id))
	}
	return result, nil
}

// RefreshScheduledMessages updates the underlying peer even for a topic:
// a topic's subset must never replace the rest of the forum's schedule.
func (s *Store) RefreshScheduledMessages(ctx context.Context, chat int64, ids ...model.ScheduledID) error {
	chat = s.realChat(chat)
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	cache := s.Cache()
	if cache == nil {
		return errors.New("schedule cache unavailable")
	}
	wanted, err := scheduledIDs(ids)
	if err != nil {
		return err
	}
	q := &s.scheduled
	read := q.start(chat)
	defer q.end(read)
	var res tg.MessagesMessagesClass
	if len(wanted) == 0 {
		current, err := cache.ScheduledMessages(ctx, chat)
		if err != nil {
			return err
		}
		res, err = api.MessagesGetScheduledHistory(ctx, &tg.MessagesGetScheduledHistoryRequest{Peer: peer.input(), Hash: scheduledHash(current)})
		if err != nil {
			return err
		}
	} else {
		res, err = api.MessagesGetScheduledMessages(ctx, &tg.MessagesGetScheduledMessagesRequest{Peer: peer.input(), ID: wanted})
		if err != nil {
			return err
		}
	}
	if res == nil {
		return errors.New("empty scheduled history reply")
	}
	found, ok := res.AsModified()
	if !ok {
		return nil
	}
	s.rememberPeers(found.GetUsers(), found.GetChats())
	notify := false
	defer func() {
		if notify {
			s.changed()
		}
	}()
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.api() != api || read.replaced {
		return nil
	}
	var items []model.ScheduledMessage
	missing := slices.DeleteFunc(slices.Clone(ids), func(id model.ScheduledID) bool { return read.changed[id] })
	for _, raw := range found.GetMessages() {
		msg, ok := raw.(*tg.Message)
		if !ok || read.changed[model.ScheduledID(msg.ID)] || len(wanted) != 0 && !slices.Contains(wanted, msg.ID) {
			continue
		}
		item, show, err := s.scheduledItem(ctx, chat, msg)
		if err != nil {
			return err
		}
		if show {
			items = append(items, item)
			missing = slices.DeleteFunc(missing, func(id model.ScheduledID) bool { return item.ID == id })
		}
	}
	var full *scheduledRead
	if len(wanted) == 0 {
		full = read
		if len(read.changed) > 0 {
			current, err := cache.ScheduledMessages(ctx, chat)
			if err != nil {
				return err
			}
			for _, m := range current {
				if read.changed[m.ID] {
					items = append(items, m)
				}
			}
		}
	}
	visible, err := s.holdNew(ctx, chat, items, missing, full)
	if err != nil {
		return err
	}
	if full != nil {
		err = cache.ReplaceScheduledMessages(ctx, chat, visible)
	} else {
		err = cache.UpdateScheduledMessages(ctx, chat, visible, missing)
	}
	if err == nil {
		q.changed(chat, len(wanted) == 0, items, missing)
		notify = true
	}
	return err
}

// requestSchedule discovers a writable chat's queue on first view or
// after missing channel updates. The caller holds c.mu.
func (s *Store) requestSchedule(chat int64) {
	c := s.history
	if c.closing || c.api == nil || c.cache == nil {
		return
	}
	c.wg.Go(func() {
		defer crash.Recover("open scheduled messages", nil)
		if s.CanSend(chat) {
			_ = s.RefreshScheduledMessages(c.ctx, chat)
		}
	})
}

// Recheck cached queues after reconnect or a gap in updates. The worker
// stops with this connection and never makes one request per dialog.
func (s *Store) refreshScheduledQueues() {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	api, cache := c.api, c.cache
	if api == nil || cache == nil || c.closing {
		return
	}
	var shown []int64
	for _, id := range c.watch.watched {
		if !slices.Contains(shown, id) {
			shown = append(shown, id)
		}
	}
	c.wg.Go(func() {
		defer crash.Recover("refresh scheduled messages", nil)
		chats, err := cache.ScheduledChats(c.ctx)
		if err != nil {
			return
		}
		for _, id := range shown {
			if s.CanSend(id) && !slices.Contains(chats, id) {
				chats = append(chats, id)
			}
		}
		for _, chat := range chats {
			if c.ctx.Err() != nil || s.api() != api {
				return
			}
			_ = s.RefreshScheduledMessages(c.ctx, chat)
		}
	})
}
