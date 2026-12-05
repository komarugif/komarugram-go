// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"sync"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

type linkStore struct {
	*mockstore.Store
	joined bool
}

func (s *linkStore) ResolveUsername(_ context.Context, name string) (model.Chat, error) {
	if name == "durov" {
		return model.Chat{ID: 77, Title: "Durov"}, nil
	}
	return model.Chat{}, model.ErrLinkNotFound
}
func (s *linkStore) ChannelByID(context.Context, int64) (model.Chat, error) {
	return model.Chat{}, model.ErrLinkNotFound
}
func (s *linkStore) UserByID(_ context.Context, id int64) (model.Chat, error) {
	return model.Chat{ID: id}, nil
}
func (s *linkStore) CheckInvite(context.Context, string) (model.ChatInvite, error) {
	return model.ChatInvite{Title: "Go club", Members: 12}, nil
}
func (s *linkStore) JoinInvite(_ context.Context, hash string) (model.Chat, error) {
	s.joined = hash == "AbCd"
	return model.Chat{ID: 88, Title: "Go club"}, nil
}

// Links of Telegram open chats, posts and invites in the client instead of
// asking to open the browser.
func TestTelegramLinksOpenInTheClient(t *testing.T) {
	h := newComposerHarness(t)
	store := &linkStore{Store: h.p.source.(*mockstore.Store)}
	h.p.source = store
	type opened struct {
		chat int64
		post model.MessageID
	}
	var got []opened
	h.p.openChat = func(c model.Chat, post model.MessageID) { got = append(got, opened{c.ID, post}) }
	wait := func(cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for h.frame(); !cond(); h.frame() {
			if time.Now().After(deadline) {
				t.Fatal("timed out")
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	h.p.askLink("https://t.me/durov/5")
	wait(func() bool { return len(got) == 1 })
	if got[0] != (opened{77, 5}) || h.p.link != "" {
		t.Fatalf("opened %v, asked for the browser %q", got, h.p.link)
	}

	h.p.askLink("https://t.me/nosuchname")
	wait(func() bool { return !h.p.tgLinks.busy })
	if len(got) != 1 || h.p.link != "" {
		t.Fatalf("an unknown name opened %v", got)
	}

	h.p.askLink("https://t.me/+AbCd")
	wait(func() bool { return h.p.tgLinks.modal.Shown() })
	h.p.resolveTelegramLink(model.TelegramLink{Kind: model.LinkInvite, Hash: h.p.tgLinks.hash}, true)
	wait(func() bool { return len(got) == 2 })
	if !store.joined || got[1] != (opened{88, 0}) {
		t.Fatalf("joined %v, opened %v", store.joined, got)
	}

	h.p.askLink("tg://user?id=5")
	wait(func() bool { return len(got) == 3 })
	if got[2] != (opened{5, 0}) {
		t.Fatalf("a mention opened %v", got)
	}

	h.p.askLink("https://telegram.org")
	if h.p.link != "https://telegram.org" {
		t.Fatalf("a site did not ask for the browser: %q", h.p.link)
	}
}

// A link to a site the user trusted opens in the browser the Mini Apps run
// in, without the dialog; one that is not asks, and its dialog's checkbox
// trusts the site and opens it there — while left empty, the user's own
// browser stays the one that opens it.
func TestTrustedSiteLinks(t *testing.T) {
	h := newComposerHarness(t)
	h.still = true
	open := localization.For("ru").T("history.link")
	var mu sync.Mutex
	var external, mini []string
	previousOpenBrowser := openBrowser
	openBrowser = func(target string) error {
		mu.Lock()
		external = append(external, target)
		mu.Unlock()
		return nil
	}
	t.Cleanup(func() { openBrowser = previousOpenBrowser })
	trusted := "fragment.com"
	h.p.openSite = func(target string) bool {
		if !miniapps.TrustedSite(target, []string{trusted}) {
			return false
		}
		mu.Lock()
		mini = append(mini, target)
		mu.Unlock()
		return true
	}
	h.p.trustSite = func(target string) bool {
		host, ok := miniapps.SiteHost(target)
		if !ok {
			return false
		}
		trusted = host
		mu.Lock()
		mini = append(mini, target)
		mu.Unlock()
		return true
	}
	h.p.siteBrowser = func() bool { return true }
	wait := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out: %s", what)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}

	// A trusted site opens without the dialog.
	h.p.askLink("https://fragment.com/username/some")
	wait("the Mini Apps browser", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(mini) == 1
	})
	if h.p.link != "" {
		t.Fatalf("the dialog opened for a trusted site: %q", h.p.link)
	}
	mu.Lock()
	if mini[0] != "https://fragment.com/username/some" {
		mu.Unlock()
		t.Fatalf("opened %v", mini)
	}
	mu.Unlock()

	// A site not trusted asks.
	h.p.askLink("https://example.org/page")
	h.frame()
	if h.p.link != "https://example.org/page" {
		t.Fatalf("the dialog did not open: %q", h.p.link)
	}
	if len(h.p.linkSite.GetValues()) != 0 {
		t.Fatal("the checkbox was not reset")
	}

	// With the checkbox set, the site is trusted and opened in the Mini
	// Apps browser, and the next link of its opens without the dialog.
	h.p.linkSite.SetValues([]string{"site"})
	clickLabel(t, &h.router, open, 0)
	h.frame()
	wait("the Mini Apps browser", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(mini) == 2
	})
	h.p.askLink("https://example.org/other")
	h.frame()
	if h.p.link != "" {
		t.Fatalf("the dialog opened for a site the checkbox trusted: %q", h.p.link)
	}

	// Left empty, the checkbox keeps the user's browser the one that
	// opens the link.
	h.p.askLink("https://example.net/page")
	h.frame()
	if h.p.link != "https://example.net/page" {
		t.Fatalf("the dialog did not open: %q", h.p.link)
	}
	h.p.linkSite.SetValues(nil)
	clickLabel(t, &h.router, open, 0)
	h.frame()
	wait("the user's browser", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(external) == 1
	})
	mu.Lock()
	defer mu.Unlock()
	if external[0] != "https://example.net/page" {
		t.Fatalf("opened %v", external)
	}
	if len(mini) != 3 {
		t.Fatalf("the Mini Apps browser opened %v", mini)
	}
}
