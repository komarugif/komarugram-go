// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"log"
	"slices"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

// row is a line of a section: a title of a group of them, or something to
// change or do.
type row struct {
	text string
	// value is what a choice is set to; on and toggle are a switch's.
	value  string
	toggle bool
	on     bool
	// act does the row's action: dir is 1 for the next value and -1 for the
	// one before. It is nil for a title.
	act func(dir int) error
	// setting is set for a row that changes the settings.
	setting bool
}

// menu is a section of rows: a table under a title.
type menu struct {
	*tview.Flex
	table       *tview.Table
	title, note string
	rows        []row
	// act does the action of the chosen row.
	act func(dir int)
}

func (a *App) newMenu() *menu {
	m := &menu{Flex: tview.NewFlex().SetDirection(tview.FlexRow), table: tview.NewTable().SetSelectable(true, false).SetSelectedStyle(inverse)}
	title := newBar(plain, func(int) []line {
		out := styled(" "+m.title, bold)
		if m.note != "" {
			out = append(out, span{" · " + m.note, dim})
		}
		return []line{out}
	})
	m.AddItem(title, 2, 0, false).AddItem(m.table, 0, 1, true)
	act := func(dir int) {
		i, _ := m.table.GetSelection()
		if i >= len(m.rows) || m.rows[i].act == nil {
			return
		}
		r := m.rows[i]
		if r.setting && a.SettingsBusy != nil && a.SettingsBusy() {
			a.tell(a.catalog().T("cli.settings_busy"))
			return
		}
		if err := r.act(dir); err != nil {
			log.Printf("save settings: %v", err)
			a.tell(err.Error())
			return
		}
		if r.setting {
			a.tellStore()
		}
	}
	m.act = act
	m.table.SetSelectedFunc(func(int, int) { act(1) })
	m.table.SetInputCapture(func(k *tcell.EventKey) *tcell.EventKey {
		i, _ := m.table.GetSelection()
		switch k.Key() {
		case tcell.KeyEscape:
			a.screen = screenChats
			return nil
		case tcell.KeyLeft, tcell.KeyRight:
			if i < len(m.rows) && m.rows[i].setting {
				if k.Key() == tcell.KeyLeft {
					act(-1)
				} else {
					act(1)
				}
			}
			return nil
		case tcell.KeyRune:
			switch r := latin(k.Rune()); r {
			case ' ':
				act(1)
				return nil
			case 'q':
				a.screen = screenChats
				return nil
			default:
				// The table has letters for moving, in the Latin layout.
				return tcell.NewEventKey(tcell.KeyRune, r, k.Modifiers())
			}
		}
		return k
	})
	return m
}

// set makes rows those of the section. The table keeps the place chosen, and
// passes the titles over.
func (m *menu) set(title, note string, rows []row) {
	m.title, m.note, m.rows = title, note, rows
	m.table.Clear()
	for i, r := range rows {
		if r.act == nil {
			m.table.SetCell(i, 0, tview.NewTableCell(" "+tview.Escape(r.text)).SetStyle(accent.Bold(true)).SetSelectable(false))
			continue
		}
		words := "  "
		if r.toggle {
			if words += "[ ] "; r.on {
				words = "  [x] "
			}
		}
		words += r.text
		if r.value != "" {
			words += ": " + r.value
		}
		m.table.SetCell(i, 0, tview.NewTableCell(tview.Escape(words)+" ").SetStyle(plain).SetExpansion(1))
	}
	if i, _ := m.table.GetSelection(); i <= 1 {
		// The title of the first group shows with its first row.
		m.table.SetOffset(0, 0)
	}
}

// accountRows are the accounts to open.
func (a *App) accountRows() []row {
	var out []row
	for _, account := range a.Accounts {
		name := terminal.CleanLine(account.Name)
		current := account.ID == a.accountID() && a.session != nil
		out = append(out, row{text: name, toggle: true, on: current, act: func(int) error {
			a.screen = screenChats
			if !current {
				a.open(account.ID)
			}
			return nil
		}})
	}
	return out
}

// settingRows are the settings the client offers, worded as the windows'
// settings are: those of what the terminal shows, of what the account tells
// others, and of the notifications of the client in a window.
func (a *App) settingRows(l localization.Catalog) []row {
	prefs, id := a.Preferences, a.accountID()
	g, v := prefs.Global(), prefs.VisibilityOf(id)
	title := func(key string) row { return row{text: l.T(key)} }
	toggle := func(key string, on bool, set func(on bool) error) row {
		return row{text: l.T(key), toggle: true, on: on, setting: true, act: func(int) error { return set(!on) }}
	}
	visible := func(key string, on bool, set func(v *preferences.Visibility, on bool)) row {
		return toggle(key, on, func(on bool) error {
			return prefs.ChangeVisibility(id, func(v *preferences.Visibility) { set(v, on) })
		})
	}
	// hidden is a box of what Ghost Mode hides: the settings keep the opposite.
	hidden := func(key string, keep bool, field func(*preferences.Ghost) *bool) row {
		r := visible(key, !keep, func(v *preferences.Visibility, on bool) { *field(&v.Ghost) = !on })
		r.text = l.Format("cli.ghost_hides", map[string]string{"what": r.text})
		return r
	}
	notify := func(key string, on bool, set func(n *preferences.Notify, on bool)) row {
		return toggle(key, on, func(on bool) error {
			n := prefs.Global().Notify
			set(&n, on)
			return prefs.SetNotify(n)
		})
	}

	languages := localization.Languages()
	language := row{text: l.T("settings.language"), value: l.Language().Name(), setting: true, act: func(dir int) error {
		at := slices.Index(languages, l.Language())
		return prefs.SetLanguage(string(languages[(at+dir+len(languages))%len(languages)]))
	}}
	themes := []preferences.Theme{preferences.ThemeAuto, preferences.ThemeLight, preferences.ThemeDark}
	names := []string{"settings.theme_auto", "settings.theme_light", "settings.theme_dark"}
	at := max(slices.Index(themes, g.Theme), 0)
	theme := row{text: l.T("settings.theme"), value: l.T(names[at]), setting: true, act: func(dir int) error {
		return prefs.SetTheme(themes[(at+dir+len(themes))%len(themes)])
	}}

	where := "cli.pictures_over"
	if g.Terminal.PicturesInWindow {
		where = "cli.pictures_window"
	}
	own := func(change func(t *preferences.Terminal)) error {
		t := prefs.Global().Terminal
		change(&t)
		return prefs.SetTerminal(t)
	}

	rows := []row{
		title("cli.section_look"),
		language,
		theme,
		toggle("look.seconds", g.Look.Seconds, func(on bool) error {
			look := prefs.Global().Look
			look.Seconds = on
			return prefs.SetLook(look)
		}),
		toggle("cli.mouse", !g.Terminal.NoMouse, func(on bool) error {
			return own(func(t *preferences.Terminal) { t.NoMouse = !on })
		}),
		title("cli.section_pictures"),
		{text: l.T("cli.pictures_open"), value: l.T(where), setting: true, act: func(int) error {
			return own(func(t *preferences.Terminal) { t.PicturesInWindow = !t.PicturesInWindow })
		}},
		toggle("cli.pictures_inline", g.Terminal.PicturesInHistory, func(on bool) error {
			return own(func(t *preferences.Terminal) { t.PicturesInHistory = on })
		}),
		toggle("cli.pictures_pixels", !g.Terminal.PicturesInBlocks, func(on bool) error {
			return own(func(t *preferences.Terminal) { t.PicturesInBlocks = !on })
		}),
		title("settings.visibility"),
		visible("ghost.title", v.Ghost.On, func(v *preferences.Visibility, on bool) { v.Ghost.On = on }),
		hidden("ghost.read", v.Ghost.KeepRead, func(g *preferences.Ghost) *bool { return &g.KeepRead }),
		hidden("ghost.online", v.Ghost.KeepOnline, func(g *preferences.Ghost) *bool { return &g.KeepOnline }),
		hidden("ghost.typing", v.Ghost.KeepTyping, func(g *preferences.Ghost) *bool { return &g.KeepTyping }),
		visible("ghost.interact", v.Ghost.ReadOnInteract, func(v *preferences.Visibility, on bool) { v.Ghost.ReadOnInteract = on }),
		visible("ghost.send_later", v.Ghost.SendLater, func(v *preferences.Visibility, on bool) { v.Ghost.SendLater = on }),
		visible("keep.deleted", v.Keep.Deleted, func(v *preferences.Visibility, on bool) { v.Keep.Deleted = on }),
		visible("keep.edits", v.Keep.Edits, func(v *preferences.Visibility, on bool) { v.Keep.Edits = on }),
		visible("filters.enable", v.Filters.Enabled, func(v *preferences.Visibility, on bool) { v.Filters.Enabled = on }),
		title("settings.notify"),
		notify("notify.desktop", g.Notify.Desktop, func(n *preferences.Notify, on bool) { n.Desktop = on }),
		notify("notify.sound", g.Notify.Sound, func(n *preferences.Notify, on bool) { n.Sound = on }),
		notify("notify.private", g.Notify.Private, func(n *preferences.Notify, on bool) { n.Private = on }),
		notify("notify.groups", g.Notify.Groups, func(n *preferences.Notify, on bool) { n.Groups = on }),
		notify("notify.channels", g.Notify.Channels, func(n *preferences.Notify, on bool) { n.Channels = on }),
	}
	if !a.graphics {
		// The terminal has no pixels to offer.
		pixels := l.T("cli.pictures_pixels")
		rows = slices.DeleteFunc(rows, func(r row) bool { return r.text == pixels })
	}
	return rows
}
