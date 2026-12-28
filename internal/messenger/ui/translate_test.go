// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
)

// With a target in the feed's settings, For You's posts in another
// language come up translated, saying from what; Don't translate adds
// their language to those not translated, and they show their original.
func TestNewsAutoTranslate(t *testing.T) {
	h := newNewsSettingsApp(t)
	p, a := &h.app.news, h.app
	l := a.catalog()
	source := a.store.(model.NewsSettingsSource)
	if _, err := source.SetNewsTranslation(context.Background(), "de", nil); err != nil {
		t.Fatal(err)
	}
	var post *newsPost
	waitFor(t, "a post translated by the feed", h.frame, func() bool {
		for _, v := range p.lists[model.NewsForYou].posts {
			if v.translationShown() && v.translation.auto {
				post = v
				return true
			}
		}
		return false
	})
	if post.translation.language != "de" || post.lang == "" || post.lang == "de" {
		t.Fatalf("translated from %q into %q", post.lang, post.translation.language)
	}
	if want := strings.ReplaceAll(l.T("news.translated_from"), "{language}", settingrules.LanguageInText(l, post.lang)); post.translationNote(l) != want {
		t.Fatalf("note %q, want %q", post.translationNote(l), want)
	}
	lang := post.dontTranslateLanguage(a)
	if lang != post.lang {
		t.Fatalf("Don't translate offers %q for a post in %q", lang, post.lang)
	}
	p.dontTranslate(a, lang)
	waitFor(t, "the language not translated", h.frame, func() bool {
		s, _ := source.NewsSettings()
		return slices.Contains(s.DoNotTranslate, lang) && !post.translationShown()
	})
	if !a.toast.ShowsAction() {
		t.Fatal("no toast with Settings")
	}
	// Show Original, then Translate: a post on request shows its
	// translation, and the feed's leaves it alone after.
	p.toggleTranslation(a, post)
	waitFor(t, "the post translated on request", h.frame, post.translationShown)
}

// The offer stands while the feed's translation is off and a post is in
// another language than the interface's; Not now answers it for good.
func TestNewsTranslateOffer(t *testing.T) {
	h := newNewsSettingsApp(t)
	p, a := &h.app.news, h.app
	if err := h.prefs.SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the offer", h.frame, func() bool { return p.offerIndex(a) >= 0 })
	// The offer's post at the top: the card is on screen whole.
	v := &p.lists[model.NewsForYou]
	v.list.Position.First, v.list.Position.Offset = p.offerIndex(a), 0
	h.click(a.catalog().T("news.translate_not_now"))
	waitFor(t, "the offer gone", h.frame, func() bool { return p.offerIndex(a) < 0 })
	if !h.prefs.NewsTranslateAnswered(a.accountID()) {
		t.Fatal("Not now was not kept")
	}
}

// A chat whose messages are in a language not skipped offers its
// translation; on, its messages show their translations, and Show
// Original gives them back; Hide hides the bar on Telegram too.
func TestChatTranslation(t *testing.T) {
	h := newNewsSettingsApp(t)
	a := h.app
	if err := h.prefs.SetTranslation(preferences.Translation{To: "en", Skip: []string{"de"}}); err != nil {
		t.Fatal(err)
	}
	chat := int64(0)
	for _, c := range a.store.Chats() {
		n := 0
		for _, m := range h.store.History(c.ID).Messages {
			if translatableMessage(m) && strings.IndexFunc(m.Text, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) >= 0 {
				n++
			}
		}
		if n >= 12 && c.Kind != model.KindSaved {
			chat = c.ID
			break
		}
	}
	if chat == 0 {
		t.Fatal("no chat of the demo has enough messages in Russian")
	}
	h.app.open(chatPick{ID: chat})
	p := a.history
	l := a.catalog()
	waitFor(t, "the translation bar", h.frame, p.translationBarShown)
	if p.chatTr.offered != "ru" {
		t.Fatalf("offers %q", p.chatTr.offered)
	}
	h.click(p.translationBarText(l))
	translated := func() bool {
		return slices.ContainsFunc(p.messages, func(m model.Message) bool { return strings.HasPrefix(m.Text, "[en] ") })
	}
	waitFor(t, "translated messages", h.frame, translated)
	if c, ok := p.chatChoice(); !ok || !c.On || c.To != "en" {
		t.Fatalf("choice %+v %v", c, ok)
	}
	h.click(l.T("translate.show_original"))
	waitFor(t, "the originals", h.frame, func() bool { return !translated() })
	p.hideTranslationBar(l)
	waitFor(t, "the bar hidden", h.frame, func() bool {
		hidden, _ := a.store.(model.ChatTranslator).ChatTranslationHidden(context.Background(), chat)
		return hidden && !p.translationBarShown()
	})
	if !p.chatTranslateRestorable() {
		t.Fatal("the chat's menu offers no Translate")
	}
}

// TRANSLATE_PNG_DIR saves the automatic translation (docs/TRANSLATION.md),
// with the pointer over what reacts to it: For You's offer and its
// languages, a post translated by the feed, the feed's settings, a chat's
// bar, its menu and the language picker.
func TestRenderTranslation(t *testing.T) { rendering(t, translationRender) }

func translationRender(t *testing.T) {
	dir := os.Getenv("TRANSLATE_PNG_DIR")
	if dir == "" {
		t.Skip("set TRANSLATE_PNG_DIR to a directory")
	}
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir("../../..")
	settle := func(h *newsSettingsApp) {
		for range 40 {
			h.frame()
		}
	}
	save := func(h *newsSettingsApp, name string) {
		settle(h)
		h.render(filepath.Join(dir, name+".png"), h.draw)
	}

	// The offer, with the pointer over Translate, then its languages.
	h := newNewsSettingsApp(t)
	p, a := &h.app.news, h.app
	if err := h.prefs.SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the offer", h.frame, func() bool { return p.offerIndex(a) >= 0 })
	v := &p.lists[model.NewsForYou]
	v.list.Position.First, v.list.Position.Offset = max(p.offerIndex(a)-1, 0), 200
	settle(h)
	l := a.catalog()
	hoverLabel(t, &h.router, l.T("menu.translate"))
	save(h, "news-offer")
	h.click(l.T("menu.translate"))
	settle(h)
	if codes := p.auto.offer.languages; len(codes) > 0 {
		hoverLabel(t, &h.router, settingrules.LanguageName(l, codes[0]))
	}
	save(h, "news-offer-languages")

	// The feed translated, the pointer over Don't translate.
	h = newNewsSettingsApp(t)
	p, a = &h.app.news, h.app
	l = a.catalog()
	source := a.store.(model.NewsSettingsSource)
	if _, err := source.SetNewsTranslation(context.Background(), "en", nil); err != nil {
		t.Fatal(err)
	}
	var post *newsPost
	waitFor(t, "a post translated", h.frame, func() bool {
		for _, candidate := range p.lists[model.NewsForYou].posts {
			if candidate.translationShown() {
				post = candidate
				return true
			}
		}
		return false
	})
	save(h, "news-auto")

	// The feed's settings with the translation on, the pointer over the
	// language.
	p.openSettings(a)
	settle(h)
	hoverLabel(t, &h.router, strings.ReplaceAll(l.T("news.translate_to"), "{language}", settingrules.LanguageInText(l, "en")))
	save(h, "news-settings")
	p.translateDraft.pickSkip = true
	p.translateDraft.picker.OpenMany(h.context(), l.T("news.translate_skip"), []string{"ru", "de"})
	settle(h)
	hoverLabel(t, &h.router, settingrules.LanguageName(l, "de"))
	save(h, "picker")

	// A chat's bar, the pointer over it, then its menu.
	h = newNewsSettingsApp(t)
	a = h.app
	if err := h.prefs.SetTranslation(preferences.Translation{To: "en", Skip: []string{"de"}}); err != nil {
		t.Fatal(err)
	}
	chat := int64(0)
	for _, c := range a.store.Chats() {
		n := 0
		for _, m := range h.store.History(c.ID).Messages {
			if translatableMessage(m) && strings.IndexFunc(m.Text, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) >= 0 {
				n++
			}
		}
		if n >= 12 && c.Kind != model.KindSaved {
			chat = c.ID
			break
		}
	}
	a.open(chatPick{ID: chat})
	cp := a.history
	l = a.catalog()
	waitFor(t, "the translation bar", h.frame, cp.translationBarShown)
	settle(h)
	hoverLabel(t, &h.router, cp.translationBarText(l))
	save(h, "chat-bar")
	h.click(cp.translationBarText(l))
	waitFor(t, "translated messages", h.frame, func() bool {
		return slices.ContainsFunc(cp.messages, func(m model.Message) bool { return strings.HasPrefix(m.Text, "[en] ") })
	})
	save(h, "chat-translated")
	h.click(l.T("translate.settings"))
	settle(h)
	hoverLabel(t, &h.router, l.T("translate.hide"))
	save(h, "chat-menu")
	_ = post
}

// The offer is decided over every message told while the chat is open,
// not the screen's: six in another language offer it, and the messages
// in the interface's language told after, as at the end of the history,
// leave it standing until the chat is opened again.
func TestChatTranslationOfferStays(t *testing.T) {
	p := &chatPage{chat: 7}
	p.chatTr.reset(7)
	l := localization.For("ru")
	p.chatTr.langs = map[model.MessageID]string{}
	for i := range 6 {
		p.chatTr.langs[model.MessageID(i+1)] = "uk"
	}
	p.decideOffer(l)
	if p.chatTr.offered != "uk" {
		t.Fatalf("offers %q", p.chatTr.offered)
	}
	for i := range 20 {
		p.chatTr.langs[model.MessageID(100+i)] = "ru"
	}
	p.decideOffer(l)
	if p.chatTr.offered != "uk" {
		t.Fatalf("the offer went: %q", p.chatTr.offered)
	}
	p.chatTr.reset(7)
	p.chatTr.langs = map[model.MessageID]string{1: "uk", 2: "ru", 3: "ru", 4: "ru", 5: "ru", 6: "ru"}
	p.decideOffer(l)
	if p.chatTr.offered != "" {
		t.Fatalf("offers %q for a chat mostly in the interface's language", p.chatTr.offered)
	}
}

func TestTranslationMenuSeparator(t *testing.T) {
	var p chatPage
	p.chatTr.offered = "en"
	ru := localization.For("ru").WithPack(nil)
	pack := localization.NewPack("ru", "", "ru", false, 1, map[string]string{
		"lng_translate_menu_to": "Перевод:",
	})
	for _, tc := range []struct {
		catalog localization.Catalog
		want    string
	}{
		{ru, "Перевести на: Русский"},
		{ru.WithPack(pack), "Перевод: Русский"},
	} {
		if got := p.translationMenuLabel(chatTrTo, tc.catalog); got != tc.want {
			t.Errorf("translation menu label = %q, want %q", got, tc.want)
		}
	}
}
