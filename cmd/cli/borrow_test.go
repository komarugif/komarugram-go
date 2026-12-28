// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"testing"

	"komarugram/internal/instance"
)

type fakeLease struct{ asked, gone, closed chan struct{} }

func newFakeLease() *fakeLease {
	return &fakeLease{make(chan struct{}), make(chan struct{}), make(chan struct{})}
}

func (l *fakeLease) Asked() <-chan struct{} { return l.asked }
func (l *fakeLease) Gone() <-chan struct{}  { return l.gone }
func (l *fakeLease) Close()                 { close(l.closed) }

// The account is run once the messenger has answered, whatever it said; a
// messenger that ends is looked for again, and the account goes back only
// when it is let go of here.
func TestBorrow(t *testing.T) {
	asks, answers := make(chan string), make(chan lease)
	b := borrow("42", func(ctx context.Context, id string) (lease, error) {
		select {
		case asks <- id:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
		if l := <-answers; l != nil {
			return l, nil
		}
		return nil, instance.ErrNotRunning
	}, func(bool) {})
	open := func(c <-chan struct{}) bool {
		select {
		case <-c:
			return false
		default:
			return true
		}
	}
	if id := <-asks; id != "42" || !open(b.ready) {
		t.Fatalf("asked for %q, ready %v", id, !open(b.ready))
	}
	answers <- nil
	<-b.ready

	first, second := newFakeLease(), newFakeLease()
	<-asks
	answers <- first
	close(first.gone)
	<-first.closed
	<-asks
	answers <- second
	close(second.asked)
	<-b.asked
	if !open(second.closed) {
		t.Error("given back before the account was let go of")
	}
	b.giveBack()
	if open(second.closed) {
		t.Error("the account was not given back")
	}
}
