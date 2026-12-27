// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"komarugram/internal/messenger/account"
)

type fakeConnection struct {
	failed     chan error
	reconnects chan struct{}
}

func (c *fakeConnection) FailConnection(err error)    { c.failed <- err }
func (c *fakeConnection) Reconnects() <-chan struct{} { return c.reconnects }

// An account another client has is not touched until that one lets it go.
func TestWaitFree(t *testing.T) {
	c := &fakeConnection{failed: make(chan error), reconnects: make(chan struct{})}
	inUse := make(chan bool, 3)
	done := make(chan struct{})
	go func() {
		defer close(done)
		waitFree(context.Background(), func() bool { return <-inUse }, c)
	}()
	for range 2 {
		inUse <- true
		if err := <-c.failed; !errors.Is(err, account.ErrInUse) {
			t.Fatalf("told %v", err)
		}
		c.reconnects <- struct{}{}
	}
	inUse <- false
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("a free account was not taken")
	}

	ctx, cancel := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		waitFree(ctx, func() bool { return true }, c)
	}()
	<-c.failed
	cancel()
	<-stopped
}
