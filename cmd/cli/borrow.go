// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"log"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/instance"
)

const (
	// askEvery is how often the messenger with windows is looked for while it
	// does not run: started later, it is told that the account is taken.
	askEvery = time.Second
	// askAgain is how long after a refusal it is asked again.
	askAgain = 5 * time.Second
)

// borrowed is an account asked of the messenger with windows for as long as
// this client has it.
type borrowed struct {
	// ready is closed once there is an answer, whatever it is: the lock of
	// the account decides then who has it.
	ready chan struct{}
	// asked is closed when the messenger wants the account back.
	asked chan struct{}
	stop  context.CancelFunc
	done  chan struct{}
}

// lease is an account the messenger has let go of (instance.Lease).
type lease interface {
	Asked() <-chan struct{}
	Gone() <-chan struct{}
	Close()
}

func takeLease(ctx context.Context, id string) (lease, error) {
	l, err := instance.Take(ctx, id)
	if err != nil {
		return nil, err
	}
	return l, nil
}

// borrow asks for account id with take, and goes on asking until giveBack.
// followed is told whether the messenger has lent it, whose window follows
// this client then.
func borrow(id string, take func(context.Context, string) (lease, error), followed func(bool)) *borrowed {
	ctx, stop := context.WithCancel(context.Background())
	b := &borrowed{ready: make(chan struct{}), asked: make(chan struct{}), stop: stop, done: make(chan struct{})}
	go func() {
		defer crash.Recover("borrow account "+id, nil)
		defer close(b.done)
		answered, asked := false, false
		for {
			l, err := take(ctx, id)
			if !answered {
				answered = true
				close(b.ready)
			}
			wait := askEvery
			if err == nil {
				followed(true)
				select {
				case <-l.Asked():
					if !asked {
						asked = true
						close(b.asked)
					}
				case <-l.Gone():
				case <-ctx.Done():
				}
				if asked {
					// It is let go of by whoever has the account here.
					select {
					case <-l.Gone():
					case <-ctx.Done():
					}
				}
				followed(false)
				l.Close()
			} else if errors.Is(err, instance.ErrRefused) {
				log.Printf("account %s: %v", id, err)
				wait = askAgain
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(wait):
			}
		}
	}()
	return b
}

// giveBack tells the messenger that the account is free, which it is to be by
// then.
func (b *borrowed) giveBack() {
	b.stop()
	<-b.done
}
