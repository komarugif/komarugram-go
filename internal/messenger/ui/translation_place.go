// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"log"
	"maps"
	"slices"
	"sync"
	"time"
	"unicode/utf16"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/messenger/translation"
)

// A message is translated where it is. While its translation is on its way the
// message's own text is fainter; one made on the device goes over it from its
// beginning, word by word, and takes its place, so that the bubble keeps about its
// height. A message's menu translates it, and shows its original again.

// liveTranslationEvery is how often a text being translated changes: each time the
// history is laid out.
const liveTranslationEvery = 100 * time.Millisecond

// faintText is how much shows of a text that is not translated yet.
const faintText = .55

// liveTranslations are the translations on their way, which the goroutines that make
// them tell of, and the frames show.
type liveTranslations struct {
	invalidate func()

	mu    sync.Mutex
	texts map[model.MessageKey]translation.Coming
	seq   int
	told  time.Time
}

// begin shows the texts of messages waiting for their translation.
func (v *liveTranslations) begin(messages ...model.Message) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.texts == nil {
		v.texts = map[model.MessageKey]translation.Coming{}
	}
	for _, m := range messages {
		v.texts[m.Key] = translation.Coming{TranslatedText: model.TranslatedText{Text: m.Text, Entities: m.Entities}}
	}
	v.seq++
}

// tell shows how far a translation has come. What comes too soon after the last is
// left for the next.
func (v *liveTranslations) tell(key model.MessageKey, c translation.Coming) {
	v.mu.Lock()
	_, waited := v.texts[key]
	now := time.Now()
	if waited = waited && now.Sub(v.told) >= liveTranslationEvery; waited {
		v.texts[key], v.told = c, now
		v.seq++
	}
	v.mu.Unlock()
	if waited {
		v.invalidate()
	}
}

// end forgets translations that came, or will not.
func (v *liveTranslations) end(keys ...model.MessageKey) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for _, key := range keys {
		delete(v.texts, key)
	}
	v.seq++
}

// look gives what is on its way, and a number that changes with it.
func (v *liveTranslations) look() (map[model.MessageKey]translation.Coming, int) {
	v.mu.Lock()
	defer v.mu.Unlock()
	return maps.Clone(v.texts), v.seq
}

func (v *liveTranslations) changes() int {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.seq
}

// comingMessage is m with the translation on its way in place of its text. An article
// stays until the first word.
func comingMessage(m model.Message, c translation.Coming) model.Message {
	m.Translated = model.TranslationComing
	if c.Left > 0 {
		m.Rich = nil
	}
	m.Text, m.Entities = c.Text, slices.Clone(c.Entities)
	if all := len(utf16.Encode([]rune(c.Text))); c.Left < all {
		m.Entities = append(m.Entities, model.Entity{Kind: model.EntityUntranslated, Offset: c.Left, Length: all - c.Left})
	}
	m.ContentRevision = model.Revision(m)
	return m
}

// translatedMessage is m with its translation in place of its text.
func translatedMessage(m model.Message, t model.TranslatedText) model.Message {
	m.Text, m.Entities, m.Rich, m.Translated = t.Text, t.Entities, nil, model.TranslationShown
	m.ContentRevision = model.Revision(m)
	return m
}

// placedTranslation is what the user asked of a message from its menu.
type placedTranslation struct {
	// of is the message's own text: another, after an edit, has no translation.
	of string
	// original shows the message's own text, in a chat translated whole too.
	original bool
	text     model.TranslatedText
	done     bool
	cancel   context.CancelFunc
}

// placedAnswer is the translation of messages from their menu.
type placedAnswer struct {
	chat     int64
	messages []model.Message
	// asked are what was asked for, one a message: a message given up and
	// asked for again has another.
	asked []*placedTranslation
	texts []model.TranslatedText
	err   error
}

// shownTranslated tells whether m shows its translation, or one on its way.
func shownTranslated(m model.Message) bool {
	return slices.ContainsFunc(messageParts(m), func(m model.Message) bool { return m.Translated != 0 })
}

// untranslated is m, or a part of an album, as Telegram has it: what is done to a
// message is done to its own text.
func (p *chatPage) untranslated(m model.Message) model.Message {
	if own, ok := p.chatTr.own[m.Key.MessageID]; ok && m.Translated != 0 && own.Key == m.Key {
		return own
	}
	return m
}

// placeTo is the language a message is translated into from its menu: the chat's, the
// settings', or the interface's.
func (p *chatPage) placeTo(l localization.Catalog) string {
	if c, ok := p.chatChoice(); ok && c.To != "" {
		return c.To
	}
	if to := p.translationPrefs().To; to != "" {
		return to
	}
	return settingrules.DefaultTranslateTo(l, "")
}

// translateInPlace translates a message where it is, all of an album's texts with it,
// or shows its original again.
func (p *chatPage) translateInPlace(m model.Message, l localization.Catalog) {
	t := &p.chatTr
	if t.chat != p.chat {
		t.reset(p.chat)
	}
	if t.placed == nil {
		t.placed = map[model.MessageID]*placedTranslation{}
	}
	back := shownTranslated(m)
	var ask []model.Message
	for _, part := range messageParts(m) {
		id, own := part.Key.MessageID, p.untranslated(part)
		if own.Text == "" {
			continue
		}
		s := t.placed[id]
		switch {
		case back:
			if s == nil {
				s = &placedTranslation{of: own.Text}
				t.placed[id] = s
			}
			s.original = true
			if s.cancel != nil {
				s.cancel()
			}
			t.live.end(part.Key)
		case s != nil && s.of == own.Text && s.done:
			s.original = false
		case s != nil && s.of == own.Text && t.texts[id].Text != "":
			// The chat's translation has it.
			delete(t.placed, id)
		default:
			ask = append(ask, own)
		}
	}
	p.revision = 0
	p.invalidate()
	if len(ask) > 0 {
		p.askPlaced(ask, p.placeTo(l))
	}
}

func (p *chatPage) askPlaced(messages []model.Message, to string) {
	t := &p.chatTr
	if t.answers == nil {
		t.answers = make(chan placedAnswer, 8)
	}
	ctx, cancel := context.WithCancel(context.Background())
	asked := make([]*placedTranslation, len(messages))
	for i, m := range messages {
		asked[i] = &placedTranslation{of: m.Text, cancel: cancel}
		t.placed[m.Key.MessageID] = asked[i]
	}
	live := t.liveOf(p.invalidate)
	live.begin(messages...)
	work := p.placedWork(messages, to, live)
	chat, done, invalidate := p.chat, t.answers, p.invalidate
	go func() {
		defer cancel()
		finish := func(texts []model.TranslatedText, err error) {
			done <- placedAnswer{chat: chat, messages: messages, asked: asked, texts: texts, err: err}
			invalidate()
		}
		defer crash.Recover("translate message", func(err *crash.Panic) { finish(nil, err) })
		texts, err := work(ctx)
		finish(texts, err)
	}()
}

// placedWork is what translates messages: the device, or Telegram by their ids, or by
// their texts those it does not have as they are shown.
func (p *chatPage) placedWork(messages []model.Message, to string, live *liveTranslations) func(context.Context) ([]model.TranslatedText, error) {
	if p.translate.device() {
		tools, private := p.translate, p.secret != nil
		return func(ctx context.Context) ([]model.TranslatedText, error) {
			return tools.messages(ctx, messages, nil, to, private, live)
		}
	}
	chats, _ := p.source.(model.ChatTranslator)
	one, _ := p.source.(model.Translator)
	chat, ids := p.chat, make([]model.MessageID, len(messages))
	for i, m := range messages {
		ids[i] = m.Key.MessageID
		if ids[i] <= 0 || m.Local() {
			chats = nil
		}
	}
	return func(ctx context.Context) ([]model.TranslatedText, error) {
		ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		if chats != nil {
			return chats.TranslateMessages(ctx, chat, ids, to, false)
		}
		if one == nil {
			return nil, errors.New("nobody translates here")
		}
		out := make([]model.TranslatedText, len(messages))
		for i, m := range messages {
			id := m.Key.MessageID
			if m.Local() {
				// By its id Telegram translates the message as it is now.
				id = 0
			}
			text, err := one.Translate(ctx, chat, id, m.Text, to)
			if err != nil {
				return nil, err
			}
			out[i].Text = text
		}
		return out, nil
	}
}

// takePlaced takes an answer for messages translated from their menu.
func (p *chatPage) takePlaced(r placedAnswer, l localization.Catalog) {
	t := &p.chatTr
	if r.chat != t.chat {
		return
	}
	failed := r.err
	for i, m := range r.messages {
		s := t.placed[m.Key.MessageID]
		if s == nil || s != r.asked[i] || s.done || s.original {
			// Given up, and maybe asked for again.
			continue
		}
		t.live.end(m.Key)
		if r.err == nil && i < len(r.texts) && r.texts[i].Text != "" {
			s.text, s.done, s.cancel = r.texts[i], true, nil
			continue
		}
		delete(t.placed, m.Key.MessageID)
		if failed == nil {
			failed = errors.New("nothing translated")
		}
	}
	p.revision = 0
	var lacks translateLacks
	switch {
	case failed == nil, errors.Is(failed, context.Canceled):
	case errors.As(failed, &lacks):
		chat := r.chat
		p.translate.get.open(lacks.codes, func() {
			if p.chat == chat && t.chat == chat {
				p.askPlaced(r.messages, p.placeTo(l))
				p.revision = 0
			}
		})
	default:
		text := translateError(l, failed)
		if text == l.T("translate.failed") {
			log.Printf("translate: %v", failed)
		}
		p.toast.Show(text)
	}
}

// liveOf is what is on its way in the chat.
func (t *chatTranslation) liveOf(invalidate func()) *liveTranslations {
	if t.live == nil {
		t.live = &liveTranslations{invalidate: invalidate}
	}
	return t.live
}

// placeTranslation is m as the chat shows it: translated, being translated, or as it
// is; on tells that the chat is translated whole.
func (p *chatPage) placeTranslation(m model.Message, coming map[model.MessageKey]translation.Coming, on bool) (model.Message, bool) {
	t := &p.chatTr
	id := m.Key.MessageID
	s := t.placed[id]
	if s != nil && s.of != m.Text {
		// Edited since.
		if s.cancel != nil {
			s.cancel()
		}
		delete(t.placed, id)
		s = nil
	}
	if s != nil && s.original || m.Text == "" {
		return m, false
	}
	if c, ok := coming[m.Key]; ok && (s != nil || on) {
		return comingMessage(m, c), true
	}
	if s != nil && s.done {
		return translatedMessage(m, s.text), true
	}
	if tr := t.texts[id]; on && tr.Text != "" && translatableMessage(m) {
		return translatedMessage(m, tr), true
	}
	return m, false
}

// forgetPlaced drops the translations of messages that are gone: a secret chat's are
// not kept after them.
func (t *chatTranslation) forgetPlaced(messages []model.Message) {
	for id, s := range t.placed {
		if slices.ContainsFunc(messages, func(m model.Message) bool { return m.Key.MessageID == id }) {
			continue
		}
		if s.cancel != nil {
			s.cancel()
		}
		delete(t.placed, id)
	}
}

// stopPlaced ends what was asked for from messages' menus, as the page closes or
// shows another chat.
func (t *chatTranslation) stopPlaced() {
	for _, s := range t.placed {
		if s.cancel != nil {
			s.cancel()
		}
	}
}
