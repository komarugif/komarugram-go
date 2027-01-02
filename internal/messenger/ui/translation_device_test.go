// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode"

	"gioui.org/gpu/headless"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/translation"
	"komarugram/internal/messenger/translation/translationtest"
)

// translateToolsOf are tools on s for a page without an app, the device chosen.
func translateToolsOf(t *testing.T, h *menuHarness, s *translation.Service) *translateTools {
	t.Helper()
	tools := newTranslateTools(s, func() preferences.Translation { return preferences.Translation{Device: true} }, func() {})
	t.Cleanup(tools.close)
	h.page.translate = tools
	return tools
}

// translatesWith has the app translate with s, on the device unless told otherwise.
func translatesWith(t *testing.T, a *App, s *translation.Service, v preferences.Translation) {
	t.Helper()
	a.translate.service, a.translate.get.service = s, s
	t.Cleanup(s.Watch(a.window.Invalidate))
	if err := a.preferences.SetTranslation(v); err != nil {
		t.Fatal(err)
	}
}

// told is how many texts the translator was asked for.
func told(f *translationtest.Fake) (asked int) {
	f.Set(func(f *translationtest.Fake) { asked = len(f.Asked) })
	return asked
}

// shownAs is message id as the page shows it.
func shownAs(h *menuHarness, id model.MessageID) model.Message {
	return h.page.messages[slices.IndexFunc(h.page.messages, func(m model.Message) bool { return m.Key.MessageID == id })]
}

// A message is translated on the device where it is, word by word over its own text,
// without a word to Telegram; a secret chat's too, which offers no other translation.
func TestTranslateInPlaceOnDevice(t *testing.T) {
	for _, secret := range []bool{false, true} {
		store := &translateStore{}
		h := newMenuHarnessOn(t, func(_ *menuStore, m []model.Message) {
			for i := range m {
				m[i].Text, m[i].Outgoing = "Сообщение для перевода целиком", false
			}
		}, func(s *menuStore) model.ConversationStore {
			store.menuStore = s
			return store
		})
		p := h.page
		if secret {
			secretOf(h)
			if p.translates() || slices.Contains(p.menuActions(shownAs(h, 4)), actionTranslate) {
				t.Fatal("a secret chat's message is offered to Telegram")
			}
		}
		f := &translationtest.Fake{Gate: make(chan struct{}), Answers: map[string]string{"Сообщение для перевода целиком": "A whole message to translate"}}
		translateToolsOf(t, h, translationtest.Installed(t, t.TempDir(), f, "en", "ru"))
		h.openMenu(4)
		h.choose(actionTranslate)
		waitFor(t, "the first words", h.frame, func() bool { return strings.HasPrefix(shownAs(h, 4).Text, "A whole ") })
		m := shownAs(h, 4)
		if last := m.Entities[len(m.Entities)-1]; m.Translated != model.TranslationComing || m.Text != "A whole для перевода целиком" || last.Kind != model.EntityUntranslated || last.Offset != len("A whole ") {
			t.Errorf("half of a translation is %q with %+v", m.Text, m.Entities)
		}
		close(f.Gate)
		waitFor(t, "the translation", h.frame, func() bool { return shownAs(h, 4).Translated == model.TranslationShown })
		// The rows come to rest: one translated is not measured for ever.
		waitFor(t, "the rows measured", h.frame, func() bool { return !p.measureLeft() })
		if m := shownAs(h, 4); m.Text != "A whole message to translate" || len(m.Entities) != 0 || len(store.asked) != 0 || shownAs(h, 5).Translated != 0 {
			t.Errorf("translated %q with %+v, Telegram was asked %v", m.Text, m.Entities, store.asked)
		}
	}
}

// Shown its original, a message on its way is given up, and one edited since has no
// translation.
func TestTranslationGivenUp(t *testing.T) {
	h := newMenuHarness(t, func(_ *menuStore, m []model.Message) {
		for i := range m {
			m[i].Text, m[i].Outgoing = "Моё сообщение", true
		}
	})
	f := &translationtest.Fake{Gate: make(chan struct{})}
	translateToolsOf(t, h, translationtest.Installed(t, t.TempDir(), f, "en", "ru"))
	p, l := h.page, localization.For("en")
	p.translateInPlace(shownAs(h, 4), l)
	waitFor(t, "the message waiting", h.frame, func() bool { return shownAs(h, 4).Translated == model.TranslationComing && told(f) == 1 })
	p.translateInPlace(shownAs(h, 4), l)
	h.frames(2)
	if m := shownAs(h, 4); m.Translated != 0 || m.Text != "Моё сообщение" || p.toast.Text() != "" {
		t.Errorf("given up, it shows %q, the toast %q", m.Text, p.toast.Text())
	}
	close(f.Gate)
	p.translateInPlace(shownAs(h, 4), l)
	waitFor(t, "the translation", h.frame, func() bool { return shownAs(h, 4).Text == "[en] Моё сообщение" })
	// What the account edits is what it wrote.
	if own := p.untranslated(shownAs(h, 4)); own.Text != "Моё сообщение" || own.Translated != 0 {
		t.Errorf("it would edit %q", own.Text)
	}
	h.store.mu.Lock()
	for i := range h.store.h.Messages {
		if m := &h.store.h.Messages[i]; m.Key.MessageID == 4 {
			m.Text = "Исправлено"
			m.ContentRevision++
		}
	}
	h.store.h.Revision++
	h.store.mu.Unlock()
	waitFor(t, "the text edited", h.frame, func() bool { return shownAs(h, 4).Text == "Исправлено" })
}

// A language that is not there is offered for download, and the translation goes on
// once it came; given up, the download ends.
func TestTranslationDownloadsLanguages(t *testing.T) {
	h := newMenuHarness(t, func(_ *menuStore, m []model.Message) {
		for i := range m {
			m[i].Text = "Сообщение"
		}
	})
	s, _, server := translationtest.New(t)
	s.Download("en")
	waitFor(t, "English", h.frame, func() bool { return s.State("en").Installed && len(s.Downloads()) == 0 })
	tools := translateToolsOf(t, h, s)
	p, l := h.page, localization.For("en")
	p.translateInPlace(shownAs(h, 4), l)
	waitFor(t, "the offer", h.frame, tools.get.modal.Shown)
	if shownAs(h, 4).Translated != 0 || !slices.Equal(tools.get.codes, []string{"ru"}) {
		t.Fatalf("it offers %v", tools.get.codes)
	}
	server.Set(func(s *translationtest.Server) { s.Hold = make(chan struct{}) })
	h.frame()
	tools.get.ok.click.Click()
	waitFor(t, "the download", h.frame, func() bool { return s.Downloads()["ru"].Active })
	tools.get.cancel.click.Click()
	waitFor(t, "the end of the download", h.frame, func() bool { return len(s.Downloads()) == 0 && !tools.get.modal.Shown() })
	if s.State("ru").Installed || shownAs(h, 4).Translated != 0 {
		t.Fatal("it went on without the language")
	}
	server.Set(func(s *translationtest.Server) { s.Hold = nil })
	p.translateInPlace(shownAs(h, 4), l)
	waitFor(t, "the offer again", h.frame, tools.get.modal.Shown)
	h.frame()
	tools.get.ok.click.Click()
	waitFor(t, "the translation", h.frame, func() bool { return shownAs(h, 4).Text == "[en] Сообщение" })
}

// Text selected in a message is translated in a dialog, word by word; into its own
// language there is nothing to translate.
func TestTranslateSelectedOnDevice(t *testing.T) {
	h := newMenuHarness(t, nil)
	f := &translationtest.Fake{Gate: make(chan struct{}), Answers: map[string]string{"Часть сообщения здесь": "A part of a message"}}
	translateToolsOf(t, h, translationtest.Installed(t, t.TempDir(), f, "en", "ru"))
	d := &h.page.translation
	d.open(h.page, "Часть сообщения здесь", "en")
	waitFor(t, "the first words", h.frame, func() bool { return strings.TrimSpace(d.result) == "A part" })
	if d.loaded {
		t.Error("half a translation is taken for all of it")
	}
	close(f.Gate)
	waitFor(t, "the translation", h.frame, func() bool { return d.loaded })
	if d.result != "A part of a message" {
		t.Errorf("translated %q", d.result)
	}
	d.open(h.page, "Часть сообщения здесь", "ru")
	waitFor(t, "the refusal", h.frame, func() bool { return d.loaded })
	if d.why == "" {
		t.Error("nothing is told of a text in the language asked for")
	}
}

// russianChat is a chat of the demo with many messages in Russian.
func russianChat(t *testing.T, h *newsSettingsApp) int64 {
	t.Helper()
	for _, c := range h.app.store.Chats() {
		n := 0
		for _, m := range h.store.History(c.ID).Messages {
			if translatableMessage(m) && strings.IndexFunc(m.Text, func(r rune) bool { return unicode.Is(unicode.Cyrillic, r) }) >= 0 {
				n++
			}
		}
		if n >= 12 && c.Kind != model.KindSaved {
			return c.ID
		}
	}
	t.Fatal("no chat of the demo has enough messages in Russian")
	return 0
}

// A chat is translated on the device one message after another, what is on screen
// first, once its language is there; Show Original ends the work.
func TestChatTranslationOnDevice(t *testing.T) {
	h := newNewsSettingsApp(t)
	a := h.app
	s, f, _ := translationtest.New(t)
	translatesWith(t, a, s, preferences.Translation{To: "en", Skip: []string{"de"}, Device: true})
	s.Download("en")
	waitFor(t, "English", h.frame, func() bool { return s.State("en").Installed })
	gate := make(chan struct{})
	f.Set(func(f *translationtest.Fake) { f.Gate = gate })
	a.open(chatPick{ID: russianChat(t, h)})
	p, l := a.history, a.catalog()
	waitFor(t, "the translation bar", h.frame, p.translationBarShown)
	h.click(p.translationBarText(l))
	waitFor(t, "the offer to download", h.frame, a.translate.get.modal.Shown)
	if p.translateOn() || told(f) != 0 {
		t.Fatal("it translates without the language")
	}
	h.click(l.T("emojipacks.download"))
	waitFor(t, "a message on its way", h.frame, func() bool { return told(f) == 1 })
	if text := p.translationBarText(l); text != l.T("translate.show_original") {
		t.Errorf("the bar says %q", text)
	}
	translated := func() (n int) {
		for _, m := range p.messages {
			if strings.HasPrefix(m.Text, "[en] ") {
				n++
			}
		}
		return n
	}
	coming := func() (n int) {
		for _, m := range p.messages {
			if m.Translated == model.TranslationComing {
				n++
			}
		}
		return n
	}
	waitFor(t, "the message it is at", h.frame, func() bool { return coming() == 1 })
	gate <- struct{}{}
	waitFor(t, "the first message", h.frame, func() bool {
		return slices.ContainsFunc(p.messages, func(m model.Message) bool { return m.Translated == model.TranslationShown })
	})
	waitFor(t, "the next on its way", h.frame, func() bool { return told(f) >= 2 })
	h.click(l.T("translate.show_original"))
	waitFor(t, "the end of the work", h.frame, func() bool { return translated() == 0 && coming() == 0 && !p.chatTr.busy })
	if len(p.chatTr.failed) != 0 {
		t.Error("what was given up is taken for failed")
	}
	close(gate)
	h.click(p.translationBarText(l))
	waitFor(t, "the messages on screen", h.frame, func() bool { return translated() >= 3 })
	// One of them shows its original, and the rest stay.
	at := slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Translated == model.TranslationShown })
	id := p.messages[at].Key.MessageID
	p.translateInPlace(p.messages[at], l)
	waitFor(t, "the original of one", h.frame, func() bool {
		i := slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Key.MessageID == id })
		return p.messages[i].Translated == 0 && translated() >= 2
	})
}

// The feed's posts are translated on the device too; one in a language that is not
// there is left alone, and asked for by hand, offers it.
func TestNewsTranslationOnDevice(t *testing.T) {
	h := newNewsSettingsApp(t)
	p, a := &h.app.news, h.app
	f := &translationtest.Fake{Gate: make(chan struct{})}
	translatesWith(t, a, translationtest.Installed(t, t.TempDir(), f, "ru", "de"), preferences.Translation{Device: true})
	if _, err := a.store.(model.NewsSettingsSource).SetNewsTranslation(context.Background(), "de", nil); err != nil {
		t.Fatal(err)
	}
	var post, other *newsPost
	waitFor(t, "a post being translated", h.frame, func() bool {
		for _, v := range p.lists[model.NewsForYou].posts {
			for id := range v.translation.coming {
				r, ok := v.translated(id)
				return ok && r.message.Translated == model.TranslationComing && strings.HasPrefix(r.message.Text, "[de] ") && !v.translationShown()
			}
		}
		return false
	})
	close(f.Gate)
	waitFor(t, "a post translated", h.frame, func() bool {
		for _, v := range p.lists[model.NewsForYou].posts {
			if v.translationShown() {
				post = v
			} else if v.lang == "en" && v.text() != "" {
				other = v
			}
		}
		return post != nil
	})
	if post.lang != "ru" || told(f) == 0 {
		t.Errorf("translated from %q, the model was asked %d times", post.lang, told(f))
	}
	if other == nil {
		t.Skip("the demo's feed has no post in English on screen")
	}
	p.toggleTranslation(a, other)
	waitFor(t, "the offer to download", h.frame, a.translate.get.modal.Shown)
	if other.translationShown() || !slices.Equal(a.translate.get.codes, []string{"en"}) {
		t.Errorf("it offers %v", a.translate.get.codes)
	}
}

// DEVICE_TRANSLATE_PNG_DIR saves the translation on the device: its languages and the
// choice in the settings, the offer to download one and a message translated.
func TestRenderDeviceTranslation(t *testing.T) { rendering(t, deviceTranslationRender) }

func deviceTranslationRender(t *testing.T) {
	dir := os.Getenv("DEVICE_TRANSLATE_PNG_DIR")
	if dir == "" {
		t.Skip("set DEVICE_TRANSLATE_PNG_DIR to a directory")
	}
	skipFrames(t)
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, lang string
		dark       bool
		width      int
	}{{"light", "ru", false, 900}, {"dark", "en", true, 900}, {"narrow", "ru", false, 360}} {
		h := newColumnHarnessLanguage(t, image.Pt(c.width, 3300), c.lang)
		h.dark = c.dark
		a := h.a
		l := a.catalog()
		win, err := headless.NewWindow(h.size.X, h.size.Y)
		if err != nil {
			t.Fatal(err)
		}
		a.openSection(h.context(), section{kind: sectionSettings})
		a.settings.section = settingsIntegrations
		shot := func(name string) {
			h.frames(20)
			saveInfoFrame(t, win, &h.ops, h.size, filepath.Join(dir, "settings-"+c.name+"-"+name+".png"))
		}
		service := func(codes ...string) *translation.Service {
			return translationtest.Installed(t, t.TempDir(), &translationtest.Fake{}, codes...)
		}
		translatesWith(t, a, service(), preferences.Translation{})
		shot("none")
		translatesWith(t, a, service("ru", "en", "pl", "uk"), preferences.Translation{Device: true})
		a.settings.deviceTranslation.row("pl").err = errors.New("no space left on the device")
		shot("chosen")
		hoverLabel(t, &h.router, l.T("translation.add"))
		shot("hover")
		h.size.Y = 800
		small, err := headless.NewWindow(h.size.X, h.size.Y)
		if err != nil {
			t.Fatal(err)
		}
		a.translate.get.open([]string{"de"}, nil)
		h.frames(20)
		saveInfoFrame(t, small, &h.ops, h.size, filepath.Join(dir, "need-"+c.name+".png"))
		a.translate.get.modal.Hide()
		s := a.settings.deviceTranslation
		s.add.click.Click()
		h.frames(20)
		saveInfoFrame(t, small, &h.ops, h.size, filepath.Join(dir, "add-"+c.name+".png"))
		small.Release()
		win.Release()
	}
	for _, c := range []struct {
		name  string
		dark  bool
		width int
	}{{"light", false, 560}, {"dark", true, 560}, {"narrow", false, 340}} {
		h := newMenuHarness(t, func(_ *menuStore, m []model.Message) {
			for i := range m {
				m[i].Text = "Последние три месяца мы переписывали хранилище, и сегодня оно наконец доступно всем."
			}
		})
		h.dark, h.width = c.dark, c.width
		f := &translationtest.Fake{Gate: make(chan struct{}), Answers: map[string]string{
			h.page.messages[0].Text: "We spent the last three months rewriting the storage, and today it finally ships to everyone."}}
		translateToolsOf(t, h, translationtest.Installed(t, t.TempDir(), f, "en", "ru"))
		win, err := headless.NewWindow(c.width, 700)
		if err != nil {
			t.Fatal(err)
		}
		p, l := h.page, localization.For("en")
		shot := func(name string) {
			h.frames(20)
			saveInfoFrame(t, win, h.ops, image.Pt(c.width, 700), filepath.Join(dir, name+"-"+c.name+".png"))
		}
		id := p.messages[2].Key.MessageID
		p.translateInPlace(shownAs(h, id), l)
		waitFor(t, "the first words", h.frame, func() bool { return strings.HasPrefix(shownAs(h, id).Text, "We ") })
		shot("place-coming")
		close(f.Gate)
		waitFor(t, "the translation", h.frame, func() bool { return shownAs(h, id).Translated == model.TranslationShown })
		shot("place-done")
		h.openMenu(id)
		shot("place-menu")
		p.closeMenu()
		p.translation.open(p, p.messages[0].Text, "en")
		waitFor(t, "the selected text", h.frame, func() bool { return p.translation.loaded })
		shot("dialog-done")
		p.translation.open(p, "Часть сообщения", "ru")
		waitFor(t, "the refusal", h.frame, func() bool { return p.translation.loaded })
		shot("dialog-same")
		win.Release()
	}
}
