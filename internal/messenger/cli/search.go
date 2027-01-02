// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"errors"
	"slices"
	"strings"
	"time"
	"unicode"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// The search of all of Telegram, which "//" opens where "/" looks among the
// chats of the list: the chats with the name, the public ones too, and under
// them the messages with the words. The store does it (model.Searcher), and
// without a connection it is of what this computer has saved.

// entry is a line of the list: a chat, or a message found in it.
type entry struct {
	model.Chat
	// message is the one found, 0 for a chat, sent at date, and words are of
	// it, or in place of the last message of a chat that has none here.
	message model.MessageID
	date    time.Time
	words   string
}

func entriesOf(chats []model.Chat) []entry {
	out := make([]entry, len(chats))
	for i, c := range chats {
		out[i].Chat = c
	}
	return out
}

// globalSearch is the state of the search of all of Telegram.
type globalSearch struct {
	on      bool
	results model.SearchResults
	// saved is the text looked for in what this computer has, as there was no
	// connection for it.
	saved string
}

// startGlobal turns the search of the list into one of all of Telegram, and
// reports whether there is one.
func (a *App) startGlobal() bool {
	if _, ok := a.session.Store.(model.Searcher); !ok {
		return false
	}
	a.list.global = globalSearch{on: true}
	return true
}

// endGlobal leaves it, and what it still looks for.
func (a *App) endGlobal() {
	if !a.list.global.on {
		return
	}
	a.list.global = globalSearch{}
	if s, ok := a.session.Store.(model.Searcher); ok {
		s.Search(model.SearchQuery{Global: true})
	}
}

// retryGlobal has the next frame search again.
func (a *App) retryGlobal() {
	g := &a.list.global
	if s, ok := a.session.Store.(model.Searcher); ok && g.on && (g.saved != "" || g.results.Err != nil) {
		g.saved = ""
		// The same is not searched twice in a row.
		s.Search(model.SearchQuery{Global: true})
	}
}

// foundEverywhere is what the search has by now.
func (a *App) foundEverywhere(l localization.Catalog) []entry {
	s, g := a.session.Store.(model.Searcher), &a.list.global
	text := strings.TrimSpace(a.search.GetText())
	if g.saved != text {
		g.saved = ""
	}
	s.Search(model.SearchQuery{Text: text, Global: g.saved == ""})
	g.results = s.SearchResults()
	if text == "" {
		if recent, ok := a.session.Store.(model.RecentChats); ok {
			return entriesOf(recent.RecentChats())
		}
		return nil
	}
	if g.saved == "" && errors.Is(g.results.Err, model.ErrSearchOffline) {
		g.saved = text
		s.Search(model.SearchQuery{Text: text})
		g.results = s.SearchResults()
	}
	out := entriesOf(g.results.Chats)
	for i := range out {
		if c := &out[i]; c.Last.IsZero() && c.Members > 0 {
			c.words = l.Count(membersKey(c.Kind), c.Members, nil)
		}
	}
	for _, f := range g.results.Messages {
		out = append(out, entry{Chat: f.Chat, message: f.Message.Key.MessageID, date: f.Message.Date, words: a.foundWords(f, text, l)})
	}
	if g.results.More && !g.results.Loading && a.list.top+a.list.rows/listRow+5 >= len(out) {
		s.SearchMore()
	}
	return out
}

// membersKey is the text of how many are in a chat of a kind.
func membersKey(kind model.ChatKind) string {
	if kind == model.KindChannel {
		return "status.subscribers"
	}
	return "status.members"
}

// foundWords is a line of a message found: who wrote it, unless the chat is
// theirs, its media, and its words about those looked for.
func (a *App) foundWords(f model.FoundMessage, query string, l localization.Catalog) string {
	m, who := f.Message, ""
	switch {
	case m.Outgoing && !m.Post:
		who = l.T("history.you") + ": "
	case m.SenderName != "" && f.Chat.Kind != model.KindUser && !m.Post:
		who = terminal.CleanLine(m.SenderName) + ": "
	}
	if media := a.mediaLine(m, l); media != "" {
		who += media + " "
	}
	words := a.oneLine(m.Text, m.Entities)
	// The mark of the line, and a space at its end.
	return who + about(words, query, a.list.width-2-terminal.Width(who))
}

// about is text from a little before query, which would not be seen in w cells
// from its start.
func about(text, query string, w int) string {
	fold := func(s string) []rune {
		return []rune(strings.Map(func(r rune) rune {
			if r = unicode.ToLower(r); r == 'ё' {
				return 'е'
			}
			return r
		}, s))
	}
	runes, folded := []rune(text), fold(text)
	for _, words := range append([]string{query}, strings.Fields(query)...) {
		looked := fold(words)
		at := indexRunes(folded, looked)
		if at < 0 || len(looked) == 0 {
			continue
		}
		if terminal.Width(string(runes[:at+len(looked)])) < w {
			return text
		}
		from := max(at-max(w/4, 0), 0)
		// From the start of a word, when one is there before it.
		if space := slices.Index(runes[from:at], ' '); space >= 0 {
			from += space + 1
		}
		if from == 0 {
			return text
		}
		return "…" + string(runes[from:])
	}
	return text
}

func indexRunes(in, what []rune) int {
	for i := 0; i+len(what) <= len(in); i++ {
		if slices.Equal(in[i:i+len(what)], what) {
			return i
		}
	}
	return -1
}

// searchStatus is what is to be told of the search under the list, "" for the
// keys alone.
func (a *App) searchStatus(l localization.Catalog) string {
	g := a.list.global
	switch {
	case g.results.Loading:
		return l.T("history.loading")
	case g.results.Err != nil:
		return l.T("search.failed") + ": " + g.results.Err.Error() + " · Ctrl+R"
	case g.saved != "":
		return l.T("cli.search_saved") + " · Ctrl+R"
	}
	return ""
}

// openEntry opens a chat of the list, at the message when one was found.
func (a *App) openEntry(e entry) {
	if recent, ok := a.session.Store.(model.RecentChats); ok && a.list.global.on {
		recent.BumpRecentChat(e.Chat)
	}
	if e.message == 0 {
		a.openChat(e.Chat)
		return
	}
	a.openAt(e.Chat, e.message)
}

// openAt opens c at message id, which is loaded around when it is not there.
func (a *App) openAt(c model.Chat, id model.MessageID) {
	loaded := false
	if a.chat != nil && a.chat.chat.ID == c.ID {
		_, loaded = a.chat.part(id)
	}
	if r, ok := a.session.Store.(model.MessageRevealer); ok && !loaded {
		r.Reveal(c.ID, id)
	}
	if a.openChat(c); a.chat != nil && a.chat.chat.ID == c.ID {
		a.chat.restored, a.chat.target = false, id
	}
}

// reach goes to the message the chat was opened for, chosen and with some of
// what is before it, and reports whether it is still awaited.
func (v *chatView) reach() (waits bool) {
	at := slices.IndexFunc(v.messages, func(m model.Message) bool { return partOf(m, v.target) >= 0 })
	if at < 0 {
		if v.history.LoadingOlder || v.history.LoadingNewer {
			v.bottom, v.below = lastID(v.messages[len(v.messages)-1]), 0
			return true
		}
		// It is no more, or the filters hide it: the history opens where the
		// store says.
		v.target = 0
		return false
	}
	v.pick(v.target)
	if v.unread {
		v.selected, v.unread = 0, false
	}
	v.target, v.restored = 0, true
	v.showFrom(at)
	for _, s := range v.visible() {
		if above := v.h/3 - s.start; s.index == at && above > 0 {
			v.scroll(-above)
			break
		}
	}
	if isAlbum(v.messages[at]) {
		v.showStop(at)
	}
	return false
}

// byHand is told as the history is moved: it no more waits for where it was to
// open.
func (v *chatView) byHand() {
	if len(v.messages) > 0 {
		v.restored, v.target = true, 0
	}
}
