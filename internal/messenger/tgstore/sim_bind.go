// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// Telegram may pause an account until the SIM card of its number is confirmed
// on a phone: every request is then refused with 401 SIM_BIND_REQUIRED, but
// for account.getSimBindState, and updateSimBindState tells when it is over.
// The session is not lost, though gotd takes any 401 for that and stops. So
// the refusal is taken for what it is before gotd sees it (Middleware), what
// runs on the connection ends, and the connection itself stays, to be told
// (RunUnpaused). As Telegram for Android does, the state read decides, and a
// refusal only has it read.

const (
	// simRecheck is how often the state of a paused account is asked for, in
	// case the update that it changed was missed.
	simRecheck = 5 * time.Minute
	// simRetry is the least between connections made again where requests are
	// refused and the state tells no reason for it.
	simRetry = 10 * time.Second
)

// ErrSimConfirmed is what RunUnpaused returns once a paused account is so no
// more: the account is to be connected again, at once.
var ErrSimConfirmed = errors.New("the SIM card of the account was confirmed")

// simBind is the account's state, and the connection it is asked on.
type simBind struct {
	// state is guarded by Store.mu.
	state model.SimBind
	// checks is how many requests for the state are on their way, one after
	// another, as one is held by each.
	checks atomic.Int32
	one    sync.Mutex
	// stopped is set once nothing runs on the connection to take updates.
	stopped atomic.Bool
	retry   time.Duration
	recheck time.Duration

	mu  sync.Mutex
	ctx context.Context
	api *tg.Client
	// pause ends what runs on the connection, and paused is set once it did.
	pause  context.CancelFunc
	paused bool
	// changed has an element once the state was told.
	changed chan struct{}
}

// simRefusal is err, of a request, as what it is of where Telegram refused it
// for the SIM card. The one of a pause does not unwrap: no one is to see its
// code.
func simRefusal(err error) error {
	switch {
	case tgerr.Is(err, "SIM_BIND_REQUIRED"):
		return model.ErrSimPaused
	case tgerr.Is(err, "SIM_BIND_LIMITED"):
		return errors.Join(model.ErrSimLimited, err)
	}
	return err
}

// SimBind implements model.SimBindSource.
func (s *Store) SimBind() (model.SimBind, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sim.state, s.sim.checks.Load() > 0
}

// CheckSimBind implements model.SimBindSource.
func (s *Store) CheckSimBind() { s.goCheckSim(false) }

// goCheckSim asks for the state off the caller's goroutine, unless it is asked
// for already. refused is set where a request was refused for a pause.
func (s *Store) goCheckSim(refused bool) {
	b := &s.sim
	b.mu.Lock()
	ctx, api := b.ctx, b.api
	b.mu.Unlock()
	if api == nil || b.checks.Load() > 0 {
		return
	}
	go func() {
		defer crash.Recover("SIM card's state", nil)
		_ = s.checkSim(ctx, api, refused)
	}()
}

// checkSim asks Telegram for the state and takes it in. Where a request was
// refused for a pause and the state cannot be had, the account is paused. It
// returns what the request for the state failed with.
func (s *Store) checkSim(ctx context.Context, api *tg.Client, refused bool) error {
	b := &s.sim
	b.checks.Add(1)
	s.changed()
	defer func() {
		b.checks.Add(-1)
		s.changed()
	}()
	b.one.Lock()
	defer b.one.Unlock()
	asked, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := api.AccountGetSimBindState(asked)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		if refused || errors.Is(err, model.ErrSimPaused) {
			s.setSimBind(model.SimPaused)
		}
		return err
	}
	all, _, _ := updatesOf(res)
	s.seeSimBind(all)
	return nil
}

// seeSimBind takes in the states all tells.
func (s *Store) seeSimBind(all []tg.UpdateClass) {
	for _, u := range all {
		u, ok := u.(*tg.UpdateSimBindState)
		if !ok {
			continue
		}
		state := model.SimFree
		switch {
		case u.State.Restricted:
			state = model.SimPaused
		case u.State.Limited:
			state = model.SimLimited
		}
		s.setSimBind(state)
	}
}

func (s *Store) setSimBind(state model.SimBind) {
	s.publish(func() { s.sim.state = state })
	b := &s.sim
	b.mu.Lock()
	defer b.mu.Unlock()
	if state == model.SimPaused && b.pause != nil {
		b.paused = true
		b.pause()
	}
	select {
	case b.changed <- struct{}{}:
	default:
	}
}

// RunUnpaused calls run, which uses api until its context ends, while the
// account is not paused for its SIM card. Once it is, run's context ends, and
// RunUnpaused waits on the connection until the card is confirmed, to return
// ErrSimConfirmed.
func (s *Store) RunUnpaused(ctx context.Context, api *tg.Client, run func(context.Context) error) error {
	b := &s.sim
	runCtx, pause := context.WithCancel(ctx)
	defer pause()
	b.mu.Lock()
	b.ctx, b.api, b.pause, b.paused = ctx, api, pause, false
	b.changed = make(chan struct{}, 1)
	changed := b.changed
	retry, recheck := b.retry, b.recheck
	b.mu.Unlock()
	if retry == 0 {
		retry, recheck = simRetry, simRecheck
	}
	defer func() {
		b.mu.Lock()
		b.ctx, b.api, b.pause = nil, nil, nil
		b.mu.Unlock()
	}()
	// Beside run, not before it: nearly no account is ever paused.
	s.goCheckSim(false)
	err := run(runCtx)
	b.stopped.Store(true)
	if ctx.Err() != nil {
		return err
	}
	refused := errors.Is(err, model.ErrSimPaused)
	b.mu.Lock()
	paused := b.paused
	b.mu.Unlock()
	if !paused && !refused {
		return err
	}
	if !paused {
		if err := s.checkSim(ctx, api, true); SessionEnd(err) != model.SessionAlive {
			return err
		}
	}
	wait := func(d time.Duration) bool {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
		case <-changed:
		case <-timer.C:
			return true
		}
		return false
	}
	waited := false
	for ctx.Err() == nil {
		if state, _ := s.SimBind(); state != model.SimPaused {
			break
		}
		waited = true
		if wait(recheck) {
			if err := s.checkSim(ctx, api, false); SessionEnd(err) != model.SessionAlive {
				// Signed out from another device meanwhile.
				return err
			}
		}
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if !waited && !paused {
		// Refused, though Telegram tells of no pause: not at once again.
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(retry):
		}
	}
	return ErrSimConfirmed
}

// updatesOf is what u holds.
func updatesOf(u tg.UpdatesClass) (all []tg.UpdateClass, users []tg.UserClass, chats []tg.ChatClass) {
	switch u := u.(type) {
	case *tg.Updates:
		return u.Updates, u.Users, u.Chats
	case *tg.UpdatesCombined:
		return u.Updates, u.Users, u.Chats
	case *tg.UpdateShort:
		return []tg.UpdateClass{u.Update}, nil, nil
	}
	return nil, nil, nil
}

// Watch returns the handler of the account's updates before next, the updates
// manager's: it takes in what the manager keeps to itself, as it does a
// channel's difference, and what comes while the account is paused and no
// manager runs. A connection has one of its own, made before it.
func (s *Store) Watch(next telegram.UpdateHandler) telegram.UpdateHandler {
	s.sim.stopped.Store(false)
	return telegram.UpdateHandlerFunc(func(ctx context.Context, u tg.UpdatesClass) error {
		all, users, chats := updatesOf(u)
		s.seeSimBind(all)
		if s.sim.stopped.Load() {
			// The next manager asks for the difference from where this one
			// stood.
			return nil
		}
		s.seeTooLong(ctx, all, users, chats)
		return next.Handle(ctx, u)
	})
}

// seeDifference is Watch for the answer to a request for the difference,
// which the manager asks for itself.
func (s *Store) seeDifference(ctx context.Context, out any) {
	box, ok := out.(*tg.UpdatesDifferenceBox)
	if !ok {
		return
	}
	switch d := box.Difference.(type) {
	case *tg.UpdatesDifference:
		s.seeSimBind(d.OtherUpdates)
		s.seeTooLong(ctx, d.OtherUpdates, d.Users, d.Chats)
	case *tg.UpdatesDifferenceSlice:
		s.seeSimBind(d.OtherUpdates)
		s.seeTooLong(ctx, d.OtherUpdates, d.Users, d.Chats)
	}
}

var _ model.SimBindSource = (*Store)(nil)
