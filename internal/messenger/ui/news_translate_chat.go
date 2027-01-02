// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"maps"
	"slices"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// A channel opened from a post of For You goes on translated while the
// feed's translation is on, for the session, as in Telegram Desktop 7.6
// (History::startNewsTranslation) and Telegram for Android: into the feed's
// language and by its list of those not translated, from the first message
// in another one. What the user chose for the channel stands.

// newsChat is the translation a channel has from the feed.
type newsChat struct {
	to   string
	skip []string
	// texts are the translations the feed had already, langs the languages
	// told there.
	texts map[model.MessageID]model.TranslatedText
	langs map[model.MessageID]string
}

// newsTranslationAllowed tells whether the account may have For You's posts
// translated.
func newsTranslationAllowed(a *App) bool {
	tr, ok := a.store.(model.NewsTranslator)
	if !ok {
		return false
	}
	posts, _ := tr.NewsTranslationAccess()
	return posts || a.translate.device()
}

// continueTranslation has the post's channel go on translated, or not, as it
// is opened from the feed.
func (p *newsPage) continueTranslation(a *App, post *newsPost) {
	tr, ok := a.store.(model.NewsTranslator)
	if !ok || p.searching || p.tab != model.NewsForYou {
		return
	}
	_, allowed := tr.NewsTranslationAccess()
	s, ok := newsSettingsOf(a)
	chat := post.channel.ID
	if allowed = allowed || a.translate.device(); !ok || !allowed || s.TranslateTo == "" {
		delete(a.history.fromNews, chat)
		return
	}
	t := &post.translation
	if t.original {
		return // The user asked for the original.
	}
	n := &newsChat{to: s.TranslateTo, skip: slices.Clone(s.DoNotTranslate), texts: map[model.MessageID]model.TranslatedText{}, langs: map[model.MessageID]string{}}
	if old := a.history.fromNews[chat]; old != nil && old.to == n.to {
		maps.Copy(n.texts, old.texts)
		maps.Copy(n.langs, old.langs)
	}
	for _, m := range post.messages {
		id := m.Key.MessageID
		if m.Text == "" || post.langState != newsLangKnown || post.lang == "" {
			continue
		}
		n.langs[id] = post.lang
		if row, ok := t.rows[id]; ok && t.language == n.to && !slices.Contains(n.skip, post.lang) {
			n.texts[id] = model.TranslatedText{Text: row.message.Text, Entities: row.message.Entities}
		}
	}
	if a.history.fromNews == nil {
		a.history.fromNews = map[int64]*newsChat{}
	}
	a.history.fromNews[chat] = n
}

// newsChat is the open chat's translation from the feed, nil for none, or
// while the user has the chat's translation hidden.
func (p *chatPage) newsChat() *newsChat {
	if t := &p.chatTr; t.chat == p.chat && t.hidden {
		return nil
	}
	return p.fromNews[p.chat]
}

// takeNewsChat takes up, in the chat's translation, what the feed has for it,
// or lets go of it.
func (p *chatPage) takeNewsChat(l localization.Catalog) {
	t, n := &p.chatTr, p.newsChat()
	if t.news == n {
		return
	}
	t.news = n
	p.revision = 0
	if n == nil {
		return
	}
	if t.langs == nil {
		t.langs = map[model.MessageID]string{}
	}
	maps.Copy(t.langs, n.langs)
	if p.translateTo(l) != n.to {
		return
	}
	if t.to != n.to || t.texts == nil {
		t.to, t.texts, t.failed = n.to, map[model.MessageID]model.TranslatedText{}, nil
	}
	maps.Copy(t.texts, n.texts)
}

// chatSkip are the languages the open chat's messages are not translated
// from.
func (p *chatPage) chatSkip(l localization.Catalog) []string {
	if n := p.newsChat(); n != nil {
		return append(slices.Clone(n.skip), n.to)
	}
	return settingrules.TranslateSkip(p.translationPrefs(), l)
}
