// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/messenger/shortcuts"
)

// The panel of commands is over whatever the window shows, by F1: a field, and
// under it what the client can do, the accounts, and everything in the settings,
// as far as they have what is written. The client in a terminal has the same
// (internal/messenger/cli/panel.go), and finds alike (settingrules.Matching).

const (
	panelWidth     unit.Dp = 640
	panelTop       unit.Dp = 56
	panelRowHeight unit.Dp = 52
	// panelRows is how many lines show at most, with a part of the next, which
	// tells that there are more.
	panelRows = 7.5
	// panelPage is how many Page Down goes by.
	panelPage = 7
	// readTime is how much of a frame reading the settings may take.
	readTime = 6 * time.Millisecond
)

// commandPanel is the panel.
type commandPanel struct {
	modal modal
	field widget.Editor
	clear searchClear
	list  scroll.List
	rows  []surface
	// chosen is the offer chosen, by its place, and id by what it is: they come
	// and go as the settings change. follow is set for the list to show it.
	chosen int
	id     string
	follow bool
	offers []offer
	// read has the rows of the settings by their sections, unread those yet to
	// be read, and language is what they were read in.
	read     map[settingsSection][]settingRow
	unread   []settingsSection
	language string
	// reading is set while a section is read, for one that panics.
	reading bool
}

// offer is a line of the panel.
type offer struct {
	icon wdk.IconWidget
	// text is what it is called, where what it is of, and about what else it is
	// found by.
	text, where, about string
	// keys is the shortcut that does it too.
	keys string
	// class is of a setting changed right here, with the panel open.
	class              semantic.ClassOp
	selected, disabled bool
	act                func(gtx layout.Context)
}

// id tells an offer from the others.
func (o offer) id() string { return o.where + "\n" + o.text }

// open shows the panel, with nothing written.
func (c *commandPanel) open() {
	c.field = widget.Editor{SingleLine: true, Submit: true}
	c.modal.field, c.modal.top = &c.field, panelTop
	c.modal.Open()
	c.chosen, c.id, c.follow = 0, "", true
	c.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	c.unread = nil
	c.read = map[settingsSection][]settingRow{}
	c.language = ""
}

// toggle opens the panel, or closes it.
func (c *commandPanel) toggle(gtx layout.Context) {
	if c.modal.Shown() && !c.modal.closing {
		c.modal.Close()
	} else {
		c.open()
	}
	gtx.Execute(op.InvalidateCmd{})
}

// settingsLook is how the settings are laid out now.
func (a *App) settingsLook() settingsLook {
	return settingsLook{mode: a.themeMode(), system: a.window.Appearance.Scheme(), dark: a.dark(), language: a.preferences.Global().Language, catalog: a.catalog()}
}

// readSettings reads the settings not read yet, as far as there is time for it in
// a frame: the first time their texts are shaped.
func (c *commandPanel) readSettings(gtx layout.Context, a *App) {
	if language := a.preferences.Global().Language; c.language != language {
		c.language = language
		c.unread = append(a.settings.sections(), settingsStorage, settingsNetwork, settingsAbout, settingsMain)
	}
	for began := time.Now(); len(c.unread) > 0 && time.Since(began) < readTime; {
		s := c.unread[0]
		c.unread = c.unread[1:]
		c.readSection(gtx, a, s, nil)
	}
	if len(c.unread) > 0 {
		gtx.Execute(op.InvalidateCmd{})
	}
}

// readSection reads a section, after a click on a row of it.
func (c *commandPanel) readSection(gtx layout.Context, a *App, s settingsSection, click *settingRow) {
	c.reading = true
	c.read[s] = a.settings.read(gtx, s, gtx.Dp(pageMaxWidth), a.settingsLook, click)
	c.reading = false
}

// find works out what the panel offers for what is written.
func (c *commandPanel) find(a *App, l localization.Catalog) {
	query := c.field.Text()
	all := a.commands(l)
	if strings.TrimSpace(query) != "" {
		// There are hundreds: with nothing written, the sections stand for them.
		// A switch of the menu is among them.
		all = slices.DeleteFunc(all, func(o offer) bool { return o.class != semantic.Unknown })
		titles := settingsTitles(l)
		for _, s := range append(a.settings.sections(), settingsStorage, settingsNetwork, settingsAbout, settingsMain) {
			for _, r := range c.read[s] {
				all = append(all, a.settingOffer(r, titles, l))
			}
		}
	}
	c.offers = settingrules.Matching(all, query, func(o offer) (string, string) { return o.text, o.where + " " + o.about })
	if i := slices.IndexFunc(c.offers, func(o offer) bool { return o.id() == c.id }); i >= 0 {
		c.chosen = i
	}
	c.chosen = max(min(c.chosen, len(c.offers)-1), 0)
	c.id = ""
	if c.chosen < len(c.offers) {
		c.id = c.offers[c.chosen].id()
	}
}

// commands are what the client does, the accounts, and the sections of the
// settings.
func (a *App) commands(l localization.Catalog) []offer {
	bindings := a.shortcutPrefs()
	keys := func(id string) string {
		c, _ := shortcuts.Find(id)
		if chords := bindings.For(c); len(chords) > 0 {
			return chords[0].String()
		}
		return ""
	}
	open := func(s section) func(layout.Context) {
		return func(gtx layout.Context) { a.openNavigation(gtx, s) }
	}
	settings := func(s settingsSection) func(layout.Context) {
		return func(gtx layout.Context) { a.openSettings(gtx, s, nil) }
	}
	out := []offer{
		{icon: iconSearch, text: l.T("panel.search"), keys: keys("app.search"), act: func(gtx layout.Context) {
			if a.section.kind == sectionSearch {
				// Opened again, it would close.
				a.chats.search.Focus(gtx)
				return
			}
			a.openNavigation(gtx, section{kind: sectionSearch})
		}},
		{icon: iconSettings, text: l.T("settings.title"), keys: keys("app.settings"), act: settings(settingsMain)},
	}
	if a.settings.accounts != nil {
		out = append(out, offer{icon: iconProfile, text: l.T("cli.accounts"), act: settings(settingsMain)})
	}
	if c := a.composerShown(); c != nil {
		out = append(out, offer{icon: iconEmoji, text: l.T("panel.picker"), about: l.T("panel.picker_about"), keys: keys("app.picker"), act: c.togglePicker})
	}
	if a.settings.shortcuts != nil {
		out = append(out, offer{icon: iconKeyboard, text: l.T("panel.help"), where: l.T("keys.title"), act: settings(settingsShortcuts)})
	}
	out = append(out, offer{icon: iconLogOut, text: l.T("panel.quit"), keys: keys("app.quit"), act: func(layout.Context) { a.quitClient() }})

	if a.settings.accounts != nil {
		current := a.settings.accountID()
		all := a.settings.accounts.All()
		for _, account := range all {
			name := account.Name
			if name == "" {
				name = l.T("settings.telegram_account")
			}
			here := account.ID == current || current == "" && len(all) == 1
			about := ""
			if !a.private() {
				about = "@" + account.Username
			}
			out = append(out, offer{icon: iconPersonal, text: name, where: l.T("cli.accounts") + " · " + accountSubtitle(account, current, a.settings.accountsTakeTurns, true, l), about: about,
				act: func(layout.Context) {
					if !here {
						a.settings.accounts.Open(account.ID)
					}
				}})
		}
	}

	shown := map[drawerKey]string{
		{section: section{kind: sectionSaved}}: keys("app.saved"), {section: section{kind: sectionProfile}}: keys("app.profile"), {theme: true}: keys("app.theme"),
	}
	for _, e := range a.withWalletEntry(navigationEntries(navigationSlotsOf(a), a.store.Folders(), a.folderDialogs(), false, l)) {
		o := offer{icon: e.icon, text: e.title, where: l.T("nav.menu"), keys: shown[e.key]}
		switch {
		case e.key.section.kind == sectionSearch || e.key.section.kind == sectionSettings:
			continue
		case e.key.theme:
			o.where, o.act = l.T("settings.theme"), func(layout.Context) { a.toggleTheme() }
		case e.key.ghost:
			o.class, o.selected, o.act = semantic.Switch, e.on, func(layout.Context) { a.toggleGhost() }
		default:
			if e.folder != nil {
				o.where = l.T("folders.title")
			}
			o.act = open(e.key.section)
		}
		out = append(out, o)
	}

	titles := settingsTitles(l)
	for _, s := range append(a.settings.sections(), settingsStorage, settingsNetwork, settingsAbout) {
		if (s == settingsStorage || s == settingsNetwork) && a.settings.usage.service == nil {
			continue
		}
		out = append(out, offer{icon: settingsIcons[s], text: titles[s], where: l.T("settings.title"), act: settings(s)})
	}
	return out
}

// navigationSlotsOf are what the sidebar has, those its owner hid too.
func navigationSlotsOf(a *App) []drawerEntry {
	return slices.DeleteFunc(navigationSlots(a.dark(), a.visibility().Ghost.On, a.catalog()), func(e drawerEntry) bool {
		switch e.key.section.kind {
		case sectionJournal:
			return !a.visibility().Journal.Sidebar
		case sectionNews:
			return !a.newsAvailable()
		}
		return false
	})
}

// settingOffer is a row of the settings in the panel.
func (a *App) settingOffer(r settingRow, titles map[settingsSection]string, l localization.Catalog) offer {
	o := offer{icon: settingsIcons[r.section], text: r.text, where: titles[r.section], about: l.T("settings.title"), disabled: r.disabled}
	if o.icon == nil {
		o.icon = iconSettings
	}
	if r.group != "" {
		o.where += " › " + r.group
	}
	if !r.changes() || r.disabled {
		o.act = func(gtx layout.Context) { a.openSettings(gtx, r.section, &r) }
		return o
	}
	o.class, o.selected = r.class, r.selected
	o.act = func(gtx layout.Context) {
		if r.class == semantic.RadioButton && r.selected {
			return
		}
		c := &a.panel
		c.readSection(gtx, a, r.section, &r)
		if a.preferences.Global().Language != c.language {
			// It was the language: all of it is called otherwise now.
			return
		}
		if i := slices.IndexFunc(c.read[r.section], r.same); i < 0 || c.read[r.section][i].selected == r.selected {
			// It asks for something first, a password or a chat: on its page.
			c.modal.Close()
			a.openSettings(gtx, r.section, &r)
		}
	}
	return o
}

// openSettings shows a section of the settings, at a row of it unless nil.
func (a *App) openSettings(gtx layout.Context, s settingsSection, row *settingRow) {
	p := a.settings
	if a.section.kind == sectionSettings && p.section == settingsFolders && p.folders != nil && p.folders.draft {
		// What is not saved is asked about first.
		p.folders.leaveDraft(gtx, a.catalog(), func(next layout.Context) { a.openSettings(next, s, row) })
		return
	}
	a.openSection(gtx, section{kind: sectionSettings})
	if s != settingsMain {
		p.show(s)
	}
	if s == settingsStorage || s == settingsNetwork {
		p.from = settingsData
	}
	if row != nil {
		p.reveal = &revealed{row: *row, until: gtx.Now.Add(revealWait)}
	}
}

// update takes the keys of the panel, before what is under it does.
func (c *commandPanel) update(gtx layout.Context, a *App) {
	if !c.modal.Shown() {
		return
	}
	c.modal.Update(gtx, false)
	if c.modal.closing {
		return
	}
	for {
		var filters []event.Filter
		for _, name := range []key.Name{key.NameUpArrow, key.NameDownArrow, key.NamePageUp, key.NamePageDown} {
			filters = append(filters, key.Filter{Focus: &c.field, Name: name})
		}
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State == key.Press {
			by := map[key.Name]int{key.NameUpArrow: -1, key.NameDownArrow: 1, key.NamePageUp: -panelPage, key.NamePageDown: panelPage}[e.Name]
			c.choose(c.chosen + by)
		}
	}
	for {
		ev, ok := c.field.Update(gtx)
		if !ok {
			break
		}
		switch ev.(type) {
		case widget.ChangeEvent:
			c.chosen, c.id, c.follow = 0, "", true
			c.find(a, a.catalog())
		case widget.SubmitEvent:
			c.press(gtx, a, c.chosen)
		}
	}
	for i := range c.rows {
		if c.rows[i].Clicked(gtx) && i < len(c.offers) {
			c.choose(i)
			c.press(gtx, a, i)
			break
		}
	}
}

// choose chooses offer i, or the nearest there is, and shows it.
func (c *commandPanel) choose(i int) {
	c.chosen, c.follow, c.id = max(min(i, len(c.offers)-1), 0), true, ""
	if c.chosen < len(c.offers) {
		c.id = c.offers[c.chosen].id()
	}
}

// press does offer i. What is changed in the panel leaves it open.
func (c *commandPanel) press(gtx layout.Context, a *App, i int) {
	if i >= len(c.offers) || c.modal.closing {
		return
	}
	o := c.offers[i]
	if o.class == semantic.Unknown {
		c.modal.Close()
	}
	o.act(gtx)
	gtx.Execute(op.InvalidateCmd{})
}

// layout draws the panel over the window.
func (c *commandPanel) layout(gtx layout.Context, a *App, l localization.Catalog) {
	if !c.modal.Shown() {
		return
	}
	if !c.modal.closing {
		c.readSettings(gtx, a)
		c.find(a, l)
	}
	c.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		margin := gtx.Dp(12)
		width := max(min(gtx.Dp(panelWidth), gtx.Constraints.Max.X-2*margin), 0)
		gtx.Constraints = layout.Constraints{Min: image.Pt(width, 0), Max: image.Pt(width, max(gtx.Constraints.Max.Y-gtx.Dp(panelTop)-margin, 0))}
		return c.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.UniformInset(4).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(searchFieldHeight)))
						return layoutSearchFieldHint(gtx, &c.field, &c.clear, l.T("panel.about"), l)
					})
				}),
				vspace(4),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return c.layoutOffers(gtx, l) }),
			)
		}, 8)
	})
}

func (c *commandPanel) layoutOffers(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	row := gtx.Dp(panelRowHeight)
	width := gtx.Constraints.Max.X
	if len(c.offers) == 0 {
		size := image.Pt(width, min(row, gtx.Constraints.Max.Y))
		gtx.Constraints = layout.Exact(size)
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return label(gtx, l.T("chat.not_found"), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 1)
		})
		return layout.Dimensions{Size: size}
	}
	if len(c.rows) < len(c.offers) {
		c.rows = append(c.rows, make([]surface, len(c.offers)-len(c.rows))...)
	}
	height := min(len(c.offers)*row, int(panelRows*float32(row)), gtx.Constraints.Max.Y)
	gtx.Constraints = layout.Exact(image.Pt(width, height))
	if c.follow {
		c.follow = false
		// The rows are of one height: where each is needs no layout.
		at := &c.list.Position
		top := at.First*row + at.Offset
		top = max(min(top, c.chosen*row), (c.chosen+1)*row-height)
		*at = layout.Position{BeforeEnd: true, First: top / row, Offset: top % row}
	}
	return c.list.Layout(gtx, len(c.offers), func(gtx layout.Context, i int) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, row))
		return c.layoutOffer(gtx, i)
	})
}

// layoutOffer draws a line: its icon, what it is called over what it is of, and
// at its end its state or its shortcut.
func (c *commandPanel) layoutOffer(gtx layout.Context, i int) layout.Dimensions {
	o, sc := c.offers[i], scheme(gtx)
	size := gtx.Constraints.Max
	inset := gtx.Dp(2)
	style := surfaceStyle{area: image.Rect(0, inset, size.X, size.Y-inset), radius: gtx.Dp(12), background: sc.SecondaryContainer.Color.SetOpacity(0), content: sc.Surface.OnColor,
		button: o.text, role: o.class, checkable: o.class != semantic.Unknown, selected: o.selected}
	text, quiet := sc.Surface.OnColor, sc.SurfaceVariant.OnColor
	if i == c.chosen {
		style.background, style.content = sc.SecondaryContainer.Color, sc.SecondaryContainer.OnColor
		text, quiet = sc.SecondaryContainer.OnColor, sc.SecondaryContainer.OnColor
	}
	if o.disabled {
		text = text.SetOpacity(token.OpacityLevel9)
	}
	return c.rows[i].Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					px := gtx.Dp(24)
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return o.icon(gtx, quiet) })
				}),
				layout.Rigid(layout.Spacer{Width: 14}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, o.text, token.TypestyleBodyLarge, text, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if o.where == "" {
								return layout.Dimensions{}
							}
							return label(gtx, o.where, token.TypestyleBodySmall, quiet, 1)
						}))
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Point{}
					return layout.Inset{Left: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if o.class != semantic.Unknown {
							return layoutState(gtx, o.class, o.selected)
						}
						return label(gtx, o.keys, token.TypestyleLabelMedium, quiet, 1)
					})
				}),
			)
		})
	})
}

// layoutState draws a switch, a box or a radio button as it is: the line around
// it takes the click.
func layoutState(gtx layout.Context, class semantic.ClassOp, on bool) layout.Dimensions {
	sc := scheme(gtx)
	line, height := gtx.Dp(2), gtx.Dp(20)
	size := image.Pt(height, height)
	if class == semantic.Switch {
		size.X = gtx.Dp(34)
	}
	radius := height / 2
	if class == semantic.CheckBox {
		radius = gtx.Dp(4)
	}
	color := sc.Outline
	if on {
		color = sc.Primary.Color
	}
	shape := clip.UniformRRect(image.Rectangle{Max: size}, radius)
	ring := func() {
		stroke := clip.UniformRRect(image.Rectangle{Max: size}.Inset(line/2), radius-line/2)
		paint.FillShape(gtx.Ops, color.AsNRGBA(), clip.Stroke{Path: stroke.Path(gtx.Ops), Width: float32(line)}.Op())
	}
	dot := func(at image.Point, r int, c token.MatColor) {
		paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Ellipse(image.Rectangle{Min: at.Sub(image.Pt(r, r)), Max: at.Add(image.Pt(r, r))}).Op(gtx.Ops))
	}
	switch {
	case class == semantic.RadioButton:
		ring()
		if on {
			dot(size.Div(2), gtx.Dp(5), color)
		}
	case !on:
		ring()
		if class == semantic.Switch {
			dot(image.Pt(radius, radius), gtx.Dp(5), color)
		}
	case class == semantic.Switch:
		paint.FillShape(gtx.Ops, color.AsNRGBA(), shape.Op(gtx.Ops))
		dot(image.Pt(size.X-radius, radius), gtx.Dp(7), sc.Primary.OnColor)
	default:
		paint.FillShape(gtx.Ops, color.AsNRGBA(), shape.Op(gtx.Ops))
		exact(gtx, size, func(gtx layout.Context) layout.Dimensions { return iconCheck(gtx, sc.Primary.OnColor) })
	}
	return layout.Dimensions{Size: size}
}
