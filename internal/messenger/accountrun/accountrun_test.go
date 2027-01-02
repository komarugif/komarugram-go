// SPDX-License-Identifier: Unlicense OR MIT

package accountrun

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/tgstore"
)

type fakeConnection struct {
	failed     chan error
	reconnects chan struct{}
}

func (c *fakeConnection) FailConnection(err error)    { c.failed <- err }
func (c *fakeConnection) Reconnects() <-chan struct{} { return c.reconnects }

func TestKeepConnected(t *testing.T) {
	c := &fakeConnection{failed: make(chan error, 1), reconnects: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	broken := errors.New("history cache: disk full")
	var calls atomic.Int32
	done := make(chan struct{})
	go func() {
		defer close(done)
		keepConnected(ctx, func(ctx context.Context) error {
			if calls.Add(1) == 1 {
				return broken
			}
			<-ctx.Done()
			return ctx.Err()
		}, c, nil, nil)
	}()
	if err := <-c.failed; err != broken {
		t.Fatalf("told %v", err)
	}
	if calls.Load() != 1 {
		t.Fatal("connected again without being asked")
	}
	c.reconnects <- struct{}{}
	cancel()
	<-done
	if calls.Load() != 2 {
		t.Fatalf("connected %d times", calls.Load())
	}
	select {
	case err := <-c.failed:
		t.Fatalf("the window closing told as a failure: %v", err)
	default:
	}

	// Nor is a paused account whose SIM card was confirmed: it connects
	// again without being asked.
	calls.Store(0)
	ctx, cancel = context.WithCancel(context.Background())
	keepConnected(ctx, func(context.Context) error {
		if calls.Add(1) == 1 {
			return tgstore.ErrSimConfirmed
		}
		cancel()
		return context.Canceled
	}, c, nil, nil)
	if calls.Load() != 2 || len(c.failed) != 0 {
		t.Fatalf("with the SIM card confirmed, connected %d times, told of %d failures", calls.Load(), len(c.failed))
	}

	// An ended session is not a connection to make again.
	ended := tgerr.New(401, "SESSION_REVOKED")
	keepConnected(context.Background(), func(context.Context) error { return ended }, c, nil, nil)
	select {
	case err := <-c.failed:
		t.Fatalf("the ended session told as a failure: %v", err)
	default:
	}
}

// fakeProxy is the proxy of the connections, which a test changes.
type fakeProxy struct {
	mu sync.Mutex
	ch chan struct{}
}

func newFakeProxy() *fakeProxy { return &fakeProxy{ch: make(chan struct{})} }

func (p *fakeProxy) ProxyChanged() <-chan struct{} {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ch
}

func (p *fakeProxy) change() {
	p.mu.Lock()
	defer p.mu.Unlock()
	close(p.ch)
	p.ch = make(chan struct{})
}

// TestKeepConnectedFollowsTheProxy checks that a change of the proxy makes
// the connection again at once, whether it is running or was told as failed,
// and tells nothing as a failure.
func TestKeepConnectedFollowsTheProxy(t *testing.T) {
	for name, failing := range map[string]bool{"running": false, "failed": true} {
		t.Run(name, func(t *testing.T) {
			c := &fakeConnection{failed: make(chan error, 2), reconnects: make(chan struct{})}
			p := newFakeProxy()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var calls atomic.Int32
			started := make(chan int32, 4)
			done := make(chan struct{})
			go func() {
				defer close(done)
				keepConnected(ctx, func(ctx context.Context) error {
					n := calls.Add(1)
					started <- n
					if failing && n == 1 {
						return errors.New("no connection")
					}
					<-ctx.Done()
					return ctx.Err()
				}, c, p, nil)
			}()
			if n := <-started; n != 1 {
				t.Fatalf("call %d first", n)
			}
			if failing {
				<-c.failed
			}
			p.change()
			select {
			case n := <-started:
				if n != 2 {
					t.Fatalf("call %d second", n)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("the connection was not made again for the proxy")
			}
			cancel()
			<-done
			select {
			case err := <-c.failed:
				t.Fatalf("the change of the proxy told as a failure: %v", err)
			default:
			}
		})
	}
}
