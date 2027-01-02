// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"gio-mw/token"
	"gio-mw/widget/button"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/translation"
)

// A chat is translated as a whole, as Telegram's clients translate it
// (docs/TRANSLATION.md): the languages of the messages around the view
// are told on the device, and when most are in a language the user does
// not skip, a bar over the history offers "Translate to {language}". On,
// the messages on screen go to messages.translateText by their ids, and
// show their translation in place of their text until Show Original.
// The bar's menu picks the language, skips the language detected, or
// hides the bar, which Telegram keeps (messages.togglePeerTranslations).
// On the device, when the user chose it (translation_device.go), the texts go
// to no one, one after another, and it needs the languages downloaded.
// By Telegram it needs Telegram Premium, or a channel whose owner turned
// autotranslation on, or one opened from News (news_translate_chat.go), and
// Translate Entire Chats in the settings.

// Limits of a request, as Telegram Desktop's TranslateTracker.
const (
	chatTranslateCount  = 20
	chatTranslateLength = 24 * 1024
)

// chatTranslateAround is how many messages past the screen, above and
// below, have their language told and their translation asked for.
const chatTranslateAround = 6

// chatTranslateBarHeight is the bar's.
const chatTranslateBarHeight = 40

// The bar's menu.
const (
	chatTrTo = iota
	chatTrDont
	chatTrHide
	chatTrItems
)

type chatDetectJob struct {
	chat int64
	id   model.MessageID
	text string
}

type chatDetected struct {
	chat int64
	id   model.MessageID
	lang string
	err  error
}

type chatTranslated struct {
	chat  int64
	to    string
	ids   []model.MessageID
	keys  []model.MessageKey
	texts []model.TranslatedText
	err   error
}

type chatHiddenAnswer struct {
	chat   int64
	hidden bool
	err    error
}

// chatTranslation is the open chat's translation.
type chatTranslation struct {
	chat int64
	// sources are the messages' own texts, as the store has them: what
	// is told and translated, the history showing translations.
	sources map[model.MessageID]model.Message
	// langs are the languages told, "" for none.
	langs    map[model.MessageID]string
	jobs     chan chatDetectJob
	detected chan chatDetected
	// stop ends the detector's goroutine (stopDetecting).
	stop    context.CancelFunc
	pending map[model.MessageID]bool
	retry   time.Time
	// offered is the language the bar offers to translate from, "" while
	// it offers nothing.
	offered string
	// offeredTo is the language the chat is translated into, as the last frame
	// had it.
	offeredTo string
	// hidden is Telegram's translations_disabled, known once read.
	hidden, hiddenKnown, hiddenAsking bool
	hiddenAnswer                      chan chatHiddenAnswer
	// texts are the translations into to, failed those Telegram did not
	// make; busy while a request is on its way, paused after a refusal.
	to           string
	texts        map[model.MessageID]model.TranslatedText
	failed       map[model.MessageID]bool
	busy, paused bool
	results      chan chatTranslated
	// quit ends what is being translated, on the device.
	quit context.CancelFunc
	// live are the translations on their way, and liveSeen those the history
	// was built with; placed what was asked for from messages' menus, and own
	// the messages shown translated, as Telegram has them
	// (translation_place.go).
	live     *liveTranslations
	liveSeen int
	placed   map[model.MessageID]*placedTranslation
	answers  chan placedAnswer
	own      map[model.MessageID]model.Message
	// shownOn is whether the history shows translations, as last built.
	shownOn bool
	// news is the translation from the feed taken up (takeNewsChat).
	news *newsChat
	// The bar and its menu.
	bar      surface
	settings *button.Button
	menuOpen bool
	menu     contextMenu
	menuRect image.Rectangle
	items    [chatTrItems]surface
	dismiss  byte
	picker   languagePicker
	// pickSkip: the picker edits the languages not translated, after the
	// toast's Settings; skipped is the language the bar's menu added.
	pickSkip bool
	skipped  string
	// toast is the action of the chat's toast: Undo of Hide, or Settings
	// of a language skipped.
	toast byte
}

const (
	chatTrToastNone byte = iota
	chatTrToastUndo
	chatTrToastSettings
)

// reset forgets the chat's translation for another chat's.
func (t *chatTranslation) reset(chat int64) {
	t.stopTranslating()
	t.stopPlaced()
	jobs, detected, stop, results, hidden := t.jobs, t.detected, t.stop, t.results, t.hiddenAnswer
	answers := t.answers
	settings, picker := t.settings, t.picker
	*t = chatTranslation{chat: chat, jobs: jobs, detected: detected, stop: stop, results: results, hiddenAnswer: hidden, settings: settings, picker: picker, answers: answers}
}

// translator is the store's, nil without one.
func (p *chatPage) translator() model.ChatTranslator {
	tr, _ := p.source.(model.ChatTranslator)
	return tr
}

// translationPrefs are the chats' translation settings.
func (p *chatPage) translationPrefs() preferences.Translation {
	if p.prefs == nil {
		return preferences.Translation{}
	}
	return p.prefs.Global().Translation
}

// translateSkip are the languages not translated: the user's, or the
// interface's.
func translateSkip(t preferences.Translation, l localization.Catalog) []string {
	if len(t.Skip) > 0 {
		return t.Skip
	}
	return []string{string(l.Language())}
}

// chatAuto tells a channel that translates itself.
func (p *chatPage) chatAuto() bool {
	tr := p.translator()
	return tr != nil && tr.ChatAutoTranslated(p.chat)
}

// translationAvailable tells whether the open chat may be translated:
// Translate Entire Chats on, and Premium or a channel that translates
// itself, as both clients' isFeatureAvailable.
func (p *chatPage) translationAvailable() bool {
	if p.translator() == nil || p.prefs == nil || p.account == nil || p.translationPrefs().Off {
		return false
	}
	if p.kind == model.KindSaved || p.threadRoot != 0 && p.kind != model.KindGroup {
		return false
	}
	if p.translate.device() {
		// Telegram is asked for nothing, but for what it has a model of: the
		// language offered, once it is told.
		_, ok := p.translate.lacks(p.chatTr.offered, p.chatTr.offered)
		return ok || p.chatTr.offered == ""
	}
	return p.premium() || p.chatAuto() || p.newsChat() != nil
}

// translationLacks are the languages to be downloaded before the device
// translates the chat; ok is false when it has no model of them.
func (p *chatPage) translationLacks() (codes []string, ok bool) {
	if !p.translate.device() || p.chatTr.offered == "" {
		return nil, true
	}
	return p.translate.lacks(p.chatTr.offered, p.chatTr.offeredTo)
}

// chatChoice is what the user chose for the chat, ok when they did.
func (p *chatPage) chatChoice() (preferences.ChatTranslation, bool) {
	if p.prefs == nil || p.account == nil {
		return preferences.ChatTranslation{}, false
	}
	return p.prefs.ChatTranslation(p.account(), p.chat)
}

// translateOn tells whether the chat is shown translated: the user's
// choice, or a channel that translates itself, or was opened from News, once
// its language is told.
func (p *chatPage) translateOn() bool {
	t := &p.chatTr
	if !p.translationAvailable() || t.offered == "" && len(t.texts) == 0 {
		return false
	}
	if lacks, ok := p.translationLacks(); !ok || len(lacks) > 0 {
		return false
	}
	if c, ok := p.chatChoice(); ok {
		return c.On
	}
	return p.newsChat() != nil || p.chatAuto()
}

// translateTo is the language the chat is translated into: the chat's
// own choice, the feed's it was opened from, the settings', or the
// interface's.
func (p *chatPage) translateTo(l localization.Catalog) string {
	if c, ok := p.chatChoice(); ok && c.To != "" {
		return c.To
	}
	if n := p.newsChat(); n != nil {
		return n.to
	}
	if to := p.translationPrefs().To; to != "" && to != p.chatTr.offered {
		return to
	}
	return defaultTranslateTo(l, p.chatTr.offered)
}

// translatable tells whether a message is one the chat's translation
// counts and translates: text of another, not a service message.
func translatableMessage(m model.Message) bool {
	return m.Text != "" && !m.Outgoing && m.Service == nil && !m.Local()
}

// translationOverlay records the messages' own texts and, while the chat
// is translated, puts the translations in their place: a translated
// message is another content, laid out anew.
func (p *chatPage) translationOverlay(messages []model.Message) []model.Message {
	t := &p.chatTr
	if t.chat != p.chat {
		t.reset(p.chat)
	}
	if t.sources == nil {
		t.sources = map[model.MessageID]model.Message{}
	}
	clear(t.sources)
	for _, m := range messages {
		if translatableMessage(m) {
			t.sources[m.Key.MessageID] = m
		}
	}
	t.shownOn = p.translateOn()
	clear(t.own)
	var coming map[model.MessageKey]translation.Coming
	if t.live != nil {
		coming, t.liveSeen = t.live.look()
	}
	if p.secret != nil {
		t.forgetPlaced(messages)
	}
	if (!t.shownOn || len(t.texts) == 0) && len(t.placed) == 0 && len(coming) == 0 {
		return messages
	}
	out := messages
	copied := false
	for i, m := range messages {
		shown, ok := p.placeTranslation(m, coming, t.shownOn)
		if !ok {
			continue
		}
		if !copied {
			out, copied = slices.Clone(messages), true
		}
		if t.own == nil {
			t.own = map[model.MessageID]model.Message{}
		}
		t.own[m.Key.MessageID] = m
		out[i] = shown
	}
	return out
}

// visibleIDs are the messages on screen and as many as around above and below.
func (p *chatPage) visibleIDs(around int) []model.MessageID {
	pos := p.list.Position
	first := pos.First - len(p.above) - around
	last := pos.First - len(p.above) + pos.Count + around
	var ids []model.MessageID
	for i := max(first, 0); i < min(last, len(p.messages)); i++ {
		m := p.messages[i]
		ids = append(ids, m.Key.MessageID)
		for _, a := range m.Attachments {
			ids = append(ids, a.Key.MessageID)
		}
	}
	return ids
}

// updateTranslation tells languages, decides the offer, asks for the
// translations on screen, and takes the answers. It runs each frame of
// the open chat.
func (p *chatPage) updateTranslation(gtx layout.Context, l localization.Catalog) {
	t := &p.chatTr
	if t.chat != p.chat {
		t.reset(p.chat)
	}
	p.takeTranslationAnswers(gtx, l)
	p.takeNewsChat(l)
	if t.live != nil && t.live.changes() != t.liveSeen {
		p.revision = 0
	}
	if !p.translationAvailable() {
		if t.shownOn {
			p.revision = 0
		}
		return
	}
	tr := p.translator()
	if !t.hiddenKnown && !t.hiddenAsking {
		t.hiddenAsking = true
		if t.hiddenAnswer == nil {
			t.hiddenAnswer = make(chan chatHiddenAnswer, 2)
		}
		chat, done, invalidate := p.chat, t.hiddenAnswer, p.invalidate
		go func() {
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			finish := func(hidden bool, err error) { done <- chatHiddenAnswer{chat, hidden, err}; invalidate() }
			defer crash.Recover("chat translation hidden", func(err *crash.Panic) { finish(false, err) })
			hidden, err := tr.ChatTranslationHidden(ctx, chat)
			finish(hidden, err)
		}()
	}
	// The languages of the messages on screen are told first, then of
	// every message loaded, the newest first, as Telegram for Android
	// tells each message a page brings: a chat opened at its end, where
	// a few messages show, is offered at once.
	ids := p.visibleIDs(chatTranslateAround)
	for _, id := range ids {
		if m, ok := t.sources[id]; ok {
			p.detectChatLanguage(gtx, m)
		}
	}
	for i := len(p.messages) - 1; i >= 0; i-- {
		m := p.messages[i]
		for _, part := range append([]model.Message{m}, m.Attachments...) {
			if src, ok := t.sources[part.Key.MessageID]; ok {
				p.detectChatLanguage(gtx, src)
			}
		}
	}
	p.decideOffer(l)
	to := p.translateTo(l)
	t.offeredTo = to
	if on := p.translateOn(); on != t.shownOn {
		p.revision = 0
	}
	if !p.translateOn() {
		t.stopTranslating()
		return
	}
	if to != t.to {
		t.to, t.texts, t.failed = to, nil, nil
		p.revision = 0
	}
	if t.busy || t.paused || t.news != nil && !t.hiddenKnown {
		// A channel of the feed is translated unasked: not before it is
		// known that the user does not have that hidden.
		return
	}
	skip := p.chatSkip(l)
	device, count := p.translate.device(), chatTranslateCount
	if device {
		// One at a time, what is on screen first: each takes a second or so,
		// and shows once it is done.
		count = 1
		ids = append(p.visibleIDs(0), ids...)
	}
	var batch []model.MessageID
	length := 0
	for _, id := range ids {
		m, ok := t.sources[id]
		if !ok || t.failed[id] || t.placed[id] != nil {
			// What the user asked of the message itself stands.
			continue
		}
		if _, done := t.texts[id]; done {
			continue
		}
		lang, told := t.langs[id]
		// No language told: a word or an emoji, not sent.
		if !told || lang == "" || lang == to || slices.Contains(skip, lang) {
			continue
		}
		if device {
			if lacks, ok := p.translate.lacks(lang, to); !ok || len(lacks) > 0 {
				continue
			}
		}
		size := len(utf16.Encode([]rune(m.Text)))
		if len(batch) > 0 && (len(batch) >= count || length+size > chatTranslateLength) {
			break
		}
		batch = append(batch, id)
		length += size
	}
	if len(batch) == 0 {
		return
	}
	t.busy = true
	if t.results == nil {
		t.results = make(chan chatTranslated, 4)
	}
	chat, done, invalidate, fromNews := p.chat, t.results, p.invalidate, t.news != nil
	work := func(ctx context.Context) ([]model.TranslatedText, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		return tr.TranslateMessages(ctx, chat, batch, to, fromNews)
	}
	var messages []model.Message
	var keys []model.MessageKey
	var from []string
	for _, id := range batch {
		m := t.sources[id]
		messages, keys, from = append(messages, m), append(keys, m.Key), append(from, t.langs[id])
	}
	live := t.liveOf(p.invalidate)
	live.begin(messages...)
	p.revision = 0
	if device {
		tools := p.translate
		work = func(ctx context.Context) ([]model.TranslatedText, error) {
			return tools.messages(ctx, messages, from, to, false, live)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	if device {
		t.quit = cancel
	}
	go func() {
		defer cancel()
		finish := func(texts []model.TranslatedText, err error) {
			done <- chatTranslated{chat: chat, to: to, ids: batch, keys: keys, texts: texts, err: err}
			invalidate()
		}
		defer crash.Recover("translate chat", func(err *crash.Panic) { finish(nil, err) })
		texts, err := work(ctx)
		finish(texts, err)
	}()
}

// detectChatLanguage asks the detector for a message's language, off
// the frame.
func (p *chatPage) detectChatLanguage(gtx layout.Context, m model.Message) {
	t := &p.chatTr
	id := m.Key.MessageID
	if _, ok := t.langs[id]; ok || t.pending[id] || gtx.Now.Before(t.retry) {
		return
	}
	if t.jobs == nil {
		jobs, detected := make(chan chatDetectJob, 64), make(chan chatDetected, 64)
		ctx, stop := context.WithCancel(context.Background())
		t.jobs, t.detected, t.stop = jobs, detected, stop
		go runDetector(ctx, "detect chat language", jobs, detected, func(job chatDetectJob) string { return job.text },
			func(job chatDetectJob, lang string, err error) chatDetected {
				return chatDetected{chat: job.chat, id: job.id, lang: lang, err: err}
			}, p.invalidate)
	}
	if t.pending == nil {
		t.pending = map[model.MessageID]bool{}
	}
	select {
	case t.jobs <- chatDetectJob{chat: p.chat, id: id, text: m.Text}:
		t.pending[id] = true
	default:
	}
}

// runDetector tells the languages of the texts of jobs, and gives the
// answers to the page, until ctx ends: when the page closes, which waits
// for no answer, and the detection under way ends with it. A detector
// left waiting for jobs, or to give an answer nobody takes, stays for ever.
func runDetector[J, A any](ctx context.Context, where string, jobs <-chan J, answers chan<- A, text func(J) string, answer func(J, string, error) A, invalidate func()) {
	tell := func(a A) bool {
		select {
		case answers <- a:
			return true
		case <-ctx.Done():
			return false
		}
	}
	for {
		var job J
		select {
		case job = <-jobs:
		case <-ctx.Done():
			return
		}
		told := func() (told bool) {
			defer crash.Recover(where, func(err *crash.Panic) { told = tell(answer(job, "", err)) })
			ctx, cancel := context.WithTimeout(ctx, time.Minute)
			defer cancel()
			lang, err := detectLanguage(ctx, text(job))
			return tell(answer(job, lang, err))
		}()
		if !told {
			return
		}
		invalidate()
	}
}

// stopTranslating ends what the device translates: nobody looks at it.
func (t *chatTranslation) stopTranslating() {
	if t.quit != nil {
		t.quit()
		t.quit = nil
	}
}

// stopDetecting ends the detector's goroutine, with the detection it is
// in: it would wait for jobs for ever.
func (t *chatTranslation) stopDetecting() {
	t.stopTranslating()
	t.stopPlaced()
	if t.stop != nil {
		t.stop()
		t.jobs, t.detected, t.stop, t.pending = nil, nil, nil, nil
	}
}

// takeTranslationAnswers takes the detector's and Telegram's answers.
func (p *chatPage) takeTranslationAnswers(gtx layout.Context, l localization.Catalog) {
	t := &p.chatTr
	for {
		select {
		case r := <-t.detected:
			if r.chat != t.chat {
				continue
			}
			delete(t.pending, r.id)
			if r.err != nil {
				t.retry = gtx.Now.Add(time.Minute)
				continue
			}
			if t.langs == nil {
				t.langs = map[model.MessageID]string{}
			}
			t.langs[r.id] = r.lang
			continue
		case r := <-t.results:
			if r.chat != t.chat {
				continue
			}
			t.busy = false
			for _, key := range r.keys {
				if t.live != nil && t.placed[key.MessageID] == nil {
					t.live.end(key)
				}
			}
			if r.to != t.to || errors.Is(r.err, context.Canceled) {
				continue
			}
			if r.err != nil {
				if newsTranslateStops(r.err) {
					t.paused = true
				}
				if t.failed == nil {
					t.failed = map[model.MessageID]bool{}
				}
				for _, id := range r.ids {
					t.failed[id] = true
				}
				continue
			}
			if t.texts == nil {
				t.texts = map[model.MessageID]model.TranslatedText{}
			}
			for i, id := range r.ids {
				if i < len(r.texts) && r.texts[i].Text != "" {
					t.texts[id] = r.texts[i]
				} else {
					if t.failed == nil {
						t.failed = map[model.MessageID]bool{}
					}
					t.failed[id] = true
				}
			}
			p.revision = 0
			continue
		case r := <-t.answers:
			p.takePlaced(r, l)
			continue
		case r := <-t.hiddenAnswer:
			if r.chat != t.chat {
				continue
			}
			t.hiddenAsking = false
			// Unread, the bar is shown: the user can hide it again.
			t.hidden, t.hiddenKnown = r.err == nil && r.hidden, true
			continue
		default:
		}
		break
	}
	switch t.toast {
	case chatTrToastUndo:
		if p.toast.ActionClicked(gtx) {
			t.toast = chatTrToastNone
			p.setTranslationHidden(false)
		}
	case chatTrToastSettings:
		if p.toast.ActionClicked(gtx) {
			t.toast = chatTrToastNone
			t.pickSkip = true
			t.picker.OpenMany(gtx, l.T("translate.skip"), translateSkip(p.translationPrefs(), l))
		}
	}
	if p.toast.Text() == "" {
		t.toast = chatTrToastNone
	}
}

// decideOffer offers a language as Telegram for Android decides it, over
// every message told while the chat is open: six at least, three in five
// of those known in languages not skipped, and fewer than two in three of
// no language told; two of two in a channel that translates itself, and one
// in a channel opened from News. An
// offer stays until the chat is opened again, as in both clients, unless
// its language is now one not translated.
func (p *chatPage) decideOffer(l localization.Catalog) {
	t := &p.chatTr
	skip := p.chatSkip(l)
	if t.offered != "" && !slices.Contains(skip, t.offered) {
		return
	}
	t.offered = ""
	counts := map[string]int{}
	total, unknown, translatable, other := 0, 0, 0, 0
	for _, lang := range t.langs {
		total++
		switch {
		case lang == "":
			unknown++
		case slices.Contains(skip, lang):
			other++
		default:
			translatable++
			counts[lang]++
		}
	}
	auto := p.chatAuto()
	need, share, unknownShare := 6, float32(0.6), float32(0.65)
	if auto {
		need, unknownShare = 2, 0.8
	}
	news := p.newsChat() != nil
	if !news && (total < need || float32(unknown)/float32(total) >= unknownShare) {
		return
	}
	if news {
		// The first one starts it: the channel was opened to read on.
	} else if auto {
		if translatable < 2 {
			return
		}
	} else if translatable+other == 0 || float32(translatable)/float32(translatable+other) < share {
		return
	}
	best := ""
	for lang, n := range counts {
		if best == "" || n > counts[best] || n == counts[best] && lang < best {
			best = lang
		}
	}
	t.offered = best
}

// translationBarShown tells whether the bar is over the history.
func (p *chatPage) translationBarShown() bool {
	t := &p.chatTr
	return t.chat == p.chat && p.translationAvailable() && t.hiddenKnown && !t.hidden && (t.offered != "" || p.translateOn())
}

// translationBarHeight is how much of the page's top the bar takes.
func (p *chatPage) translationBarHeight(gtx layout.Context) int {
	if !p.translationBarShown() {
		return 0
	}
	return gtx.Dp(chatTranslateBarHeight)
}

// toggleChatTranslation shows the chat translated, or its original.
func (p *chatPage) toggleChatTranslation(l localization.Catalog) {
	if p.prefs == nil || p.account == nil {
		return
	}
	c, _ := p.chatChoice()
	c.On = !p.translateOn()
	if c.To == "" {
		c.To = p.translateTo(l)
	}
	if err := p.prefs.SetChatTranslation(p.account(), p.chat, c); err != nil {
		p.toast.Show(err.Error())
	}
	p.revision = 0
	if c.On {
		p.getLanguages(c.To, l)
	}
}

// getLanguages offers to download what the device lacks to translate the chat into
// a language: it is translated once they are there.
func (p *chatPage) getLanguages(to string, l localization.Catalog) {
	p.chatTr.offeredTo = to
	if codes, ok := p.translationLacks(); !ok {
		p.toast.Show(translateError(l, translateUnsupported{to}))
	} else if len(codes) > 0 {
		p.translate.get.open(codes, nil)
	}
}

// setTranslationHidden hides the bar or shows it again, on Telegram too.
func (p *chatPage) setTranslationHidden(hidden bool) {
	t := &p.chatTr
	tr := p.translator()
	if tr == nil {
		return
	}
	t.hidden, t.hiddenKnown = hidden, true
	chat := p.chat
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		defer crash.Recover("hide chat translation", nil)
		_ = tr.SetChatTranslationHidden(ctx, chat, hidden)
	}()
	p.invalidate()
}

// skipLanguage adds lang to the languages not translated, and hides the
// bar in the chat, as both clients' Don't translate.
func (p *chatPage) skipLanguage(lang string, l localization.Catalog) {
	if p.prefs == nil || lang == "" {
		return
	}
	g := p.translationPrefs()
	skip := slices.Clone(translateSkip(g, l))
	if !slices.Contains(skip, lang) {
		skip = append(skip, lang)
	}
	g.Skip = skip
	if err := p.prefs.SetTranslation(g); err != nil {
		p.toast.Show(err.Error())
		return
	}
	p.setTranslationHidden(true)
	p.chatTr.skipped = lang
	p.toast.ShowAction(strings.ReplaceAll(l.T("translate.dont_added"), "{name}", languageName(l, lang)), l.T("translate.settings"))
	p.chatTr.toast = chatTrToastSettings
}

// hideTranslationBar hides the bar, with Undo.
func (p *chatPage) hideTranslationBar(l localization.Catalog) {
	p.setTranslationHidden(true)
	key := "translate.hidden_user"
	switch p.kind {
	case model.KindChannel:
		key = "translate.hidden_channel"
	case model.KindGroup:
		key = "translate.hidden_group"
	}
	p.toast.ShowAction(l.T(key), l.T("translate.undo"))
	p.chatTr.toast = chatTrToastUndo
}

// translationBarText is what the bar says.
func (p *chatPage) translationBarText(l localization.Catalog) string {
	t := &p.chatTr
	if p.translateOn() {
		if _, chosen := p.chatChoice(); !chosen && p.chatAuto() && t.offered != "" {
			return strings.ReplaceAll(l.T("translate.return_original"), "{language}", languageInText(l, t.offered))
		}
		return l.T("translate.show_original")
	}
	return strings.ReplaceAll(l.T("translate.bar_to"), "{name}", languageInText(l, p.translateTo(l)))
}

// layoutTranslationBar draws the bar across the top of gtx, and takes
// its clicks.
func (p *chatPage) layoutTranslationBar(gtx layout.Context, l localization.Catalog) {
	t := &p.chatTr
	if t.settings == nil {
		t.settings = button.Text()
	}
	if t.bar.Clicked(gtx) {
		p.toggleChatTranslation(l)
	}
	if t.settings.Clicked(gtx) {
		t.menuOpen = !t.menuOpen
	}
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(chatTranslateBarHeight))
	fillRect(gtx, sc.Surface.Color, size)
	gtx.Constraints = layout.Exact(size)
	text := p.translationBarText(l)
	t.bar.Layout(gtx, size, surfaceStyle{content: sc.Primary.Color, button: text}, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			gtx.Constraints.Max.X = max(0, size.X-2*gtx.Dp(52))
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					px := gtx.Dp(18)
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconTranslate(gtx, sc.Primary.Color) })
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, text, token.TypestyleLabelLarge, sc.Primary.Color, 1)
				}))
		})
	})
	// An icon button takes Material's 48 dp of touch target.
	side := gtx.Dp(48)
	at := image.Pt(size.X-side-gtx.Dp(4), (size.Y-side)/2)
	t.menuRect = image.Rectangle{Min: at, Max: at.Add(image.Pt(side, side))}
	offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(side, side))
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return t.settings.LayoutIconOnly(gtx, l.T("translate.settings"), iconMore)
		})
	})
	offset(gtx, image.Pt(0, size.Y-gtx.Dp(1)), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, sc.OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
		return layout.Dimensions{}
	})
}

// translationMenuItems are the bar's menu, as both clients': the
// language, Don't translate the language detected, Hide.
func (p *chatPage) translationMenuItems() []int {
	items := []int{chatTrTo}
	if p.chatTr.offered != "" {
		items = append(items, chatTrDont)
	}
	return append(items, chatTrHide)
}

func (p *chatPage) translationMenuLabel(item int, l localization.Catalog) string {
	switch item {
	case chatTrTo:
		// Telegram language packs may already include the separator.
		label := strings.TrimSpace(l.T("translate.choose_to"))
		if !strings.HasSuffix(label, ":") && !strings.HasSuffix(label, "：") {
			label += ":"
		}
		return label + " " + languageName(l, p.translateTo(l))
	case chatTrDont:
		return strings.ReplaceAll(l.T("translate.dont"), "{name}", languageInText(l, p.chatTr.offered))
	}
	return l.T("translate.hide")
}

// layoutTranslationOverlays draws the bar's menu and the language picker
// over the page, the menu at the bar's top right corner, offset by top.
func (p *chatPage) layoutTranslationOverlays(gtx layout.Context, top int, l localization.Catalog) {
	t := &p.chatTr
	if t.chat != p.chat {
		return
	}
	if !p.translationBarShown() {
		t.menuOpen = false
	}
	if codes, ok := t.picker.Layout(gtx, l); ok {
		p.pickedLanguages(codes, l)
	}
	if t.menuOpen {
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &t.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			switch e := ev.(type) {
			case pointer.Event:
				t.menuOpen = false
			case key.Event:
				if e.State == key.Press {
					t.menuOpen = false
				}
			}
		}
		for _, item := range p.translationMenuItems() {
			if !t.items[item].Clicked(gtx) {
				continue
			}
			t.menuOpen = false
			switch item {
			case chatTrTo:
				t.pickSkip = false
				t.picker.OpenOne(gtx, l.T("translate.choose_to"), p.translateTo(l))
			case chatTrDont:
				p.skipLanguage(t.offered, l)
			case chatTrHide:
				p.hideTranslationBar(l)
			}
		}
	}
	if t.menuOpen {
		area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
		event.Op(gtx.Ops, &t.dismiss)
		area.Pop()
	} else {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	}
	items := p.translationMenuItems()
	radius := gtx.Dp(12)
	rect := t.menuRect.Add(image.Pt(0, top))
	width := gtx.Dp(280)
	rect = image.Rect(rect.Max.X-width, rect.Max.Y, rect.Max.X, rect.Max.Y+gtx.Dp(menuPadding)*2+len(items)*gtx.Dp(menuItemHeight))
	t.menu.LayoutItems(gtx, t.menuOpen, rect, menuFromTopRight, radius, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		size := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		fillRounded(gtx, sc.SurfaceContainerHigh, size, radius)
		event.Op(gtx.Ops, &t.menu)
		y := gtx.Dp(menuPadding)
		for _, item := range items {
			height := gtx.Dp(menuItemHeight)
			inRect(gtx, image.Rect(0, y, size.X, y+height), func(gtx layout.Context) layout.Dimensions {
				row := gtx.Constraints.Max
				text := p.translationMenuLabel(item, l)
				content := sc.Surface.OnColor
				style := surfaceStyle{background: content.SetOpacity(0), content: content, button: text}
				return t.items[item].Layout(gtx, row, style, func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = image.Point{}
							return label(gtx, text, token.TypestyleBodyMedium, content, 1)
						})
					})
				})
			})
			y += height
		}
		return layout.Dimensions{Size: size}
	})
}

// pickedLanguages takes the picker's answer: the chat's language, or the
// languages not translated after Settings; a skipped language taken off
// them shows the bar again, as Telegram Desktop does.
func (p *chatPage) pickedLanguages(codes []string, l localization.Catalog) {
	t := &p.chatTr
	if p.prefs == nil || p.account == nil {
		return
	}
	if !t.pickSkip {
		if len(codes) == 0 {
			return
		}
		c, _ := p.chatChoice()
		c.To, c.On = codes[0], true
		if err := p.prefs.SetChatTranslation(p.account(), p.chat, c); err != nil {
			p.toast.Show(err.Error())
		}
		p.revision = 0
		p.getLanguages(c.To, l)
		return
	}
	if len(codes) == 0 {
		p.toast.Show(l.T("translate.skip_one"))
		return
	}
	g := p.translationPrefs()
	g.Skip = codes
	if err := p.prefs.SetTranslation(g); err != nil {
		p.toast.Show(err.Error())
		return
	}
	if t.skipped != "" && !slices.Contains(codes, t.skipped) {
		p.setTranslationHidden(false)
	}
	t.skipped = ""
}

// chatTranslateRestorable tells whether the chat's menu offers Translate:
// the bar hidden in a chat it would offer, as Telegram Desktop's
// Filler::addTranslate.
func (p *chatPage) chatTranslateRestorable() bool {
	t := &p.chatTr
	return t.chat == p.chat && t.hidden && t.offered != "" && p.translationAvailable() && !p.translateOn()
}
