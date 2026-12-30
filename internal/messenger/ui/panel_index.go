// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"maps"
	"slices"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"gio-mw/exp/appearance"
	"komarugram/internal/messenger/localization"
)

// The panel of commands (panel.go) offers what is in the settings, which are
// widgets, not a list. So it reads them as a screen reader does: a section is
// laid out aside, as tall as it needs, and the semantic tree of that tells each
// switch, box and button, its text, its state and where it is. A switch is
// turned by a click in that same layout, on the very widget the page has. What
// is on a page is so in the panel, with nothing listed twice.

const (
	// readingKey is set in the context of a section laid out to be read, for
	// what the semantic tree lacks to be marked in it: see markRead.
	readingKey = "komarugram.reading"
	// The marks: a card begins, a title of a part of one, and a name of what
	// has no control with a text, as a slider.
	markCard  = "\x00card"
	markTitle = "\x00title"
	markName  = "\x00name"
	// readHeight is higher than any section.
	readHeight = 1 << 16
)

// settingRow is a line of a section of the settings.
type settingRow struct {
	section settingsSection
	// group is the title of its part of the card, "" for none.
	group, text string
	// class is Switch, CheckBox or RadioButton for what is changed by a click,
	// and Button, Editor or Unknown for what is only gone to.
	class              semantic.ClassOp
	selected, disabled bool
	// bounds are in the page, from its top.
	bounds image.Rectangle
}

// changes reports whether a click changes the row and leads nowhere.
func (r settingRow) changes() bool {
	return r.class == semantic.Switch || r.class == semantic.CheckBox || r.class == semantic.RadioButton
}

// same reports whether o is the row, whatever its state and place.
func (r settingRow) same(o settingRow) bool {
	return r.section == o.section && r.group == o.group && r.text == o.text && r.class == o.class
}

func reading(gtx layout.Context) bool {
	on, _ := gtx.Values[readingKey].(bool)
	return on
}

// markRead adds a node to the semantic tree of a section that is read.
func markRead(gtx layout.Context, mark, text string, size image.Point) {
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	wdk.Semantic{Label: text, Description: mark}.Add(gtx.Ops)
	area.Pop()
}

// readLabel marks a label by the role its style has in the settings.
func readLabel(gtx layout.Context, style token.Typestyle, text string, size image.Point) {
	switch style {
	case token.TypestyleTitleMedium, token.TypestyleTitleSmall:
		markRead(gtx, markTitle, text, size)
	case token.TypestyleBodyLarge:
		markRead(gtx, markName, text, size)
	}
}

// settingsLook is what the page is laid out by, besides the context.
type settingsLook struct {
	mode     themeMode
	system   appearance.Scheme
	dark     bool
	language string
	catalog  localization.Catalog
}

// read lays section s out aside, as wide as width, and returns its rows. A row
// given is clicked before, which may change what the page is laid out by: now
// tells it anew.
func (p *settingsPage) read(gtx layout.Context, s settingsSection, width int, now func() settingsLook, click *settingRow) []settingRow {
	section, from, list := p.section, p.from, p.list
	defer func() {
		p.section, p.from, p.list = section, from, list
		// A panic is not of the section shown.
		p.layingOut = false
	}()
	p.section, p.list = s, scrollPage{}.list

	var router input.Router
	var ops op.Ops
	values := maps.Clone(gtx.Values)
	values[readingKey] = true
	frame := func() []settingRow {
		ops.Reset()
		aside := layout.Context{Ops: &ops, Source: router.Source(), Now: gtx.Now, Metric: gtx.Metric, Locale: gtx.Locale, Values: values,
			Constraints: layout.Exact(image.Pt(width, readHeight))}
		wdk.SetAnimationsEnabled(aside, false)
		look := now()
		p.Update(aside, look.mode, look.language)
		p.Layout(aside, look.mode, look.system, look.dark, look.catalog)
		router.Frame(&ops)
		return rowsOf(s, router.AppendSemantics(nil), look.catalog)
	}
	rows := frame()
	if click == nil {
		return rows
	}
	for _, r := range rows {
		if r.same(*click) && !r.disabled {
			at := f32.Pt(float32(r.bounds.Min.X+r.bounds.Max.X)/2, float32(r.bounds.Min.Y+r.bounds.Max.Y)/2)
			router.Queue(
				pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
				pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
			// The widgets are told in the first, and what they changed is drawn
			// in the second.
			frame()
			return frame()
		}
	}
	return rows
}

// rowsOf are the rows of a section by its semantic tree.
func rowsOf(s settingsSection, nodes []input.SemanticNode, l localization.Catalog) []settingRow {
	if len(nodes) == 0 {
		return nil
	}
	var rows, names []settingRow
	// group is the title told last in the card, or without one the switch the
	// boxes under it are of.
	group, titled := "", false
	known := map[settingRow]bool{}
	add := func(row settingRow) {
		key := row
		key.bounds, key.selected, key.disabled = image.Rectangle{}, false, false
		if !known[key] {
			// Of the same buttons of a list, as those of each file, the first.
			known[key] = true
			rows = append(rows, row)
		}
	}
	var walk func(n input.SemanticNode)
	walk = func(n input.SemanticNode) {
		d := n.Desc
		row := settingRow{section: s, group: group, text: d.Label, class: d.Class, selected: d.Selected, disabled: d.Disabled, bounds: d.Bounds}
		if row.group == row.text || s == settingsFolders {
			// A row whose text is a title.
			row.group = ""
		}
		switch {
		case d.Description == markCard:
			group, titled = "", false
		case d.Description == markTitle:
			group, titled = d.Label, true
		case d.Description == markName:
			names = append(names, row)
		case d.Label != "" && row.offered(l):
			if d.Class == semantic.Switch && !titled {
				row.group, group = "", d.Label
			}
			add(row)
		}
		for _, c := range n.Children {
			walk(c)
		}
	}
	walk(nodes[0])
	for _, row := range names {
		// The names of the controls themselves are theirs already.
		if s == settingsShortcuts || strings.Contains(row.text, ": ") {
			add(row)
		}
	}
	return rows
}

// offered reports whether a control is something to look for.
func (r settingRow) offered(l localization.Catalog) bool {
	switch {
	case r.changes() || r.class == semantic.Editor:
		return true
	case r.class != semantic.Button || r.text == l.T("settings.back") || r.section == settingsMenuOrder:
		// The items of the menus are on their page, tens of them.
		return false
	case r.section == settingsMain:
		// The accounts and the sections are offered as they are.
		return slices.Contains([]string{l.T("settings.add_account"), l.T("account.logout"), l.T("uninstall.settings")}, r.text)
	case r.section == settingsShortcuts:
		return r.group == ""
	case r.section == settingsNetwork:
		// Whose traffic it is is no setting.
		return r.text == l.T("network.reset")
	}
	return true
}

const (
	// revealWait is how long a row may take to come, of a page that loads.
	revealWait = 8 * time.Second
	revealPace = 150 * time.Millisecond
	// litTime is how long the row gone to is told from the others.
	litTime = 1600 * time.Millisecond
)

// revealed is a row to be scrolled to, looked for until a time, at the next.
type revealed struct {
	row         settingRow
	until, next time.Time
}

// litRow is where the row gone to is in its section, and since when it shows.
type litRow struct {
	section settingsSection
	bounds  image.Rectangle
	since   time.Time
}

// revealRow scrolls to the row asked for, once the page has it, and tells it
// from the others for a while.
func (p *settingsPage) revealRow(gtx layout.Context, now func() settingsLook) {
	if r := p.reveal; r != nil {
		switch {
		case r.row.section != p.section || gtx.Now.After(r.until):
			p.reveal = nil
		case gtx.Now.Before(r.next):
			gtx.Execute(op.InvalidateCmd{At: r.next})
		default:
			r.next = gtx.Now.Add(revealPace)
			rows := p.read(gtx, p.section, gtx.Constraints.Max.X, now, nil)
			if i := slices.IndexFunc(rows, r.row.same); i >= 0 {
				p.reveal = nil
				p.lit = litRow{section: p.section, bounds: rows[i].bounds, since: gtx.Now}
				p.list.Position = layout.Position{BeforeEnd: true, Offset: max(rows[i].bounds.Min.Y-gtx.Constraints.Max.Y/4, 0)}
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	if p.lit.since.IsZero() {
		return
	}
	left := 1 - float32(gtx.Now.Sub(p.lit.since))/float32(litTime)
	if left <= 0 || p.lit.section != p.section {
		p.lit = litRow{}
		return
	}
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	at := p.lit.bounds.Sub(image.Pt(0, p.list.Position.Offset)).Inset(-gtx.Dp(2))
	color := scheme(gtx).Primary.Color.SetOpacity(token.OpacityLevel(0.24 * min(2*left, 1)))
	paint.FillShape(gtx.Ops, color.AsNRGBA(), clip.UniformRRect(at, gtx.Dp(12)).Op(gtx.Ops))
	gtx.Execute(op.InvalidateCmd{})
}
