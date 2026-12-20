// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Translate shows the post's text translated in its card, Show Original
// puts it aside, and Translate again shows it with no new request.
func TestNewsTranslatePost(t *testing.T) {
	h := newNewsSettingsApp(t)
	p, l := &h.app.news, h.app.catalog()
	var post *newsPost
	for _, v := range p.currentList().posts {
		if v.translatable(h.app) {
			post = v
			break
		}
	}
	if post == nil {
		t.Fatal("no post with text in the feed")
	}
	// The target follows the post's language once the detector tells it:
	// told while the translation is on its way, it made the one kept for
	// another language, and Translate asked again.
	waitFor(t, "the post's language", h.frame, func() bool { return post.langState == newsLangKnown })
	to := p.translateTarget(h.app, post)
	p.toggleTranslation(h.app, post)
	if !post.translation.loading || post.translationNote(l) != l.T("news.translating") {
		t.Fatal("the post does not say it is being translated")
	}
	waitFor(t, "the translation", h.frame, func() bool { return post.translationShown() })
	for _, m := range post.messages {
		if m.Text == "" {
			continue
		}
		r, ok := post.translated(m.Key.MessageID)
		if !ok || !strings.HasPrefix(r.message.Text, "["+to+"] ") {
			t.Fatalf("message %d shows no translation", m.Key.MessageID)
		}
		if r.message.Rich != nil {
			t.Fatal("a translated article kept its blocks")
		}
	}
	if note := post.translationNote(l); note != l.T("news.translated") && !strings.HasPrefix(note, strings.Split(l.T("news.translated_from"), "{")[0]) {
		t.Fatalf("the translated post says %q", note)
	}
	p.toggleTranslation(h.app, post)
	if post.translationShown() || post.translationNote(l) != "" {
		t.Fatal("Show Original kept the translation")
	}
	p.toggleTranslation(h.app, post)
	if !post.translationShown() || post.translation.loading {
		t.Fatal("the kept translation was asked for again")
	}
	h.frame()
}

// NEWS_TRANSLATE_PNG saves a post of the feed translated, with its menu
// open and the pointer over Show Original: the rail is short, and the
// button goes to the menu first.
func TestRenderNewsTranslate(t *testing.T) { rendering(t, newsTranslateRender) }

func newsTranslateRender(t *testing.T) {
	path := os.Getenv("NEWS_TRANSLATE_PNG")
	if path == "" {
		t.Skip("set NEWS_TRANSLATE_PNG to a file")
	}
	path, err := filepath.Abs(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir("../../..")
	h := newNewsSettingsApp(t)
	p, l := &h.app.news, h.app.catalog()
	var post *newsPost
	for _, v := range p.currentList().posts {
		if v.translatable(h.app) {
			post = v
			break
		}
	}
	if post == nil {
		t.Fatal("no post with text in the feed")
	}
	p.toggleTranslation(h.app, post)
	waitFor(t, "the translation", h.frame, func() bool { return post.translationShown() })
	for range 30 {
		h.frame()
	}
	h.click(l.T("nav.more") + " · " + post.channel.Title)
	for range 30 {
		h.frame()
	}
	hoverLabel(t, &h.router, l.T("news.show_original"))
	for range 30 {
		h.frame()
	}
	h.render(path, h.draw)
}
