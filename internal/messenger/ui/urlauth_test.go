// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/model"
)

// authFrame draws one frame of a login's dialog, as the window that carries
// it does, on a context of the test's own.
func authFrame() (func(*authorizeDialog), func()) {
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Now:         time.Now(),
		Constraints: layout.Exact(image.Pt(480, 560)),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Values:      map[string]any{},
	}
	return func(d *authorizeDialog) {
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		gtx.Now = gtx.Now.Add(time.Second / 60)
		d.Update(gtx)
		d.Layout(gtx)
	}, func() { _ = ops }
}

// The dialog a page's login is confirmed on shows what Telegram reported of
// the site, allows what the site asked, and answers the runner with the
// user's choice.
func TestAuthorizeDialog(t *testing.T) {
	skipFrames(t)
	frame, stop := authFrame()
	defer stop()
	answered := make(chan miniapps.Answer, 1)
	d := newAuthorizeDialog(authAsk{
		req: miniapps.AuthorizeRequest{URLAuthRequest: model.URLAuthRequest{
			Domain: "fragment.com", BotName: "Fragment Auction Alerts",
			WriteAccess: true,
		}, URL: "tg://resolve?domain=oauth&startapp=x", Origin: "https://fragment.com"},
		user:   "Maintainer",
		phone:  "+1 555 0100",
		answer: func(a miniapps.Answer) { answered <- a },
	}, localization.For("en"))
	frame(d)

	// The bot's messages are allowed the way the dialog has it by default;
	// the phone number is the user's to give.
	d.login.click.Click()
	frame(d)
	select {
	case a := <-answered:
		if !a.Allow || !a.Write || a.Phone || a.MatchCode != "" {
			t.Fatalf("answered %+v", a)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the dialog did not answer")
	}
	if !d.answered {
		t.Error("the dialog stayed after its answer")
	}
	// Answering once is once: the window closing after cannot answer again.
	d.decline()
	select {
	case <-answered:
		t.Error("the dialog answered twice")
	default:
	}
}

// Refusing the login tells the runner so, too: the page is not left waiting
// for the user who closed the window.
func TestAuthorizeDialogRefused(t *testing.T) {
	skipFrames(t)
	frame, stop := authFrame()
	defer stop()
	answered := make(chan miniapps.Answer, 1)
	d := newAuthorizeDialog(authAsk{
		req:    miniapps.AuthorizeRequest{URLAuthRequest: model.URLAuthRequest{Domain: "example.org", MatchCodes: []string{"🐼", "🦊", "🦁"}}},
		answer: func(a miniapps.Answer) { answered <- a },
	}, localization.For("en"))
	frame(d)

	// A code the site shows must be picked before the login can go on.
	d.login.click.Click()
	frame(d)
	select {
	case <-answered:
		t.Fatal("the login went on without a code picked")
	default:
	}
	if d.status == "" {
		t.Error("the dialog did not say why the login could not go on")
	}
	// A page that asks for a code shows which was picked.
	d.codes[1].click.click.Click()
	frame(d)
	if d.pick != 1 {
		t.Fatalf("picked %d, want 1", d.pick)
	}
	// Closing the window refuses the login.
	d.decline()
	select {
	case a := <-answered:
		if a.Allow {
			t.Fatal("closing the window allowed the login")
		}
		if a.MatchCode != "" {
			t.Fatal("closing sent a code")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the dialog did not answer")
	}
}

// The window the dialog opens in is as tall as the dialog measured itself:
// no empty end under a short ask, and a longer ask a taller window.
func TestAuthorizeHeight(t *testing.T) {
	skipFrames(t)
	ops := new(op.Ops)
	gtx := layout.Context{
		Ops:         ops,
		Now:         time.Now(),
		Constraints: layout.Exact(image.Pt(480, 1024)),
		Metric:      unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Values:      map[string]any{},
	}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
	plain := newAuthorizeDialog(authAsk{
		req: miniapps.AuthorizeRequest{URLAuthRequest: model.URLAuthRequest{Domain: "fragment.com"}},
	}, localization.For("en"))
	h := authorizeHeight(gtx, plain)
	if h <= 0 {
		t.Fatalf("measured %v, want some height", h)
	}
	// A dialog with more to show — the codes a page offers to pick from —
	// takes more room, and says so before the window is opened.
	full := newAuthorizeDialog(authAsk{
		req: miniapps.AuthorizeRequest{URLAuthRequest: model.URLAuthRequest{
			Domain: "example.org", PhoneNumber: true,
			MatchCodes: []string{"🐼", "🦊", "🦁"},
		}},
		user:  "Maintainer",
		phone: "+1 555 0100",
	}, localization.For("en"))
	full.status = localization.For("en").T("urlauth.pick_code")
	hFull := authorizeHeight(gtx, full)
	if hFull <= h {
		t.Errorf("a fuller dialog measured %v, want more than %v", hFull, h)
	}
}
