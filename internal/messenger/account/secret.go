// SPDX-License-Identifier: Unlicense OR MIT

package account

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"

	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/securedb"
	"komarugram/internal/messenger/security"
)

const secretFile = "secret.db"

// The empty marker survives loss of secret.db. Neither file belongs to
// historycache. Both leave with the account directory on logout.
func hasSecretStore(dir string) (bool, error) {
	for _, name := range []string{secretFile, secretFile + ".required"} {
		if _, err := os.Lstat(filepath.Join(dir, name)); err == nil {
			return true, nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	return false, nil
}

// Check every account directory, including accounts not loaded yet, before
// any plaintext migration. Disable has already set Busy. Holding mu here
// also waits for a first use that passed the Busy check before Disable.
func (m *Manager) checkSecretStores() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	entries, err := os.ReadDir(m.accountsDir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		present, err := hasSecretStore(filepath.Join(m.accountsDir, entry.Name()))
		if err != nil {
			return err
		}
		if present {
			return security.ErrSecretChats
		}
	}
	return nil
}

// SecretInbox resumes an existing inbox on each connection. A nil inbox
// with no error means the account has never started a secret chat.
// Set create only on explicit first use (starting or accepting a chat).
// The account is held (Hold) for as long as the inbox is open: two processes
// with one would use the same keys twice.
func (m *Manager) SecretInbox(ctx context.Context, a *Account, create bool) (*secretchat.Inbox, error) {
	if create && m.security != nil {
		defer m.security.CheckSecretChats()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.secretInboxLocked(ctx, a, create)
}

func (m *Manager) secretInboxLocked(ctx context.Context, a *Account, create bool) (*secretchat.Inbox, error) {
	if !a.held() {
		return nil, errNotHeld
	}
	if !slices.Contains(m.accounts, a) {
		return nil, errors.New("account: unknown secret chat account")
	}
	present, err := hasSecretStore(a.dir)
	if err != nil {
		return nil, err
	}
	if !present && !create {
		return nil, nil
	}
	if runtime.GOOS == "js" {
		return nil, errors.New("account: secret chats unavailable in browser")
	}
	if m.security == nil {
		return nil, security.ErrNotProtected
	}
	st := m.security.State()
	if !st.Enabled {
		return nil, security.ErrNotProtected
	}
	if !st.Unlocked || st.Busy || m.security.Disabling() {
		return nil, security.ErrLocked
	}
	path := filepath.Join(a.dir, secretFile)
	if !present {
		if m.readOnly {
			return nil, errors.New("account: cannot create secret chats in read-only mode")
		}
		if err := m.createSecretStore(ctx, a, path); err != nil {
			return nil, err
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() == 0 {
		return nil, errors.New("account: invalid secret chat database")
	}
	db, err := securedb.OpenSecret(m.security, path, a.ID, a.AuthorizationID())
	if err != nil {
		return nil, err
	}
	inbox, err := secretchat.Resume(ctx, db, a.UserID, a.AuthorizationID())
	if err != nil {
		db.Close()
		return nil, err
	}
	// A crash between publishing the database and writing the marker
	// leaves a complete database. Finish the operation before using it.
	if err := markSecretStore(path); err != nil {
		db.Close()
		return nil, err
	}
	return inbox, nil
}

// RetireSecretInbox is an explicit action between connections. The account
// and its ordinary history stay in place. Never recreate a lost store. The
// account is held, as it is between the connections of a store.
func (m *Manager) RetireSecretInbox(ctx context.Context, a *Account) error {
	if m.readOnly {
		return errors.New("account: cannot remove secret chats in read-only mode")
	}
	if !a.held() {
		return errNotHeld
	}
	if m.security != nil {
		defer m.security.CheckSecretChats()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	i, err := m.secretInboxLocked(ctx, a, false)
	if err != nil || i == nil {
		return err
	}
	ok, err := i.CanRetire(ctx)
	if err = errors.Join(err, i.Close()); err != nil {
		return err
	}
	if !ok {
		return security.ErrSecretChats
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	path := filepath.Join(a.dir, secretFile)
	// If interrupted, the database itself still blocks decryption.
	if err := os.Remove(path + ".required"); err != nil {
		return err
	}
	return removeDatabase(path)
}

func markSecretStore(path string) error {
	marker := path + ".required"
	f, err := os.OpenFile(marker, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if errors.Is(err, os.ErrExist) {
		info, err := os.Lstat(marker)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() {
			return errors.New("account: invalid secret chat marker")
		}
		return nil
	}
	if err != nil {
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// Publish only a fully initialized, closed encrypted database. No live
// chat data is ever written to the staging file.
func (m *Manager) createSecretStore(ctx context.Context, a *Account, path string) error {
	f, err := os.CreateTemp(a.dir, ".new-secret-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer removeDatabase(tmp)
	if err := f.Close(); err != nil {
		return err
	}
	db, err := securedb.OpenSecret(m.security, tmp, a.ID, a.AuthorizationID())
	if err != nil {
		return err
	}
	_, err = secretchat.Open(ctx, db, a.UserID, a.AuthorizationID())
	if closeErr := db.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
