// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/radio"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/player"
)

// askedPlayers are the kinds to ask among: the players, and after them any
// other app where Android offers those.
func askedPlayers(installed []player.Kind) []player.Kind {
	kinds := settingrules.DedicatedPlayers(installed)
	if slices.Contains(installed, player.System) {
		kinds = append(kinds, player.System)
	}
	return kinds
}

// playerChoice asks which of the installed players to open media in, the
// first time there is more than one to choose from.
type playerChoice struct {
	// viewer is the media viewer that asks, nil for the page itself. The
	// viewer lies over the page's dialogs, so the window draws the choice
	// after it: layoutPlayerChoice.
	viewer *mediaViewer
	modal  modal
	kinds  []player.Kind
	msg    model.Message
	start  time.Duration
	report func(error)
	// media is what plays it: what reads its file.
	media  *chatmedia.Manager
	cancel surface
	pick   map[player.Kind]*surface
}

// play opens m in the external player, asking which one first when the user
// has not chosen and more than one is installed.
func (p *chatPage) play(gtx layout.Context, m model.Message, report func(error), l localization.Catalog) {
	p.playFrom(gtx, m, -1, report, l)
}

// playFrom is play from start, a time from the start of m (below 0, from
// the start); m moves there when it plays already.
func (p *chatPage) playFrom(gtx layout.Context, m model.Message, start time.Duration, report func(error), l localization.Catalog) {
	p.playWith(gtx, p.media, m, start, report, l)
}

// playWith is playFrom of what media reads, a source other than the chat's.
func (p *chatPage) playWith(gtx layout.Context, media *chatmedia.Manager, m model.Message, start time.Duration, report func(error), l localization.Catalog) {
	report(nil)
	var chosen player.Kind
	if p.player != nil {
		chosen = p.player()
	}
	installed := player.Installed(p.customPlayers())
	kind, ask := settingrules.PlayerFor(chosen, installed)
	report = playerReport(report, l)
	switch {
	case ask:
		c := &p.playerChoice
		c.kinds, c.msg, c.start, c.report, c.media = askedPlayers(installed), m, start, report, media
		c.viewer = nil
		c.modal.Open()
		gtx.Execute(op.InvalidateCmd{})
	case kind == "":
		report(errors.New(settingrules.PlayerText(l, "player.none")))
	default:
		media.PlayFrom(m, kind, kind.Resolve(p.customPlayers()[kind]), start, report)
	}
}

// playFromViewer is playWith for v, which lies over the page.
func (p *chatPage) playFromViewer(gtx layout.Context, v *mediaViewer, media *chatmedia.Manager, m model.Message, start time.Duration, l localization.Catalog) {
	p.playWith(gtx, media, m, start, v.reportPlay, l)
	if p.playerChoice.modal.Shown() {
		p.playerChoice.viewer = v
	}
}

// playerAskedOver is the page whose choice of a player lies over a viewer,
// nil when none does: the viewer takes no input meanwhile.
func (a *App) playerAskedOver() *chatPage {
	for _, p := range a.chatPages() {
		if p.playerChoice.viewer != nil && p.playerChoice.modal.Shown() {
			return p
		}
	}
	return nil
}

// layoutPlayerChoice draws the choice of p over the viewer that asks, which
// gets the keyboard back after it.
func (a *App) layoutPlayerChoice(gtx layout.Context, p *chatPage) {
	c := &p.playerChoice
	p.playerDialog(gtx, a.catalog())
	if !c.modal.Shown() {
		c.viewer.focus = c.viewer.open
		c.viewer = nil
		a.window.Invalidate()
	}
}

// playerReport is report that says in the user's language why the browser
// would not play a file: the reason it gives is for developers.
func playerReport(report func(error), l localization.Catalog) func(error) {
	return func(err error) {
		if errors.Is(err, player.ErrCannotPlay) {
			err = errors.New(settingrules.PlayerText(l, "player.browser_cannot_play"))
		}
		if errors.Is(err, player.ErrNoApp) {
			err = errors.New(settingrules.PlayerText(l, "player.none"))
		}
		report(err)
	}
}

// customPlayers are the players the user pointed at, by kind.
func (p *chatPage) customPlayers() map[player.Kind]string {
	if p.playerPaths == nil {
		return nil
	}
	return p.playerPaths()
}

func (p *chatPage) playerDialog(gtx layout.Context, l localization.Catalog) {
	c := &p.playerChoice
	if !c.modal.Shown() {
		return
	}
	if c.pick == nil {
		c.pick = make(map[player.Kind]*surface)
	}
	for _, kind := range c.kinds {
		if c.pick[kind] == nil {
			c.pick[kind] = new(surface)
		}
	}
	if c.cancel.Clicked(gtx) {
		c.modal.Close()
	}
	for _, kind := range c.kinds {
		if c.pick[kind].Clicked(gtx) && !c.modal.closing {
			if p.setPlayer != nil {
				p.setPlayer(kind)
			}
			c.media.PlayFrom(c.msg, kind, kind.Resolve(p.customPlayers()[kind]), c.start, c.report)
			c.modal.Close()
		}
	}
	sc := scheme(gtx)
	c.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return c.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("player.ask"), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if len(c.kinds) < 2 {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						body := l.Format("player.ask_body", map[string]string{"first": c.kinds[0].Title(), "second": c.kinds[1].Title()})
						return label(gtx, body, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 4)
					})
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					buttons := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &c.cancel, l.T("history.cancel"))
					})}
					for _, kind := range c.kinds {
						buttons = append(buttons, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							title := kind.Title()
							if kind == player.System {
								// playerTitle's is too long for a phone.
								title = l.T("player.other")
							}
							return textButton(gtx, c.pick[kind], title)
						}))
					}
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx, buttons...)
				}),
			)
		}, defaultCardPadding)
	})
}

// playerSettings is the choice of the external player in the settings. Its
// last option, "", is to ask when a video opens, which is what the app does
// while the user has not chosen.
type playerSettings struct {
	height heightTransition
	radios *radio.Radios[player.Kind]
	// installed is looked up when the settings open, not on every frame,
	// and off the frame: finding the browser starts programs to ask their
	// versions, which may take a second. checked is set once it is known.
	installed []player.Kind
	checked   bool
	// find looks the players up: player.Installed, and the browser of Mini
	// Apps with it. looking is set while it runs; again, when the players
	// were asked for again meanwhile.
	find       func(custom map[player.Kind]string) []player.Kind
	looking    bool
	again      bool
	found      chan []player.Kind
	invalidate func()
	chosen     func() player.Kind
	choose     func(player.Kind)
	// paths are the players the user pointed at; programs, where they
	// point at them.
	paths    func() map[player.Kind]string
	programs map[player.Kind]*programSetting
}

func newPlayerSettings() *playerSettings {
	s := &playerSettings{programs: make(map[player.Kind]*programSetting), find: findPlayers, found: make(chan []player.Kind, 1)}
	for _, kind := range player.Kinds {
		// A fallback plays in a program set elsewhere, such as the browser.
		if kind.Fallback() {
			continue
		}
		s.programs[kind] = &programSetting{
			title: kind.Title(),
			found: func(ctx context.Context) (string, string, error) {
				path := kind.Find()
				if path == "" {
					return "", "", nil
				}
				about, err := player.Check(ctx, kind, path)
				return path, about, err
			},
			check: func(ctx context.Context, path string) (string, error) { return player.Check(ctx, kind, path) },
			custom: func() string {
				if s.paths == nil {
					return ""
				}
				return s.paths()[kind]
			},
			save: func(string) {},
		}
	}
	s.radios = radio.NewRadios(append(slices.Clone(player.Kinds), ""), "", func(kind player.Kind) {
		if s.choose != nil {
			s.choose(kind)
		}
	})
	// Nothing is chosen among players not found yet.
	for _, kind := range append(slices.Clone(player.Kinds), "") {
		s.radios.DisableOption(kind)
	}
	return s
}

// findPlayers is player.Installed, and the browser of Mini Apps looked for
// with it: the settings show it too, and a player may be the browser.
func findPlayers(custom map[player.Kind]string) []player.Kind {
	installed := player.Installed(custom)
	miniapp.Browser()
	return installed
}

// refresh looks for installed players again, as one may have been installed
// or removed since. It does not wait: what is found comes to receive, and
// what was found before is shown meanwhile.
func (s *playerSettings) refresh() {
	if s.looking {
		s.again = true
		return
	}
	var paths map[player.Kind]string
	if s.paths != nil {
		paths = s.paths()
	}
	s.looking = true
	find, found, invalidate := s.find, s.found, s.invalidate
	go func() {
		// Players that panic are not offered, as those not found.
		defer crash.Recover("find players", func(*crash.Panic) {
			found <- nil
			if invalidate != nil {
				invalidate()
			}
		})
		found <- find(paths)
		if invalidate != nil {
			invalidate()
		}
	}()
}

// receive takes the players found, once they are, and looks again when
// asked to meanwhile.
func (s *playerSettings) receive() {
	select {
	case installed := <-s.found:
		s.looking = false
		s.installed, s.checked = installed, true
		for _, kind := range player.Kinds {
			if s.has(kind) {
				s.radios.EnableOption(kind)
			} else {
				s.radios.DisableOption(kind)
			}
		}
		// There is nothing to ask about with one player or none.
		if len(settingrules.DedicatedPlayers(s.installed)) > 1 {
			s.radios.EnableOption("")
		} else {
			s.radios.DisableOption("")
		}
		if s.again {
			s.again = false
			s.refresh()
		}
	default:
	}
}

func (s *playerSettings) has(kind player.Kind) bool {
	for _, k := range s.installed {
		if k == kind {
			return true
		}
	}
	return false
}

// current is the player media open in; while the players are not known
// yet, the one chosen.
func (s *playerSettings) current() (player.Kind, bool) {
	var chosen player.Kind
	if s.chosen != nil {
		chosen = s.chosen()
	}
	if !s.checked {
		return chosen, false
	}
	return settingrules.PlayerFor(chosen, s.installed)
}

func (s *playerSettings) Update(gtx layout.Context) {
	for _, program := range s.programs {
		program.Update(gtx)
	}
	kind, _ := s.current()
	s.radios.SetValue(kind)
	s.radios.Update(gtx)
}

// subtitle is the line under the section on the main settings page.
func (s *playerSettings) subtitle(l localization.Catalog) string {
	kind, ask := s.current()
	name := settingrules.PlayerTitle(kind, l)
	switch {
	case !s.checked:
		name = l.T("program.searching")
	case ask:
		name = l.T("player.not_chosen")
	case kind == "":
		name = l.T("player.not_installed")
	}
	return l.Format("player.subtitle", map[string]string{"player": name})
}

func (s *playerSettings) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	kind, ask := s.current()
	hint := l.T("player.hint")
	if player.HandsOver {
		hint = settingrules.PlayerText(l, "player.hint")
	}
	switch {
	case !s.checked:
	case ask:
		hint = l.T("player.undecided")
	case kind == player.System:
		hint = settingrules.PlayerText(l, "player.fallback")
	case player.HandsOver:
	case kind == "":
		hint = settingrules.PlayerText(l, "player.none")
	case kind.Fallback() && len(settingrules.DedicatedPlayers(s.installed)) == 0:
		hint = settingrules.PlayerText(l, "player.fallback")
	case kind.Fallback():
		hint = l.T("player.browser")
	case len(settingrules.DedicatedPlayers(s.installed)) == 1:
		key := "player.only"
		if !slices.Contains(player.Kinds, player.MPV) {
			key += "_no_mpv"
		}
		hint = l.Format(key, map[string]string{"player": kind.Title()})
	}
	labels := map[player.Kind]string{"": l.T("player.ask_option")}
	for _, k := range player.Kinds {
		labels[k] = settingrules.PlayerTitle(k, l)
		if s.checked && !s.has(k) {
			labels[k] += " · " + l.T("player.not_installed")
		}
	}
	return settingsChoiceCard(gtx, &s.height, l.T("player.title"), hint, func(gtx layout.Context) layout.Dimensions {
		return s.radios.Layout(gtx, radio.LeadingKind, labels)
	})
}

// newBrowserSetting is the browser Mini Apps run in, as a program the user
// can point at.
func newBrowserSetting() *programSetting {
	return &programSetting{
		found: func(ctx context.Context) (string, string, error) {
			ref, banner := miniapp.AutoBrowser()
			return ref, banner, nil
		},
		check:  miniapp.CheckBrowser,
		custom: func() string { return "" },
		save:   func(string) {},
	}
}

// refreshPrograms looks for the programs of the integrations section again.
func (p *settingsPage) refreshPrograms() {
	p.players.invalidate = p.invalidate
	p.players.refresh()
	for _, program := range p.players.programs {
		program.refresh(context.Background(), p.invalidate)
	}
	p.browser.refresh(context.Background(), p.invalidate)
	p.browsers.refresh(context.Background(), p.invalidate)
	p.decoders.program.refresh(context.Background(), p.invalidate)
}

func (p *settingsPage) layoutIntegrations(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	p.browser.title = l.T("program.browser")
	p.browser.only = miniapp.OnlyBrowser()
	children := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.players.Layout(gtx, l)
	}), vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.decoders.stickers.Layout(gtx, l)
	}), vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.decoders.animations.Layout(gtx, l)
	}), vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.decoders.audio.Layout(gtx, l)
	}), vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.decoders.video.Layout(gtx, l)
	})}
	for _, kind := range []player.Kind{player.VLC, player.MPV} {
		// Where it does not run, as mpv on Windows 7, it is not offered, and
		// an app has no file to point at.
		if player.HandsOver || !slices.Contains(player.Kinds, kind) {
			continue
		}
		children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.players.programs[kind].Layout(gtx, l)
		}))
	}
	if !mediacodec.Supported {
		// Where the system's decoders stand in its place, no FFmpeg runs.
		children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.decoders.program.Layout(gtx, l)
		}))
	}
	children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.browser.Layout(gtx, l)
	}))
	if p.browser.only {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	}
	// The choice of which browser runs Mini Apps, under the card of the
	// browser found: it tells what the automatic one is.
	p.browsers.chosen, p.browsers.save = p.browser.custom, p.browser.save
	children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		p.browsers.Update(gtx)
		return p.browsers.Layout(gtx, l)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}
