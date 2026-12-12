// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"
	"gio-mw/widget/slider"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// The main window alone can open its forward picker and native Save As
// dialog. With none open, it opens, and takes the action on its first
// frame: see Music.request.
type musicAction struct {
	song    model.Message
	forward bool
}

func (a *App) takeMusicAction(gtx layout.Context) {
	if a.music == nil || a.history == nil {
		return
	}
	request := a.music.window.action.Swap(nil)
	if request == nil {
		return
	}
	p, m := a.history, request.song
	rights := p.rightsForChat(m.Key.ChatID, []model.Message{m})
	if request.forward {
		if rights.Forward || m.Playlist && !m.NoForwards && !p.frozen.Frozen() {
			a.window.PerformLater(system.ActionRaise)
			p.openForwardFrom(gtx, m.Key.ChatID, []model.Message{m}, false)
		}
	} else if rights.Save && p.saveWayOf(m) == saveAs {
		p.saveMessage(m, saveAs, a.catalog())
	}
}

type musicMenu struct {
	// panel opens and closes the menu as the window's other menus do.
	// drawn is the page it shows, kept while it closes after page is
	// cleared.
	panel contextMenu
	// sheet slides the settings up from below and fades them in, and
	// back the same way: its value is the motion's linear progress.
	sheet                 wdk.FloatTween
	switches              map[string]*wdk.FloatTween
	page, drawn           string
	collapse, more, heart surface
	outside, inside       widget.Clickable
	rows                  map[string]*surface
	list                  scroll.List
	progress              tabRow
	fine                  widget.Float
	pending               <-chan error
	saved                 bool
	// transitions are the settings' sliders of the transitions between
	// tracks, by row id, in half seconds.
	transitions map[string]*slider.Slider
}

// show opens page, or closes the menu for "". A closing menu keeps its
// rows and scroll position to draw them while it animates out.
func (m *musicMenu) show(page string) {
	m.page = page
	if page == "" {
		return
	}
	m.switches = nil
	m.rows = nil
	m.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
}

func (p *musicWindow) heart(gtx layout.Context, song model.Message) layout.Dimensions {
	store, ok := p.source.(model.SavedMusicStore)
	if !ok || song.Sending || song.NoForwards || song.Deleted {
		return layout.Dimensions{}
	}
	m := &p.menu
	m.saved = store.SavedMusic(song)
	icon, k := iconReacted, "menu.save_music"
	if m.saved {
		icon, k = iconLiked, "player.remove"
	}
	if m.pending != nil {
		gtx = gtx.Disabled()
	}
	return musicIcon(gtx, &m.heart, p.l.T(k), icon, 40, 40, 20, 25, token.MatColor{}, scheme(gtx).Primary.Color)
}

// Serialize with profile drags and additions. A retained queue must reflect
// the result even if the playlist page or the player window has closed.
func (p *musicWindow) toggleProfile(song model.Message) {
	store, ok := p.source.(model.SavedMusicStore)
	profile := p.profile
	if p.music != nil {
		profile = p.music.profileInfo()
	}
	if !ok || profile == nil || p.menu.pending != nil || song.NoForwards || song.Sending || song.Deleted {
		return
	}
	remove := p.menu.saved
	if remove != store.SavedMusic(song) {
		return
	}
	done := make(chan error, 1)
	p.menu.pending = done
	player, session := p.player, p.queuePanel.session
	finish := func(saved model.Message, err error) {
		defer p.w.Invalidate()
		defer func() { done <- err }()
		if err != nil || session == nil || !session.origin.own {
			return
		}
		player.changeQueue(session, func(q *musicQueue, current model.MessageKey) {
			if remove {
				id := profileIdentity(song.Media)
				kept := slices.DeleteFunc(slices.Clone(q.confirmed), func(m model.Message) bool { return m.Media != nil && profileIdentity(m.Media) == id })
				q.sync(kept, current)
			} else {
				q.sync(prependSavedSong(q.confirmed, saved), current)
			}
		})
	}
	if remove {
		profile.changeMusic(func(ctx context.Context, s model.SavedMusicStore) error { return s.RemoveMusic(ctx, song) }, musicResult{removed: &song}, func(err error) { finish(model.Message{}, err) })
	} else {
		profile.saveProfileSong(song, p.store.Me().ID, finish)
	}
}

var lineModes = []string{"", "horizontal", "vertical"}

func (p *musicWindow) updateMenu(gtx layout.Context) bool {
	m := &p.menu
	select {
	case err := <-m.pending:
		m.pending = nil
		if err != nil {
			p.orderError.Show(mediaErrorText(err))
		}
	default:
	}
	song, state, speed, ok := p.player.current()
	if !ok || song.Key != p.shown || song.Media == nil {
		m.show("")
		return false
	}
	if m.page == "" {
		switch {
		case m.collapse.Clicked(gtx):
			// The player collapses into the main window's bar, which
			// opens when it is not.
			if p.music != nil && p.request != nil && p.music.showOwner() {
				p.request.kept.Store(true)
			}
			p.w.PerformLater(system.ActionClose)
		case m.more.Clicked(gtx):
			m.show("more")
			// The button that opened the menu lets go of its focus, as
			// it does of its hover: the menu is what is used now.
			gtx.Execute(key.FocusCmd{})
		case m.heart.Clicked(gtx):
			p.toggleProfile(song)
		case p.speed.Clicked(gtx):
			m.show("speed")
			gtx.Execute(key.FocusCmd{})
		default:
			return false
		}
		return true
	}
	if m.outside.Clicked(gtx) {
		m.show("")
		return true
	}
	m.inside.Clicked(gtx)
	if ev, ok := gtx.Event(key.Filter{Name: key.NameEscape}); ok {
		if k, ok := ev.(key.Event); ok && k.State == key.Press {
			m.show("")
			return true
		}
	}
	if m.page == "speed" {
		dragging := m.fine.Dragging()
		moved := m.fine.Update(gtx)
		if (dragging || moved) && !m.fine.Dragging() {
			tempo := math.Round((0.5+1.5*float64(m.fine.Value))*20) / 20
			if tempo != speed {
				p.player.chooseTempo(p.shown, tempo)
				p.ownerChanged()
			}
		}
	}
	options := p.visual.prefs
	if m.page == "settings" {
		if i, clicked := m.progress.Clicked(gtx, max(0, slices.Index(lineModes, options.LineProgress)), 3); clicked {
			options.LineProgress = lineModes[i]
		}
	}
	for id, row := range m.rows {
		if !row.Clicked(gtx) {
			continue
		}
		switch id {
		case "compact":
			m.show("")
			if p.canCompact(gtx) {
				p.w.ResizeWindowed(musicInitialWidth, musicInitialHeight)
			}
		case "back":
			m.show("more")
		case "details", "settings":
			m.show(id)
		case "forward", "save":
			if p.music != nil {
				p.music.request(&musicAction{song: song, forward: id == "forward"})
			}
			m.show("")
		case "profile":
			p.toggleProfile(song)
			m.show("")
		case "colors":
			options.PlainCover = !options.PlainCover
		case "bar":
			options.PlainBar = !options.PlainBar
		case "rhythm":
			options.NoRhythm = !options.NoRhythm
		case "particles":
			options.NoParticles = !options.NoParticles
		case "online":
			if p.prefs != nil {
				_, online := p.prefs.MusicSettings()
				if err := p.prefs.SetOnlineLyrics(!online); err != nil {
					p.orderError.Show(mediaErrorText(err))
				} else if p.lyrics.open {
					p.lyrics.reset()
				}
			}
		default:
			if strings.HasPrefix(id, "copy.") {
				// A detail copies its value, as the profile's do.
				for _, r := range p.menuRows(gtx, m.page, song, state, speed) {
					if r.id == id {
						gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(r.value))})
						p.orderError.Show(p.l.T("info.copied"))
						break
					}
				}
				break
			}
			for _, tempo := range musicSpeeds {
				if id == speedText(tempo) {
					p.player.chooseTempo(p.shown, tempo)
					p.ownerChanged()
					m.show("")
					break
				}
			}
		}
		break
	}
	if options != p.visual.prefs && p.prefs != nil {
		if err := p.prefs.SetMusicAppearance(options); err != nil {
			p.orderError.Show(mediaErrorText(err))
		}
	}
	return true
}

type musicMenuRow struct {
	id, title, value string
	icon             wdk.IconWidget
	toggle, on       bool
}

func (p *musicWindow) menuRows(gtx layout.Context, page string, song model.Message, state audioState, speed float64) []musicMenuRow {
	l, m := p.l, &p.menu
	var rows []musicMenuRow
	action := func(id, k string, icon wdk.IconWidget) {
		rows = append(rows, musicMenuRow{id: id, title: l.T(k), icon: icon})
	}
	switch page {
	case "more":
		if !song.NoForwards && !song.Sending && !song.Deleted {
			_, forward := p.source.(model.MessageForwarder)
			if song.Playlist {
				_, forward = p.source.(model.ComposerStore)
			}
			save := song.Media.ID != ""
			if s, ok := p.source.(model.RightsSource); ok && !song.Playlist {
				rights := s.MessageRights(song.Key.ChatID, []model.Message{song})
				forward = forward && rights.Forward
				save = save && rights.Save
			}
			if forward {
				action("forward", "menu.forward", iconForward)
			}
			if save {
				action("save", "menu.save_as", iconDownload)
			}
			if _, ok := p.source.(model.SavedMusicStore); ok && m.pending == nil {
				if m.saved {
					action("profile", "player.remove", iconLiked)
				} else {
					action("profile", "menu.save_music", iconReacted)
				}
			}
		}
		action("details", "player.details", iconSongInfo)
		if p.canCompact(gtx) {
			action("compact", "player.compact", iconCompactPlayer)
		}
		action("settings", "player.settings", iconSettings)
	case "details":
		action("back", "settings.back", iconBack)
		field := func(k, value string) {
			if value != "" {
				rows = append(rows, musicMenuRow{id: "copy." + k, title: l.T("player." + k), value: value})
			}
		}
		media := song.Media
		format := map[string]string{"audio/mpeg": "MP3", "audio/mp3": "MP3", "audio/flac": "FLAC", "audio/x-flac": "FLAC", "audio/wav": "WAV", "audio/x-wav": "WAV", "audio/mp4": "M4A", "audio/ogg": "Ogg", "audio/opus": "Opus"}[media.MIMEType]
		if format == "" {
			format = media.MIMEType
		}
		field("format", format)
		duration, size := state.duration, state.bytes
		if duration <= 0 {
			duration = media.Duration
		}
		if size <= 0 {
			size = media.Size
		}
		if duration > 0 && size > 0 {
			field("bitrate", fmt.Sprintf(l.T("player.kbps"), int(math.Round(float64(size)*8/duration.Seconds()/1000))))
		}
		if state.rate > 0 {
			field("rate", fmt.Sprintf("%g kHz", float64(state.rate)/1000))
		}
		if size > 0 {
			field("size", sizeText(l, size))
		}
		if duration > 0 {
			field("duration", playTime(duration))
		}
		field("file", strings.TrimSpace(media.FileName))
	case "settings":
		action("back", "player.settings", iconBack)
		opt := p.visual.prefs
		setting := func(id string, on bool) {
			rows = append(rows, musicMenuRow{id: id, title: l.T("player." + id), toggle: true, on: on})
		}
		setting("colors", !opt.PlainCover)
		setting("bar", !opt.PlainBar)
		setting("rhythm", !opt.NoRhythm)
		setting("particles", !opt.NoParticles)
		online := false
		if p.prefs != nil {
			_, online = p.prefs.MusicSettings()
		}
		setting("online", online)
		rows[len(rows)-1].value = l.T("player.online_hint")
		for _, t := range transitionSettings {
			ms := *transitionMs(&opt, t.id)
			rows = append(rows, musicMenuRow{title: l.T(t.title), value: transitionText(l, time.Duration(ms)*time.Millisecond)}, musicMenuRow{id: t.id})
		}
		rows = append(rows, musicMenuRow{title: l.T("player.line")}, musicMenuRow{id: "line"})
	case "speed":
		rows = append(rows, musicMenuRow{id: "fine"})
		for _, tempo := range musicSpeeds {
			row := musicMenuRow{id: speedText(tempo), title: speedText(tempo)}
			if tempo == speed {
				row.icon = iconCheck
			}
			rows = append(rows, row)
		}
	}
	return rows
}

func (p *musicWindow) layoutMenu(gtx layout.Context, song model.Message, state audioState, speed float64, anchors image.Rectangle) {
	m := &p.menu
	open := m.page != ""
	if open && m.page != m.drawn {
		// Another page opens afresh from its own button.
		m.panel = contextMenu{}
		m.sheet = wdk.FloatTween{Duration: token.DurationMedium2, Easing: &token.EasingLinear}
		m.sheet.AnimateFor(gtx, wdk.AnimationMenu, 0)
		m.drawn = m.page
	}
	page := m.drawn
	if page == "" {
		return
	}
	var visibility float32
	if page == "settings" {
		// Eased after the linear progress, closing plays the opening
		// backwards.
		visibility = float32(token.EasingStandard.Ease(float64(m.sheet.AnimateFor(gtx, wdk.AnimationMenu, boolAmount(open)))))
	} else {
		visibility = m.panel.animate(gtx, open)
	}
	if visibility == 0 && !open {
		m.drawn = ""
		return
	}
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	// The player dims under the menu, fading with it.
	fillRect(gtx, token.MatColor{A: uint8(math.Round(98 * float64(visibility)))}, size)
	if open {
		m.outside.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: size} })
	}
	rows := p.menuRows(gtx, page, song, state, speed)
	if m.rows == nil {
		m.rows = map[string]*surface{}
	}
	if m.switches == nil {
		m.switches = map[string]*wdk.FloatTween{}
	}
	width, height := gtx.Dp(260), gtx.Dp(48)
	// visible is how high the panel is, by its rows: all of them, but in
	// the settings.
	visible := 0
	padding := gtx.Dp(8)
	available := image.Pt(max(0, size.X-2*padding), max(0, size.Y-2*padding))
	switch page {
	case "settings":
		width = gtx.Dp(400)
		height = min(gtx.Dp(62), max(gtx.Dp(54), available.Y/max(1, len(rows))))
		// The sheet shows its switches, and half the row after them, to
		// tell that the rest scrolls up from under them: the sliders of
		// the transitions and the line's fill.
		switches := 0
		for i, r := range rows {
			if r.toggle {
				switches = i + 1
			}
		}
		if switches > 0 && switches < len(rows) {
			height = min(gtx.Dp(62), max(gtx.Dp(54), available.Y*2/(2*switches+1)))
			visible = switches*height + height/2
		}
	case "details":
		width = gtx.Dp(320)
		height = gtx.Dp(56)
	case "speed":
		width = gtx.Dp(220)
	}
	if visible == 0 {
		visible = len(rows) * height
	}
	panel := image.Pt(min(width, available.X), min(visible, available.Y))
	if panel.X == 0 || panel.Y == 0 {
		return
	}
	// Align overflow and its details below the right button, opening from
	// its corner. Speed opens above the left button. Settings remains a
	// centered bottom sheet.
	at := image.Pt(anchors.Max.X-panel.X, anchors.Min.Y+gtx.Dp(4))
	corner := menuFromTopRight
	switch page {
	case "speed":
		at = image.Pt(anchors.Min.X, anchors.Max.Y-gtx.Dp(4)-panel.Y)
		corner = menuFromBottomLeft
	case "settings":
		at = image.Pt((size.X-panel.X)/2, size.Y-padding-panel.Y)
	}
	at.X = max(padding, min(at.X, size.X-padding-panel.X))
	at.Y = max(padding, min(at.Y, size.Y-padding-panel.Y))
	radius := gtx.Dp(18)
	content := func(gtx layout.Context) layout.Dimensions {
		panel := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: panel}, radius).Push(gtx.Ops).Pop()
		base := sc.SurfaceContainer
		if page == "settings" {
			base = sc.Surface.Color
		}
		fillRect(gtx, base, panel)
		m.inside.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return layout.Dimensions{Size: panel} })
		return m.list.Layout(gtx, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
			row := rows[i]
			size := image.Pt(panel.X, height)
			gtx.Constraints = layout.Exact(size)
			// A setting is a card inset in its row: the surface fills it,
			// and its hover and ripple keep to the card's corners. The
			// sheet's back row hovers in the same inset, without a card.
			style := surfaceStyle{button: row.title, content: sc.Surface.OnColor}
			if page == "settings" && (row.toggle || row.id == "back") {
				inset := gtx.Dp(8)
				style.area = image.Rect(inset, 0, max(inset, size.X-inset), size.Y-gtx.Dp(2))
				style.radius = gtx.Dp(14)
				if row.toggle {
					style.background = sc.SurfaceContainer
				} else {
					// From the sheet's top edge too.
					style.area.Min.Y = inset
				}
			}
			switch row.id {
			case "line":
				titles := []string{p.l.T("player.off"), p.l.T("player.horizontal"), p.l.T("player.vertical")}
				active := max(0, slices.Index(lineModes, p.visual.prefs.LineProgress))
				if size.X >= gtx.Dp(350) {
					return m.progress.Layout(gtx, titles, active)
				}
				m.progress.titles = titles
				return m.progress.LayoutWith(gtx, len(titles), active, func(gtx layout.Context, i int, col token.MatColor) layout.Dimensions {
					return centeredLabel(gtx, titles[i], token.TypestyleLabelMedium, col, 2)
				})
			case "fade", "overlap", "manual_fade", "manual_overlap":
				return p.transitionSlider(gtx, row.id)
			case "fine":
				if !m.fine.Dragging() {
					m.fine.Value = float32((speed - 0.5) / 1.5)
				}
				fillRect(gtx, sc.PrimaryContainer.Color, image.Pt(int(float32(size.X)*m.fine.Value), size.Y))
				value := math.Round((0.5+1.5*float64(m.fine.Value))*20) / 20
				layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, speedText(value), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
				})
				return m.fine.Layout(gtx, layout.Horizontal, 0)
			}
			content := func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if row.icon == nil {
								return layout.Dimensions{}
							}
							return layout.Inset{Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								d := gtx.Dp(22)
								return exact(gtx, image.Pt(d, d), func(gtx layout.Context) layout.Dimensions { return row.icon(gtx, sc.Primary.Color) })
							})
						}),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.Y = 0
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									style := token.TypestyleBodyLarge
									if row.id == "back" && page == "settings" {
										style = token.TypestyleTitleLargeEmphasized
									}
									return label(gtx, row.title, style, sc.Surface.OnColor, 1)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									if row.value == "" {
										return layout.Dimensions{}
									}
									return label(gtx, row.value, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
								}))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !row.toggle {
								return layout.Dimensions{}
							}
							slide := m.switches[row.id]
							if slide == nil {
								slide = &wdk.FloatTween{}
								m.switches[row.id] = slide
							}
							t := slide.AnimateFor(gtx, wdk.AnimationCheckboxSlider, boolAmount(row.on))
							bg := token.LerpColor(sc.OutlineVariant, sc.Primary.Color, t)
							fg := token.LerpColor(sc.Surface.Color, sc.Primary.OnColor, t)
							x := gtx.Dp(unit.Dp(3 + 18*t))
							track := image.Pt(gtx.Dp(44), gtx.Dp(26))
							fillRounded(gtx, bg, track, track.Y/2)
							offset(gtx, image.Pt(x, gtx.Dp(3)), func(gtx layout.Context) layout.Dimensions {
								d := gtx.Dp(20)
								fillRounded(gtx, fg, image.Pt(d, d), d/2)
								return layout.Dimensions{}
							})
							return layout.Dimensions{Size: track}
						}))
				})
			}
			if row.id == "" {
				return content(gtx)
			}
			b := m.rows[row.id]
			if b == nil {
				b = new(surface)
				m.rows[row.id] = b
			}
			return b.Layout(gtx, size, style, content)
		})
	}
	if page != "settings" {
		m.panel.Layout(gtx, open, image.Rectangle{Min: at, Max: at.Add(panel)}, corner, radius, content)
		return
	}
	if !open {
		// A closing sheet takes no input.
		gtx = gtx.Disabled()
	}
	offset(gtx, at.Add(image.Pt(0, int(float32(gtx.Dp(72))*(1-visibility)))), func(gtx layout.Context) layout.Dimensions {
		defer paint.PushOpacity(gtx.Ops, visibility).Pop()
		return exact(gtx, panel, content)
	})
}

// transitionStep is a step of the sliders of the transitions, in ms.
const transitionStep = 500

// transitionText is how long a transition is, in seconds, or off.
func transitionText(l localization.Catalog, d time.Duration) string {
	if d <= 0 {
		return l.T("player.off")
	}
	return fmt.Sprintf(l.T("player.seconds"), strconv.FormatFloat(d.Seconds(), 'g', 3, 64))
}

// transitionSettings are the sliders of the transitions between tracks, by
// row id, with the keys of their titles: the queue going on by itself, then
// the user moving on.
var transitionSettings = []struct{ id, title string }{
	{"fade", "player.fade"}, {"overlap", "player.overlap"},
	{"manual_fade", "player.manual_fade"}, {"manual_overlap", "player.manual_overlap"},
}

// transitionMs is the setting of the slider of id in o, in milliseconds.
func transitionMs(o *preferences.MusicAppearance, id string) *int {
	switch id {
	case "overlap":
		return &o.OverlapMs
	case "manual_fade":
		return &o.ManualFadeMs
	case "manual_overlap":
		return &o.ManualOverlapMs
	}
	return &o.FadeMs
}

// transitionSlider is the slider of a transition between tracks, by its row
// id, which keeps the choice and gives it to the player at once: the
// player plays on without the main window, which gives it the settings
// otherwise.
func (p *musicWindow) transitionSlider(gtx layout.Context, id string) layout.Dimensions {
	m := &p.menu
	if m.transitions == nil {
		m.transitions = map[string]*slider.Slider{}
	}
	steps := preferences.MusicTransitionMaxMs / transitionStep
	o := p.visual.prefs
	current := min(max(*transitionMs(&o, id)/transitionStep, 0), steps)
	s := m.transitions[id]
	if s == nil {
		options := make([]int, steps+1)
		for i := range options {
			options[i] = i
		}
		s = slider.StandardSlider(options, current, func(v int) {
			o := p.visual.prefs
			*transitionMs(&o, id) = v * transitionStep
			p.visual.prefs = o
			p.player.setTransitions(o.Transitions())
			if p.prefs != nil {
				if err := p.prefs.SetMusicAppearance(o); err != nil {
					p.orderError.Show(mediaErrorText(err))
				}
			}
		})
		m.transitions[id] = s
	} else if s.GetValue() != current {
		s.SetValue(current)
	}
	return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, s.Layout)
	})
}
