// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"log"
	"slices"
	"strings"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
)

// page is a page of a menu. What it has is asked for each frame, so rows
// neither waits nor starts anything: what a page needs of Telegram or of the
// disk is asked for as it opens (request).
type page struct {
	title func(l localization.Catalog) string
	// note, if set, is said beside the title.
	note func(l localization.Catalog) string
	rows func(l localization.Catalog) []row
	// filtered has a field over the rows, which takes the letters: query is
	// what is written in it, in lower case.
	filtered bool
	query    string
	// finds, if set, are the rows the panel of commands offers in place of
	// rows, of a page that has them only once it has loaded.
	finds func(l localization.Catalog) []row
	// leave, if set, is called once the page is closed.
	leave func()
	// failed, if set, is told that what the page asked for did not come, so
	// that it can ask again.
	failed func()

	// chosen is the row chosen, -1 before there is one, by its text too: rows
	// come and go. offset is how far the page is scrolled.
	chosen int
	text   string
	offset int
}

// mark is a box or a radio button before a row.
type mark uint8

const (
	noMark mark = iota
	boxOff
	boxOn
	radioOff
	radioOn
)

var marks = [...]string{noMark: "", boxOff: "[ ] ", boxOn: "[x] ", radioOff: "( ) ", radioOn: "(•) "}

func box(on bool) mark {
	if on {
		return boxOn
	}
	return boxOff
}

func radio(on bool) mark {
	if on {
		return radioOn
	}
	return radioOff
}

// row is a line of a page: a title of a group of them, words, or something to
// change or do.
type row struct {
	text string
	// value is what a choice is set to, or says more of the row.
	value string
	mark  mark
	// act does the row's action: dir is 1 for the next value and -1 for the
	// one before. It is nil for a title and for words.
	act func(dir int) error
	// steps has ← and → change the row, and opens tells that it leads to
	// another page. move, if set, is what ← and → do in place of act.
	steps, opens bool
	move         func(dir int) error
	// words are a text between the rows, which wraps, and alert has them, or
	// an action, in the color of what is wrong or cannot be undone.
	words, alert bool
	// page makes the page an action leads to, for the panel of commands to
	// offer its rows too: nil for one with nothing to offer, as it is of what
	// Telegram tells. waits is set while the value is yet to be known.
	// also is what else the row is found by.
	page  func() *page
	waits bool
	also  string
}

// The kinds of rows. Texts are given as they are to be shown.

func heading(text string) row { return row{text: text} }

func words(text string) row { return row{text: text, words: true} }

func warn(text string) row { return row{text: text, words: true, alert: true} }

func toggle(text string, on bool, set func(on bool) error) row {
	return row{text: text, mark: box(on), steps: true, act: func(int) error { return set(!on) }}
}

func do(text string, act func()) row {
	return row{text: text, act: func(int) error { act(); return nil }}
}

func leads(text, value string, open func()) row {
	r := do(text, open)
	r.value, r.opens = value, true
	return r
}

// section is leads to a page of the settings whose rows the panel of commands
// offers too.
func (a *App) section(text, value string, of func() *page) row {
	r := leads(text, value, func() { a.settings.open(of()) })
	r.page = of
	return r
}

// step is a choice of one of n values, at the one chosen, which ← and → go
// through.
func step(text, value string, at, n int, set func(i int) error) row {
	return row{text: text, value: value, steps: true, act: func(dir int) error { return set((at + dir + n) % n) }}
}

func titled(key string) func(localization.Catalog) string {
	return func(l localization.Catalog) string { return l.T(key) }
}

func named(text string) func(localization.Catalog) string {
	return func(localization.Catalog) string { return text }
}

// open shows p over the page shown.
func (m *menu) open(p *page) {
	p.chosen = -1
	m.pages = append(m.pages, p)
}

// top is the page shown.
func (m *menu) top() *page { return m.pages[len(m.pages)-1] }

// shows reports whether p is among the pages open.
func (m *menu) shows(p *page) bool { return slices.Contains(m.pages, p) }

// back closes the page shown, and reports false for the first one, which
// stays.
func (m *menu) back() bool {
	if len(m.pages) == 1 {
		return false
	}
	p := m.top()
	m.pages = m.pages[:len(m.pages)-1]
	if p.leave != nil {
		p.leave()
	}
	return true
}

// closePage closes p and what is over it.
func (m *menu) closePage(p *page) {
	for m.shows(p) && m.back() {
	}
}

// reset goes back to the first page.
func (m *menu) reset() {
	m.asking = nil
	for m.back() {
	}
	p := m.top()
	p.chosen, p.offset = -1, 0
}

// question is a text asked for under the rows.
type question struct {
	label, text string
	// hint is said over the field, and secret hides what is written.
	hint   string
	secret bool
	// done takes the text, and returns what is wrong with it, "" for nothing.
	done func(text string) (problem string)
}

func (m *menu) ask(q question) {
	m.asking, m.problem = &q, ""
	m.answer.SetText(q.text)
	mask := rune(0)
	if q.secret {
		mask = '*'
	}
	m.answer.SetMaskCharacter(mask)
}

// answered takes what is written, and closes the question unless something is
// wrong with it.
func (m *menu) answered() {
	q := m.asking
	m.asking = nil
	if problem := q.done(m.answer.GetText()); problem != "" {
		m.asking, m.problem = q, problem
		return
	}
	if m.asking == nil {
		m.answer.SetText("")
	}
}

// requestTime is how long the store may take to answer.
const requestTime = 30 * time.Second

// request does work aside, and then done, with how it ended.
func (a *App) request(what string, work func(ctx context.Context) error, done func(err error)) {
	if !a.asleep {
		a.requestThen(a.later, what, work, done)
	}
}

// sync is request for what the store told of a change in.
func (a *App) sync(what string, work func(ctx context.Context) error, done func(err error)) {
	a.requestThen(a.synced, what, work, done)
}

func (a *App) requestThen(then func(func()), what string, work func(ctx context.Context) error, done func(err error)) {
	doThen(then, what, func(err error) { done(err) }, func() func() {
		ctx, cancel := context.WithTimeout(a.ctx, requestTime)
		defer cancel()
		err := work(ctx)
		if err != nil {
			log.Printf("%s: %v", what, err)
		}
		return func() { done(err) }
	})
}

// aside is request for work that tells nothing of its end.
func (a *App) aside(what string, work func()) {
	a.request(what, func(context.Context) error { work(); return nil }, func(error) {})
}

// long is request for work without an end in sight, which the page p stops as
// it closes. progress may be called from any goroutine.
func (a *App) long(what string, p *page, work func(ctx context.Context, progress func()) func()) {
	ctx, cancel := context.WithCancel(a.ctx)
	leave := p.leave
	p.leave = func() {
		cancel()
		if leave != nil {
			leave()
		}
	}
	go func() {
		defer cancel()
		var after func()
		defer func() {
			if after != nil {
				a.later(after)
			}
		}()
		defer crash.Recover(what, func(e *crash.Panic) {
			after = func() {
				a.tell(settingrules.ErrorText(e))
				a.settings.closePage(p)
			}
		})
		after = work(ctx, a.Changed)
	}()
}

// choose opens a page that sets one of options, texts that notes tell of.
func (a *App) choose(title string, options []string, at int, notes []string, set func(i int) error) {
	p := &page{title: named(title)}
	p.rows = func(localization.Catalog) []row {
		var out []row
		for i, text := range options {
			out = append(out, row{text: text, mark: radio(i == at), act: func(int) error {
				if err := set(i); err != nil {
					return err
				}
				a.settings.closePage(p)
				return nil
			}})
		}
		for _, note := range notes {
			out = append(out, words(note))
		}
		return out
	}
	a.settings.open(p)
	p.chosen = max(at, 0)
}

// confirm asks before act, which cannot be taken back: Cancel is what is
// chosen at first.
func (a *App) confirm(title string, notes []string, action string, act func()) *page {
	p := &page{title: named(title)}
	p.rows = func(l localization.Catalog) []row {
		var out []row
		for _, note := range notes {
			out = append(out, words(note))
		}
		return append(out, a.cancelRow(l, p), row{text: action, alert: true, act: func(int) error {
			a.settings.closePage(p)
			act()
			return nil
		}})
	}
	a.settings.open(p)
	return p
}

func (a *App) cancelRow(l localization.Catalog, p *page) row {
	return do(l.T("account.cancel"), func() { a.settings.closePage(p) })
}

// peer is a chat a page of them offers.
type peer struct {
	model.Chat
	// name is its title, and find what a search looks in.
	name, find string
}

// peers are chats as a page offers them, each once and without the
// communities; keep has only those it reports true for.
func (a *App) peers(l localization.Catalog, keep func(model.Chat) bool, lists ...[]model.Chat) []peer {
	names, _ := storeAs[model.UsernameSource](a)
	known := map[int64]bool{}
	var out []peer
	for _, chats := range lists {
		for _, c := range chats {
			if c.ID == 0 || known[c.ID] || c.Kind == model.KindCommunity || keep != nil && !keep(c) {
				continue
			}
			known[c.ID] = true
			p := peer{Chat: c, name: terminal.CleanLine(l.ChatTitle(c))}
			p.find = strings.ToLower(p.name)
			if names != nil {
				p.find += " @" + strings.ToLower(names.Username(c.ID))
			}
			out = append(out, p)
		}
	}
	return out
}

// dialogs are the chats of the account, those of the archive too.
func (a *App) dialogs() []model.Chat {
	if a.session == nil {
		return nil
	}
	return model.DialogsOf(a.session.Store)
}

// found are the rows for the peers the page's search leaves.
func (p *page) found(l localization.Catalog, peers []peer, of func(peer) row) []row {
	var out []row
	for _, c := range peers {
		if strings.Contains(c.find, p.query) {
			out = append(out, of(c))
		}
	}
	if len(out) == 0 {
		out = append(out, words(l.T("chat.not_found")))
	}
	return out
}

// shownStore is where what the open chat shows comes from: the account's store,
// or that of a secret chat or of the messages sent later.
func (a *App) shownStore() Store {
	if a.chat != nil && a.chat.source != nil {
		return a.chat.source
	}
	return a.session.Store
}

// writtenStore is what takes the messages written in the open chat.
func (a *App) writtenStore() Store {
	if a.chat != nil && a.chat.private != nil {
		return a.chat.private
	}
	return a.session.Store
}

// writtenAs is writtenStore as T, false where it is none.
func writtenAs[T any](a *App) (T, bool) {
	if a.session == nil {
		var none T
		return none, false
	}
	s, ok := a.writtenStore().(T)
	return s, ok
}

// permissions are what may be sent to the open chat.
func (a *App) permissions() model.SendPermissions {
	return model.SendPermissionsOf(a.writtenStore(), a.chat.chat.ID)
}

// storeAs is the open account's store as T, false when there is no account or
// its store is none.
func storeAs[T any](a *App) (T, bool) {
	if a.session == nil {
		var none T
		return none, false
	}
	s, ok := a.session.Store.(T)
	return s, ok
}
