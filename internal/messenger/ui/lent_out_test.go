// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/motion"
)

// lentAccounts are two accounts, one of them the window's.
type lentAccounts struct {
	model.Accounts
	opened []string
}

func (l *lentAccounts) All() []model.AccountInfo {
	return []model.AccountInfo{{ID: "1", Name: "Своя"}, {ID: "2", Name: "Анна Смирнова"}}
}
func (l *lentAccounts) Open(id string)          { l.opened = append(l.opened, id) }
func (l *lentAccounts) Subscribe(func()) func() { return func() {} }

// While another client has the account the window shows nothing of it, and
// offers to take it back once.
func TestLentOutCoversTheWindow(t *testing.T) {
	skipFrames(t)
	lent, asked, accounts := true, 0, &lentAccounts{}
	w := &appwindow.Window{Window: new(app.Window), Motion: motion.Unwatched()}
	defer w.Motion.Close()
	a := New(w, mockstore.New(time.Now(), 0), Services{Accounts: accounts, AccountID: "1",
		LentOut: func() bool { return lent }, TakeBack: func() { asked++ }})
	defer a.Close()
	h := &focusHarness{draw: func(gtx layout.Context) { a.Update(gtx); a.Layout(gtx) }}
	h.frame()
	l := a.catalog()
	if len(semanticsOf(&h.router).labeled("Мама")) != 0 {
		t.Error("the chats show while the account is lent")
	}
	clickLabel(t, &h.router, l.T("lent.take_back"), 0)
	h.frame()
	h.frame()
	clickLabel(t, &h.router, "Анна Смирнова", 0)
	h.frame()
	if asked != 1 || len(accounts.opened) != 1 || accounts.opened[0] != "2" {
		t.Errorf("asked %d times, opened %v", asked, accounts.opened)
	}
	lent = false
	h.frame() // Must not draw what was not updated.
	h.frame()
	if a.lentOut.Shown() || !a.lentOut.asked.IsZero() {
		t.Error("the account is back, and the window does not know")
	}
}

// The dialog of a connection made again without the user closes by itself.
func TestConnectionFailedDialogClosesOnItsOwn(t *testing.T) {
	skipFrames(t)
	d, failed := newConnectionFailedDialog(), error(account.ErrInUse)
	h := &focusHarness{draw: func(gtx layout.Context) {
		d.Update(gtx, endedStore{failed: failed})
		d.Layout(gtx, localization.For("ru"))
	}}
	h.frame()
	if !d.modal.Shown() {
		t.Fatal("the dialog does not show")
	}
	failed = nil
	for end := time.Now().Add(5 * time.Second); d.modal.Shown() && time.Now().Before(end); time.Sleep(10 * time.Millisecond) {
		h.frame()
	}
	if d.modal.Shown() || d.dismissed {
		t.Errorf("shown %v, dismissed %v", d.modal.Shown(), d.dismissed)
	}
}

// TestRenderLentOut draws what covers the window of a lent account, and saves
// the screenshots, for looking at them:
//
//	SESSION_PNG_DIR=/tmp/session go test ./internal/messenger/ui -run RenderLentOut
func TestRenderLentOut(t *testing.T) { rendering(t, lentOutRender) }

func lentOutRender(t *testing.T) {
	dir := os.Getenv("SESSION_PNG_DIR")
	if dir == "" {
		t.Skip("set SESSION_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"ru", "en"} {
		l := localization.For(lang)
		for i, name := range []string{"", "-asked", "-no-answer", "-hover", "-hover-account"} {
			v := newLentOutView(Services{LentOut: func() bool { return true }, Accounts: &lentAccounts{}}, func() string { return "1" })
			var router input.Router
			var over string
			switch i {
			case 3:
				over = l.T("lent.take_back")
			case 4:
				over = "Анна Смирнова"
			}
			renderFrames(t, image.Pt(700, 460), filepath.Join(dir, fmt.Sprintf("%s-lent%s.png", lang, name)), func(gtx layout.Context) {
				switch i {
				case 1:
					v.asked = gtx.Now
				case 2:
					v.asked = gtx.Now.Add(-time.Minute)
				}
				gtx.Source = router.Source()
				v.Update(gtx)
				v.Layout(gtx, l)
				router.Frame(gtx.Ops)
				if over != "" {
					pos := center(semanticsOf(&router).node(t, over).Desc.Bounds)
					router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos})
				}
			})
		}
	}
}
