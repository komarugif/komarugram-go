// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"time"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// newsTranslation is a post's text in the language of the interface,
// shown in its card in place of the original, as Telegram's clients show
// For You translated. A post is translated when the user asks, with
// feed.translatePosts (model.NewsTranslator); the translation is kept
// with the post, and the button puts it aside for the original and back.
type newsTranslation struct {
	// language is the one the rows are in.
	language localization.Language
	loading  bool
	shown    bool
	rows     map[model.MessageID]newsTranslatedRow
}

// newsTranslatedRow is a message of the post with its text translated,
// and the row that lays it out.
type newsTranslatedRow struct {
	message model.Message
	row     *messageRow
}

// newsTranslated is Telegram's answer to a post's translation.
type newsTranslated struct {
	post     *newsPost
	language localization.Language
	messages []model.Message
	texts    []model.TranslatedText
	err      error
}

// translatable tells whether the post has text to translate, and the
// store a translator.
func (post *newsPost) translatable(a *App) bool {
	if _, ok := a.store.(model.NewsTranslator); !ok {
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
// its translation in language.
func (post *newsPost) translated(id model.MessageID, language localization.Language) (newsTranslatedRow, bool) {
	t := &post.translation
	if !t.shown || t.language != language {
		return newsTranslatedRow{}, false
	}
	r, ok := t.rows[id]
	return r, ok
}

// translationShown tells whether the post shows its translation.
func (post *newsPost) translationShown(language localization.Language) bool {
	t := &post.translation
	return t.shown && t.language == language && len(t.rows) > 0
}

// toggleTranslation shows the post translated, asking Telegram the
// first time, or its original again.
func (p *newsPage) toggleTranslation(a *App, post *newsPost) {
	t := &post.translation
	language := a.catalog().Language()
	switch {
	case t.loading:
		return
	case t.language == language && len(t.rows) > 0:
		t.shown = !t.shown
		return
	}
	translator, ok := a.store.(model.NewsTranslator)
	if !ok {
		return
	}
	var messages []model.Message
	for _, m := range post.messages {
		if m.Text != "" {
			messages = append(messages, m)
		}
	}
	if len(messages) == 0 {
		return
	}
	if p.translated == nil {
		p.translated = make(chan newsTranslated, 8)
	}
	t.loading = true
	done := p.translated
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		finish := func(texts []model.TranslatedText, err error) {
			done <- newsTranslated{post: post, language: language, messages: messages, texts: texts, err: err}
			a.window.Invalidate()
		}
		defer crash.Recover("translate news", func(err *crash.Panic) { finish(nil, err) })
		texts, err := translator.TranslateNewsPosts(ctx, messages, string(language))
		finish(texts, err)
	}()
}

// finishTranslations takes Telegram's answers: the posts show their
// translations, or stay as they are with a word of the failure.
func (p *newsPage) finishTranslations(gtx layout.Context, a *App) {
	for {
		select {
		case r := <-p.translated:
			p.applyTranslation(gtx, a, r)
			continue
		default:
		}
		return
	}
}

func (p *newsPage) applyTranslation(gtx layout.Context, a *App, r newsTranslated) {
	t := &r.post.translation
	t.loading = false
	l := a.catalog()
	if r.err != nil {
		a.toast.Show(l.T("translate.failed"))
		return
	}
	rows := make(map[model.MessageID]newsTranslatedRow)
	for i, m := range r.messages {
		if i >= len(r.texts) || r.texts[i].Text == "" {
			continue
		}
		// The translation is plain text with its formatting: an
		// article's blocks do not come back translated.
		m.Text, m.Entities, m.Rich = r.texts[i].Text, r.texts[i].Entities, nil
		row := newMessageRow(m, l, gtx.Now)
		row.news = true
		rows[m.Key.MessageID] = newsTranslatedRow{message: m, row: row}
	}
	if len(rows) == 0 {
		a.toast.Show(l.T("translate.failed"))
		return
	}
	t.language, t.rows, t.shown = r.language, rows, true
}

// translationNote is the line under a translated post's text.
func (post *newsPost) translationNote(l localization.Catalog) string {
	switch {
	case post.translation.loading:
		return l.T("news.translating")
	case post.translationShown(l.Language()):
		return l.T("translate.to")
	}
	return ""
}
