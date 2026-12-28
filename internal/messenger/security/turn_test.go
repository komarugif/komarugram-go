// SPDX-License-Identifier: Unlicense OR MIT

package security

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"
)

// opened is the protection at path as a process that starts now has it.
func opened(t *testing.T, path string, tpm TPM) *Manager {
	t.Helper()
	m, err := OpenPath(path, tpm)
	if err != nil {
		t.Fatal(err)
	}
	m.SetUnmigration(func() error { return nil })
	return m
}

// Two processes share the local data: what one switches, the other must not
// go on writing as before.
func TestAnotherProcessSwitches(t *testing.T) {
	path, tpm := filepath.Join(t.TempDir(), "security.json"), new(fakeTPM)
	window, terminal := opened(t, path, tpm), opened(t, path, tpm)
	if err := window.Enable(t.Context(), "first"); err != nil {
		t.Fatal(err)
	}
	if window.Changed() || !terminal.Changed() {
		t.Errorf("after enabling: changed %v here, %v there", window.Changed(), terminal.Changed())
	}
	if err := terminal.Enable(t.Context(), "second"); !errors.Is(err, ErrChanged) {
		t.Errorf("enabled over the other's key: %v", err)
	}

	terminal = opened(t, path, tpm)
	locked := opened(t, path, tpm)
	if err := terminal.Unlock(t.Context(), "first"); err != nil || terminal.Changed() {
		t.Fatalf("unlock: %v, changed %v", err, terminal.Changed())
	}
	if err := window.Disable(t.Context(), "first"); err != nil {
		t.Fatal(err)
	}
	if window.Changed() || !terminal.Changed() {
		t.Errorf("after disabling: changed %v here, %v there", window.Changed(), terminal.Changed())
	}
	if err := terminal.Disable(t.Context(), "first"); !errors.Is(err, ErrChanged) {
		t.Errorf("disabled what is off: %v", err)
	}
	// There is nothing to unlock any more, whatever the password.
	if err := locked.Unlock(t.Context(), "whatever"); err != nil || locked.State().Enabled || !locked.State().Unlocked {
		t.Errorf("unlock what is plain: %v, %+v", err, locked.State())
	}

	// Enabled again, it has another key.
	if err := window.Enable(t.Context(), "third"); err != nil {
		t.Fatal(err)
	}
	stale := opened(t, path, tpm)
	if err := window.Disable(t.Context(), "third"); err != nil {
		t.Fatal(err)
	}
	if err := window.Enable(t.Context(), "fourth"); err != nil {
		t.Fatal(err)
	}
	if !stale.Changed() {
		t.Error("another key is no change")
	}
	if err := stale.Unlock(t.Context(), "fourth"); err != nil || stale.Changed() {
		t.Errorf("unlock with the new key: %v", err)
	}
}

func TestUnlockWaitsForItsTurn(t *testing.T) {
	path, tpm := filepath.Join(t.TempDir(), "security.json"), new(fakeTPM)
	if err := opened(t, path, tpm).Enable(t.Context(), "pass"); err != nil {
		t.Fatal(err)
	}
	m := opened(t, path, tpm)
	asked, free := make(chan struct{}, 100), make(chan struct{})
	released := false
	m.SetTurn(func() (func(), error) {
		asked <- struct{}{}
		select {
		case <-free:
			return func() { released = true }, nil
		default:
			return nil, ErrTurnTaken
		}
	})
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err := m.Unlock(ctx, "pass"); !errors.Is(err, context.DeadlineExceeded) || m.State().Unlocked {
		t.Fatalf("unlocked out of turn: %v", err)
	}
	<-asked
	result := make(chan error, 1)
	go func() { result <- m.Unlock(t.Context(), "pass") }()
	<-asked
	close(free)
	if err := <-result; err != nil || !m.State().Unlocked || !released {
		t.Errorf("unlock in turn: %v, released %v", err, released)
	}
}
