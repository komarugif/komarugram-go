// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"log"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// Messages are pinned and unpinned one request each, and several at once meet
// a FLOOD_WAIT. They wait in a queue, as what is forwarded to several chats
// does (outbox.go): one goes after another, with outgoingPace between them,
// and as long after as Telegram asks; the queue is kept in the cache for the
// next start. What is in it shows done already.

var _ model.PinQueue = (*Store)(nil)

// pinQueueKey is where the cache keeps the queue.
const pinQueueKey = "pin-queue"

// pinPatience is how long one request may take.
const pinPatience = 30 * time.Second

// pinJob is a message to pin or to unpin, or all of a chat or a topic to
// unpin.
type pinJob struct {
	Chat int64
	Peer peerRecord
	// Top is the topic the message is in, where that is known, or the one to
	// unpin all of; 0 for a whole chat.
	Top int `json:",omitempty"`
	// ID is the message; 0 to unpin all.
	ID              model.MessageID `json:",omitempty"`
	Unpin           bool            `json:",omitempty"`
	Silent, OnlyMe  bool            `json:",omitempty"`
	Attempts, Batch int
	// Of is how many were asked for with it, done since or not.
	Of int
	// calledOff: refused now, or put off, it is not asked for again.
	calledOff bool
	// told is set while who asked for it waits to hear how it went.
	told chan error
}

// tell answers who waits for the job: nil once it is done or put off.
func (j *pinJob) tell(err error) {
	if j.told != nil {
		j.told <- err
		j.told = nil
	}
}

// in reports whether the job is of scope.
func (j *pinJob) in(scope pinScope) bool {
	return j.Chat == scope.chat && (scope.top == 0 || j.Top == scope.top || j.ID == 0 && j.Top == 0)
}

// pinQueue is the jobs to do, in their order. The conversation's lock guards
// it all but wg and saving.
type pinQueue struct {
	jobs []*pinJob
	// current is the one asked of Telegram now, among jobs still.
	current *pinJob
	// at is when the next may go, and flood set when that is for Telegram to
	// have asked to wait.
	at     time.Time
	flood  bool
	batch  int
	loaded bool
	closed bool
	wake   chan struct{}
	cancel context.CancelFunc
	wg     sync.WaitGroup
	// saving keeps the writes of the queue in their order.
	saving sync.Mutex
}

// drop takes out the jobs that match, but the one on its way, and reports
// whether there were any.
func (q *pinQueue) drop(match func(*pinJob) bool) (dropped bool) {
	q.jobs = slices.DeleteFunc(q.jobs, func(j *pinJob) bool {
		if j == q.current || !match(j) {
			return false
		}
		j.tell(nil)
		dropped = true
		return true
	})
	return dropped
}

// pinsAsked is what the queue makes of the pinned messages of a scope.
type pinsAsked struct {
	// all: those before are unpinned.
	all bool
	// pin has the messages asked for last, true to be pinned.
	pin map[model.MessageID]bool
}

// asked is what is in the queue for scope. The caller holds c.mu.
func (c *conversation) asked(scope pinScope) pinsAsked {
	out := pinsAsked{}
	for _, j := range c.pinQueue.jobs {
		switch {
		case j.ID != 0 && j.in(scope):
			if out.pin == nil {
				out.pin = map[model.MessageID]bool{}
			}
			out.pin[j.ID] = !j.Unpin
		case j.ID != 0 || j.Chat != scope.chat:
		case j.in(scope) && (j.Top == 0 || scope.top != 0):
			out = pinsAsked{all: true}
		case scope.top == 0:
			// One topic of the chat.
			if out.pin == nil {
				out.pin = map[model.MessageID]bool{}
			}
			for _, id := range c.knownPins(pinScope{chat: j.Chat, top: j.Top}) {
				out.pin[id] = false
			}
		}
	}
	return out
}

// unpins reports whether a pinned message is to be unpinned.
func (a pinsAsked) unpins(id model.MessageID) bool {
	pin, ok := a.pin[id]
	return ok && !pin || !ok && a.all
}

// pins are the messages to be pinned, in the order of ids.
func (a pinsAsked) pins() []model.MessageID {
	var out []model.MessageID
	for id, pin := range a.pin {
		if pin {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return out
}

// PinMessages implements model.MessagePinner.
func (s *Store) PinMessages(ctx context.Context, chat int64, ids []model.MessageID, o model.PinOptions) error {
	c := s.history
	c.mu.Lock()
	scope := c.pinsOf(chat)
	peer := c.peers[scope.chat]
	if peer.ID == 0 {
		c.mu.Unlock()
		return errUnknownPeer
	}
	var jobs []*pinJob
	for _, id := range ids {
		c.pinQueue.drop(func(j *pinJob) bool { return j.Chat == scope.chat && j.ID == id && j.Unpin })
		asked := c.asked(scope)
		if asked.pin[id] || c.isPinned(chat, scope, id) && !asked.unpins(id) {
			continue
		}
		j := &pinJob{Chat: scope.chat, Peer: peer, Top: scope.top, ID: id, Silent: true, OnlyMe: o.OnlyMe}
		if m, ok := c.messageKnown(model.MessageKey{AccountID: c.account, ChatID: scope.chat, MessageID: id}); ok && j.Top == 0 {
			j.Top = m.TopicID()
		}
		jobs = append(jobs, j)
	}
	if len(jobs) > 0 {
		// One notification for them all, as Telegram Desktop.
		jobs[len(jobs)-1].Silent = o.Silent
	}
	return s.queuePins(ctx, scope.chat, jobs)
}

// UnpinMessages implements model.MessageUnpinner. What waits to be pinned is
// not.
func (s *Store) UnpinMessages(ctx context.Context, chat int64, ids []model.MessageID) error {
	c := s.history
	c.mu.Lock()
	scope := c.pinsOf(chat)
	peer := c.peers[scope.chat]
	if peer.ID == 0 {
		c.mu.Unlock()
		return errUnknownPeer
	}
	var jobs []*pinJob
	if len(ids) == 0 {
		c.pinQueue.drop(func(j *pinJob) bool { return j.in(scope) && (scope.top == 0 || j.Top == scope.top) })
		jobs = append(jobs, &pinJob{Chat: scope.chat, Peer: peer, Top: scope.top, Unpin: true})
	}
	for _, id := range ids {
		dropped := c.pinQueue.drop(func(j *pinJob) bool { return j.Chat == scope.chat && j.ID == id && !j.Unpin })
		if dropped && !c.isPinned(chat, scope, id) || c.asked(scope).unpins(id) {
			continue
		}
		jobs = append(jobs, &pinJob{Chat: scope.chat, Peer: peer, Top: scope.top, ID: id, Unpin: true})
	}
	return s.queuePins(ctx, scope.chat, jobs)
}

// queuePins puts jobs of chat in the queue. With nothing before them it
// returns how the first went, for the refusal of one the account may not do to
// be told where it was asked; nil once it is put off, as for a FLOOD_WAIT. The
// caller holds c.mu, which it unlocks.
func (s *Store) queuePins(ctx context.Context, chat int64, jobs []*pinJob) error {
	c := s.history
	q := &c.pinQueue
	if q.closed {
		c.mu.Unlock()
		return errNotConnected
	}
	var told chan error
	if len(jobs) > 0 && len(q.jobs) == 0 && !(q.flood && time.Now().Before(q.at)) {
		told = make(chan error, 1)
		jobs[0].told = told
	}
	q.batch++
	for _, j := range jobs {
		j.Batch, j.Of = q.batch, len(jobs)
	}
	q.jobs = append(q.jobs, jobs...)
	c.touchPinLists(chat)
	c.mu.Unlock()
	s.savePins()
	s.changed()
	s.startPins()
	if told == nil {
		return nil
	}
	select {
	case err := <-told:
		return err
	case <-ctx.Done():
		// It stays in the queue.
		return nil
	}
}

// touchPinLists has the lists of the pinned messages in chat shown again. The
// caller holds c.mu.
func (c *conversation) touchPinLists(chat int64) {
	for _, id := range c.pinListsOf(chat) {
		c.histories[id].Revision++
	}
}

func (s *Store) savePins() {
	c := s.history
	q := &c.pinQueue
	q.saving.Lock()
	defer q.saving.Unlock()
	c.mu.Lock()
	cache := c.cache
	jobs := make([]pinJob, len(q.jobs))
	for i, j := range q.jobs {
		jobs[i] = *j
	}
	c.mu.Unlock()
	if cache == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := cache.Put(ctx, pinQueueKey, jobs); err != nil {
		log.Printf("pin queue: %v", err)
	}
}

// restorePins reads the queue left by the last run, once.
func (s *Store) restorePins(ctx context.Context) error {
	c := s.history
	q := &c.pinQueue
	c.mu.Lock()
	cache, loaded := c.cache, q.loaded
	q.loaded = true
	c.mu.Unlock()
	if loaded || cache == nil {
		return nil
	}
	var jobs []*pinJob
	if _, err := cache.Get(ctx, pinQueueKey, &jobs); err != nil {
		// Pins that cannot be read must not lock the account out.
		log.Printf("pin queue: %v", err)
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, j := range jobs {
		if _, ok := c.peers[j.Chat]; !ok {
			c.setPeer(j.Chat, j.Peer)
		}
		q.batch = max(q.batch, j.Batch)
	}
	q.jobs = append(jobs, q.jobs...)
	return nil
}

// startPins has the queue looked through, by a worker started for it.
func (s *Store) startPins() {
	c := s.history
	q := &c.pinQueue
	c.mu.Lock()
	defer c.mu.Unlock()
	if q.closed || q.wake == nil && len(q.jobs) == 0 {
		return
	}
	if q.wake == nil {
		q.wake = make(chan struct{}, 1)
		ctx, cancel := context.WithCancel(context.Background())
		q.cancel = cancel
		wake := q.wake
		q.wg.Go(func() {
			defer crash.Recover("pin queue", func(*crash.Panic) {
				c.mu.Lock()
				q.wake, q.current = nil, nil
				c.mu.Unlock()
			})
			s.runPins(ctx, wake)
		})
	}
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (s *Store) stopPins() {
	c := s.history
	q := &c.pinQueue
	c.mu.Lock()
	q.closed = true
	if q.cancel != nil {
		q.cancel()
	}
	c.mu.Unlock()
	q.wg.Wait()
}

func (s *Store) runPins(ctx context.Context, wake <-chan struct{}) {
	c := s.history
	q := &c.pinQueue
	for ctx.Err() == nil {
		c.mu.Lock()
		api := c.api
		var next *pinJob
		wait := time.Duration(-1)
		if len(q.jobs) > 0 {
			wait = max(0, time.Until(q.at))
			if api == nil {
				wait = max(wait, time.Second)
				q.jobs[0].tell(nil)
			}
			if wait == 0 {
				next = q.jobs[0]
				q.current = next
			}
		}
		c.mu.Unlock()
		if next != nil {
			err := s.askPin(ctx, api, next)
			if ctx.Err() != nil {
				return
			}
			s.finishPin(next, err)
			continue
		}
		var timer <-chan time.Time
		if wait >= 0 {
			timer = time.After(wait)
		}
		select {
		case <-ctx.Done():
		case <-wake:
		case <-timer:
		}
	}
}

// askPin asks Telegram to do j, and does here what it did.
func (s *Store) askPin(ctx context.Context, api *tg.Client, j *pinJob) (err error) {
	defer crash.Recover("pin a message", func(p *crash.Panic) { err = p })
	ctx, cancel := context.WithTimeout(ctx, pinPatience)
	defer cancel()
	if j.ID == 0 {
		return s.unpinAll(ctx, api, j)
	}
	updates, err := api.MessagesUpdatePinnedMessage(ctx, &tg.MessagesUpdatePinnedMessageRequest{
		Unpin: j.Unpin, Silent: j.Silent && !j.Unpin, PmOneside: j.OnlyMe, Peer: j.Peer.input(), ID: int(j.ID),
	})
	if err != nil {
		return err
	}
	c := s.history
	if !j.Unpin {
		c.mu.Lock()
		for of, p := range c.pinned {
			if scope := c.pinsOf(of); scope.chat == j.Chat && (scope.top == 0 || scope.top == j.Top) {
				// An older message than those the account hid shows the bar too.
				p.Hidden = 0
			}
		}
		c.mu.Unlock()
	}
	s.applyPinned(ctx, j.Chat, []int{int(j.ID)}, !j.Unpin)
	// Pinned it is: what else the answer tells comes again as updates.
	if err := s.Handle(ctx, updates); err != nil {
		log.Printf("pin a message: %v", err)
	}
	return nil
}

// unpinAll unpins all of the job's chat, or topic.
func (s *Store) unpinAll(ctx context.Context, api *tg.Client, j *pinJob) error {
	req := &tg.MessagesUnpinAllMessagesRequest{Peer: j.Peer.input()}
	if j.Top != 0 {
		req.SetTopMsgID(j.Top)
	}
	// Telegram unpins as many as it can at a time.
	for {
		done, err := api.MessagesUnpinAllMessages(ctx, req)
		if err != nil {
			return err
		}
		if done.Offset <= 0 {
			break
		}
	}
	c := s.history
	c.mu.Lock()
	var all []int
	for _, id := range c.knownPins(pinScope{chat: j.Chat, top: j.Top}) {
		all = append(all, int(id))
	}
	c.mu.Unlock()
	s.applyPinned(ctx, j.Chat, all, false)
	return nil
}

// finishPin takes j out of the queue, done or refused, or has the queue wait.
// A refusal is of all that was asked for with it, unless it is of the message:
// Telegram is not asked as much for each.
func (s *Store) finishPin(j *pinJob, err error) {
	c := s.history
	q := &c.pinQueue
	c.mu.Lock()
	q.current, q.flood = nil, false
	q.at = time.Now().Add(outgoingPace)
	retry := false
	if err != nil {
		j.Attempts++
		var delay time.Duration
		if delay, retry = outgoingRetry(err, j.Attempts); retry {
			q.at = time.Now().Add(max(outgoingPace, delay))
			_, q.flood = tgerr.AsFloodWait(err)
			j.tell(nil)
			if j.calledOff {
				retry, err = false, nil
			}
		}
	}
	if !retry {
		gone := tgerr.Is(err, "MESSAGE_ID_INVALID", "MSG_ID_INVALID")
		told := j.told
		j.told = nil
		q.drop(func(other *pinJob) bool { return other == j || err != nil && !gone && other.Batch == j.Batch })
		if gone && slices.ContainsFunc(q.jobs, func(other *pinJob) bool { return other.Batch == j.Batch }) {
			// Deleted meanwhile: the others are what is left.
			err = nil
		}
		if told != nil {
			told <- err
		} else if err != nil {
			s.sendFailure.Store(&model.SendFailure{Text: err.Error(), Pin: !j.Unpin, Unpin: j.Unpin})
		}
	}
	c.touchPinLists(j.Chat)
	c.mu.Unlock()
	s.savePins()
	s.changed()
}

// PinsQueued implements model.PinQueue.
func (s *Store) PinsQueued(chat int64) (left model.PinsLeft) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	q := &c.pinQueue
	if len(q.jobs) == 0 {
		return left
	}
	scope := c.pinsOf(chat)
	for _, j := range q.jobs {
		switch {
		case !j.in(scope):
		case j.Unpin:
			left.Unpin++
		default:
			left.Pin++
		}
	}
	if q.flood && left != (model.PinsLeft{}) {
		left.Until = q.at
	}
	return left
}
