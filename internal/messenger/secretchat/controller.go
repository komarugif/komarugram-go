// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
)

// runSenders sends what is queued until ctx ends.
func (h *Handshake) runSenders(ctx context.Context, changed func()) {
	sender := *h
	sender.background = false
	var group sync.WaitGroup
	defer group.Wait()
	var mu sync.Mutex
	retrying := map[int]bool{}
	// send goes on trying while the database fails: nothing else would, until
	// the next message or connection. One of them waits for a chat, and those
	// called meanwhile try once.
	send := func(id int) {
		var delay backoff
		if _, stuck := h.inbox.stuck.LoadAndDelete(id); stuck {
			changed() // tried again: it waits, and has not failed
		}
		for {
			err := sender.sendWaiting(ctx, id)
			changed()
			mu.Lock()
			again := databaseFault(err) && ctx.Err() == nil && (delay != 0 || !retrying[id])
			if again {
				retrying[id] = true
			} else if delay != 0 {
				delete(retrying, id)
			}
			mu.Unlock()
			if !again {
				return
			}
			wait(ctx, delay.next())
		}
	}
	var failed backoff
	for {
		select {
		case <-ctx.Done():
			return
		case <-h.inbox.queued:
		}
		ids, err := h.waiting(ctx)
		if err != nil {
			time.AfterFunc(failed.next(), func() { signal(h.inbox.queued) })
			continue
		}
		failed = 0
		for _, id := range ids {
			group.Add(1)
			go func() {
				defer group.Done()
				defer crash.Recover("send secret messages", func(*crash.Panic) {
					h.inbox.stuck.Store(id, true)
					mu.Lock()
					delete(retrying, id)
					mu.Unlock()
					changed()
				})
				send(id)
			}()
		}
	}
}

// Controller belongs to one account across reconnects. Before protection
// exists, invitations are volatile and never enter the ordinary cache.
type Controller struct {
	Notice   func(chat, date int, silent bool)
	mu       sync.Mutex
	invites  map[int]*tg.EncryptedChatRequested
	commands chan *command
	// Only the account runner touches pending, between successive connections.
	pending *command
}

func NewController() *Controller {
	return &Controller{commands: make(chan *command), invites: make(map[int]*tg.EncryptedChatRequested)}
}

func (c *Controller) Observe(chat tg.EncryptedChatClass, self int64) {
	if c.observe(chat, self) && c.Notice != nil {
		c.Notice(chat.GetID(), chat.(*tg.EncryptedChatRequested).Date, false)
	}
}

// observe reports a new invitation.
func (c *Controller) observe(chat tg.EncryptedChatClass, self int64) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch v := chat.(type) {
	case *tg.EncryptedChatRequested:
		if v.ID == 0 || v.ParticipantID != self || v.AdminID <= 0 || v.AdminID == self || len(v.GA) == 0 || len(v.GA) > 256 {
			return false
		}
		known := c.invites[v.ID] != nil
		cp := *v
		cp.GA = slices.Clone(v.GA)
		c.invites[v.ID] = &cp
		return !known
	case *tg.EncryptedChatDiscarded, *tg.EncryptedChat:
		delete(c.invites, chat.GetID())
	}
	return false
}

func (c *Controller) invitations() []Chat {
	c.mu.Lock()
	defer c.mu.Unlock()
	var result []Chat
	for _, v := range c.invites {
		result = append(result, Chat{ID: v.ID, Peer: v.AdminID, State: Invited, LastDate: int64(v.Date)})
	}
	return result
}

// The old connection is stopped. Transfer even the invitations which
// arrived while the account was switching update managers.
func (c *Controller) transfer(ctx context.Context, i *Inbox) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	var batch []tg.UpdateClass
	for _, v := range c.invites {
		batch = append(batch, &tg.UpdateEncryption{Chat: v})
	}
	if err := i.keep(ctx, batch); err != nil {
		return err
	}
	clear(c.invites)
	return nil
}

type Action uint8

const (
	List Action = iota
	Start
	Accept
	Discard
	Retry
	Retire
	Pin
	Unpin
)

type Request struct {
	Action Action
	Peer   tg.InputUser
	ChatID int
}

type command struct {
	Request
	ctx  context.Context
	done chan result
}
type result struct {
	chats []Chat
	err   error
}

// Do runs on a worker with a bounded context. A list returns all local
// states. Start, Accept and Retry return the affected chat if known.
func (c *Controller) Do(ctx context.Context, req Request) ([]Chat, error) {
	return c.submit(ctx, &command{Request: req})
}

func (c *Controller) submit(ctx context.Context, cmd *command) ([]Chat, error) {
	cmd.ctx, cmd.done = ctx, make(chan result, 1)
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case c.commands <- cmd:
	}
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	case r := <-cmd.done:
		return r.chats, r.err
	}
}

var ErrSwitch = errors.New("secret chat: change update manager")

// Switch runs after the old connection, its inbox and its authorization
// lock are released. On first use hold the command until the new manager
// is running. A failed provision never sends the command.
func (c *Controller) Switch(ctx context.Context, provision, retire func(context.Context) error) {
	cmd := c.pending
	if cmd == nil {
		return
	}
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(cmd.ctx, cancel)
	defer stop()
	if err := cmd.ctx.Err(); err != nil {
		c.Stop(err)
		return
	}
	if cmd.Action == Retire {
		c.Stop(retire(run))
		return
	}
	if err := provision(run); err != nil {
		c.Stop(err)
	}
}

func (c *Controller) Stop(err error) {
	if cmd := c.pending; cmd != nil {
		c.pending = nil
		cmd.done <- result{err: err}
	}
}

func (h *Handshake) watchExpiry(ctx context.Context, changed func()) error {
	for {
		if err := h.capDeadlines(ctx); err != nil {
			return errors.Join(ctx.Err(), err)
		}
		expired, err := h.expireThrough(ctx, h.now().Unix())
		if err != nil {
			return errors.Join(ctx.Err(), err)
		}
		if expired {
			changed()
		}
		delay, err := h.nextExpiry(ctx)
		if err != nil {
			return errors.Join(ctx.Err(), err)
		}
		var expiry <-chan time.Time
		if delay > 0 {
			expiry = time.After(delay)
		}
		select {
		case <-ctx.Done():
			return nil
		case <-h.inbox.reschedule:
		case <-expiry:
		}
	}
}

// Run starts from updates.AuthOptions.OnStart. All commands and what
// arrives are taken in turn here, independently of gotd's dispatch
// goroutine. What waits to be sent goes from goroutines of its own, one
// for a chat: a file on its way must not keep back a message received,
// another chat, or the user closing this one.
func (c *Controller) Run(ctx context.Context, api ExchangeAPI, inbox *Inbox, changed func()) (runErr error) {
	var h *Handshake
	var wake <-chan struct{}
	// A rejected exchange must not disconnect cloud dialogs. Report any
	// failure to the secret view with the next snapshot, never to a log.
	var problem error
	// A failure of the database is no reason to end the connection, which the
	// cloud chats use too: what waits is tried again.
	var again <-chan time.Time
	var delay backoff
	drained := func(err error) {
		problem, again = err, nil
		if databaseFault(err) {
			again = time.After(delay.next())
		} else {
			delay = 0
		}
		changed()
	}
	resume := func() { drained(errors.Join(c.transfer(ctx, inbox), h.resume(ctx))) }
	if inbox != nil {
		h = inbox.Handshake(api)
		h.notice = c.Notice
		h.background = true
		wake = inbox.wake
		_, _ = h.expireThrough(ctx, h.now().Unix()) // watchExpiry goes on with it
		var cancel context.CancelFunc
		ctx, cancel = context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			defer cancel()
			defer crash.Recover("send secret messages", func(p *crash.Panic) { done <- p })
			h.runSenders(ctx, changed)
			done <- nil
		}()
		defer func() {
			cancel()
			runErr = errors.Join(runErr, <-done)
		}()
		resume()
	} else if c.pending != nil {
		return ErrExchange
	}
	for {
		cmd := c.pending
		if cmd == nil {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-wake:
				if again != nil {
					resume() // owes more than what has just come
				} else {
					drained(h.Sync(ctx))
				}
				continue
			case <-again:
				resume()
				continue
			case cmd = <-c.commands:
				c.pending = cmd
			}
		}
		if err := cmd.ctx.Err(); err != nil {
			c.Stop(err)
			continue
		}
		if cmd.Action == Start && (cmd.Peer.UserID <= 0 || cmd.Peer.AccessHash == 0) {
			c.Stop(ErrExchange)
			continue
		}
		if cmd.Action == Retire || h == nil && (cmd.Action == Start || cmd.Action == Accept) {
			if h == nil && cmd.Action == Accept && !c.invited(cmd.ChatID) {
				c.Stop(ErrExchange)
				continue
			}
			return ErrSwitch
		}
		chats, err := c.execute(ctx, cmd, h, api)
		if cmd.Action == List {
			err = errors.Join(err, problem)
		}
		c.pending = nil
		cmd.done <- result{chats, err}
		if cmd.Action != List {
			changed()
		}
	}
}

func (c *Controller) invited(id int) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.invites[id] != nil
}

func (c *Controller) execute(ctx context.Context, cmd *command, h *Handshake, api ExchangeAPI) ([]Chat, error) {
	run, cancel := context.WithCancel(ctx)
	defer cancel()
	stop := context.AfterFunc(cmd.ctx, cancel)
	defer stop()
	if h == nil {
		if cmd.Action == List {
			return c.invitations(), nil
		}
		if cmd.Action != Discard || !c.invited(cmd.ChatID) {
			return nil, ErrExchange
		}
		ok, err := api.MessagesDiscardEncryption(run, &tg.MessagesDiscardEncryptionRequest{ChatID: cmd.ChatID})
		if err != nil {
			return nil, err
		}
		if !ok {
			return nil, ErrExchange
		}
		c.Observe(&tg.EncryptedChatDiscarded{ID: cmd.ChatID}, 0)
		return nil, nil
	}
	var chat Chat
	var err error
	switch cmd.Action {
	case List:
		return h.Chats(run)
	case Start:
		chat, err = h.Start(run, cmd.Peer)
	case Accept:
		chat, err = h.Accept(run, cmd.ChatID)
	case Discard:
		return nil, h.Discard(run, cmd.ChatID)
	case Retry:
		chat, err = h.Retry(run, cmd.ChatID)
	default:
		return nil, ErrExchange
	}
	if chat.ID == 0 {
		return nil, err
	}
	return []Chat{chat}, err
}
