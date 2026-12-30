// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"path/filepath"
	"slices"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/mediacodec"
	"komarugram/pkg/miniapp"
	"komarugram/pkg/player"
	"komarugram/pkg/video"
)

// program is one the clients start: the one found, or one the user pointed at.
type program struct {
	title  string
	custom func() string
	save   func(path string) error
	check  func(ctx context.Context, path string) (string, error)
	find   func(ctx context.Context) (path, about string, err error)

	// path, about and err are what was found, once looked is set; checked is
	// the file pointed at that about2 and err2 are of.
	looked, busy bool
	path, about  string
	err          error
	checked      string
	about2       string
	err2         error
}

func (a *App) programs() (ffmpeg, browser *program, players map[player.Kind]*program) {
	prefs := a.Preferences
	ffmpeg = &program{title: "FFmpeg", check: video.CheckFFmpeg, save: prefs.SetFFmpegPath,
		custom: func() string { return prefs.Global().FFmpegPath },
		find: func(ctx context.Context) (string, string, error) {
			path := video.ResolveFFmpeg("")
			if path == "" {
				return "", "", nil
			}
			about, err := video.CheckFFmpeg(ctx, path)
			return path, about, err
		}}
	browser = &program{title: a.catalog().T("program.browser"), check: miniapp.CheckBrowser, save: prefs.SetBrowserPath,
		custom: func() string { return prefs.Global().BrowserPath },
		find: func(context.Context) (string, string, error) {
			ref, banner := miniapp.AutoBrowser()
			return ref, banner, nil
		}}
	players = map[player.Kind]*program{}
	for _, kind := range player.Kinds {
		// A fallback plays in a program set elsewhere, such as the browser.
		if kind.Fallback() {
			continue
		}
		players[kind] = &program{title: kind.Title(),
			custom: func() string { return prefs.Global().PlayerPaths()[kind] },
			save:   func(path string) error { return prefs.SetPlayerPath(kind, path) },
			check:  func(ctx context.Context, path string) (string, error) { return player.Check(ctx, kind, path) },
			find: func(ctx context.Context) (string, string, error) {
				path := kind.Find()
				if path == "" {
					return "", "", nil
				}
				about, err := player.Check(ctx, kind, path)
				return path, about, err
			}}
	}
	return ffmpeg, browser, players
}

// look finds the program, and asks the one pointed at what it is.
func (s *program) look(a *App) {
	if s.busy {
		return
	}
	s.busy = true
	custom := s.custom()
	var path, about, about2 string
	var err2 error
	a.request("find "+s.title, func(ctx context.Context) (err error) {
		if custom != "" {
			about2, err2 = s.check(ctx, custom)
		}
		path, about, err = s.find(ctx)
		return err
	}, func(err error) {
		s.busy, s.looked = false, true
		s.path, s.about, s.err = path, about, err
		s.checked, s.about2, s.err2 = custom, about2, err2
	})
}

// state is the program in a few words.
func (s *program) state(l localization.Catalog) string {
	switch custom := s.custom(); {
	case custom != "":
		return l.T("program.custom") + ", " + filepath.Base(custom)
	case !s.looked:
		return l.T("program.searching")
	case s.path == "":
		return l.T("cli.program_missing")
	}
	return l.T("program.found")
}

// page points the clients at another file, or back at the one found. changed
// is called after either.
func (s *program) page(a *App, changed func()) *page {
	checking := false
	return &page{title: named(s.title), rows: func(l localization.Catalog) []row {
		var rows []row
		tell := func(about string, err error) {
			if err != nil {
				rows = append(rows, warn(settingrules.ProgramErrorText(err, s.title, l)))
			} else if about != "" {
				rows = append(rows, words(about))
			}
		}
		custom := s.custom()
		switch {
		case custom != "":
			rows = append(rows, words(l.T("program.custom")+": "+custom))
			if s.checked == custom {
				tell(s.about2, s.err2)
			}
		case !s.looked:
			rows = append(rows, words(l.T("program.searching")))
		case s.path == "":
			rows = append(rows, words(l.T("program.not_found")))
		default:
			rows = append(rows, words(l.T("program.found")+": "+s.path))
			tell(s.about, s.err)
		}
		if checking {
			return append(rows, words(l.T("proxy.checking")))
		}
		rows = append(rows, do(l.T("program.choose"), func() {
			a.settings.ask(question{label: l.T("cli.program_path"), text: custom, done: func(path string) string {
				if path == "" {
					return ""
				}
				checking = true
				var about string
				a.request("check "+s.title, func(ctx context.Context) (err error) {
					about, err = s.check(ctx, path)
					return err
				}, func(err error) {
					if checking = false; err == nil {
						err = s.save(path)
					}
					if err != nil {
						a.tell(l.T("program.rejected") + ": " + settingrules.ProgramErrorText(err, s.title, l))
						return
					}
					s.checked, s.about2, s.err2 = path, about, nil
					changed()
				})
				return ""
			}})
		}))
		if custom != "" {
			rows = append(rows, row{text: l.T("program.reset"), act: func(int) error {
				err := s.save("")
				changed()
				return err
			}})
		}
		return rows
	}}
}

// programsPage is what plays media, in the windows of either client, and which
// programs they start for it.
func (a *App) programsPage() *page {
	prefs := a.Preferences
	ffmpeg, browser, players := a.programs()
	var installed []player.Kind
	var browsers []miniapp.FoundBrowser
	looked, searched := false, false
	find := func() {
		custom := prefs.Global().PlayerPaths()
		var got []player.Kind
		a.request("find players", func(context.Context) error {
			got = player.Installed(custom)
			return nil
		}, func(error) { installed, looked = got, true })
	}
	find()
	var found []miniapp.FoundBrowser
	a.request("find browsers", func(context.Context) error {
		found = miniapp.FoundBrowsers()
		return nil
	}, func(error) { browsers, searched = found, true })
	ffmpeg.look(a)
	browser.look(a)
	for _, s := range players {
		s.look(a)
	}
	decoder := func(l localization.Catalog, d settingrules.Decoder, chosen string, save func(string) error) []row {
		at := slices.Index(d.Options, d.Current(chosen, prefs.Global().FFmpegPath))
		rows := []row{step(l.T(d.Title), d.Label(l, d.Options[max(at, 0)]), at, len(d.Options), func(i int) error {
			return save(settingrules.DecoderSetting(d.Options[i]))
		})}
		if d.Hint != "" {
			rows = append(rows, words(l.T(d.Hint)))
		}
		return rows
	}
	return &page{title: titled("settings.integrations"), rows: func(l localization.Catalog) []row {
		g := prefs.Global()
		rows := []row{heading(l.T("player.title"))}
		current, ask := settingrules.PlayerFor(g.Player, installed)
		if !looked {
			rows = append(rows, words(l.T("program.searching")))
		}
		for _, kind := range player.Kinds {
			if looked && slices.Contains(installed, kind) {
				rows = append(rows, row{text: settingrules.PlayerTitle(kind, l), mark: radio(kind == current && !ask), act: func(int) error { return prefs.SetPlayer(kind) }})
			}
		}
		if len(settingrules.DedicatedPlayers(installed)) > 1 {
			rows = append(rows, row{text: l.T("player.ask_option"), mark: radio(ask), act: func(int) error { return prefs.SetPlayer("") }})
		}
		if looked && len(installed) == 0 {
			rows = append(rows, words(settingrules.PlayerText(l, "player.none")))
		}
		rows = append(rows, heading(l.T("cli.section_players")))
		rows = append(rows, decoder(l, settingrules.StickerDecoder(mediacodec.Supported), g.StickerPlayer, prefs.SetStickerPlayer)...)
		rows = append(rows, decoder(l, settingrules.AnimationDecoder(), g.AnimationPlayer, prefs.SetAnimationPlayer)...)
		rows = append(rows, decoder(l, settingrules.AudioDecoder(), g.AudioPlayer, prefs.SetAudioPlayer)...)
		rows = append(rows, decoder(l, settingrules.VideoDecoder(), g.VideoPlayer, prefs.SetVideoPlayer)...)
		if a.View == nil {
			rows = append(rows, words(l.T("cli.no_viewer")))
		}
		rows = append(rows, heading(l.T("cli.section_programs")))
		add := func(s *program, changed func()) {
			r := leads(s.title, s.state(l), func() { a.settings.open(s.page(a, changed)) })
			r.waits = !s.looked && s.custom() == ""
			rows = append(rows, r)
		}
		for _, kind := range player.Kinds {
			if s := players[kind]; s != nil {
				add(s, find)
			}
		}
		if !mediacodec.Supported {
			// Where the system's decoders stand in its place, no FFmpeg runs.
			add(ffmpeg, func() {})
		}
		add(browser, func() {})
		if miniapp.OnlyBrowser() {
			return rows
		}
		rows = append(rows, heading(l.T("browserchoice.title")))
		if !searched {
			return append(rows, words(l.T("program.searching")))
		}
		if len(browsers) == 0 {
			return append(rows, words(l.T("browserchoice.none")))
		}
		listed := g.BrowserPath == ""
		for _, b := range browsers {
			if b.Ref != "" {
				listed = listed || b.Ref == g.BrowserPath
				rows = append(rows, row{text: b.Banner, mark: radio(b.Ref == g.BrowserPath), act: func(int) error { return prefs.SetBrowserPath(b.Ref) }})
			}
		}
		if !listed {
			rows = append(rows, row{text: filepath.Base(g.BrowserPath), mark: radioOn, act: func(int) error { return nil }})
		}
		return append(rows,
			row{text: l.T("browserchoice.auto"), mark: radio(g.BrowserPath == ""), act: func(int) error { return prefs.SetBrowserPath("") }},
			words(l.T("browserchoice.hint")))
	}}
}
