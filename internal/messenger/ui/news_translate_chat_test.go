// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"strings"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// openTranslated turns For You's translation on, and opens the channel of a
// post translated.
func openTranslated(t *testing.T, h *newsSettingsApp, skip ...string) *newsPost {
	t.Helper()
	a := h.app
	if _, err := a.store.(model.NewsSettingsSource).SetNewsTranslation(context.Background(), "en", skip); err != nil {
		t.Fatal(err)
	}
	var post *newsPost
	waitFor(t, "a post translated", h.frame, func() bool {
		for _, p := range a.news.lists[model.NewsForYou].posts {
			if p.translationShown() {
				post = p
				return true
			}
		}
		return false
	})
	a.news.openChannel(a, post, false)
	h.frame()
	return post
}

// A channel opened from a post of For You goes on translated into the feed's
// language, until the user shows the original, which stays so; opened from
// the chats it is not.
func TestNewsTranslationGoesOn(t *testing.T) {
	h := newNewsSettingsApp(t)
	a := h.app
	// The chats' own translation skips the posts' language: the feed's list
	// is the one that counts.
	if err := h.prefs.SetTranslation(preferences.Translation{To: "de", Skip: []string{"ru"}}); err != nil {
		t.Fatal(err)
	}
	post := openTranslated(t, h)
	p, l := a.history, a.catalog()
	translated := func() bool {
		return slices.ContainsFunc(p.messages, func(m model.Message) bool { return strings.HasPrefix(m.Text, "[en] ") })
	}
	if p.chat != post.channel.ID {
		t.Fatalf("opened %d", p.chat)
	}
	waitFor(t, "the channel translated", h.frame, translated)
	waitFor(t, "the translation bar", h.frame, p.translationBarShown)
	h.click(l.T("translate.show_original"))
	waitFor(t, "the originals", h.frame, func() bool { return !translated() })
	a.news.openChannel(a, post, false)
	for range 30 {
		h.frame()
	}
	if translated() {
		t.Fatal("the user's choice for the channel was not kept")
	}

	// Hidden, the translation ends; shown again, it is back.
	if err := h.prefs.SetChatTranslation(a.accountID(), p.chat, preferences.ChatTranslation{On: true, To: "en"}); err != nil {
		t.Fatal(err)
	}
	p.setTranslationHidden(true)
	h.frame()
	if p.newsChat() != nil {
		t.Fatal("the feed's translation stays while it is hidden")
	}
	p.setTranslationHidden(false)
	if p.newsChat() == nil {
		t.Fatal("the feed's translation does not come back")
	}
}

// noNewsTranslation is the demo's store for an account without Telegram
// Premium, where the server gives what it does.
type noNewsTranslation struct {
	*newsTranslationStore
	posts, channels bool
}

type newsTranslationStore struct {
	model.NewsTranslator
	model.NewsSettingsSource
	model.Store
}

func (s noNewsTranslation) NewsTranslationAccess() (posts, channels bool) {
	return s.posts, s.channels
}

// Without Telegram Premium the feed's translation and the channels' each
// follow their key.
func TestNewsTranslationKeys(t *testing.T) {
	h := newNewsSettingsApp(t)
	a := h.app
	post := openTranslated(t, h)
	if a.history.fromNews[post.channel.ID] == nil {
		t.Fatal("the channel does not go on translated")
	}
	demo := a.store
	with := func(posts, channels bool) {
		a.store = noNewsTranslation{&newsTranslationStore{demo.(model.NewsTranslator), demo.(model.NewsSettingsSource), demo}, posts, channels}
	}
	with(true, false)
	a.news.continueTranslation(a, post)
	if a.history.fromNews[post.channel.ID] != nil {
		t.Fatal("the channel goes on translated against its key")
	}
	if !post.translatable(a) {
		t.Fatal("the posts are not translated with their key")
	}
	with(false, true)
	a.news.continueTranslation(a, post)
	if a.history.fromNews[post.channel.ID] == nil || post.translatable(a) {
		t.Fatal("the keys are mixed up")
	}
	gtx := h.context()
	a.news.autoTranslate(gtx, a)
	if post.translationShown() {
		t.Fatal("the feed's translation stays without its key")
	}
	with(true, true)
	a.news.autoTranslate(gtx, a)
	if !post.translationShown() {
		t.Fatal("the feed's translation does not come back with its key")
	}
}
