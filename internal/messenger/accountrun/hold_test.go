// SPDX-License-Identifier: Unlicense OR MIT

package accountrun

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/keylock"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/security"
	"komarugram/internal/messenger/tgstore"
	"komarugram/pkg/tdata"
)

// ownHome gives the test accounts of its own.
func ownHome(t *testing.T) {
	t.Helper()
	root := t.TempDir()
	for name, dir := range map[string]string{"HOME": "", "XDG_CONFIG_HOME": "config", "XDG_CACHE_HOME": "cache", "APPDATA": "config", "LOCALAPPDATA": "cache"} {
		t.Setenv(name, filepath.Join(root, dir))
	}
	for _, dir := range []string{"config", "cache"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

// process is one of the clients on the same accounts, whose connections lead
// nowhere.
type process struct {
	Runner
	a *account.Account
}

func newProcess(t *testing.T) *process {
	t.Helper()
	m, err := OpenManager("socks5://127.0.0.1:1", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.Close() })
	if err := m.Load(); err != nil {
		t.Fatal(err)
	}
	if len(m.Accounts()) == 0 {
		archive, err := tdata.CreateZipBytes([]tdata.TDataSession{{AuthKey: hex.EncodeToString(make([]byte, 256)), UserID: 42, DC: 2}})
		if err != nil {
			t.Fatal(err)
		}
		data, err := account.ReadTData(archive)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.ImportTData(t.Context(), data); err != nil {
			t.Fatal(err)
		}
	}
	return &process{Runner{Manager: m, Preferences: preferences.Memory(), Locks: new(keylock.Locks),
		Card: func(string) (account.Card, bool) { return account.Card{}, false }}, m.Accounts()[0]}
}

// run runs the account on a new store until stop, which does not close it.
func (p *process) run(t *testing.T) (store *tgstore.Store, stop func()) {
	t.Helper()
	store = tgstore.New(nil)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		p.Run(ctx, p.a, store)
	}()
	return store, func() { cancel(); <-done }
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(20 * time.Second); !ok(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("no ", what)
		}
	}
}

// The account is one process's from before its cache opens until it has
// closed, connected or not: the other one does not so much as open it.
func TestOneProcessHasTheCache(t *testing.T) {
	ownHome(t)
	first, second := newProcess(t), newProcess(t)

	one, stopOne := first.run(t)
	waitFor(t, "cache", func() bool { return one.Cache() != nil })
	two, stopTwo := second.run(t)
	waitFor(t, "refusal", func() bool { return two.ConnectionFailed() != nil })
	if err := two.ConnectionFailed(); !errors.Is(err, account.ErrInUse) || two.Cache() != nil {
		t.Fatalf("the second process: %v, cache %v", err, two.Cache() != nil)
	}

	// Without a connection the first one still writes what it knows.
	stopOne()
	two.Reconnect()
	waitFor(t, "second refusal", func() bool { return two.ConnectionFailed() != nil })
	if two.Cache() != nil {
		t.Fatal("the cache was opened while another store had it")
	}
	if err := one.Close(); err != nil {
		t.Fatal(err)
	}
	two.Reconnect()
	waitFor(t, "cache for the second", func() bool { return two.Cache() != nil })

	// And back, in the first process, with a store of its own.
	three, stopThree := first.run(t)
	waitFor(t, "refusal of the first", func() bool { return three.ConnectionFailed() != nil })
	stopTwo()
	if err := two.Close(); err != nil {
		t.Fatal(err)
	}
	// It is taken without being asked to, once it is free.
	waitFor(t, "cache for the first", func() bool { return three.Cache() != nil })
	if err := three.ConnectionFailed(); errors.Is(err, account.ErrInUse) {
		t.Errorf("still told as in use: %v", err)
	}

	// A store of the same process waits for the one before to close.
	four, stopFour := first.run(t)
	time.Sleep(20 * time.Millisecond)
	if four.Cache() != nil || four.ConnectionFailed() != nil {
		t.Fatalf("a second store of the process: cache %v, %v", four.Cache() != nil, four.ConnectionFailed())
	}
	stopThree()
	if err := three.Close(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "cache for the last", func() bool { return four.Cache() != nil })
	stopFour()
	if err := four.Close(); err != nil {
		t.Fatal(err)
	}
}

// An account whose local data another process has encrypted since is not
// opened: its cache and its session would be written as they were before.
func TestDoesNotOpenWhatAnotherProcessSwitched(t *testing.T) {
	ownHome(t)
	path := filepath.Join(t.TempDir(), "security.json")
	p := newProcess(t)
	var err error
	if p.Security, err = security.OpenPath(path, nil); err != nil {
		t.Fatal(err)
	}
	other, err := security.OpenPath(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := other.Enable(t.Context(), "pass"); err != nil {
		t.Fatal(err)
	}
	store, stop := p.run(t)
	defer func() { stop(); store.Close() }()
	waitFor(t, "failure", func() bool { return store.ConnectionFailed() != nil })
	if err := store.ConnectionFailed(); !errors.Is(err, security.ErrChanged) || store.Cache() != nil {
		t.Errorf("run: %v, cache %v", err, store.Cache() != nil)
	}
	// Nor is it kept from whoever can open it.
	release, err := p.Manager.Hold(t.Context(), p.a)
	if err != nil {
		t.Fatal(err)
	}
	release()
}
