// SPDX-License-Identifier: Unlicense OR MIT

package instance

import (
	"bufio"
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"komarugram/internal/crash"
)

// The client in a terminal asks the running messenger for an account over its
// socket: "take <id>". The messenger lets the account go, answers "lent", and
// has it back once the connection ends, however the other process does. Until
// then it may ask for it with "back". What keeps the two apart is the lock of
// the account (account.Manager.Hold), not this: it is how they agree.

var (
	// ErrNotRunning is what Take returns when there is no messenger to ask.
	ErrNotRunning = errors.New("the messenger is not running")
	// ErrRefused is what it returns when the messenger does not lend the
	// account: it is of a build that cannot, or another client has it.
	ErrRefused = errors.New("the messenger does not lend the account")
)

// takePatience is how long the messenger may take to let an account go: it
// ends its connections and writes what it knows.
const takePatience = 30 * time.Second

// Loan is an account asked for, on the messenger's side.
type Loan struct {
	// Account is the account's id.
	Account string
	conn    net.Conn
	over    chan struct{}
	back    sync.Once
}

// newLoan reads the rest of what the client says, which is nothing but its end.
func newLoan(account string, conn net.Conn, r *bufio.Reader) *Loan {
	conn.SetDeadline(time.Time{})
	l := &Loan{Account: account, conn: conn, over: make(chan struct{})}
	go func() {
		defer crash.Recover("loan of an account", nil)
		defer close(l.over)
		for {
			if _, err := r.ReadString('\n'); err != nil {
				return
			}
		}
	}()
	return l
}

func (l *Loan) say(word string) error {
	l.conn.SetWriteDeadline(time.Now().Add(time.Second))
	_, err := l.conn.Write([]byte(word + "\n"))
	return err
}

// Grant tells the client that the account is free to take.
func (l *Loan) Grant() error { return l.say("lent") }

// TakeBack asks for the account; Over tells when it is there.
func (l *Loan) TakeBack() {
	// A client that does not read must not hold a window's frame.
	l.back.Do(func() {
		go func() {
			defer crash.Recover("take an account back", nil)
			l.say("back")
		}()
	})
}

// Over is closed once the client has let the account go.
func (l *Loan) Over() <-chan struct{} { return l.over }

// Lease is an account taken, on the client's side.
type Lease struct {
	conn  net.Conn
	asked chan struct{}
	gone  chan struct{}
}

// Take asks the messenger for an account, and waits until it has let it go.
func Take(ctx context.Context, account string) (*Lease, error) {
	path, err := instanceSocket()
	if err != nil || len(path) > maxSocketPath {
		return nil, ErrNotRunning
	}
	conn, prefix, err := dialInstance(path)
	if err != nil {
		return nil, ErrNotRunning
	}
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	conn.SetDeadline(time.Now().Add(takePatience))
	r := bufio.NewReader(conn)
	if _, err = conn.Write([]byte(prefix + "take " + account + "\n")); err == nil {
		var answer string
		if answer, err = r.ReadString('\n'); err == nil && strings.TrimSpace(answer) != "lent" {
			err = ErrRefused
		}
	}
	if err != nil {
		conn.Close()
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, ErrRefused
	}
	conn.SetDeadline(time.Time{})
	l := &Lease{conn: conn, asked: make(chan struct{}), gone: make(chan struct{})}
	go func() {
		defer crash.Recover("lease of an account", nil)
		defer close(l.gone)
		asked := false
		for {
			word, err := r.ReadString('\n')
			if err != nil {
				return
			}
			if strings.TrimSpace(word) == "back" && !asked {
				asked = true
				close(l.asked)
			}
		}
	}()
	return l, nil
}

// Asked is closed when the messenger asks for the account.
func (l *Lease) Asked() <-chan struct{} { return l.asked }

// Gone is closed when the messenger has ended, or Close was called: the account
// stays with whoever holds it.
func (l *Lease) Gone() <-chan struct{} { return l.gone }

// Close gives the account back, which nothing of this process holds any more.
func (l *Lease) Close() {
	l.conn.Close()
	<-l.gone
}
