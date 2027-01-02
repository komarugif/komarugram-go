// SPDX-License-Identifier: Unlicense OR MIT

//go:build !js

package account

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"
)

const privateMarker = "only-in-the-secret-queue-74bcb2"

// Drive a difference through gotd. The second request proves the first
// slice and its cursor committed before the account went offline.
func deliverSecret(t *testing.T, a *Account, inbox *secretchat.Inbox, p *security.Manager) {
	t.Helper()
	cache, err := historycache.Open(a.HistoryPath(), a.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	api := tg.NewClient(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.UpdatesGetStateRequest:
			*out.(*tg.UpdatesState) = tg.UpdatesState{Date: 10, Pts: 1}
		case *tg.UpdatesGetDifferenceRequest:
			if req.Qts == 1 {
				cancel()
				return context.Canceled
			}
			if req.Qts != 0 {
				t.Errorf("unexpected qts %d", req.Qts)
				cancel()
				return fmt.Errorf("unexpected qts %d", req.Qts)
			}
			out.(*tg.UpdatesDifferenceBox).Difference = &tg.UpdatesDifferenceSlice{
				IntermediateState:    tg.UpdatesState{Date: 11, Pts: 1, Qts: 1},
				NewEncryptedMessages: []tg.EncryptedMessageClass{&tg.EncryptedMessageService{ChatID: 8, RandomID: 13, Date: 11, Bytes: []byte(privateMarker)}},
			}
		default:
			t.Errorf("unexpected request %T", in)
			cancel()
			return fmt.Errorf("unexpected request %T", in)
		}
		return nil
	}))
	mgr := secretchat.NewManager(updates.Config{Storage: cache, Handler: telegram.UpdateHandlerFunc(func(context.Context, tg.UpdatesClass) error {
		return errors.New("secret envelope reached cloud handler")
	})}, inbox, false)
	if err := mgr.Run(ctx, api, a.UserID, updates.AuthOptions{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("delivery: %v", err)
	}
}

// holdFor holds a, as its store does for as long as an inbox is open.
func holdFor(t *testing.T, m *Manager, a *Account) (release func()) {
	t.Helper()
	release, err := m.Hold(t.Context(), a)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(release)
	return release
}

func TestSecretStoreLifecycle(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	config := filepath.Join(root, "config", "security.json")
	tpm := new(fakeSecurityTPM)
	p, err := security.OpenPath(config, tpm)
	if err != nil {
		t.Fatal(err)
	}
	m := testManager(t, root, p)
	accounts, err := m.ImportTData(ctx, readTData(t, fakeSession(), anotherFakeSession()))
	if err != nil {
		t.Fatal(err)
	}
	a := accounts[0]
	unprotected := holdFor(t, m, a)
	if _, err := m.SecretInbox(ctx, a, true); !errors.Is(err, security.ErrNotProtected) {
		t.Fatalf("unprotected: %v", err)
	}
	unprotected()
	if err := p.Enable(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
	if _, err := m.SecretInbox(ctx, a, true); !errors.Is(err, errNotHeld) {
		t.Fatalf("an account not held: %v", err)
	}
	release := holdFor(t, m, a)
	if i, err := m.SecretInbox(ctx, a, false); err != nil || i != nil {
		t.Fatalf("unexpected first-use provisioning: %v", err)
	}
	inbox, err := m.SecretInbox(ctx, a, true)
	if err != nil {
		t.Fatal(err)
	}
	defer inbox.Close()
	if !p.State().SecretChats {
		t.Fatal("settings still offer decryption after first use")
	}
	deliverSecret(t, a, inbox, p)
	if err := inbox.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.dir, secretFile)
	check, err := securedb.OpenSecret(p, path, a.ID, a.AuthorizationID())
	if err != nil {
		t.Fatal(err)
	}
	var overwrite int
	err = check.QueryRow("PRAGMA secure_delete").Scan(&overwrite)
	check.Close()
	if err != nil || overwrite != 1 {
		t.Fatalf("secret database does not overwrite deleted content: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil || len(raw) == 0 || bytes.Contains(raw, []byte("SQLite format 3")) {
		t.Fatalf("missing or plaintext secret database: %v", err)
	}
	// The payload is a JSON base64 string. Check a full interior block for
	// every alignment as well as the original bytes, also outside the DB.
	if err := filepath.WalkDir(root, func(name string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		for offset := 0; offset < 3; offset++ {
			part := base64.StdEncoding.EncodeToString([]byte(privateMarker[offset : offset+18]))
			if bytes.Contains(b, []byte(privateMarker)) || bytes.Contains(b, []byte(part)) {
				return fmt.Errorf("marker in %s", name)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for label, open := range map[string]func() (*sql.DB, error){
		"history":             func() (*sql.DB, error) { return securedb.Open(p, path, a.ID) },
		"other account":       func() (*sql.DB, error) { return securedb.OpenSecret(p, path, accounts[1].ID, a.keyID) },
		"other authorization": func() (*sql.DB, error) { return securedb.OpenSecret(p, path, a.ID, accounts[1].keyID) },
	} {
		if db, err := open(); err == nil {
			var qts int
			err := db.QueryRow("SELECT qts FROM secret_state").Scan(&qts)
			db.Close()
			if err == nil {
				t.Fatalf("%s key read the inbox", label)
			}
		}
	}
	release()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	// Discard the disposable test cache and restart locked.
	if err := removeDatabase(a.HistoryPath() + ".secure"); err != nil {
		t.Fatal(err)
	}
	locked, err := security.OpenPath(config, tpm)
	if err != nil {
		t.Fatal(err)
	}
	if db, err := securedb.OpenSecret(locked, path, a.ID, a.keyID); !errors.Is(err, security.ErrLocked) {
		if db != nil {
			db.Close()
		}
		t.Fatalf("locked: %v", err)
	}
	restarted := testManager(t, root, locked)
	if !locked.State().SecretChats {
		t.Fatal("an inactive account was missed by the protection check")
	}
	if err := locked.Unlock(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
	a = restarted.Accounts()[0]
	release = holdFor(t, restarted, a)
	restored, err := restarted.SecretInbox(ctx, a, false)
	if err != nil || restored == nil {
		t.Fatalf("resume: %v", err)
	}
	defer restored.Close()
	events, err := restored.Pending(ctx, 8, 0, 10)
	if err != nil || len(events) != 1 || string(events[0].Update.(*tg.UpdateNewEncryptedMessage).Message.GetBytes()) != privateMarker {
		t.Fatalf("lost encrypted event: %v", err)
	}
	if err := locked.Disable(ctx, "secret"); !errors.Is(err, security.ErrSecretChats) {
		t.Fatalf("disable with chats: %v", err)
	}
	if !locked.Enabled() || locked.Disabling() {
		t.Fatal("disable started despite a secret database")
	}
	for _, name := range []string{config + ".disabling", restarted.registry.plainPath(), path + ".plain"} {
		if _, err := os.Stat(name); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected plaintext transition: %s", name)
		}
	}
	if err := restored.Close(); err != nil {
		t.Fatal(err)
	}
	release()
	if err := restarted.Remove(a); err != nil {
		t.Fatal(err)
	}
	if present, err := hasSecretStore(a.dir); err != nil || present {
		t.Fatalf("logout left secret data: %v", err)
	}
	if locked.State().SecretChats {
		t.Fatal("logout did not restore the decryption option")
	}
	if err := locked.Disable(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
}

func TestRetireSecretStore(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	p, err := security.OpenPath(filepath.Join(root, "security.json"), new(fakeSecurityTPM))
	if err != nil {
		t.Fatal(err)
	}
	m := testManager(t, root, p)
	accounts, err := m.ImportTData(ctx, readTData(t, fakeSession(), anotherFakeSession()))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Enable(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
	for j, a := range accounts {
		holdFor(t, m, a)
		i, err := m.SecretInbox(ctx, a, true)
		if err != nil {
			t.Fatal(err)
		}
		if j == 1 {
			deliverSecret(t, a, i, p)
		}
		if err := i.Close(); err != nil {
			t.Fatal(err)
		}
		if j == 1 {
			if err := m.RetireSecretInbox(ctx, a); !errors.Is(err, security.ErrSecretChats) || !p.State().SecretChats {
				t.Fatalf("lost pending queue: %v", err)
			}
			continue
		}
		if err := m.RetireSecretInbox(ctx, a); err != nil || p.State().SecretChats {
			t.Fatalf("empty store: %v", err)
		}
		if i, err := m.SecretInbox(ctx, a, false); err != nil || i != nil {
			t.Fatalf("retired inbox still present: %v", err)
		}
	}
}

func TestLostSecretStore(t *testing.T) {
	ctx := t.Context()
	root := t.TempDir()
	config := filepath.Join(root, "config", "security.json")
	p, err := security.OpenPath(config, nil) // Password-only protection.
	if err != nil {
		t.Fatal(err)
	}
	m := testManager(t, root, p)
	accounts, err := m.ImportTData(ctx, readTData(t, fakeSession()))
	if err != nil {
		t.Fatal(err)
	}
	a := accounts[0]
	if err := p.Enable(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
	m.SetReadOnly()
	release := holdFor(t, m, a)
	if i, err := m.SecretInbox(ctx, a, true); err == nil || i != nil || p.State().SecretChats {
		t.Fatal("read-only session provisioned an inbox")
	}
	release()
	if err := m.Close(); err != nil {
		t.Fatal(err)
	}
	p, err = security.OpenPath(config, nil)
	if err != nil {
		t.Fatal(err)
	}
	m = testManager(t, root, p)
	if err := p.Unlock(ctx, "secret"); err != nil {
		t.Fatal(err)
	}
	a = m.Accounts()[0]
	holdFor(t, m, a)
	i, err := m.SecretInbox(ctx, a, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := i.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.dir, secretFile)
	// A crash just after the rename leaves the marker to be installed
	// by the next open.
	if err := os.Remove(path + ".required"); err != nil {
		t.Fatal(err)
	}
	i, err = m.SecretInbox(ctx, a, false)
	if err != nil || i == nil {
		t.Fatalf("incomplete provisioning: %v", err)
	}
	if err := i.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, create := range []bool{false, true} {
		if i, err := m.SecretInbox(ctx, a, create); err == nil || i != nil {
			t.Fatal("missing inbox silently replaced or ignored")
		}
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("lost file was recreated")
	}
	if err := os.WriteFile(path, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if i, err := m.SecretInbox(ctx, a, true); err == nil || i != nil {
		t.Fatal("truncated inbox reinitialized")
	}
}
