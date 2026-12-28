// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/security"
)

// openTPM seals nothing in earnest.
type openTPM struct{}

func (openTPM) Probe() error { return nil }
func (openTPM) Seal(secret, auth []byte) ([]byte, []byte, error) {
	// The manager clears both of them.
	return slices.Clone(auth), slices.Clone(secret), nil
}
func (openTPM) Unseal(public, private, auth []byte) ([]byte, error) {
	if string(public) != string(auth) {
		return nil, errors.New("refused")
	}
	return append([]byte(nil), private...), nil
}

// protected is the protection of a client started after it was turned on.
func protected(t *testing.T, sealedBy, now security.TPM) *security.Manager {
	t.Helper()
	path := filepath.Join(t.TempDir(), "security.json")
	m, err := security.OpenPath(path, sealedBy)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Enable(t.Context(), "correct horse"); err != nil {
		t.Fatal(err)
	}
	if m, err = security.OpenPath(path, now); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestAsksForTheMasterPassword(t *testing.T) {
	var opened []string
	h := newHarness(t, nil, func(o *Options) {
		o.Protection, o.Accounts = protected(t, openTPM{}, openTPM{}), nil
		o.Unlocked = func() ([]Account, string, error) {
			return []Account{{ID: "1", Name: "First"}, {ID: "2", Name: "Second"}}, "2", nil
		}
		o.Open = func(id string, _ func()) (*Session, error) {
			opened = append(opened, id)
			return &Session{ID: id, Store: mockstore.New(testNow, 0)}, nil
		}
	})
	h.want(h.draw(), "Разблокировка локальных данных", "Мастер-пароль:", "Enter разблокировать")
	h.want(h.press(enter), "Введите мастер-пароль.")
	// The letters that are commands elsewhere are the password's here.
	out := h.press("qsa/?")
	h.want(out, "Мастер-пароль: *****")
	h.wantNot(out, "qsa", "Аккаунты", "Клавиши")
	h.want(h.press(enter), "Проверяем…")
	h.settle()
	out = h.draw()
	h.want(out, "Не удалось выполнить операцию")
	h.wantNot(out, "*")
	if len(opened) != 0 || !h.a.locked {
		t.Fatalf("a wrong password opened %v", opened)
	}
	h.want(h.press("x", escape), "Мастер-пароль:")
	h.paste("correct horse")
	h.press(enter)
	h.settle()
	h.settle()
	h.want(h.draw(), "Анна Смирнова")
	h.want(h.press("a"), "[ ] First", "[x] Second")
	if len(opened) != 1 || opened[0] != "2" {
		t.Errorf("opened %v", opened)
	}
}

// What there is to open is known only once the data are unlocked.
func TestEndsWithoutAccountsUnlocked(t *testing.T) {
	none := errors.New("no accounts")
	h := newHarness(t, nil, func(o *Options) {
		o.Protection = protected(t, openTPM{}, openTPM{})
		o.Unlocked = func() ([]Account, string, error) { return nil, "", none }
	})
	h.press("correct horse", enter)
	h.settle()
	if !h.a.quit || h.a.failure != none {
		t.Errorf("quit %v, failure %v", h.a.quit, h.a.failure)
	}
}

func TestTellsThatTheTPMIsGone(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Protection = protected(t, openTPM{}, nil) })
	out := h.press("password", enter)
	h.want(out, "TPM 2.0 не найден", "Ctrl+R проверить снова")
	h.wantNot(out, "Мастер-пароль:", "*")
	h.press(ctrlR)
}

func TestTellsThatTheProtectionWasSwitched(t *testing.T) {
	store := &brokenStore{Store: mockstore.New(testNow, 0), err: security.ErrChanged}
	h := newHarness(t, store, nil)
	h.want(h.draw(), "Аккаунт не подключён", "Перезапустите этот")
}

func TestLockDrawsInAnySize(t *testing.T) {
	h := newHarness(t, nil, func(o *Options) { o.Protection = protected(t, openTPM{}, openTPM{}) })
	h.a.lock.err = security.ErrUnlockFailed
	for w := 1; w < 120; w += 7 {
		for _, height := range []int{1, 7, 8, 9, 24} {
			h.screen.SetSize(w, height)
			out := h.draw()
			if w >= minWidth && height >= minHeight {
				h.want(out, "Мастер-пароль:")
			}
		}
	}
}
