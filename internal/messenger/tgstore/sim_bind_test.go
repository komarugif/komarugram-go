// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func simState(restricted, limited bool) *tg.Updates {
	return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateSimBindState{State: tg.AccountSimBindState{Required: true, Restricted: restricted, Limited: limited}}}}
}

func waitSim(t *testing.T, s *Store, want model.SimBind) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(2 * time.Millisecond) {
		if state, _ := s.SimBind(); state == want {
			return
		}
		if time.Now().After(end) {
			t.Fatalf("the account is not %v", want)
		}
	}
}

// simServer is a Telegram that refuses a paused account everything but the
// state of its SIM card.
type simServer struct{ paused atomic.Bool }

func (v *simServer) invoke(_ context.Context, in bin.Encoder, out bin.Decoder) error {
	if _, ok := in.(*tg.AccountGetSimBindStateRequest); ok {
		out.(*tg.UpdatesBox).Updates = simState(v.paused.Load(), false)
		return nil
	}
	if v.paused.Load() {
		return tgerr.New(401, "SIM_BIND_REQUIRED")
	}
	*out.(*tg.NearestDC) = tg.NearestDC{Country: "IN", ThisDC: 2, NearestDC: 2}
	return nil
}

// An account Telegram pauses until its SIM card is confirmed is told of as
// paused, not as signed out or failed: what it is connected with stays, and it
// goes on by itself once the card is confirmed, by the update or as asked. So
// it does when paused while connected; what comes meanwhile is left to the
// next difference.
func TestPausedAccountGoesOnOnceItsSimIsConfirmed(t *testing.T) {
	s := testStore(t)
	server := &simServer{}
	server.paused.Store(true)
	ctx, cancel := context.WithCancel(context.Background())
	api := tg.NewClient(s.Middleware().Handle(telegram.InvokeFunc(server.invoke)))
	var passed atomic.Int32
	var watched atomic.Pointer[telegram.UpdateHandler]
	running := make(chan struct{}, 4)
	ended := make(chan error, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			h := s.Watch(telegram.UpdateHandlerFunc(func(context.Context, tg.UpdatesClass) error { passed.Add(1); return nil }))
			watched.Store(&h)
			ended <- s.RunUnpaused(ctx, api, func(ctx context.Context) error {
				if _, err := api.HelpGetNearestDC(ctx); err != nil {
					return err
				}
				running <- struct{}{}
				<-ctx.Done()
				return ctx.Err()
			})
		}
	}()
	defer func() { cancel(); <-done }()

	waitSim(t, s, model.SimPaused)
	select {
	case err := <-ended:
		t.Fatalf("the connection of the paused account ended: %v", err)
	case <-running:
		t.Fatal("the paused account runs")
	case <-time.After(50 * time.Millisecond):
	}
	if s.SessionEnded() != model.SessionAlive || s.ConnectionFailed() != nil {
		t.Fatal("the paused account is told of as signed out, or as failed")
	}
	push := func(u tg.UpdatesClass) {
		t.Helper()
		if err := (*watched.Load()).Handle(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	push(&tg.UpdateShort{Update: &tg.UpdateConfig{}})
	if passed.Load() != 0 {
		t.Fatal("an update went to a manager that does not run")
	}

	confirmed := func(what string) {
		t.Helper()
		select {
		case err := <-ended:
			if !errors.Is(err, ErrSimConfirmed) {
				t.Fatalf("%s: ended with %v", what, err)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: still paused", what)
		}
		select {
		case <-running:
			waitSim(t, s, model.SimFree)
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: not connected again", what)
		}
	}
	server.paused.Store(false)
	push(simState(false, false))
	confirmed("told by the update")
	push(&tg.UpdateShort{Update: &tg.UpdateConfig{}})
	if passed.Load() == 0 {
		t.Fatal("the updates of the account do not go on")
	}

	// Paused while it runs: a request refused has the state asked for.
	waitSimChecked(s)
	server.paused.Store(true)
	if _, err := api.HelpGetNearestDC(ctx); !errors.Is(err, model.ErrSimPaused) {
		t.Fatalf("a refused request tells %v", err)
	}
	waitSim(t, s, model.SimPaused)
	server.paused.Store(false)
	// What the user asks for with the button.
	waitSimChecked(s)
	s.CheckSimBind()
	confirmed("asked for")
}

// What the state tells decides, and a refusal only where there is none.
func TestSimBindStates(t *testing.T) {
	refused := tgerr.New(401, "SIM_BIND_REQUIRED")
	for _, c := range []struct {
		name string
		// state answers the request for it.
		state func() (*tg.Updates, error)
		// run is what the account's requests come to.
		run  error
		want model.SimBind
		// waits is whether the account stays paused, and err what it ends
		// with otherwise.
		waits bool
		err   error
	}{
		{"nothing withheld", func() (*tg.Updates, error) { return simState(false, false), nil }, errors.New("no network"), model.SimFree, false, nil},
		{"limited", func() (*tg.Updates, error) { return simState(false, true), nil }, errors.New("no network"), model.SimLimited, false, nil},
		{"the state is refused too", func() (*tg.Updates, error) { return nil, refused }, refused, model.SimPaused, true, nil},
		{"the state is not known to the server", func() (*tg.Updates, error) { return nil, tgerr.New(400, "METHOD_INVALID") }, refused, model.SimPaused, true, nil},
		{"refused late, and confirmed since", func() (*tg.Updates, error) { return simState(false, false), nil }, refused, model.SimFree, false, ErrSimConfirmed},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := testStore(t)
			s.sim.retry, s.sim.recheck = time.Millisecond, time.Hour
			invoke := s.Middleware().Handle(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
				if _, ok := in.(*tg.AccountGetSimBindStateRequest); ok {
					u, err := c.state()
					if err == nil {
						out.(*tg.UpdatesBox).Updates = u
					}
					return err
				}
				return c.run
			}))
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			api := tg.NewClient(invoke)
			ended := make(chan error, 1)
			go func() {
				ended <- s.RunUnpaused(ctx, api, func(ctx context.Context) error {
					// Not before the state asked for beside it is told.
					waitSimChecked(s)
					_, err := api.HelpGetNearestDC(ctx)
					return err
				})
			}()
			if c.waits {
				waitSim(t, s, c.want)
				select {
				case err := <-ended:
					t.Fatalf("ended with %v", err)
				case <-time.After(50 * time.Millisecond):
				}
				cancel()
				<-ended
				return
			}
			err := <-ended
			if want := c.err; want == nil && !errors.Is(err, c.run) || want != nil && !errors.Is(err, want) {
				t.Fatalf("ended with %v", err)
			}
			if state, _ := s.SimBind(); state != c.want {
				t.Fatalf("the state is %v", state)
			}
		})
	}
}

// Signed out from another device while paused, the account is told of as that.
func TestPausedAccountSignedOut(t *testing.T) {
	s := testStore(t)
	s.sim.retry, s.sim.recheck = time.Millisecond, time.Millisecond
	var asked atomic.Int32
	api := tg.NewClient(s.Middleware().Handle(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.AccountGetSimBindStateRequest); ok && asked.Add(1) < 4 {
			out.(*tg.UpdatesBox).Updates = simState(true, false)
			return nil
		}
		return tgerr.New(401, "SESSION_REVOKED")
	})))
	err := s.RunUnpaused(t.Context(), api, func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() })
	if SessionEnd(err) != model.SessionRevoked {
		t.Fatalf("ended with %v", err)
	}
}

func waitSimChecked(s *Store) {
	for end := time.Now().Add(5 * time.Second); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if s.sim.checks.Load() == 0 {
			time.Sleep(5 * time.Millisecond)
			if s.sim.checks.Load() == 0 {
				return
			}
		}
	}
}

// A request refused for a limit says so, and keeps its code for gotd.
func TestSimLimitedRefusal(t *testing.T) {
	err := simRefusal(tgerr.New(403, "SIM_BIND_LIMITED"))
	if !errors.Is(err, model.ErrSimLimited) || !tgerr.Is(err, "SIM_BIND_LIMITED") {
		t.Fatalf("told as %v", err)
	}
	if err := simRefusal(tgerr.New(401, "SESSION_REVOKED")); SessionEnd(err) != model.SessionRevoked {
		t.Fatalf("another refusal became %v", err)
	}
	if err := simRefusal(tgerr.New(401, "SIM_BIND_REQUIRED")); SessionEnd(err) != model.SessionAlive || tgerr.IsCode(err, 401) {
		t.Fatalf("the pause is still a 401 to gotd: %v", err)
	}
}
