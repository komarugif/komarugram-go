// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"log"

	"komarugram/internal/crash"
	"komarugram/internal/keylock"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/accountrun"
	"komarugram/internal/messenger/cli"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/tgstore"
)

// accounts are the accounts kept on this computer, and what runs them.
type accounts struct {
	prefs      *preferences.Store
	protection *security.Manager
	manager    *account.Manager
	cards      map[string]account.Card
	locks      keylock.Locks
	readOnly   bool
}

func (h *accounts) accounts() []cli.Account {
	l := localization.For(h.prefs.Global().Language)
	var out []cli.Account
	for i, a := range h.manager.Accounts() {
		name := h.cards[a.ID].Name()
		if name == "" {
			name = fmt.Sprintf("%s %d", l.T("settings.account"), i+1)
		}
		out = append(out, cli.Account{ID: a.ID, Name: name})
	}
	return out
}

func (h *accounts) byID(id string) *account.Account {
	for _, a := range h.manager.Accounts() {
		if a.ID == id {
			return a
		}
	}
	return nil
}

// choose is the account to open: the one asked for, or the one used last,
// or the first.
func (h *accounts) choose(id string) (string, error) {
	l := localization.For(h.prefs.Global().Language)
	all := h.manager.Accounts()
	switch {
	case len(all) == 0:
		return "", errors.New(l.T("cli.no_accounts"))
	case id == "":
		if last := h.prefs.Global().LastAccountID; h.byID(last) != nil {
			return last, nil
		}
		return all[0].ID, nil
	case h.byID(id) == nil:
		return "", errors.New(l.Format("cli.unknown_account", map[string]string{"id": id}))
	}
	return id, nil
}

// open runs account id.
func (h *accounts) open(id string, changed func()) (*cli.Session, error) {
	a := h.byID(id)
	if a == nil {
		return nil, fmt.Errorf("no account %q", id)
	}
	store := tgstore.New(changed)
	if h.readOnly {
		store.SetReadOnly()
	}
	runner := accountrun.Runner{
		Manager: h.manager, Preferences: h.prefs, Security: h.protection, Locks: &h.locks,
		Card: func(id string) (account.Card, bool) { c, ok := h.cards[id]; return c, ok },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer crash.Recover("account "+id, func(p *crash.Panic) { store.FailConnection(p) })
		waitFree(ctx, func() bool { return h.manager.InUse(a) }, store)
		if ctx.Err() == nil {
			runner.Run(ctx, a, store)
		}
	}()
	return &cli.Session{ID: id, Store: store, Close: func() {
		cancel()
		<-done
		if err := store.Close(); err != nil {
			log.Printf("close history cache: %v", err)
		}
	}}, nil
}

// connection is where waitFree tells that the account is in use.
type connection interface {
	FailConnection(error)
	Reconnects() <-chan struct{}
}

// waitFree returns once no other client has the account, or ctx ends. It
// tells each time that one has it, and asks again when asked to connect: its
// cache is not even opened meanwhile, which the other client writes.
func waitFree(ctx context.Context, inUse func() bool, c connection) {
	for ctx.Err() == nil && inUse() {
		c.FailConnection(account.ErrInUse)
		select {
		case <-c.Reconnects():
		case <-ctx.Done():
		}
	}
}
