// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"
	"time"

	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/model"
)

// The dialog a page's login is confirmed on shows what Telegram reported of
// the site, allows what the site asked, and answers the runner with the
// user's choice.
func TestAuthorizeDialog(t *testing.T) {
	h := newComposerHarness(t)
	answered := make(chan miniapps.Answer, 1)
	h.p.openAuthorize(authAsk{
		req: miniapps.AuthorizeRequest{URLAuthRequest: model.URLAuthRequest{
			Domain: "fragment.com", BotName: "Fragment Auction Alerts",
			WriteAccess: true, PhoneNumber: true,
		}, URL: "tg://oauth?token=x", Origin: "https://fragment.com"},
		user:   "Maintainer",
		phone:  "+1 555 0100",
		answer: func(a miniapps.Answer) { answered <- a },
	})
	waitFor(t, "the dialog to show", func() { h.frame() }, func() bool { return h.p.authModal.Shown() })

	// The bot's messages are allowed the way the dialog has it by default;
	// the phone number is the user's to give.
	h.p.authLogin.click.Click()
	h.frame()
	select {
	case a := <-answered:
		if !a.Allow || !a.Write || a.Phone || a.MatchCode != "" {
			t.Fatalf("answered %+v", a)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the dialog did not answer")
	}
	if h.p.authReq != nil {
		t.Error("the dialog stayed after its answer")
	}
}

// Refusing the login tells the runner so, too: the page is not left waiting
// for the user who closed the dialog.
func TestAuthorizeDialogRefused(t *testing.T) {
	h := newComposerHarness(t)
	answered := make(chan miniapps.Answer, 1)
	h.p.openAuthorize(authAsk{
		req: miniapps.AuthorizeRequest{URLAuthRequest: model.URLAuthRequest{
			Domain: "example.org", MatchCodes: []string{"🐼", "🦊", "🦁"},
		}},
		answer: func(a miniapps.Answer) { answered <- a },
	})
	waitFor(t, "the dialog to show", func() { h.frame() }, func() bool { return h.p.authModal.Shown() })

	// A code the site shows must be picked before the login can go on.
	h.p.authLogin.click.Click()
	h.frame()
	select {
	case <-answered:
		t.Fatal("the login went on without a code picked")
	default:
	}
	// A page that asks for a code shows which was picked.
	h.p.authCancel.click.Click()
	h.frame()
	select {
	case a := <-answered:
		if a.Allow {
			t.Fatal("cancelling allowed the login")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the dialog did not answer")
	}
}
