// SPDX-License-Identifier: Unlicense OR MIT

package miniapps

import (
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/model"
)

// The login widget of oauth.telegram.org, embedded by the page, asks for a
// login: the page is told at once the client can, Telegram is asked with the
// page's origin, the user confirms, and the frame that asked is told where
// the login is complete.
func TestRunnerOauthWidget(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.authAnswer = model.URLAuth{Request: &model.URLAuthRequest{
		Domain: "fragment.com", BotName: "Fragment", WriteAccess: true,
	}}
	h.store.acceptAnswer = model.URLAuth{URL: "https://fragment.com/auth?ok=1"}
	h.reply = func(req AuthorizeRequest, answer func(Answer)) {
		if req.Domain != "fragment.com" || !req.WriteAccess {
			t.Errorf("asked to confirm %+v", req.URLAuthRequest)
		}
		if req.Origin != "https://oauth.telegram.org" {
			t.Errorf("asked from origin %q", req.Origin)
		}
		answer(Answer{Allow: true, Write: true})
	}
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })
	h.site.emitFrom("frame7", "https://oauth.telegram.org", "oauth_request", `{"url":"tg://oauth?token=abc"}`)
	h.wait("the login to end", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.logins) == 1 })
	h.store.authMu.Lock()
	if len(h.store.authAsked) != 1 || h.store.authAsked[0] != [2]string{"tg://oauth?token=abc", "https://fragment.com"} {
		t.Errorf("Telegram asked %v", h.store.authAsked)
	}
	if len(h.store.authAccepts) != 1 || h.store.authAccepts[0] != (authCall{url: "tg://oauth?token=abc", write: true}) {
		t.Errorf("accepted %+v", h.store.authAccepts)
	}
	h.store.authMu.Unlock()
	h.site.mu.Lock()
	sentTo := append([]string(nil), h.site.sentTo...)
	h.site.mu.Unlock()
	want := []string{
		`frame7|https://oauth.telegram.org|oauth_supported|{"version":1}`,
		`frame7|https://oauth.telegram.org|oauth_result_confirmed|{"result_url":"https://fragment.com/auth?ok=1"}`,
	}
	if len(sentTo) != len(want) {
		t.Fatalf("sent to the frame %v", sentTo)
	}
	for i, w := range want {
		if sentTo[i] != w {
			t.Errorf("frame event %q, want %q", sentTo[i], w)
		}
	}
	h.mu.Lock()
	done := h.logins[0]
	h.mu.Unlock()
	if done.site != "fragment.com" || done.err != nil {
		t.Errorf("login ended %q, %v", done.site, done.err)
	}
}

// A frame that is neither the page nor the login widget of oauth.telegram.org
// is not answered: a page cannot borrow a login it did not embed.
func TestRunnerOauthStrangerFrame(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.authAnswer = model.URLAuth{Request: &model.URLAuthRequest{Domain: "fragment.com"}}
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })
	h.site.emitFrom("frame9", "https://evil.example", "oauth_request", `{"url":"tg://oauth?token=abc"}`)
	time.Sleep(200 * time.Millisecond)
	h.store.authMu.Lock()
	asked := len(h.store.authAsked)
	h.store.authMu.Unlock()
	h.site.mu.Lock()
	sentTo := len(h.site.sentTo)
	h.site.mu.Unlock()
	h.mu.Lock()
	auths := len(h.auths)
	h.mu.Unlock()
	if asked != 0 || sentTo != 0 || auths != 0 {
		t.Fatalf("a stranger frame was answered: %d asks, %d events, %d dialogs", asked, sentTo, auths)
	}
}

// The user refuses: Telegram is told so, and the frame that asked is left
// with the failure to show.
func TestRunnerOauthDeclined(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.authAnswer = model.URLAuth{Request: &model.URLAuthRequest{Domain: "fragment.com", PhoneNumber: true}}
	h.reply = func(req AuthorizeRequest, answer func(Answer)) { answer(Answer{}) }
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })
	h.site.emitFrom("f1", "https://oauth.telegram.org", "oauth_request", `{"url":"tg://oauth?token=abc"}`)
	h.wait("the refusal to be told", func() bool {
		h.site.mu.Lock()
		defer h.site.mu.Unlock()
		for _, s := range h.site.sentTo {
			if strings.HasSuffix(s, "oauth_result_failed|{}") {
				return true
			}
		}
		return false
	})
	h.store.authMu.Lock()
	if len(h.store.authDecline) != 1 || h.store.authDecline[0] != "tg://oauth?token=abc" {
		t.Errorf("declined %v", h.store.authDecline)
	}
	h.store.authMu.Unlock()
}

// A page that moved to t.me/oauth, the widget's way when it cannot reach the
// client, is logged in the same way: the window is opened on the link
// Telegram answers.
func TestRunnerOauthLink(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.authAnswer = model.URLAuth{Request: &model.URLAuthRequest{Domain: "fragment.com"}}
	h.store.acceptAnswer = model.URLAuth{URL: "https://fragment.com/auth?ok=1"}
	h.reply = func(req AuthorizeRequest, answer func(Answer)) { answer(Answer{Allow: true}) }
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })
	h.site.moved("https://fragment.com/username/some")
	h.site.moved("https://t.me/oauth?startapp=token-42")
	h.wait("the window to move on", func() bool {
		h.site.mu.Lock()
		defer h.site.mu.Unlock()
		return len(h.site.movedTo) > 0
	})
	h.store.authMu.Lock()
	if len(h.store.authAsked) != 1 || h.store.authAsked[0] != [2]string{"tg://resolve?domain=oauth&startapp=token-42", ""} {
		t.Errorf("Telegram asked %v", h.store.authAsked)
	}
	h.store.authMu.Unlock()
	h.site.mu.Lock()
	movedTo := append([]string(nil), h.site.movedTo...)
	h.site.mu.Unlock()
	if len(movedTo) != 1 || movedTo[0] != "https://fragment.com/auth?ok=1" {
		t.Errorf("moved to %v", movedTo)
	}
}

// Refusing a linked login returns the page it came from.
func TestRunnerOauthLinkDeclined(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.authAnswer = model.URLAuth{Request: &model.URLAuthRequest{Domain: "fragment.com"}}
	h.reply = func(req AuthorizeRequest, answer func(Answer)) { answer(Answer{}) }
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })
	h.site.moved("https://fragment.com/username/some")
	h.site.moved("https://t.me/oauth?startapp=tok")
	h.wait("the page back", func() bool {
		h.site.mu.Lock()
		defer h.site.mu.Unlock()
		return len(h.site.movedTo) > 0
	})
	h.site.mu.Lock()
	movedTo := h.site.movedTo
	h.site.mu.Unlock()
	if len(movedTo) != 1 || movedTo[0] != "https://fragment.com/username/some" {
		t.Errorf("moved to %v", movedTo)
	}
}

// One login is asked of the user at a time: a second request while the first
// waits is not answered.
func TestRunnerOauthOneAtATime(t *testing.T) {
	h := newHarness(t)
	h.site.homepage = "https://fragment.com"
	h.store.authAnswer = model.URLAuth{Request: &model.URLAuthRequest{Domain: "fragment.com"}}
	answered := make(chan struct{})
	h.reply = func(req AuthorizeRequest, answer func(Answer)) {
		<-answered // The user reads the first dialog before answering.
		answer(Answer{Allow: true})
	}
	h.r.OpenSite("https://fragment.com/username/some", "acc")
	h.wait("the site to open", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return h.siteURL != "" })
	h.site.emitFrom("f1", "https://oauth.telegram.org", "oauth_request", `{"url":"tg://oauth?token=one"}`)
	h.wait("the first dialog", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.auths) == 1 })
	h.site.emitFrom("f2", "https://oauth.telegram.org", "oauth_request", `{"url":"tg://oauth?token=two"}`)
	close(answered)
	h.wait("the login to end", func() bool { h.mu.Lock(); defer h.mu.Unlock(); return len(h.logins) == 1 })
	h.store.authMu.Lock()
	asked := append([][2]string(nil), h.store.authAsked...)
	h.store.authMu.Unlock()
	if len(asked) != 1 || asked[0][0] != "tg://oauth?token=one" {
		t.Errorf("asked %v", asked)
	}
}

// The login links a page can move to are the widget's t.me/oauth ones and
// the tg:// ones of the client's own; anything else is not a login.
func TestOauthLinkOf(t *testing.T) {
	for _, test := range []struct {
		url, link string
	}{
		{"https://t.me/oauth?startapp=tok", "tg://resolve?domain=oauth&startapp=tok"},
		{"https://telegram.me/oauth?startapp=a%20b", "tg://resolve?domain=oauth&startapp=a+b"},
		{"https://t.me/oauth", ""},
		{"https://t.me/other?startapp=tok", ""},
		{"tg://oauth?token=tok", "tg://oauth?token=tok"},
		{"tg://oauth?token=", ""},
		{"https://fragment.com/oauth?startapp=tok", ""},
		{"tg://resolve?domain=oauth&startapp=tok", "tg://resolve?domain=oauth&startapp=tok"},
		{"tg://resolve?domain=other&startapp=tok", ""},
	} {
		link, ok := oauthLinkOf(test.url)
		if test.link == "" {
			if ok {
				t.Errorf("%s is a login link: %q", test.url, link)
			}
			continue
		}
		if !ok || link != test.link {
			t.Errorf("%s is the login link %q, %v; want %q", test.url, link, ok, test.link)
		}
	}
}
