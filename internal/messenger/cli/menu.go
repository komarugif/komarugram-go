// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"log"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
)

// menu is pages of rows, one over another: a table under a title, with a field
// that searches the rows over it, and one that asks for a text under it.
type menu struct {
	*tview.Flex
	a     *App
	table *tview.Table
	pages []*page
	// shown is the page in the table, rows are what it has, and of tells whose
	// each row of the table is: a long one takes several.
	shown *page
	rows  []row
	of    []int

	name   line
	filter *tview.InputField
	// asking is the question asked, problem what is wrong with its answer, and
	// told both of them as they are shown.
	asking  *question
	problem string
	told    []line
	above   *bar
	answer  *tview.InputField
}

func (a *App) newMenu(first *page) *menu {
	m := &menu{Flex: tview.NewFlex().SetDirection(tview.FlexRow), a: a, table: tview.NewTable().SetSelectable(true, false).SetSelectedStyle(inverse)}
	m.open(first)
	title := newBar(plain, func(int) []line { return []line{m.name} })
	m.filter = tview.NewInputField().SetLabel(" / ").SetLabelStyle(bold).SetFieldStyle(bold)
	m.filter.SetChangedFunc(func(text string) { m.search(text) })
	m.filter.SetInputCapture(func(k *tcell.EventKey) *tcell.EventKey {
		switch k.Key() {
		case tcell.KeyUp, tcell.KeyDown, tcell.KeyPgUp, tcell.KeyPgDn, tcell.KeyEnter, tcell.KeyEscape, tcell.KeyTab, tcell.KeyBacktab:
			m.table.InputHandler()(k, func(tview.Primitive) {})
			return nil
		}
		return k
	})
	m.above = newBar(plain, func(int) []line { return m.told })
	m.answer = tview.NewInputField().SetLabelStyle(accent).SetFieldStyle(plain.Underline(true))
	m.answer.SetInputCapture(func(k *tcell.EventKey) *tcell.EventKey {
		switch k.Key() {
		case tcell.KeyEnter:
			m.answered()
			return nil
		case tcell.KeyEscape:
			m.asking = nil
			m.answer.SetText("")
			return nil
		}
		return k
	})
	m.AddItem(title, 2, 0, false).AddItem(m.filter, 0, 0, false).AddItem(m.table, 0, 1, true).
		AddItem(m.above, 0, 0, false).AddItem(m.answer, 0, 0, false)
	m.table.SetInputCapture(m.key)
	return m
}

// focus is the widget the keys go to.
func (m *menu) focus() tview.Primitive {
	switch {
	case m.asking != nil:
		return m.answer
	case m.top().filtered:
		return m.filter
	}
	return m.table
}

// current is the row chosen, by its place in rows; -1 for none.
func (m *menu) current() int {
	i, _ := m.table.GetSelection()
	if m.shown != m.top() || i < 0 || i >= len(m.of) || m.rows[m.of[i]].act == nil {
		return -1
	}
	return m.of[i]
}

// act does the action of the row chosen.
func (m *menu) act(dir int) {
	i := m.current()
	if i < 0 {
		return
	}
	m.done(m.rows[i].act(dir))
}

// done tells what went wrong with an action.
func (m *menu) done(err error) {
	if err != nil {
		log.Printf("settings: %v", err)
		m.a.tell(settingrules.ErrorText(err))
	}
}

// key takes a key of the table.
func (m *menu) key(k *tcell.EventKey) *tcell.EventKey {
	i := m.current()
	switch k.Key() {
	case tcell.KeyEnter:
		m.act(1)
		return nil
	case tcell.KeyEscape:
		m.escape()
		return nil
	case tcell.KeyLeft, tcell.KeyRight:
		dir := 1
		if k.Key() == tcell.KeyLeft {
			dir = -1
		}
		switch {
		case i >= 0 && m.rows[i].move != nil:
			m.done(m.rows[i].move(dir))
		case i >= 0 && k.Key() == tcell.KeyLeft && m.rows[i].steps:
			m.act(-1)
		case i >= 0 && k.Key() == tcell.KeyRight && (m.rows[i].steps || m.rows[i].opens):
			m.act(1)
		}
		return nil
	case tcell.KeyRune:
		switch r := latin(k.Rune()); r {
		case ' ':
			m.act(1)
			return nil
		case 'q':
			m.escape()
			return nil
		case 'j':
			k = tcell.NewEventKey(tcell.KeyDown, 0, tcell.ModNone)
		case 'k':
			k = tcell.NewEventKey(tcell.KeyUp, 0, tcell.ModNone)
		default:
			// The table has letters for moving, in the Latin layout.
			return tcell.NewEventKey(tcell.KeyRune, r, k.Modifiers())
		}
	}
	return m.move(k, i)
}

// move scrolls to the words over the first row that can be chosen, and under
// the last one, which the table would not: it goes from row to row.
func (m *menu) move(k *tcell.EventKey, chosen int) *tcell.EventKey {
	offset, _ := m.table.GetOffset()
	before, after := 0, 0
	for i, r := range m.rows {
		if r.act != nil && i < chosen {
			before++
		} else if r.act != nil && i > chosen {
			after++
		}
	}
	switch {
	case k.Key() == tcell.KeyUp && before == 0:
		m.table.SetOffset(max(offset-1, 0), 0)
		return nil
	case k.Key() == tcell.KeyUp && before == 1:
		m.table.SetOffset(0, 0)
	case k.Key() == tcell.KeyDown && after == 0:
		m.table.SetOffset(offset+1, 0)
		return nil
	}
	return k
}

// escape closes the page, and with the first one the section.
func (m *menu) escape() {
	if !m.back() {
		m.a.screen = screenChats
		m.reset()
	}
}

// mouse takes a click on a row, or on the title, which leads back, and the
// wheel, which chooses the row above or below.
func (m *menu) mouse(x, y int, click bool, wheel int) {
	if m.asking != nil {
		return
	}
	if wheel != 0 {
		key := tcell.KeyUp
		if wheel > 0 {
			key = tcell.KeyDown
		}
		m.table.InputHandler()(tcell.NewEventKey(key, 0, tcell.ModNone), func(tview.Primitive) {})
		return
	}
	if _, top, _, _ := m.GetRect(); y == top {
		m.escape()
		return
	}
	if !m.table.InRect(x, y) || m.shown != m.top() {
		return
	}
	if i, _ := m.table.CellAt(x, y); i >= 0 && i < len(m.of) && m.rows[m.of[i]].act != nil {
		for i > 0 && m.of[i-1] == m.of[i] {
			i--
		}
		m.table.Select(i, 0)
		m.act(1)
	}
}

// refresh brings the widgets up to date, in w columns and h rows.
func (m *menu) refresh(l localization.Catalog, w, h int) {
	p := m.top()
	if m.shown == p {
		if i := m.current(); i >= 0 {
			p.chosen, p.text = i, m.rows[i].text
		}
		p.offset, _ = m.table.GetOffset()
	} else if p.filtered {
		// Not what the page before was searched for.
		query := p.query
		m.filter.SetText(query)
		p.query = query
	}
	m.name = line{{" ", bold}}
	for i, over := range m.pages {
		if i > 0 {
			m.name = append(m.name, span{" › ", dim})
		}
		style := dim
		if over == p {
			style = bold
		}
		m.name = append(m.name, span{terminal.CleanLine(over.title(l)), style})
	}
	for len(m.name) > 3 && m.name.width() > w-1 {
		// The pages before give way to the one shown.
		m.name = append(line{m.name[0]}, m.name[3:]...)
	}
	if p.note != nil {
		m.name = append(m.name, span{" · " + p.note(l), dim})
	}
	m.rows, m.of = p.rows(l), m.of[:0]
	m.shown = p
	m.table.Clear()
	for i, r := range m.rows {
		m.addRow(i, r, w)
	}
	m.restore(p)

	m.told = nil
	fields := 0
	if q := m.asking; q != nil {
		fields = 1
		for _, row := range terminal.Wrap(q.hint, w-2) {
			if q.hint != "" {
				m.told = append(m.told, styled(" "+row, dim))
			}
		}
		for _, row := range terminal.Wrap(terminal.CleanLine(m.problem), w-2) {
			if m.problem != "" {
				m.told = append(m.told, styled(" "+row, failure))
			}
		}
		m.told = m.told[max(len(m.told)-h/2, 0):]
		m.answer.SetLabel(" " + q.label + ": ")
	}
	filter := 0
	if p.filtered {
		filter = 1
	}
	m.ResizeItem(m.filter, filter, 0).ResizeItem(m.above, len(m.told), 0).ResizeItem(m.answer, fields, 0)
}

// search is told of what is written in the field over the rows.
func (m *menu) search(text string) {
	if p := m.top(); p.filtered {
		p.query, p.chosen, p.text = query(text), -1, ""
		if m.shown == p {
			// The first of what is found is chosen.
			m.shown = nil
			p.offset = 0
		}
	}
}

// addRow adds row i to the table, in as many of its rows as it takes.
func (m *menu) addRow(i int, r row, w int) {
	indent, style, text := "  ", plain, marks[r.mark]+terminal.CleanLine(r.text)
	switch {
	case r.words:
		style = dim
	case r.act == nil:
		indent, style = " ", accent.Bold(true)
	}
	if r.alert {
		style = failure
	}
	if r.value != "" {
		text += ": " + terminal.CleanLine(r.value)
	}
	if r.opens {
		text += " ›"
	}
	hang := indent + repeat(" ", terminal.Width(marks[r.mark]))
	for n, part := range terminal.Wrap(text, w-terminal.Width(hang)-1) {
		lead := indent
		if n > 0 {
			lead = hang
		}
		cell := tview.NewTableCell(tview.Escape(lead+part) + " ").SetStyle(style).SetExpansion(1)
		m.table.SetCell(len(m.of), 0, cell.SetSelectable(r.act != nil && n == 0))
		m.of = append(m.of, i)
	}
}

// restore chooses the row of p chosen last: the nearest of its text, or else
// what stands in its place.
func (m *menu) restore(p *page) {
	best := -1
	near := func(i int) int { return max(i-p.chosen, p.chosen-i) }
	for i, r := range m.rows {
		if r.act == nil {
			continue
		}
		switch {
		case best < 0, r.text == p.text && m.rows[best].text != p.text, (r.text == p.text) == (m.rows[best].text == p.text) && near(i) < near(best):
			best = i
		}
	}
	m.table.SetSelectable(best >= 0, false)
	for at, i := range m.of {
		if i == best {
			m.table.Select(at, 0)
			break
		}
	}
	m.table.SetOffset(p.offset, 0)
}

// accountsPage has the accounts to open.
func (a *App) accountsPage() *page {
	return &page{title: titled("cli.accounts"), rows: func(localization.Catalog) []row {
		var out []row
		for _, account := range a.Accounts {
			current := account.ID == a.accountID() && a.session != nil
			out = append(out, row{text: account.Name, mark: box(current), act: func(int) error {
				a.screen = screenChats
				if !current {
					a.open(account.ID)
				}
				return nil
			}})
		}
		return out
	}}
}
