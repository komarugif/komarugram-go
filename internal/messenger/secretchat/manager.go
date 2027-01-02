// SPDX-License-Identifier: Unlicense OR MIT

package secretchat

import (
	"context"
	"errors"
	"slices"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"golang.org/x/sync/errgroup"

	"komarugram/internal/crash"
)

// API uses the same account connection for both forms of acknowledgement.
type API interface {
	updates.API
	MessagesReceivedQueue(context.Context, int) ([]int64, error)
}

// Manager is for one connection attempt, like updates.Manager. On failure
// the account host constructs a new one and replays from committed storage.
type Manager struct {
	OnTyping func(int)
	manager  *updates.Manager
	storage  *storage
	readOnly bool
}

// storage wraps only the common state. gotd serializes calls for the common
// sequence. Channel workers use the original channel storage unchanged.
type storage struct {
	updates.StateStorage
	inbox *Inbox
	saved updates.State
	ack   chan int
}

func NewManager(cfg updates.Config, inbox *Inbox, readOnly bool) *Manager {
	s := &storage{StateStorage: cfg.Storage, inbox: inbox, ack: make(chan int, 1)}
	cfg.Storage = s
	cfg.StopOnApplyError = true
	cfg.BeforeRun = updates.BeforeRunBuffer
	m := &Manager{storage: s, readOnly: readOnly}
	cloud := cfg.Handler
	cfg.Handler = telegram.UpdateHandlerFunc(func(ctx context.Context, u tg.UpdatesClass) error {
		// gotd normalizes live and difference batches to Updates. Never
		// let the cloud path see a secret payload, even in a mixed batch.
		batch, ok := u.(*tg.Updates)
		if !ok {
			return errors.New("secret inbox: unexpected updates envelope")
		}
		first := slices.IndexFunc(batch.Updates, secretUpdate)
		if first < 0 {
			return cloud.Handle(ctx, u)
		}
		if err := inbox.keep(ctx, batch.Updates[first:]); err != nil {
			return err
		}
		if !readOnly && m.OnTyping != nil {
			for _, v := range batch.Updates[first:] {
				if u, ok := v.(*tg.UpdateEncryptedChatTyping); ok {
					m.OnTyping(u.ChatID)
				}
			}
		}
		rest := *batch
		rest.Updates = slices.DeleteFunc(slices.Clone(batch.Updates), secretUpdate)
		if len(rest.Updates)+len(rest.Users)+len(rest.Chats) == 0 {
			return nil
		}
		return cloud.Handle(ctx, &rest)
	})
	m.manager = updates.New(cfg)
	return m
}

func secretUpdate(u tg.UpdateClass) bool {
	switch u.(type) {
	case *tg.UpdateNewEncryptedMessage, *tg.UpdateEncryption, *tg.UpdateEncryptedMessagesRead, *tg.UpdateEncryptedChatTyping:
		return true
	}
	return false
}

func (m *Manager) Handle(ctx context.Context, u tg.UpdatesClass) error {
	return m.manager.Handle(ctx, u)
}

func (m *Manager) HandleAffected(ctx context.Context, channel int64, pts, count int) error {
	return m.manager.HandleAffected(ctx, channel, pts, count)
}

func (m *Manager) Run(ctx context.Context, api API, user int64, opt updates.AuthOptions) error {
	s := m.storage
	if s.inbox == nil || s.inbox.user != user || opt.Forget || opt.IsBot {
		return errors.New("secret inbox: invalid session")
	}
	saved, err := s.inbox.state(ctx)
	if err != nil {
		return err
	}
	s.saved = saved
	guarded := &queueAPI{API: api, storage: s, readOnly: m.readOnly}
	// Seed a missing cloud checkpoint before Run. Otherwise gotd treats
	// buffered updates as covered by the remote snapshot and dispatches
	// them outside its ordered loop, ignoring handler errors.
	if _, found, err := s.GetState(ctx, user); err != nil {
		return err
	} else if !found {
		st, err := guarded.UpdatesGetState(ctx)
		if err != nil {
			return err
		}
		if err := s.SetState(ctx, user, updates.State{Pts: st.Pts, Date: st.Date, Seq: st.Seq, Qts: st.Qts}); err != nil {
			return err
		}
	}
	if m.readOnly {
		return m.manager.Run(ctx, guarded, user, opt)
	}
	// Keep a slow acknowledgement off the common update loop. If the RPC
	// fails the next difference also acknowledges the durable prefix.
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	group, run := errgroup.WithContext(ctx)
	group.Go(func() (err error) {
		defer crash.Recover("acknowledge secret queue", func(p *crash.Panic) { err = p })
		for {
			select {
			case <-run.Done():
				return nil
			case q := <-s.ack:
				_, _ = api.MessagesReceivedQueue(run, q)
			}
		}
	})
	err = m.manager.Run(run, guarded, user, opt)
	cancel()
	if workerErr := group.Wait(); workerErr != nil {
		return workerErr
	}
	return err
}

// getState is a snapshot, not evidence of delivery. This applies both
// to bootstrap and to gotd's reset after a rejected persistent timestamp.
type queueAPI struct {
	updates.API
	storage  *storage
	readOnly bool
}

func (a *queueAPI) UpdatesGetState(ctx context.Context) (*tg.UpdatesState, error) {
	remote, err := a.API.UpdatesGetState(ctx)
	if err != nil {
		return nil, err
	}
	state := *remote
	state.Qts = a.storage.saved.Qts
	return &state, nil
}

func (a *queueAPI) UpdatesGetDifference(ctx context.Context, r *tg.UpdatesGetDifferenceRequest) (tg.UpdatesDifferenceClass, error) {
	req := *r
	if a.readOnly {
		req.Qts = 0
	}
	if req.Qts < 0 || req.Qts > a.storage.saved.Qts {
		return nil, errors.New("secret inbox: uncommitted difference cursor")
	}
	return a.API.UpdatesGetDifference(ctx, &req)
}

func (s *storage) GetState(ctx context.Context, id int64) (updates.State, bool, error) {
	state, found, err := s.StateStorage.GetState(ctx, id)
	if err != nil {
		return updates.State{}, false, err
	}
	if !found {
		if s.saved.Date == 0 {
			return updates.State{}, false, nil
		}
		// Seed the cloud storage as well: its incremental setters need a row.
		return s.saved, true, s.StateStorage.SetState(ctx, id, s.saved)
	}
	state.Qts = s.saved.Qts
	if s.saved.Date == 0 {
		if err := s.save(ctx, state); err != nil {
			return updates.State{}, false, err
		}
	}
	return state, true, nil
}

func (s *storage) save(ctx context.Context, state updates.State) error {
	if state == s.saved {
		return nil
	}
	if err := s.inbox.checkpoint(ctx, state); err != nil {
		return err
	}
	s.saved = state
	return nil
}

// SetState follows successful delivery of the entire difference, including
// the last message of a slice. No individual message carries its position.
func (s *storage) SetState(ctx context.Context, id int64, state updates.State) error {
	if err := s.save(ctx, state); err != nil {
		return err
	}
	return s.StateStorage.SetState(ctx, id, state)
}

// SetQts follows gotd's ordered live dispatch, including resolved gaps.
func (s *storage) SetQts(ctx context.Context, id int64, qts int) error {
	state := s.saved
	state.Qts = qts
	if err := s.save(ctx, state); err != nil {
		return err
	}
	if err := s.StateStorage.SetQts(ctx, id, qts); err != nil {
		return err
	}
	if qts > 0 {
		// Only the highest unsent acknowledgement matters. One producer.
		select {
		case <-s.ack:
		default:
		}
		s.ack <- qts
	}
	return nil
}
