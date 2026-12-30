// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/security"
)

const f1 = "<f1>"

func init() { keys[f1] = tcell.NewEventKey(tcell.KeyF1, 0, 0) }

// offered are the lines of the panel, as they are named.
func (h *harness) offered() (out []string) {
	for _, o := range h.a.panelView.offers {
		out = append(out, o.text)
	}
	return out
}

// F1 opens the panel from anywhere, and what is written there finds what the
// client does.
func TestPanelCommands(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.want(h.press(f1), "Команда, аккаунт или настройка", "Глобальный поиск", "Настройки", "Аккаунты", "Справка", "Выход", "Esc закрыть")
	if h.press(f1); h.a.panel != nil {
		t.Fatal("it does not close")
	}
	h.open("Анна")
	h.press("черновик")
	// Written there, not to the chat, and a paste too.
	h.press(f1, "глоб")
	h.want(h.paste("альный"), "> глобальный", "Глобальный поиск")
	h.press(enter)
	if h.a.panel != nil || h.a.inChat || !h.a.list.global.on || h.a.composer().GetText() != "черновик" {
		t.Error("the search of all of Telegram is not open")
	}
	h.press(f1, "справка", enter)
	h.want(h.draw(), "эта справка", "F1")
	if _, _, cursor := h.screen.GetCursor(); !h.a.help || cursor {
		t.Errorf("help %v, with the cursor of the field %v", h.a.help, cursor)
	}
	h.press(f1, "аккаунты", enter)
	if h.a.help || h.a.screen != screenAccounts {
		t.Error("no accounts")
	}
	h.press(f1, "НАСТРОЙКИ", enter)
	if h.a.screen != screenSettings {
		t.Error("no settings")
	}
	h.press(f1, "нет такого")
	h.want(h.press(enter), "Ничего не найдено")
	h.press(escape, f1, "выход", enter)
	if !h.a.quit {
		t.Error("it does not quit")
	}
}

// The accounts are found by their names, and by what they are.
func TestPanelAccounts(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.press(f1, "аккаунты")
	if got := h.offered(); !slices.Equal(got[:3], []string{"Аккаунты", "First", "Second"}) {
		t.Errorf("%q", got)
	}
	h.want(h.draw(), "[x] First", "[ ] Second")
	h.press(f1, f1, "sec", enter)
	h.settle()
	if h.a.accountID() != "2" || h.a.panel != nil || h.a.screen != screenChats {
		t.Errorf("account %q", h.a.accountID())
	}
}

// A setting found is changed in the panel, which stays; what opens or asks is
// gone to, by the pages that lead there.
func TestPanelSettings(t *testing.T) {
	s := newSettings(t, nil)
	s.press(escape, f1)
	s.want(s.press("секунды"), "[ ] Секунды", "Настройки чатов")
	s.want(s.press(enter), "[x] Секунды")
	if !s.a.Preferences.Global().Look.Seconds || s.a.panel == nil {
		t.Error("it is not changed in place")
	}
	s.press(left)
	if s.a.Preferences.Global().Look.Seconds {
		t.Error("the arrows do not change it")
	}
	// By the page and the group too, in any order, and in another language.
	s.press(f1, f1, "отправка призрак")
	if got := s.offered(); !slices.Contains(got, "Отправка") || len(got) > 3 {
		t.Errorf("%q", got)
	}
	s.press(f1, f1, "язык", right)
	s.want(s.draw(), "Language: English")
	s.want(s.press(left), "Язык: Русский")

	s.press(f1, f1, "добавить прокси", enter)
	if s.a.settings.asking == nil || s.a.panel != nil {
		t.Fatalf("the link is not asked for:\n%s", s.draw())
	}
	s.want(s.press(escape), "Настройки › ")
	s.press(escape)
	if i := s.a.settings.current(); i < 0 || !strings.HasPrefix(s.a.settings.rows[i].text, "Прокси") {
		t.Errorf("back at row %d:\n%s", i, s.draw())
	}
	s.press(f1, "кэш")
	if got := s.offered(); !slices.Contains(got, "Очистить весь кеш") {
		t.Errorf("%q", got)
	}
	s.press(f1)
	// What cannot be undone is only gone to.
	s.press(f1, "сбросить", enter)
	if m := s.a.settings; m.current() < 0 || !m.rows[m.current()].alert {
		t.Errorf("not at it:\n%s", s.draw())
	}
}

// The panel lists the settings without what their pages ask for, and every line
// of theirs leads to where it is.
func TestPanelLeadsToEveryRow(t *testing.T) {
	protection, err := security.OpenPath(filepath.Join(t.TempDir(), "security.json"), openTPM{})
	if err != nil {
		t.Fatal(err)
	}
	var pings atomic.Int32
	s := newSettings(t, func(o *Options) {
		o.Ping = func(context.Context, *proxy.Proxy) (time.Duration, error) { pings.Add(1); return 0, nil }
		o.Protection = protection
	})
	s.press(escape, f1)
	n := len(s.a.panelView.offers)
	if n < 100 {
		t.Errorf("%d lines", n)
	}
	select {
	case <-s.done:
		t.Error("it asks for something")
	case <-time.After(20 * time.Millisecond):
	}
	if s.a.asleep || pings.Load() != 0 {
		t.Errorf("asleep %v, %d pings", s.a.asleep, pings.Load())
	}
	ids := map[string]bool{}
	for i := range n {
		if s.a.panel == nil {
			s.press(f1)
		}
		s.a.panelView.refresh()
		o := s.a.panelView.offers[i]
		if ids[o.id()] {
			t.Errorf("two of %q", o.id())
		}
		ids[o.id()] = true
		if o.act == nil {
			t.Fatalf("%q does nothing", o.id())
		}
		if o.stays || i < 7 {
			// Those before are the commands and the accounts.
			continue
		}
		s.a.panel.at, s.a.panel.id = i, o.id()
		s.press(enter)
		m := s.a.settings
		if s.a.panel != nil || s.a.screen != screenSettings {
			t.Fatalf("%q does not leave", o.id())
		}
		named := func() bool {
			return slices.ContainsFunc(m.pages, func(p *page) bool { return p.text == o.text }) || slices.ContainsFunc(m.rows, func(r row) bool { return r.text == o.text })
		}
		if m.asking == nil && !named() {
			s.until(o.id(), named)
		}
	}
}

// In any size, and with the local data locked, it is safe to open.
func TestPanelInAnySize(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.press(f1)
	for w := 1; w < 130; w += 7 {
		for _, height := range []int{1, 7, 8, 9, 24} {
			h.screen.SetSize(w, height)
			h.draw()
			if x, y, shown := h.screen.GetCursor(); shown && (x >= w || y >= height) {
				t.Fatalf("%d×%d: the cursor is at %d,%d", w, height, x, y)
			}
		}
	}
	h.screen.SetSize(100, 30)
	h.draw()
	// The wheel goes along the lines, a click does one, and one beside closes.
	list := h.a.panelView.list
	h.wheel(list.Min.X+2, list.Min.Y, 2)
	if h.a.panel.at != 2 {
		t.Errorf("at %d", h.a.panel.at)
	}
	h.click(list.Min.X+2, list.Min.Y+1)
	if h.a.screen != screenSettings || h.a.panel != nil {
		t.Error("a click does nothing")
	}
	h.press(f1)
	if h.click(0, 29); h.a.panel != nil {
		t.Error("a click beside does not close it")
	}
	h.a.locked = true
	h.a.openPanel()
	h.a.panelView.refresh()
	if got := h.offered(); !slices.Equal(got, []string{"Справка", "Выход"}) {
		t.Errorf("locked: %q", got)
	}
}
