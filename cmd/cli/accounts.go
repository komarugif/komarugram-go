// SPDX-License-Identifier: Unlicense OR MIT

package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync/atomic"

	"komarugram/internal/crash"
	"komarugram/internal/keylock"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/accountrun"
	"komarugram/internal/messenger/cli"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/storage"
	"komarugram/internal/messenger/tgstore"
	"komarugram/internal/terminal"
)

// accounts are the accounts kept on this computer, and what runs them.
type accounts struct {
	prefs      *preferences.Store
	protection *security.Manager
	manager    *account.Manager
	proxies    *proxy.Store
	cards      map[string]account.Card
	locks      keylock.Locks
	readOnly   bool
	// opened is the account that runs, nil for none, and disk and sweeper are
	// for what the accounts keep (storage.go).
	opened  atomic.Pointer[opened]
	disk    storage.Service
	sweeper storage.Sweeper
}

// locked reports whether load needs the local data unlocked first.
func (h *accounts) locked() bool { return !h.protection.State().Unlocked }

// load reads the accounts, and the proxies they connect through.
func (h *accounts) load() error {
	err := h.proxies.Load()
	if err == nil {
		err = h.manager.Load()
	}
	if err == nil {
		h.cards, err = h.manager.Cards()
	}
	if err == nil && len(h.manager.Accounts()) > 0 {
		// With an account the list is there to stay.
		err = h.proxies.Persist()
	}
	return err
}

// list prints the accounts, having asked for the master password where the
// local data are locked.
func (h *accounts) list() error {
	if h.locked() {
		l := localization.For(h.prefs.Global().Language)
		if state := h.protection.State(); !state.Available {
			return errors.New(h.protection.Access().Explain(l.T))
		}
		password, err := terminal.ReadPassword(l.T("security.password") + ": ")
		if errors.Is(err, terminal.ErrNoTerminal) {
			return errors.New(l.T("cli.locked"))
		} else if err != nil {
			return err
		}
		err = h.protection.Unlock(context.Background(), password)
		if errors.Is(err, security.ErrUnlockFailed) {
			return errors.New(l.T(h.protection.State().TextKey("security.failed")))
		} else if err != nil {
			return err
		}
	}
	if err := h.load(); err != nil {
		return err
	}
	for _, a := range h.accounts() {
		fmt.Println(a.ID, terminal.CleanLine(a.Name))
	}
	return nil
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

// open runs account id, which the messenger with windows lets go of first if
// it has it.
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
		ReadOnly: h.readOnly,
		Card:     func(id string) (account.Card, bool) { c, ok := h.cards[id]; return c, ok },
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	b := borrow(id, takeLease, store.KeepOften)
	h.opened.Store(&opened{id: id, store: store, changed: changed})
	unsubscribe := h.prefs.Subscribe(func() { store.SetAutoPolicy(storage.AutoPolicy(h.prefs.Global().AutoDownload)) })
	go func() {
		defer close(done)
		defer crash.Recover("account "+id, func(p *crash.Panic) { store.FailConnection(p) })
		select {
		case <-b.ready:
			runner.Run(ctx, a, store)
		case <-ctx.Done():
		}
	}()
	return &cli.Session{ID: id, Store: store, Asked: b.asked, Close: func() {
		unsubscribe()
		h.opened.Store(nil)
		cancel()
		<-done
		if err := store.Close(); err != nil {
			log.Printf("close history cache: %v", err)
		}
		// Nothing of the account is open here any more.
		b.giveBack()
	}}, nil
}
