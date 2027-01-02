// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/langdetect"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/messenger/translation"
)

// For You is translated as Telegram's clients translate it
// (docs/TRANSLATION.md): while the feed's settings name a target, the
// posts on screen whose language the detector tells, and which is
// neither the target nor one of the languages not to translate, go to
// feed.translatePosts in batches, and show their translation in place of
// their text. A post is also translated on request, by its Translate
// button, which turns into Show Original.

// Limits of a batch, as both clients send them.
const (
	newsTranslateCount  = 20
	newsTranslateLength = 32000
)

// newsDetectAhead is how many posts below the screen have their language
// told before they come up, as Android detects ahead, so that they come
// up translating.
const newsDetectAhead = 6

// detectLanguage tells a text's language: langdetect's, a fake in the
// tests, which reach no server for the module.
var detectLanguage = langdetect.Detect

// newsOfferAt is the post the offer to translate stands before: after
// For You's third, as both clients place it.
const newsOfferAt = 3

// newsTranslation is a post's text in another language, shown in its
// card in place of the original.
type newsTranslation struct {
	// language is the one the rows are in.
	language string
	loading  bool
	shown    bool
	// auto: the rows came from the feed's translation, not a request.
	// original: the user asked for the original, which the feed's
	// translation leaves. failed is the language Telegram did not
	// translate the post into, not asked again.
	auto, original bool
	failed         string
	rows           map[model.MessageID]newsTranslatedRow
	// coming are the rows of a translation on its way.
	coming map[model.MessageID]newsTranslatedRow
}

// newsTranslatedRow is a message of the post with its text translated,
// and the row that lays it out.
type newsTranslatedRow struct {
	message model.Message
	row     *messageRow
}

// newsTranslated is Telegram's answer to the translation of posts.
type newsTranslated struct {
	posts    []*newsPost
	owners   []*newsPost
	language string
	auto     bool
	messages []model.Message
	texts    []model.TranslatedText
	err      error
}

// A post's language, as the detector told it.
const (
	newsLangUnknown byte = iota
	newsLangDetecting
	newsLangKnown
)

type newsDetectJob struct {
	post *newsPost
	text string
}

type newsDetected struct {
	post *newsPost
	lang string
	err  error
}

// newsAutoTranslation is the page's state of the feed's translation.
type newsAutoTranslation struct {
	jobs     chan newsDetectJob
	detected chan newsDetected
	// stop ends the detector's goroutine (stopDetecting).
	stop context.CancelFunc
	// busy while a batch is on its way; paused after Telegram refused
	// for a quota, Premium or a flood wait, for the session, as Android
	// stops; retry is when the detector is asked again after it failed.
	busy, paused bool
	retry        time.Time
	// rules are the target and the languages not translated the posts
	// were last checked against.
	rules string
	// saved is the answer to a change of the settings from the feed: a
	// language not to translate, or the offer's.
	saved chan newsTranslateSaved
	// toastSettings: the toast shown has Settings, which opens the
	// feed's settings.
	toastSettings bool
	offer         newsTranslateOffer
}

type newsTranslateSaved struct {
	settings model.NewsSettings
	added    string
	offer    bool
	err      error
}

// text is what tells the post's language: its messages' texts.
func (post *newsPost) text() string {
	var b strings.Builder
	for _, m := range post.messages {
		if m.Text != "" {
			if b.Len() > 0 {
				b.WriteByte('\n')
			}
			b.WriteString(m.Text)
		}
	}
	return b.String()
}

// translatable tells whether the post has text to translate, and the
// account may have it translated.
func (post *newsPost) translatable(a *App) bool {
	if !newsTranslationAllowed(a) {
		return false
	}
	for _, m := range post.messages {
		if m.Text != "" {
			return true
		}
	}
	return false
}

// translated is the translated row of message id, when the post shows
// its translation.
func (post *newsPost) translated(id model.MessageID) (newsTranslatedRow, bool) {
	if r, ok := post.translation.coming[id]; ok {
		return r, true
	}
	if !post.translationShown() {
		return newsTranslatedRow{}, false
	}
	r, ok := post.translation.rows[id]
	return r, ok
}

// translationShown tells whether the post shows its translation.
func (post *newsPost) translationShown() bool {
	t := &post.translation
	return t.shown && len(t.rows) > 0
}

// translationNote is the line under a translated post's text, as
// Telegram Desktop's: "Translating...", then the language it was
// translated from.
func (post *newsPost) translationNote(l localization.Catalog) string {
	switch {
	case post.translation.loading:
		return l.T("news.translating")
	case !post.translationShown():
		return ""
	case post.lang != "" && post.lang != post.translation.language:
		return strings.ReplaceAll(l.T("news.translated_from"), "{language}", settingrules.LanguageInText(l, post.lang))
	}
	return l.T("news.translated")
}

// newsSettingsOf are the feed's settings the store keeps, ok once
// Telegram told them.
func newsSettingsOf(a *App) (model.NewsSettings, bool) {
	source, ok := a.store.(model.NewsSettingsSource)
	if !ok {
		return model.NewsSettings{}, false
	}
	return source.NewsSettings()
}

// translateTarget is the language a post is translated into: the feed's
// target, or the interface's for a post translated on request while the
// feed's translation is off.
func (p *newsPage) translateTarget(a *App, post *newsPost) string {
	if s, ok := newsSettingsOf(a); ok && s.TranslateTo != "" {
		return s.TranslateTo
	}
	return settingrules.DefaultTranslateTo(a.catalog(), post.lang)
}

// toggleTranslation shows the post translated, asking Telegram the
// first time, or its original again.
func (p *newsPage) toggleTranslation(a *App, post *newsPost) {
	t := &post.translation
	switch {
	case t.loading:
		return
	case post.translationShown():
		t.shown, t.original = false, true
		return
	}
	to := p.translateTarget(a, post)
	if len(t.rows) > 0 && t.language == to {
		t.shown, t.original = true, false
		return
	}
	p.requestTranslation(a, []*newsPost{post}, to, false)
}

// requestTranslation sends the posts' texts to feed.translatePosts.
func (p *newsPage) requestTranslation(a *App, posts []*newsPost, to string, auto bool) {
	translator, ok := a.store.(model.NewsTranslator)
	if !ok {
		return
	}
	var messages []model.Message
	var owners, sent []*newsPost
	for _, post := range posts {
		before := len(messages)
		for _, m := range post.messages {
			if m.Text != "" {
				messages = append(messages, m)
				owners = append(owners, post)
			}
		}
		if len(messages) > before {
			post.translation.loading = true
			sent = append(sent, post)
		}
	}
	if len(messages) == 0 {
		return
	}
	if p.translated == nil {
		p.translated = make(chan newsTranslated, 8)
	}
	if auto {
		p.auto.busy = true
	}
	done := p.translated
	if p.live == nil {
		p.live = &liveTranslations{invalidate: a.window.Invalidate}
	}
	live := p.live
	live.begin(messages...)
	work, limit := translator.TranslateNewsPosts, 30*time.Second
	if tools := a.translate; tools.device() {
		from := make([]string, len(messages))
		for i, post := range owners {
			if post.langState == newsLangKnown {
				from[i] = post.lang
			}
		}
		work = func(ctx context.Context, messages []model.Message, to string) ([]model.TranslatedText, error) {
			return tools.messages(ctx, messages, from, to, false, live)
		}
		limit = deviceTranslateTime
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), limit)
		defer cancel()
		finish := func(texts []model.TranslatedText, err error) {
			done <- newsTranslated{posts: sent, owners: owners, language: to, auto: auto, messages: messages, texts: texts, err: err}
			a.window.Invalidate()
		}
		defer crash.Recover("translate news", func(err *crash.Panic) { finish(nil, err) })
		texts, err := work(ctx, messages, to)
		finish(texts, err)
	}()
}

// finishTranslations takes Telegram's answers and the detector's: the
// posts show their translations, or stay as they are.
func (p *newsPage) finishTranslations(gtx layout.Context, a *App) {
	defer p.showComing(gtx, a)
	for {
		select {
		case r := <-p.translated:
			p.applyTranslation(gtx, a, r)
			continue
		case r := <-p.auto.detected:
			if r.err != nil {
				r.post.langState = newsLangUnknown
				p.auto.retry = gtx.Now.Add(time.Minute)
			} else {
				r.post.lang, r.post.langState = r.lang, newsLangKnown
			}
			continue
		case r := <-p.auto.saved:
			p.applySaved(a, r)
			continue
		default:
		}
		break
	}
	if p.auto.toastSettings && a.toast.ActionClicked(gtx) {
		p.auto.toastSettings = false
		p.openSettings(a)
	}
}

// showComing shows the posts' translations on their way as far as they have come.
func (p *newsPage) showComing(gtx layout.Context, a *App) {
	if p.live == nil || p.live.changes() == p.liveSeen {
		return
	}
	var coming map[model.MessageKey]translation.Coming
	coming, p.liveSeen = p.live.look()
	for _, v := range []*newsList{&p.lists[model.NewsForYou], &p.lists[model.NewsAdded], &p.results} {
		for _, post := range v.posts {
			if !post.translation.loading {
				continue
			}
			rows := map[model.MessageID]newsTranslatedRow{}
			for _, m := range post.messages {
				c, ok := coming[m.Key]
				if !ok || m.Rich != nil && c.Left == 0 {
					continue
				}
				m = comingMessage(m, c)
				row := newMessageRow(m, a.catalog(), gtx.Now)
				row.news = true
				rows[m.Key.MessageID] = newsTranslatedRow{message: m, row: row}
			}
			post.translation.coming = rows
		}
	}
}

// newsTranslateStops tells a refusal after which the feed's translation
// stops for the session, as Telegram for Android's NewsTranslator.
func newsTranslateStops(err error) bool {
	text := err.Error()
	return strings.Contains(text, "QUOTA") || strings.Contains(text, "PREMIUM") || strings.Contains(text, "FLOOD")
}

func (p *newsPage) applyTranslation(gtx layout.Context, a *App, r newsTranslated) {
	if r.auto {
		p.auto.busy = false
	}
	l := a.catalog()
	for _, post := range r.posts {
		post.translation.loading, post.translation.coming = false, nil
	}
	for _, m := range r.messages {
		p.live.end(m.Key)
	}
	if r.err != nil {
		if !r.auto {
			var lacks translateLacks
			if errors.As(r.err, &lacks) {
				a.translate.get.open(lacks.codes, func() { p.requestTranslation(a, r.posts, r.language, false) })
				return
			}
			a.toast.Show(translateError(l, r.err))
			return
		}
		for _, post := range r.posts {
			post.translation.failed = r.language
		}
		if newsTranslateStops(r.err) {
			p.auto.paused = true
		}
		return
	}
	rows := make(map[*newsPost]map[model.MessageID]newsTranslatedRow)
	for i, m := range r.messages {
		if i >= len(r.texts) || r.texts[i].Text == "" {
			continue
		}
		// The translation is plain text with its formatting: an
		// article's blocks do not come back translated.
		m.Text, m.Entities, m.Rich = r.texts[i].Text, r.texts[i].Entities, nil
		row := newMessageRow(m, l, gtx.Now)
		row.news = true
		owner := r.owners[i]
		if rows[owner] == nil {
			rows[owner] = make(map[model.MessageID]newsTranslatedRow)
		}
		rows[owner][m.Key.MessageID] = newsTranslatedRow{message: m, row: row}
	}
	for _, post := range r.posts {
		t := &post.translation
		got := rows[post]
		if len(got) == 0 {
			t.failed = r.language
			if !r.auto {
				a.toast.Show(l.T("translate.failed"))
			}
			continue
		}
		t.language, t.rows, t.auto = r.language, got, r.auto
		if r.auto {
			t.shown = !t.original
		} else {
			t.shown, t.original = true, false
		}
	}
}

// stopDetecting ends the detector's goroutine with the page: the posts it
// was asked for are asked for again when the page shows them.
func (p *newsPage) stopDetecting() {
	if p.auto.stop == nil {
		return
	}
	p.auto.stop()
	p.auto.jobs, p.auto.detected, p.auto.stop = nil, nil, nil
	for _, list := range []*newsList{&p.lists[0], &p.lists[1], &p.results} {
		for _, post := range list.posts {
			if post.langState == newsLangDetecting {
				post.langState = newsLangUnknown
			}
		}
	}
}

// queueDetect asks the detector for the post's language, off the frame.
func (p *newsPage) queueDetect(gtx layout.Context, a *App, post *newsPost) {
	if post.langState != newsLangUnknown || gtx.Now.Before(p.auto.retry) {
		return
	}
	text := post.text()
	if text == "" {
		post.langState = newsLangKnown
		return
	}
	if p.auto.jobs == nil {
		jobs, detected := make(chan newsDetectJob, 64), make(chan newsDetected, 64)
		ctx, stop := context.WithCancel(context.Background())
		p.auto.jobs, p.auto.detected, p.auto.stop = jobs, detected, stop
		go runDetector(ctx, "detect news language", jobs, detected, func(job newsDetectJob) string { return job.text },
			func(job newsDetectJob, lang string, err error) newsDetected {
				return newsDetected{post: job.post, lang: lang, err: err}
			}, a.window.Invalidate)
	}
	select {
	case p.auto.jobs <- newsDetectJob{post: post, text: text}:
		post.langState = newsLangDetecting
	default:
		// The queue is full: the post is asked for in a later frame.
	}
}

// translationLength is how long Telegram counts a post's texts, as
// Telegram Desktop counts them toward a batch's 32000: its entities as
// markup.
func (post *newsPost) translationLength() (messages, length int) {
	for _, m := range post.messages {
		if m.Text == "" {
			continue
		}
		messages++
		length += len(utf16.Encode([]rune(m.Text)))
		for _, e := range m.Entities {
			switch {
			case e.Kind == model.EntityBold, e.Kind == model.EntityItalic, e.Kind == model.EntityUnderline:
				length += 7
			case e.Kind == model.EntityURL && e.URL != "":
				length += 15 + len(e.URL)
			case e.Kind == model.EntityURL:
				length += 15 + e.Length
			default:
				length += 62
			}
		}
	}
	return messages, length
}

// wantsTranslation tells whether the feed's translation asks for the
// post: in a language told, neither the target nor one not translated,
// not translated into the target yet.
func (post *newsPost) wantsTranslation(s model.NewsSettings) bool {
	t := &post.translation
	return post.langState == newsLangKnown && post.lang != "" && post.lang != s.TranslateTo &&
		!slices.Contains(s.DoNotTranslate, post.lang) && !post.collapsed &&
		!t.loading && t.failed != s.TranslateTo && !(t.language == s.TranslateTo && len(t.rows) > 0)
}

// newsRules is what the posts' translation follows.
func newsRules(s model.NewsSettings) string {
	return s.TranslateTo + "|" + strings.Join(s.DoNotTranslate, ",")
}

// applyRules hides what the settings no longer translate: a language
// added to those not translated, or the feed's translation off. What they
// translate again shows again.
func (p *newsPage) applyRules(s model.NewsSettings) {
	rules := newsRules(s)
	if rules == p.auto.rules {
		return
	}
	p.auto.rules = rules
	for _, v := range []*newsList{&p.lists[model.NewsForYou], &p.lists[model.NewsAdded], &p.results} {
		for _, post := range v.posts {
			t := &post.translation
			switch {
			case !t.auto:
			case s.TranslateTo == "" || slices.Contains(s.DoNotTranslate, post.lang):
				t.shown = false
			case t.language == s.TranslateTo:
				t.shown = !t.original
			}
		}
	}
}

// autoTranslate tells the languages of For You's posts on screen and a
// few below, and sends those to translate: Added and a search are never
// translated, as in both clients.
func (p *newsPage) autoTranslate(gtx layout.Context, a *App) {
	s, ok := newsSettingsOf(a)
	if !ok {
		return
	}
	if !newsTranslationAllowed(a) {
		s = model.NewsSettings{}
	}
	p.applyRules(s)
	if p.searching || p.tab != model.NewsForYou {
		return
	}
	v := &p.lists[model.NewsForYou]
	collecting := p.offerCollecting(a, s)
	if s.TranslateTo == "" && !collecting {
		return
	}
	pos := v.list.Position
	first, last := pos.First, pos.First+pos.Count+newsDetectAhead
	if collecting {
		// The offer stands only once a post in another language is
		// among those loaded: they are told first, as Telegram Desktop
		// recognizes the rows before it shows its offer.
		first, last = 0, max(last, 30)
	}
	var batch []*newsPost
	device := a.translate.device()
	messages, length := 0, 0
	for i := max(first, 0); i < min(last, len(v.posts)); i++ {
		post := v.posts[i]
		if post.langState != newsLangKnown {
			p.queueDetect(gtx, a, post)
			continue
		}
		visible := i >= pos.First && i <= pos.First+pos.Count
		if s.TranslateTo == "" || p.auto.busy || p.auto.paused || !visible || !post.wantsTranslation(s) {
			continue
		}
		n, size := post.translationLength()
		if size > newsTranslateLength {
			// Over the limit, as Telegram Desktop leaves it.
			post.translation.failed = s.TranslateTo
			continue
		}
		if device {
			// One at a time, each shown once it is done, and none whose
			// language is not there.
			if lacks, ok := a.translate.lacks(post.lang, s.TranslateTo); !ok || len(lacks) > 0 {
				continue
			}
			batch = append(batch, post)
			break
		}
		if messages+n > newsTranslateCount || length+size > newsTranslateLength {
			break
		}
		batch = append(batch, post)
		messages, length = messages+n, length+size
	}
	if len(batch) > 0 {
		p.requestTranslation(a, batch, s.TranslateTo, true)
	}
}

// dontTranslateLanguage is the language a post's Don't translate adds:
// the one it was translated from by the feed's translation.
func (post *newsPost) dontTranslateLanguage(a *App) string {
	s, ok := newsSettingsOf(a)
	if !ok || s.TranslateTo == "" || !post.translationShown() || !post.translation.auto || post.lang == "" {
		return ""
	}
	if _, ok := a.store.(model.NewsSettingsSource); !ok {
		return ""
	}
	return post.lang
}

// saveNewsTranslation sends For You's translation to Telegram, off the
// frame: added is a language a post's menu adds to those not
// translated, offer the offer's answer.
func (p *newsPage) saveNewsTranslation(a *App, to string, skip []string, added string, offer bool) {
	source, ok := a.store.(model.NewsSettingsSource)
	if !ok {
		return
	}
	if p.auto.saved == nil {
		p.auto.saved = make(chan newsTranslateSaved, 4)
	}
	done := p.auto.saved
	skip = slices.Clone(skip)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		finish := func(s model.NewsSettings, err error) {
			done <- newsTranslateSaved{settings: s, added: added, offer: offer, err: err}
			a.window.Invalidate()
		}
		defer crash.Recover("save news translation", func(err *crash.Panic) { finish(model.NewsSettings{}, err) })
		s, err := source.SetNewsTranslation(ctx, to, skip)
		finish(s, err)
	}()
}

// dontTranslate adds the post's language to those For You does not
// translate.
func (p *newsPage) dontTranslate(a *App, lang string) {
	s, ok := newsSettingsOf(a)
	if !ok || lang == "" {
		return
	}
	skip := slices.Clone(s.DoNotTranslate)
	if !slices.Contains(skip, lang) {
		skip = append(skip, lang)
	}
	p.saveNewsTranslation(a, s.TranslateTo, skip, lang, false)
}

func (p *newsPage) applySaved(a *App, r newsTranslateSaved) {
	l := a.catalog()
	o := &p.auto.offer
	if r.offer {
		o.saving = false
	}
	if r.err != nil {
		if !errors.Is(r.err, context.Canceled) {
			a.toast.Show(l.T("news.translate_failed"))
		}
		return
	}
	if r.offer {
		o.closed = true
		if a.preferences != nil {
			_ = a.preferences.AnswerNewsTranslate(a.accountID())
		}
	}
	p.applyRules(r.settings)
	if r.added != "" {
		a.toast.ShowAction(strings.ReplaceAll(l.T("translate.dont_added"), "{name}", settingrules.LanguageName(l, r.added)), l.T("translate.settings"))
		p.auto.toastSettings = true
	}
}
