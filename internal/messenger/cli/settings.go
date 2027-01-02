// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"slices"
	"strings"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
)

// The settings are those of the messenger with windows, by its sections and in
// its words, in the same files: what is changed here changes there. Those of
// the windows alone, how they look and what they are drawn with, are left to
// it. What the terminal has of its own is a section too (terminalPage). What
// the two share but for the drawing is in package settingrules.

// settingsPage is the first page, with the sections.
func (a *App) settingsPage() *page {
	p := &page{title: titled("settings.title")}
	p.rows = func(l localization.Catalog) []row {
		prefs := a.Preferences.Global()
		languages := localization.Languages()
		notify := "notify.on"
		if !prefs.Notify.Desktop {
			notify = "notify.off"
		}
		// The language is found in any of them: it may have been changed to one
		// the user does not read.
		var also []string
		for _, language := range languages {
			also = append(also, localization.For(string(language)).T("settings.language"), language.Name())
		}
		language := step(l.T("settings.language"), l.Language().Name(), slices.Index(languages, l.Language()), len(languages), func(i int) error {
			return a.Preferences.SetLanguage(string(languages[i]))
		})
		language.also = strings.Join(also, " ")
		rows := []row{a.section(l.T("cli.section_terminal"), "", a.terminalPage), language}
		if s, ok := storeAs[model.PremiumSource](a); ok {
			rows = append(rows, a.section(l.T("premium.title"), a.premiumText(l, s.Premium()), a.premiumPage))
		}
		rows = append(rows, a.section(l.T("settings.chats"), "", a.chatsPage))
		if _, ok := storeAs[model.FolderManager](a); ok {
			rows = append(rows, a.section(l.T("folders.title"), "", a.foldersPage))
		}
		security := ""
		if a.Protection != nil {
			security = l.T("security.off")
			if a.Protection.State().Enabled {
				security = l.T("security.on_short")
			}
		}
		if prefs.VisualPrivacy {
			security = strings.TrimPrefix(security+" · "+l.T("privacy.visual_on"), " · ")
		}
		rows = append(rows,
			a.section(l.T("settings.visibility"), "", a.visibilityPage),
			a.section(l.T("settings.notify"), l.T(notify), a.notifyPage),
			a.section(l.T("settings.privacy"), security, a.privacyPage),
			a.section(l.T("usage.data"), "", a.dataPage),
		)
		if a.Proxies != nil {
			use := l.T("settings.proxy_none")
			if p, ok := a.Proxies.Active(); ok {
				use = settingrules.ProxyTitle(p, l)
			}
			rows = append(rows, a.section(l.T("settings.proxy"), use, a.proxyPage))
		}
		if _, ok := storeAs[model.SessionsSource](a); ok {
			rows = append(rows, a.section(l.T("settings.devices"), "", a.devicesPage))
		}
		rows = append(rows, a.section(l.T("settings.integrations"), "", a.programsPage))
		return rows
	}
	return p
}

// global is a switch of the settings all accounts share: field finds it, and
// save keeps what it is of.
func global[T any](text string, get func() T, save func(T) error, field func(*T) *bool) row {
	v := get()
	return toggle(text, *field(&v), func(on bool) error {
		v := get()
		*field(&v) = on
		return save(v)
	})
}

// terminalPage has what the client in a terminal has of its own.
func (a *App) terminalPage() *page {
	return &page{title: titled("cli.section_terminal"), rows: func(l localization.Catalog) []row {
		get := func() preferences.Terminal { return a.Preferences.Global().Terminal }
		t := get()
		own := func(key string, on bool, set func(t *preferences.Terminal, on bool)) row {
			return toggle(l.T(key), on, func(on bool) error {
				t := get()
				set(&t, on)
				return a.Preferences.SetTerminal(t)
			})
		}
		where, at := "cli.pictures_over", 0
		if t.PicturesInWindow {
			where, at = "cli.pictures_window", 1
		}
		rows := []row{
			own("cli.mouse", !t.NoMouse, func(t *preferences.Terminal, on bool) { t.NoMouse = !on }),
		}
		if a.dust.braille {
			rows = append(rows, own("cli.spoiler_dust", !t.StillSpoilers, func(t *preferences.Terminal, on bool) { t.StillSpoilers = !on }))
		}
		rows = append(rows,
			heading(l.T("cli.section_pictures")),
		)
		if a.View != nil {
			rows = append(rows, step(l.T("cli.pictures_open"), l.T(where), at, 2, func(i int) error {
				t := get()
				t.PicturesInWindow = i == 1
				return a.Preferences.SetTerminal(t)
			}))
		}
		rows = append(rows,
			own("cli.pictures_inline", t.PicturesInHistory, func(t *preferences.Terminal, on bool) { t.PicturesInHistory = on }),
		)
		pixels := ""
		switch {
		case a.graphics:
			pixels = "cli.pictures_pixels"
		case a.sixel:
			pixels = "cli.pictures_sixel"
		}
		if pixels != "" {
			// Else the terminal has no pixels to offer.
			if a.graphics {
				rows = append(rows, own("cli.emoji_moving", !t.StillEmoji, func(t *preferences.Terminal, on bool) { t.StillEmoji = !on }),
					own("cli.gifs_moving", !t.StillGIFs, func(t *preferences.Terminal, on bool) { t.StillGIFs = !on }),
					own("cli.stickers_moving", !t.StillStickers, func(t *preferences.Terminal, on bool) { t.StillStickers = !on }))
			}
			rows = append(rows, own("cli.avatars", t.Avatars, func(t *preferences.Terminal, on bool) { t.Avatars = on }), own(pixels, !t.PicturesInBlocks, func(t *preferences.Terminal, on bool) { t.PicturesInBlocks = !on }))
		}
		return append(rows, words(l.T("cli.terminal_about")))
	}}
}

// notifyPage is how new messages are told of, which the client with windows
// does.
func (a *App) notifyPage() *page {
	groups := []struct {
		title, hint string
		keys        []string
	}{
		{"notify.global", "", []string{"desktop", "sound"}},
		{"notify.shown", "", []string{"name", "text"}},
		{"notify.chats", "notify.chats_hint", []string{"private", "groups", "channels"}},
		{"notify.from", "notify.all_accounts_hint", []string{"all_accounts"}},
	}
	return &page{title: titled("settings.notify"), rows: func(l localization.Catalog) []row {
		rows := []row{words(l.T("cli.notify_about"))}
		get := func() preferences.Notify { return a.Preferences.Global().Notify }
		for _, g := range groups {
			if g.title == "notify.from" && len(a.Accounts) < 2 {
				continue
			}
			rows = append(rows, heading(l.T(g.title)))
			for _, key := range g.keys {
				rows = append(rows, global(l.T("notify."+key), get, a.Preferences.SetNotify, func(n *preferences.Notify) *bool { return settingrules.NotifySwitch(n, key) }))
			}
			if g.hint != "" {
				rows = append(rows, words(l.T(g.hint)))
			}
		}
		return rows
	}}
}

// chatsPage is what is sent, read, translated and shown of messages.
func (a *App) chatsPage() *page {
	return &page{title: titled("settings.chats"), rows: func(l localization.Catalog) []row {
		prefs, g := a.Preferences, a.Preferences.Global()
		video, at := "settings.silent_video_gif", 0
		if g.SilentVideoAsVideo {
			video, at = "settings.silent_video_video", 1
		}
		sticker, gif := g.ConfirmSticker, g.ConfirmGIF
		read := func() preferences.AutoRead { return prefs.Global().AutoRead }
		look := func() preferences.Look { return prefs.Global().Look }
		mark := func(key, usual string, field func(*preferences.Look) *string) row {
			v := look()
			value := *field(&v)
			if value == "" {
				value = l.T(usual)
			}
			return leads(l.T(key), value, func() {
				v := look()
				a.settings.ask(question{label: l.T(key), text: *field(&v), hint: l.T("cli.mark_hint"), done: func(text string) string {
					v := look()
					*field(&v) = strings.TrimSpace(text)
					return problemOf(prefs.SetLook(v))
				}})
			})
		}
		rows := []row{
			step(l.T("settings.silent_video"), l.T(video), at, 2, func(i int) error { return prefs.SetSilentVideoAsVideo(i == 1) }),
			heading(l.T("settings.confirm")),
			toggle(l.T("settings.confirm_sticker"), sticker, func(on bool) error { return prefs.SetConfirmations(on, gif) }),
			toggle(l.T("settings.confirm_gif"), gif, func(on bool) error { return prefs.SetConfirmations(sticker, on) }),
			heading(l.T("settings.auto_read")),
			global(l.T("settings.auto_read_mentions"), read, prefs.SetAutoRead, func(r *preferences.AutoRead) *bool { return &r.Mentions }),
			global(l.T("settings.auto_read_reactions"), read, prefs.SetAutoRead, func(r *preferences.AutoRead) *bool { return &r.Reactions }),
			words(l.T("settings.auto_read_hint")),
		}
		if !prefs.VisibilityOf(a.accountID()).Ghost.Tells().Online {
			rows = append(rows, words(l.T("settings.auto_read_blocked")))
		}
		rows = append(rows, a.translationRows(l)...)
		return append(rows,
			heading(l.T("cli.section_messages")),
			global(l.T("look.seconds"), look, prefs.SetLook, func(v *preferences.Look) *bool { return &v.Seconds }),
			mark("look.edited_mark", "history.edited", func(v *preferences.Look) *string { return &v.EditedMark }),
			mark("look.deleted_mark", "history.deleted_mark", func(v *preferences.Look) *string { return &v.DeletedMark }),
		)
	}}
}

// problemOf is err as a question tells it.
func problemOf(err error) string { return settingrules.ErrorText(err) }

// translationRows are the chats' translation, which needs Premium unless the
// device translates.
func (a *App) translationRows(l localization.Catalog) []row {
	premium := false
	if s, ok := storeAs[model.PremiumSource](a); ok {
		premium = s.Premium().Active
	}
	get := func() preferences.Translation { return a.Preferences.Global().Translation }
	t := get()
	premium = premium || t.Device
	on := !t.Off && premium
	rows := []row{
		heading(l.T("translate.title")),
		toggle(l.T("translate.chats"), on, func(on bool) error {
			if on && !premium {
				a.tell(l.T("translate.premium"))
				return nil
			}
			t := get()
			t.Off = !on
			return a.Preferences.SetTranslation(t)
		}),
	}
	if on {
		to := t.To
		if to == "" {
			to = settingrules.DefaultTranslateTo(l, "")
		}
		var skip []string
		for _, code := range settingrules.TranslateSkip(t, l) {
			skip = append(skip, settingrules.LanguageName(l, code))
		}
		rows = append(rows,
			leads(l.T("translate.choose_to"), settingrules.LanguageName(l, to), func() {
				a.languages(l.T("translate.choose_to"), radio, func(code string) bool {
					to := get().To
					return code == to || to == "" && code == settingrules.DefaultTranslateTo(l, "")
				}, func(p *page, code string) error {
					t := get()
					t.To = code
					err := a.Preferences.SetTranslation(t)
					if err == nil {
						a.settings.closePage(p)
					}
					return err
				})
			}),
			leads(l.T("translate.skip"), strings.Join(skip, ", "), func() {
				a.languages(l.T("translate.skip"), box, func(code string) bool {
					return slices.Contains(settingrules.TranslateSkip(get(), l), code)
				}, func(_ *page, code string) error {
					t := get()
					codes := slices.Clone(settingrules.TranslateSkip(t, l))
					if i := slices.Index(codes, code); i < 0 {
						codes = append(codes, code)
					} else if codes = slices.Delete(codes, i, i+1); len(codes) == 0 {
						a.tell(l.T("translate.skip_one"))
						return nil
					}
					t.Skip = codes
					return a.Preferences.SetTranslation(t)
				})
			}))
	}
	return append(rows, words(l.T("translate.chats_about")))
}

// languages opens a page of the languages Telegram translates into, those
// marked first.
func (a *App) languages(title string, as func(on bool) mark, marked func(code string) bool, pick func(p *page, code string) error) {
	p := &page{title: named(title), filtered: true}
	l := a.catalog()
	codes := settingrules.SortedLanguages(l, settingrules.TranslationTargets)
	slices.SortStableFunc(codes, func(a, b string) int {
		switch x, y := marked(a), marked(b); {
		case x == y:
			return 0
		case x:
			return -1
		}
		return 1
	})
	p.rows = func(l localization.Catalog) []row {
		var out []row
		for _, code := range codes {
			name, native := settingrules.LanguageName(l, code), settingrules.NativeLanguageName(code)
			if !strings.Contains(strings.ToLower(name+" "+native+" "+code), p.query) {
				continue
			}
			if native != name {
				name += " (" + native + ")"
			}
			out = append(out, row{text: name, mark: as(marked(code)), act: func(int) error { return pick(p, code) }})
		}
		if len(out) == 0 {
			out = append(out, words(l.T("chat.not_found")))
		}
		return out
	}
	a.settings.open(p)
}

// query is text as it is looked for.
func query(text string) string { return strings.ToLower(strings.TrimSpace(text)) }
