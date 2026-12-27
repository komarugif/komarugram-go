// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"log"
	"slices"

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

// menu is a section of rows.
type menu struct{ index, top int }

// place keeps the chosen row on one that does something.
func (s *menu) place(rows []row, dir int) {
	s.index = max(min(s.index, len(rows)-1), 0)
	for i := s.index; i >= 0 && i < len(rows); i += dir {
		if rows[i].act != nil {
			s.index = i
			return
		}
	}
	// None that way: the nearest the other way.
	for i := s.index; i >= 0 && i < len(rows); i -= dir {
		if rows[i].act != nil {
			s.index = i
			return
		}
	}
}

func (a *App) menuKey(s *menu, rows []row, k terminal.Key) {
	s.place(rows, 1)
	act := func(dir int) {
		if s.index >= len(rows) || rows[s.index].act == nil {
			return
		}
		r := rows[s.index]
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
	switch k.Code {
	case terminal.Up:
		s.index--
		s.place(rows, -1)
	case terminal.Down:
		s.index++
		s.place(rows, 1)
	case terminal.PageUp:
		s.index -= 10
		s.place(rows, -1)
	case terminal.PageDown:
		s.index += 10
		s.place(rows, 1)
	case terminal.Home:
		s.index = 0
		s.place(rows, 1)
	case terminal.End:
		s.index = len(rows) - 1
		s.place(rows, -1)
	case terminal.Enter:
		act(1)
	case terminal.Right, terminal.Left:
		if s.index < len(rows) && rows[s.index].setting {
			if k.Code == terminal.Left {
				act(-1)
			} else {
				act(1)
			}
		}
	case terminal.Escape:
		a.screen = screenChats
	case terminal.Char:
		switch {
		case k.Ctrl || k.Alt:
		case k.Rune == ' ':
			act(1)
		case latin(k.Rune) == 'q':
			a.screen = screenChats
		}
	}
}

// draw draws the section from row top to before bottom.
func (s *menu) draw(f *terminal.Frame, top, bottom int, title, note string, rows []row) {
	line := terminal.Text(" "+title, terminal.Style{Bold: true})
	if note != "" {
		line = append(line, terminal.Span{Text: " · " + note, Style: terminal.Style{Dim: true}})
	}
	f.Put(0, top, f.W, line, terminal.Style{})
	top += 2
	s.place(rows, 1)
	n := max(bottom-top, 1)
	s.top = max(min(s.top, s.index), s.index-n+1)
	if s.index > 0 && s.top == s.index && rows[s.index-1].act == nil {
		// The title of the first group shows with its first row.
		s.top--
	}
	s.top = max(min(s.top, len(rows)-n), 0)
	for i := s.top; i < len(rows) && i < s.top+n; i++ {
		r, y := rows[i], top+i-s.top
		if r.act == nil {
			f.Put(1, y, f.W-1, terminal.Text(r.text, terminal.Style{Bold: true, Color: terminal.Cyan}), terminal.Style{})
			continue
		}
		style := terminal.Style{Reverse: i == s.index}
		mark := "  "
		if i == s.index {
			mark = "▌ "
		}
		if r.toggle {
			if mark += "[ ] "; r.on {
				mark = mark[:len(mark)-len("[ ] ")] + "[x] "
			}
		}
		text := mark + r.text
		if r.value != "" {
			text += ": " + r.value
		}
		f.Put(1, y, f.W-1, terminal.Text(text, style), style)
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

	return []row{
		title("cli.section_look"),
		language,
		theme,
		toggle("look.seconds", g.Look.Seconds, func(on bool) error {
			look := prefs.Global().Look
			look.Seconds = on
			return prefs.SetLook(look)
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
}
