// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// simStore is the demo's store for an account whose SIM card withholds state.
type simStore struct {
	*mockstore.Store
	state  *model.SimBind
	checks *int
}

func (s simStore) SimBind() (model.SimBind, bool) { return *s.state, false }
func (s simStore) CheckSimBind()                  { *s.checks++ }

// A paused account is told of by itself, once, and can write nothing; closed,
// the dialog comes back from the bar, and it goes once the card is confirmed.
// A limited one has the bar alone, and can write.
func TestPausedAccountIsTold(t *testing.T) {
	state, checks := model.SimFree, 0
	f := newFrozenView(simStore{mockstore.New(time.Now(), 0), &state, &checks})
	gtx := layout.Context{}
	if f.Update(gtx); f.modal.Shown() || f.Told() || f.Frozen() {
		t.Fatal("an account nothing is withheld from is told of")
	}
	state = model.SimLimited
	if f.Update(gtx); f.modal.Shown() || !f.Told() || f.Frozen() {
		t.Fatal("a limited account has no bar, or more than it")
	}
	state = model.SimPaused
	if f.Update(gtx); !f.modal.Shown() || !f.Told() || !f.Frozen() {
		t.Fatal("a paused account is not told of")
	}
	f.check.Clickable().Click()
	if f.Update(gtx); checks != 1 {
		t.Fatalf("the button asked %d times", checks)
	}
	f.close.Clickable().Click()
	f.Update(gtx)
	f.modal = modal{}
	if f.Update(gtx); f.modal.Shown() {
		t.Fatal("closed, the dialog came back by itself")
	}
	f.Show()
	state = model.SimFree
	if f.Update(gtx); f.Told() {
		t.Fatal("the confirmed account is told of still")
	}
	state = model.SimPaused
	f.modal = modal{}
	if f.Update(gtx); !f.modal.Shown() {
		t.Fatal("paused again, the account is not told of")
	}
}

// A request refused for the SIM card is told of in words, not by its code.
func TestSimRefusalInWords(t *testing.T) {
	for _, lang := range []string{"ru", "en"} {
		l := localization.For(lang)
		for _, err := range []error{model.ErrSimPaused, errors.Join(model.ErrSimLimited, errors.New("rpc error code 403: SIM_BIND_LIMITED"))} {
			for _, text := range []string{composerErrorText(err, l), historyErrorText(err, l), openErrorText(err, l)} {
				if text == "" || strings.Contains(text, "SIM_BIND") {
					t.Errorf("%s: %q", lang, text)
				}
			}
		}
	}
}

// TestRenderPausedAccount saves the window of a paused and of a limited
// account: SESSION_PNG_DIR=/tmp/session.
func TestRenderPausedAccount(t *testing.T) { rendering(t, pausedAccountRender) }

func pausedAccountRender(t *testing.T) {
	dir := os.Getenv("SESSION_PNG_DIR")
	if dir == "" {
		t.Skip("set SESSION_PNG_DIR to a directory")
	}
	for name, state := range map[string]model.SimBind{"paused": model.SimPaused, "limited": model.SimLimited} {
		checks := 0
		h := newColumnHarness(t, image.Pt(1100, 760))
		h.a.frozen.sim = simStore{h.a.store.(*mockstore.Store), &state, &checks}
		save := func(name string) {
			t.Helper()
			h.frames(40)
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, "sim-window-"+name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		}
		h.a.open(chatPick{ID: 5})
		save(name)
		if state == model.SimPaused {
			h.a.frozen.close.Clickable().Click()
			save(name + "-closed")
		}
	}
}
