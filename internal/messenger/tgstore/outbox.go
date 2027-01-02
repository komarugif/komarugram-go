// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/pool"
	"github.com/gotd/td/rpc"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// outgoingEntry owns the immutable request, routing and presentation data.
// Progress is committed after each accepted request, including parts of albums.
type outgoingEntry struct {
	Uploads        map[int]*uploadCheckpoint `json:",omitempty"`
	Chat           int64
	Peer           peerRecord
	Top            int
	ThreadPost     model.MessageKey
	Topic          bool
	ThreadTop      int
	Request        model.OutgoingMessage
	Draft          *model.Draft
	Messages       []model.Message
	Created        time.Time
	Attempts       int
	RetryAt        time.Time
	Error          string
	LocalEmoji     bool
	EmojiLocal     map[int64]bool
	LocalSticker   bool
	ResolveSticker bool
	Done           map[int64]int
	Forward        *outgoingForward
	// Cancelled are the files, by their place in the message, taken out of it.
	Cancelled map[int]bool `json:",omitempty"`
	// Scheduled are the ids, among the scheduled of the chat, of the messages
	// Telegram took to send later, until it does; Due is when, by its clock,
	// 0 for what goes at once (send_later.go).
	Scheduled map[int64]int `json:",omitempty"`
	Due       int           `json:",omitempty"`
	pending   []*pendingMessage
	result    *outgoingResult
	// cancels end the uploads going on, sending are the files a request
	// carries: both by a file's place. stop ends delivering the message, and
	// abandoned says it has nothing left to deliver. alive tells that a file
	// moved. The queue's lock guards them all but alive, the worker's.
	cancels   map[int]context.CancelFunc
	sending   map[int]bool
	stop      context.CancelFunc
	abandoned bool
	// calledOff: one that did not go is not tried again (cancelPaced).
	calledOff bool
	alive     func()
}

type outgoingResult struct {
	done     chan struct{}
	err      error
	finished bool
}

type outgoingQueue struct {
	// current is the message the worker is delivering.
	current *outgoingEntry
	// uploads is how far its files went, with a lock of its own.
	uploads uploadTable
	// pacedAt is when the next of the messages sent to several chats
	// together may go (OutgoingMessage.Paced).
	pacedAt time.Time
	// pacedFlood is set while that is for Telegram to have asked to wait,
	// and pacedTotal is how many they were since none was left.
	pacedFlood     bool
	pacedTotal     int
	mu             sync.Mutex
	entries        []*outgoingEntry
	loaded, closed bool
	staging        map[int64]bool
	wake           chan struct{}
	cancel         context.CancelFunc
	wg             sync.WaitGroup
}

func (s *Store) restoreOutgoing(ctx context.Context) error {
	q := &s.outbox
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.loaded {
		return nil
	}
	cache := s.Cache()
	if cache == nil {
		return errors.New("outbox: cache unavailable")
	}
	rows, err := cache.Outgoing(ctx)
	if err != nil {
		return err
	}
	var local []model.Message
	if _, err := cache.Get(ctx, "local-premium/stickers", &local); err != nil {
		log.Printf("outbox: local stickers: %v", err)
	}
	s.history.mu.Lock()
	s.history.localStickers = local
	for _, m := range local {
		s.history.pending.seq = max(s.history.pending.seq, -int(m.Key.MessageID)-pendingIDBase)
	}
	s.history.mu.Unlock()
	for _, row := range rows {
		e := new(outgoingEntry)
		if err := json.Unmarshal(row, e); err != nil {
			// One message that cannot be read must not lock the account out.
			log.Printf("outbox: %v", err)
			continue
		}
		e.result = &outgoingResult{done: make(chan struct{})}
		if e.Error != "" {
			e.result.err = errors.New(e.Error)
			e.result.finished = true
			close(e.result.done)
		}
		if e.Done == nil {
			e.Done = map[int64]int{}
		}
		for index, msg := range e.Messages {
			if !e.Cancelled[index] {
				s.restoreOutgoingPreview(ctx, msg.Media, msg.Kind)
			}
		}
		s.history.mu.Lock()
		if _, ok := s.history.peers[e.Peer.key()]; !ok {
			s.history.setPeer(e.Peer.key(), e.Peer)
		}
		if isThread(e.Chat) {
			if s.history.threads == nil {
				s.history.threads = map[int64]*thread{}
				s.history.threadIDs = map[model.MessageKey]int64{}
			}
			s.history.threads[e.Chat] = &thread{post: e.ThreadPost, group: e.Peer.key(), top: e.ThreadTop, topic: e.Topic}
			s.history.threadIDs[e.ThreadPost] = e.Chat
		}
		for index, msg := range e.Messages {
			msg.Sending, msg.SendError = true, e.Error
			p := &pendingMessage{scheduled: !e.Request.Schedule.IsZero(), chat: e.Chat, msg: msg, id: model.MessageID(e.Done[outgoingRandomID(e.Request.RandomID, index)])}
			e.pending = append(e.pending, p)
			// A cancelled file keeps its place, and shows no more.
			if e.Cancelled[index] {
				continue
			}
			s.history.pending.list = append(s.history.pending.list, p)
			if seq := -int(msg.Key.MessageID) - pendingIDBase; seq > s.history.pending.seq {
				s.history.pending.seq = seq
			}
		}
		s.history.touchPending(e.Chat)
		s.history.mu.Unlock()
		s.addUploads(e)
		q.entries = append(q.entries, e)
	}
	q.loaded = true
	if _, err := cache.Get(ctx, pacedTotalKey, &q.pacedTotal); err != nil {
		log.Printf("outbox: %v", err)
	}
	s.notePaced()
	return nil
}

func (s *Store) QueueMessage(ctx context.Context, chat int64, msg model.OutgoingMessage) error {
	if handled, err := s.sendEphemeral(ctx, chat, msg); handled {
		return err
	}
	_, err := s.enqueueOutgoing(ctx, chat, msg)
	if err == nil {
		s.startOutgoing()
	}
	return err
}

// Send waits for delivery; the composer uses QueueMessage so that the next
// message can be written as soon as this one has been saved locally.
func (s *Store) Send(ctx context.Context, chat int64, msg model.OutgoingMessage) error {
	if handled, err := s.sendEphemeral(ctx, chat, msg); handled {
		return err
	}
	e, err := s.enqueueOutgoing(ctx, chat, msg)
	if err != nil {
		return err
	}
	s.startOutgoing()
	return s.waitOutgoingResult(ctx, e)
}

func (s *Store) waitOutgoingResult(ctx context.Context, e *outgoingEntry) error {
	s.outbox.mu.Lock()
	result := e.result
	s.outbox.mu.Unlock()
	select {
	case <-result.done:
		return result.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Store) enqueueOutgoing(ctx context.Context, chat int64, msg model.OutgoingMessage) (*outgoingEntry, error) {
	if err := msg.Validate(); err != nil {
		return nil, err
	}
	if err := s.checkSend(chat, msg); err != nil {
		return nil, err
	}
	q := &s.outbox
	q.mu.Lock()
	if e, err := q.queued(chat, msg.RandomID); e != nil || err != nil {
		q.mu.Unlock()
		return e, err
	}
	// Copying the attachments may take long, and delivery goes on meanwhile.
	if q.staging[msg.RandomID] {
		q.mu.Unlock()
		return nil, errors.New("outbox: message is being queued")
	}
	if q.staging == nil {
		q.staging = map[int64]bool{}
	}
	q.staging[msg.RandomID] = true
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		delete(q.staging, msg.RandomID)
		q.mu.Unlock()
	}()
	c := s.history
	c.mu.Lock()
	real, top := c.threadChat(chat)
	if c.isTopic(chat) && top == model.GeneralTopic {
		top = 0
	}
	peer, ok := c.peers[real]
	cache := c.cache
	c.mu.Unlock()
	if !ok {
		return nil, errors.New("unknown chat")
	}
	if cache == nil {
		return nil, errors.New("outbox: cache unavailable")
	}
	if err := s.checkSchedule(peer, msg.Schedule); err != nil {
		return nil, err
	}
	// Clone all slices and pointers: the caller is free to change its draft.
	b, err := json.Marshal(msg)
	if err != nil {
		return nil, err
	}
	var copied model.OutgoingMessage
	if err = json.Unmarshal(b, &copied); err != nil {
		return nil, err
	}
	msg = copied
	e := &outgoingEntry{Chat: chat, Peer: peer, Top: top, Request: msg, Created: time.Now(), Done: map[int64]int{}, result: &outgoingResult{done: make(chan struct{})}}
	if msg.Story == nil && (msg.Item == nil || !msg.Item.Media.Playlist) {
		// What is forwarded is not what is written in the chat: it leaves
		// the draft there.
		e.Draft = s.draft(chat)
	}
	c.mu.Lock()
	if thread := c.threads[chat]; thread != nil {
		e.ThreadPost, e.Topic, e.ThreadTop = thread.post, thread.topic, thread.top
	}
	c.mu.Unlock()
	local := s.local().Media && !s.Premium().Active
	// Saved Messages take paid emoji from anyone: they go as they are.
	e.LocalEmoji = local && !s.savedChat(chat)
	if e.LocalEmoji {
		e.EmojiLocal = s.localEmojiKinds(ctx, chat, msg.Entities)
	}
	e.LocalSticker = local && msg.Item != nil && msg.Item.Media.Kind == model.MessageSticker && msg.Item.Media.Media != nil && msg.Item.Media.Media.Premium
	e.ResolveSticker = local && msg.Item != nil && msg.Item.Media.Kind == model.MessageSticker && msg.Item.Media.Media != nil && !msg.Item.Media.Media.PremiumKnown && !msg.Item.Media.Media.Premium
	paths := outgoingPaths(msg)
	pending, err := s.outgoingMessages(ctx, chat, msg, e.Created)
	if err != nil {
		return nil, err
	}
	e.pending = pending
	for _, p := range pending {
		e.Messages = append(e.Messages, p.msg)
	}
	// Stored paths are display names; file contents are staged in the same
	// transaction. Actual paths are materialized only for an upload attempt.
	if msg.Path != "" {
		e.Request.Path = filepath.Base(msg.Path)
	}
	if msg.Files != nil {
		for i, path := range msg.Files.Paths {
			e.Request.Files.Paths[i] = filepath.Base(path)
		}
	}
	if err := cache.PutOutgoing(ctx, msg.RandomID, e, paths); err != nil {
		return nil, err
	}
	q.mu.Lock()
	if q.closed {
		// It is kept, and goes when the account is opened again.
		q.mu.Unlock()
		return nil, errors.New("outbox: closed")
	}
	c.mu.Lock()
	c.pending.list = append(c.pending.list, pending...)
	c.touchPending(chat)
	c.mu.Unlock()
	s.addUploads(e)
	s.addPaced(e)
	q.entries = append(q.entries, e)
	s.notePaced()
	if !msg.Schedule.IsZero() {
		s.scheduled.revision.Add(1)
	}
	q.mu.Unlock()
	s.changed()
	return e, nil
}

// queued is the entry already queued as randomID, if any, for chat. The caller
// holds q.mu.
func (q *outgoingQueue) queued(chat, randomID int64) (*outgoingEntry, error) {
	if q.closed {
		return nil, errors.New("outbox: closed")
	}
	for _, e := range q.entries {
		if e.Request.RandomID == randomID {
			if e.Chat != chat {
				return nil, errors.New("outbox: message identity already used")
			}
			return e, nil
		}
	}
	return nil, nil
}

func outgoingPaths(msg model.OutgoingMessage) []string {
	if msg.Files != nil {
		return append([]string(nil), msg.Files.Paths...)
	}
	if msg.Path != "" {
		return []string{msg.Path}
	}
	return nil
}

func (s *Store) startOutgoing() {
	q := &s.outbox
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return
	}
	if q.wake == nil {
		q.wake = make(chan struct{}, 1)
		ctx, cancel := context.WithCancel(context.Background())
		q.cancel = cancel
		q.wg.Add(1)
		go func() {
			defer q.wg.Done()
			defer crash.Recover("outbox", func(p *crash.Panic) {
				q.mu.Lock()
				q.wake = nil
				q.mu.Unlock()
				s.outgoingPanicked(p)
			})
			s.runOutgoing(ctx)
		}()
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (s *Store) stopOutgoing() {
	q := &s.outbox
	q.mu.Lock()
	q.closed = true
	if q.cancel != nil {
		q.cancel()
	}
	q.mu.Unlock()
	q.wg.Wait()
}

// outgoingOrder is what goes in the order it was written: the messages of a
// chat that go at once, and those scheduled there for one date, which
// Telegram sends in the order it took them.
type outgoingOrder struct {
	chat int64
	date int
}

func (s *Store) runOutgoing(ctx context.Context) {
	q := &s.outbox
	for ctx.Err() == nil {
		later := s.ghostSettings().SendLater
		s.history.mu.Lock()
		online := s.history.api != nil
		s.history.mu.Unlock()
		q.mu.Lock()
		var next *outgoingEntry
		blocked := map[outgoingOrder]bool{}
		// With nothing on its way, the worker sleeps until it is woken.
		wait := time.Duration(-1)
		for _, e := range q.entries {
			order := outgoingOrder{chat: e.Chat}
			if !e.Request.Schedule.IsZero() {
				order.date = scheduleDate(e.Request.Schedule)
			}
			if e.Error != "" || blocked[order] {
				continue
			}
			// One with Telegram already holds back only what would go at once,
			// and so before it.
			if !later || !e.waits() {
				blocked[order] = true
			}
			delay := time.Until(e.RetryAt)
			if e.Request.Paced && !e.waits() {
				delay = max(delay, time.Until(q.pacedAt))
			}
			// A sticker that stays on this device needs no connection.
			if !online && !e.LocalSticker {
				delay = max(delay, time.Second)
			}
			if delay > 0 {
				if wait < 0 || delay < wait {
					wait = delay
				}
				continue
			}
			next = e
			break
		}
		// Taken in the same breath: a cancel must see it is on its way.
		q.current = next
		wake := q.wake
		q.mu.Unlock()
		if next != nil {
			err := s.deliverOutgoing(ctx, next)
			if ctx.Err() != nil {
				return
			}
			s.finishOutgoing(next, err)
			q.mu.Lock()
			q.current = nil
			q.mu.Unlock()
			continue
		}
		var timer <-chan time.Time
		if wait >= 0 {
			timer = time.After(wait)
		}
		select {
		case <-ctx.Done():
			return
		case <-wake:
		case <-timer:
		}
	}
}

func (s *Store) deliverOutgoing(ctx context.Context, e *outgoingEntry) (err error) {
	defer crash.Recover("outgoing message", func(p *crash.Panic) { err = p })
	defer s.finishGhostRequest()
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	// However long it takes, delivery goes on while it moves; out of time, it
	// is an attempt that may have sent a whole upload (outgoingRetry).
	var stalled atomic.Bool
	timer := outgoingAfter(outgoingPatience, func() {
		stalled.Store(true)
		cancel()
	})
	defer timer.Stop()
	e.alive = func() { timer.Reset(outgoingPatience) }
	defer func() {
		if err != nil && stalled.Load() {
			err = context.DeadlineExceeded
		}
	}()
	q := &s.outbox
	q.mu.Lock()
	if e.abandoned {
		q.mu.Unlock()
		return errOutgoingCancelled
	}
	e.stop = cancel
	waits := e.waits()
	q.mu.Unlock()
	defer func() {
		q.mu.Lock()
		e.stop, e.sending = nil, nil
		q.mu.Unlock()
	}()
	if waits {
		return s.checkLater(ctx, e)
	}
	if e.ResolveSticker {
		if err := s.resolveOutgoingSticker(ctx, e); err != nil {
			return err
		}
	}
	if e.Forward != nil {
		return s.deliverForward(ctx, e)
	}
	msg := e.Request
	if msg.Files == nil {
		if _, ok := s.part(e, msg.RandomID); ok {
			return s.restoreOutgoingEmoji(ctx, e)
		}
	}
	paths := outgoingPaths(msg)
	if len(paths) > 0 {
		dir, err := os.MkdirTemp("", "komarugram-outbox-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		materialized := make([]string, len(paths))
		for i, name := range paths {
			// Of a file alone, its cancel ends all this.
			if msg.Files != nil && s.fileCancelled(e, i) {
				continue
			}
			folder := filepath.Join(dir, fmt.Sprint(i))
			if err := os.Mkdir(folder, 0700); err != nil {
				return err
			}
			path := filepath.Join(folder, filepath.Base(name))
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			err = s.Cache().WriteOutgoingFile(ctx, msg.RandomID, i, f)
			if closeErr := f.Close(); err == nil {
				err = closeErr
			}
			if err != nil {
				return err
			}
			materialized[i] = path
		}
		if msg.Files != nil {
			files := *msg.Files
			files.Paths = materialized
			msg.Files = &files
		} else {
			msg.Path = materialized[0]
		}
	}
	if e.LocalSticker {
		if !e.Request.Schedule.IsZero() {
			return errors.New("a device-only sticker cannot be scheduled")
		}
		return s.keepLocalSticker(ctx, e)
	}
	err = s.sendOnce(ctx, e.Chat, msg, e)
	if msg.Item != nil && tgerr.Is(err, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_EMPTY", "FILE_REFERENCE_INVALID") {
		if err = s.refreshReference(ctx, msg.Item.Media); err == nil {
			err = s.sendOnce(ctx, e.Chat, msg, e)
		}
	}
	return err
}

// outgoingBackoff is the wait before the first retry of what was sent, which
// doubles with each attempt; the store's tests wait less (main_test.go).
var outgoingBackoff = time.Second

// outgoingRetry is how long to wait before asking again after err, if at all.
// Waiting for Telegram or for the network spends no attempts: however long they
// last, the message goes in the end. An attempt out of time may have sent a
// whole upload, and a server error may not pass, so those of them are limited.
func outgoingRetry(err error, attempts int) (time.Duration, bool) {
	if errors.Is(err, model.ErrInlineExpired) {
		// Its answer is gone: it would fail for ever.
		return 0, false
	}
	if delay, ok := tgerr.AsFloodWait(err); ok {
		return max(time.Second, delay), true
	}
	backoff := outgoingBackoff << min(attempts, 5)
	var serverError *tgerr.Error
	if errors.As(err, &serverError) {
		return backoff, serverError.Code >= 500 && attempts < 5
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return backoff, attempts < 5
	}
	var network net.Error
	if errors.As(err, &network) || errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.Canceled) || errors.Is(err, errNotConnected) || errors.Is(err, net.ErrClosed) || errors.Is(err, pool.ErrConnDead) || errors.Is(err, rpc.ErrEngineClosed) {
		return backoff, true
	}
	return 0, false
}

// outgoingPace is the pause after each of the messages sent to several chats
// together. Telegram tells no numbers for accounts. To bots it does: a message
// a second to a chat, 20 a minute to a group, 30 a second in all; libraries for
// accounts keep to about 30 a minute in all, which this is. Tests wait less.
var outgoingPace = 2 * time.Second

// pace has the messages that go with e wait their turn after it, or for as
// long as Telegram asked to: the wait is the account's, whatever chat it was
// told for. What Telegram takes for spam ends them all, not to ask for each.
// The caller holds q.mu.
func (s *Store) pace(e *outgoingEntry, err error) {
	if !e.Request.Paced {
		return
	}
	q := &s.outbox
	defer s.notePaced()
	wait := outgoingPace
	q.pacedFlood = false
	if flood, ok := tgerr.AsFloodWait(err); ok {
		q.pacedFlood = true
		wait = max(wait, flood)
	}
	q.pacedAt = time.Now().Add(wait)
	if !tgerr.Is(err, "PEER_FLOOD") {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, other := range q.entries {
		if other != e && other.Request.Paced && other.Error == "" && !other.waits() {
			s.keepOutgoingError(ctx, other, err, true)
		}
	}
	s.changed()
}

func (s *Store) finishOutgoing(e *outgoingEntry, err error) {
	q := &s.outbox
	q.mu.Lock()
	defer q.mu.Unlock()
	defer s.pace(e, err)
	if e.abandoned || err != nil && e.calledOff {
		s.dropOutgoing(e)
		s.changed()
		return
	}
	if err == nil && e.waits() && !s.arrived(e) {
		// Telegram has it: who waits for it to be sent waits no more, and the
		// history shows it on its way until it is.
		s.awaitLater(e)
		if !e.result.finished {
			e.result.finished = true
			close(e.result.done)
		}
		s.changed()
		return
	}
	if e.Peer.Rights.Megagroup && !e.LocalSticker && e.Request.Schedule.IsZero() && !e.waits() {
		s.slowModeResult(e.Peer.key(), err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err == nil {
		err = s.Cache().DropOutgoing(ctx, e.Request.RandomID)
	}
	if err == nil {
		for i, other := range q.entries {
			if other == e {
				q.entries = append(q.entries[:i], q.entries[i+1:]...)
				break
			}
		}
		for _, p := range e.pending {
			q.uploads.remove(p.msg.Key)
		}
		s.dropPending(e.pending...)
	} else {
		e.Attempts++
		delay, retry := outgoingRetry(err, e.Attempts)
		if retry {
			e.RetryAt = time.Now().Add(delay)
		}
		s.keepOutgoingError(ctx, e, err, !retry)
	}
	if err == nil && !e.result.finished {
		e.result.finished = true
		close(e.result.done)
	}
	s.changed()
}

// keepOutgoingError keeps that sending e failed with err, for good when final
// is set: until the user asks for it again. The caller holds the queue's lock.
func (s *Store) keepOutgoingError(ctx context.Context, e *outgoingEntry, err error, final bool) {
	if final {
		e.Error = err.Error()
		s.sendFailure.Store(&model.SendFailure{Text: e.Error, NoFFprobe: errors.Is(err, model.ErrNoFFprobe), InlineExpired: errors.Is(err, model.ErrInlineExpired), TooSoon: errors.Is(err, model.ErrScheduleTooSoon)})
	}
	if saveErr := s.Cache().PutOutgoing(ctx, e.Request.RandomID, e, nil); saveErr != nil {
		e.Error = errors.Join(err, saveErr).Error()
	}
	s.history.mu.Lock()
	for _, p := range e.pending {
		p.msg.SendError = e.Error
		p.msg.ContentRevision++
		s.history.touchPending(p.chat)
	}
	s.history.mu.Unlock()
	if e.Error != "" && !e.Request.Schedule.IsZero() {
		s.scheduled.revision.Add(1)
	}
	if e.Error != "" && !e.result.finished {
		e.result.finished = true
		e.result.err = err
		close(e.result.done)
	}
}

// TakeSendFailure implements model.SendFailureSource.
func (s *Store) TakeSendFailure() (model.SendFailure, bool) {
	if f := s.sendFailure.Swap(nil); f != nil {
		return *f, true
	}
	return model.SendFailure{}, false
}

// outgoingPanicked goes on from a panic in the worker. The message it was
// delivering fails, if it is still queued: the panic may be its doing, and it must
// not come round again. The others had no part in it, and a new worker takes them;
// each turn has one message fewer, so that this ends. A panic with no message in
// hand is left to the next message or retry: nothing says it would not recur.
func (s *Store) outgoingPanicked(err error) {
	q := &s.outbox
	q.mu.Lock()
	current := q.current
	q.current = nil
	queued := current != nil && slices.Contains(q.entries, current)
	q.mu.Unlock()
	if current == nil {
		return
	}
	if queued {
		s.finishOutgoing(current, err)
	}
	s.startOutgoing()
}

func (s *Store) RetryOutgoing(key model.MessageKey) {
	q := &s.outbox
	func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		for _, e := range q.entries {
			for _, p := range e.pending {
				if p.msg.Key == key && e.Error != "" {
					if !e.Request.Schedule.IsZero() {
						s.scheduled.revision.Add(1)
					}
					e.Error = ""
					e.Attempts, e.calledOff = 0, false
					e.RetryAt = time.Time{}
					e.result = &outgoingResult{done: make(chan struct{})}
					s.history.mu.Lock()
					for _, p := range e.pending {
						p.msg.SendError = ""
						p.msg.ContentRevision++
						s.history.touchPending(p.chat)
					}
					s.history.mu.Unlock()
					_ = s.Cache().PutOutgoing(context.Background(), e.Request.RandomID, e, nil)
				}
			}
		}
		s.notePaced()
	}()
	s.startOutgoing()
	s.changed()
}

func (s *Store) CancelOutgoing(key model.MessageKey) {
	// Cancellation is offered only after delivery stopped with an error: an
	// in-flight request may already have reached Telegram. A scheduled one is
	// offered it while it waits its turn too.
	q := &s.outbox
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.removeLocalSticker(key) {
		return
	}
	for i, e := range q.entries {
		for _, p := range e.pending {
			if p.msg.Key == key && e.Error == "" && !e.Request.Schedule.IsZero() && q.current != e {
				s.dropOutgoing(e)
				// What waited for it to go first may go.
				select {
				case q.wake <- struct{}{}:
				default:
				}
				s.changed()
				return
			}
			if p.msg.Key == key && e.Error != "" {
				if s.Cache().DropOutgoing(context.Background(), e.Request.RandomID) != nil {
					return
				}
				q.entries = append(q.entries[:i], q.entries[i+1:]...)
				if !e.Request.Schedule.IsZero() {
					s.scheduled.revision.Add(1)
				}
				for _, p := range e.pending {
					q.uploads.remove(p.msg.Key)
					s.dropPending(p)
				}
				s.changed()
				return
			}
		}
	}
}
