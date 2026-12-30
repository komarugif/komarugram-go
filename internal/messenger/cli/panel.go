// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"slices"
	"strings"
	"unicode"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// The panel of commands is over whatever is shown, by F1: a field, and under it
// what the client can do, the accounts, and every row of the settings, as far as
// they have what is written. The settings are asked for theirs, by the pages
// that show them (row.page): nothing is listed twice, and what a page would ask
// Telegram or the disk for as it opens is not asked for here (App.asleep).

// panel is the panel while it is open.
type panel struct {
	// settings is the first page of the settings, made once there is an
	// account.
	settings *branch
	// at is the offer chosen, by its place, and id by what it is: offers come
	// and go as the settings change. top is the first one shown.
	at, top int
	id      string
}

// branch is a page of the settings the panel offers the rows of, with the pages
// they lead to, by their texts.
type branch struct {
	page *page
	next map[string]*branch
}

// offer is a line of the panel.
type offer struct {
	text, value string
	mark        mark
	// where is what it is of, beside it, and find what a search looks in.
	where, find string
	// act does it. One that stays is a setting changed right here, with the
	// panel open, and steps has ← and → do it too.
	act          func(dir int) error
	stays, steps bool
	opens, alert bool
}

// way is a page on the way to a row of the settings: the row that leads to it,
// of the page before, and what makes it.
type way struct {
	at   int
	text string
	page func() *page
}

// openPanel shows the panel, or closes it.
func (a *App) openPanel() {
	if a.panel != nil {
		a.panel = nil
		return
	}
	a.panel = new(panel)
	a.panelView.field.SetText("")
}

// offers are the lines of the panel for what is written.
func (a *App) offers(l localization.Catalog) []offer {
	all := a.commands(l)
	if a.session != nil && !a.locked {
		p := a.panel
		if p.settings == nil {
			p.settings = a.branchOf(a.settingsPage)
		}
		all = append(all, a.settingOffers(l, p.settings, nil, []string{l.T("settings.title")})...)
	}
	return matching(all, a.panelView.field.GetText())
}

// commands are what the client does, and the accounts.
func (a *App) commands(l localization.Catalog) []offer {
	// command closes the panel, and does it.
	command := func(text string, act func()) offer {
		return offer{text: text, find: text, act: func(int) error { a.panel = nil; act(); return nil }}
	}
	var out []offer
	if !a.locked {
		if _, ok := storeAs[model.Searcher](a); ok {
			out = append(out, command(l.T("cli.panel_search"), func() {
				a.leaveFor(screenChats)
				a.leaveChat()
				a.endSearch()
				a.list.searching = true
				a.startGlobal()
			}))
		}
		if a.session != nil {
			out = append(out, command(l.T("settings.title"), func() { a.leaveFor(screenSettings) }))
		}
		out = append(out, command(l.T("cli.accounts"), func() { a.leaveFor(screenAccounts) }))
	}
	out = append(out, command(l.T("cli.panel_help"), func() { a.help = true }), command(l.T("cli.panel_quit"), a.stop))
	if a.locked {
		return out
	}
	for _, r := range a.accountsPage().rows(l) {
		o := command(terminal.CleanLine(r.text), func() {
			a.leaveFor(screenAccounts)
			r.act(1)
		})
		o.mark, o.where = r.mark, l.T("cli.accounts")
		o.find += " " + o.where
		out = append(out, o)
	}
	return out
}

// leaveFor shows a section from its start.
func (a *App) leaveFor(s screen) {
	a.help, a.screen = false, s
	a.settings.reset()
	a.accounts.reset()
}

// leaveChat has the keys go to the list, with nothing open over the chat.
func (a *App) leaveChat() {
	a.inChat, a.shown, a.set, a.dialog = false, nil, nil, nil
}

// branchOf makes a page for its rows alone.
func (a *App) branchOf(of func() *page) *branch {
	a.asleep = true
	defer func() { a.asleep = false }()
	return &branch{page: of(), next: map[string]*branch{}}
}

// settingOffers are the rows of the page of b and of those under it, which are
// reached by to and called names.
func (a *App) settingOffers(l localization.Catalog, b *branch, to []way, names []string) []offer {
	rows, awake := b.page.rows(l), true
	if b.page.finds != nil {
		rows, awake = b.page.finds(l), false
	}
	var out []offer
	group := ""
	for i, r := range rows {
		if r.words {
			continue
		}
		if r.act == nil {
			group = terminal.CleanLine(r.text)
			continue
		}
		o := offer{text: terminal.CleanLine(r.text), value: terminal.CleanLine(r.value), mark: r.mark, steps: r.steps, opens: r.opens, alert: r.alert}
		if r.waits {
			o.value = ""
		}
		where := names
		if group != "" && group != names[len(names)-1] {
			where = append(slices.Clone(names), group)
		}
		o.find = o.text + " " + strings.Join(where, " ") + " " + r.also
		if o.where = where[0]; len(where) > 1 {
			// That it is of the settings, the page tells.
			o.where = strings.Join(where[1:], " › ")
		}
		if awake && (r.steps || r.mark != noMark) {
			o.act, o.stays = r.act, true
		} else {
			// What cannot be taken back, and what is not here to be done, is
			// only gone to.
			o.act = func(int) error { return a.goToRow(to, i, r.text, awake && !r.alert) }
		}
		out = append(out, o)
		if r.page == nil {
			continue
		}
		next := b.next[r.text]
		if next == nil {
			next = a.branchOf(r.page)
			b.next[r.text] = next
		}
		out = append(out, a.settingOffers(l, next, append(slices.Clone(to), way{i, r.text, r.page}), append(slices.Clone(names), o.text))...)
	}
	return out
}

// goToRow opens the settings at a row, the i-th of the page to leads to, and
// with act does what it is for.
func (a *App) goToRow(to []way, i int, text string, act bool) error {
	a.panel = nil
	a.leaveFor(screenSettings)
	m := a.settings
	for _, w := range to {
		m.top().chosen, m.top().text = w.at, w.text
		m.open(w.page())
	}
	p := m.top()
	p.chosen, p.text = i, text
	// The table has another page's row, or this one's before.
	m.shown = nil
	if !act {
		return nil
	}
	rows := p.rows(a.catalog())
	if i >= len(rows) || rows[i].text != text {
		i = slices.IndexFunc(rows, func(r row) bool { return r.text == text && r.act != nil })
	}
	if i < 0 || rows[i].act == nil {
		return nil
	}
	return rows[i].act(1)
}

// folded is text as the panel compares it: "ё" is written as "е" too, and so
// is "э", as in "кэш".
func folded(text string) string {
	return strings.Map(func(r rune) rune {
		if r = unicode.ToLower(r); r == 'ё' || r == 'э' {
			return 'е'
		}
		return r
	}, text)
}

// matching are the offers that have every word of a text, those that say it
// themselves before those of a page or a group that does.
func matching(all []offer, text string) []offer {
	text = strings.Join(strings.Fields(folded(text)), " ")
	if text == "" {
		return all
	}
	words := strings.Fields(text)
	has := func(in string) bool {
		return !slices.ContainsFunc(words, func(w string) bool { return !strings.Contains(in, w) })
	}
	const ranks = 7
	var found [ranks][]offer
	for _, o := range all {
		if !has(folded(o.find)) {
			continue
		}
		own, rank := folded(o.text), ranks-1
		switch {
		case own == text:
			rank = 0
		case strings.HasPrefix(own, text):
			rank = 1
		case strings.Contains(" "+own, " "+text):
			rank = 2
		case strings.Contains(own, text):
			rank = 3
		case has(own):
			rank = 4
		case slices.ContainsFunc(words, func(w string) bool { return strings.Contains(own, w) }):
			rank = 5
		}
		found[rank] = append(found[rank], o)
	}
	return slices.Concat(found[:]...)
}

// panelView draws the panel, and takes its keys.
type panelView struct {
	a     *App
	frame *tview.Box
	field *tview.InputField
	// offers are those of the frame drawn, and list where its lines are, the
	// first of them panel.top.
	offers []offer
	list   image.Rectangle
}

func newPanelView(a *App) *panelView {
	p := &panelView{a: a, frame: tview.NewBox().SetBorder(true), field: tview.NewInputField()}
	p.field.SetLabel("> ").SetLabelStyle(accent.Bold(true)).SetFieldStyle(plain).SetPlaceholderStyle(dim)
	p.field.SetChangedFunc(func(string) {
		if a.panel != nil {
			a.panel.at, a.panel.top, a.panel.id = 0, 0, ""
		}
	})
	p.field.SetInputCapture(p.key)
	return p
}

// key takes the keys that are not of the field.
func (p *panelView) key(k *tcell.EventKey) *tcell.EventKey {
	rows := max(p.list.Dy(), 1)
	switch k.Key() {
	case tcell.KeyEscape:
		p.a.panel = nil
	case tcell.KeyUp, tcell.KeyBacktab:
		p.move(-1)
	case tcell.KeyDown, tcell.KeyTab:
		p.move(1)
	case tcell.KeyPgUp:
		p.move(-rows)
	case tcell.KeyPgDn:
		p.move(rows)
	case tcell.KeyEnter:
		p.press(1)
	case tcell.KeyLeft, tcell.KeyRight:
		if o, ok := p.chosen(); !ok || !o.steps {
			return k
		}
		dir := 1
		if k.Key() == tcell.KeyLeft {
			dir = -1
		}
		p.press(dir)
	default:
		return k
	}
	return nil
}

// refresh finds the offers again, and the one chosen among them.
func (p *panelView) refresh() {
	n := p.a.panel
	p.offers = p.a.offers(p.a.catalog())
	if n.id != "" {
		if i := slices.IndexFunc(p.offers, func(o offer) bool { return o.id() == n.id }); i >= 0 {
			n.at = i
		}
	}
	n.at = max(min(n.at, len(p.offers)-1), 0)
	if o, ok := p.chosen(); ok {
		n.id = o.id()
	}
}

// id tells an offer from the others.
func (o offer) id() string { return o.where + "\n" + o.text }

func (p *panelView) chosen() (offer, bool) {
	if n := p.a.panel; n != nil && n.at < len(p.offers) {
		return p.offers[n.at], true
	}
	return offer{}, false
}

func (p *panelView) move(by int) {
	p.refresh()
	n := p.a.panel
	n.at = max(min(n.at+by, len(p.offers)-1), 0)
	n.id = ""
	if o, ok := p.chosen(); ok {
		n.id = o.id()
	}
}

// press does what is chosen.
func (p *panelView) press(dir int) {
	// What is written may be newer than the frame.
	p.refresh()
	if o, ok := p.chosen(); ok {
		p.a.settings.done(o.act(dir))
	}
}

// mouse takes a click on a line, or beside the panel, which closes it; and the
// wheel, which chooses the line above or below.
func (p *panelView) mouse(x, y int, click bool, wheel int) {
	switch at := image.Pt(x, y); {
	case wheel != 0:
		p.move(wheel)
	case !click:
	case at.In(p.list):
		if i := p.a.panel.top + y - p.list.Min.Y; i < len(p.offers) {
			p.a.panel.at, p.a.panel.id = i, p.offers[i].id()
			p.press(1)
		}
	case !p.frame.InRect(x, y):
		p.a.panel = nil
	}
}

// The most cells the panel takes, and lines of it.
const (
	panelWidth, panelRows = 90, 14
)

// draw draws the panel in an area of the screen.
func (p *panelView) draw(screen tcell.Screen, area image.Rectangle) {
	n, l := p.a.panel, p.a.catalog()
	p.refresh()
	rows := min(max(len(p.offers), 1), panelRows, area.Dy()-3)
	w := min(area.Dx()-2, panelWidth)
	if rows < 1 || w < 10 {
		return
	}
	left := area.Min.X + (area.Dx()-w)/2
	p.frame.SetRect(left, area.Min.Y, w, rows+3)
	p.frame.Draw(screen)
	p.field.SetPlaceholder(terminal.Cut(l.T("cli.panel_about"), w-5))
	p.field.SetRect(left+2, area.Min.Y+1, w-4, 1)
	p.field.Draw(screen)
	p.list = image.Rect(left+1, area.Min.Y+2, left+w-1, area.Min.Y+2+rows)
	if len(p.offers) == 0 {
		put(screen, p.list.Min.X, p.list.Min.Y, p.list.Dx(), styled(" "+l.T("chat.not_found"), dim), plain)
		return
	}
	n.top = max(min(n.top, n.at, len(p.offers)-rows), n.at-rows+1)
	for i, o := range p.offers[n.top : n.top+rows] {
		put(screen, p.list.Min.X, p.list.Min.Y+i, p.list.Dx(), o.line(p.list.Dx(), n.top+i == n.at), plain)
	}
}

// line is o in w cells.
func (o offer) line(w int, chosen bool) line {
	style, beside := plain, dim
	if o.alert {
		style = failure
	}
	if chosen {
		style, beside = inverse, inverse
	}
	text := marks[o.mark] + o.text
	if o.value != "" {
		text += ": " + o.value
	}
	if o.opens {
		text += " ›"
	}
	// What it is of gives way to it.
	text = terminal.Cut(text, w-2)
	where := ""
	if room := w - 2 - terminal.Width(text) - 2; room >= 8 {
		where = terminal.Cut(o.where, room)
	}
	pad := w - 2 - terminal.Width(text) - terminal.Width(where)
	return line{{" " + text + repeat(" ", pad), style}, {where + " ", beside}}
}
