// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"regexp"
	"slices"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
)

// visibilityPage is what others see of the account, and what the client shows
// and keeps of them.
func (a *App) visibilityPage() *page {
	p := &page{title: titled("settings.visibility")}
	// saving is set while Telegram is told of the archive's rule.
	saving := false
	if s, ok := storeAs[model.ArchiveMuteStore](a); ok {
		a.request("archive and mute", s.RefreshArchiveMute, func(error) {})
	}
	p.rows = func(l localization.Catalog) []row {
		id := a.accountID()
		v := a.Preferences.VisibilityOf(id)
		set := func(key string, field func(*preferences.Visibility) *bool) row {
			return toggle(l.T(key), *field(&v), func(on bool) error {
				return a.Preferences.ChangeVisibility(id, func(v *preferences.Visibility) { *field(v) = on })
			})
		}
		// hidden is a box of what is hidden: the settings keep the opposite.
		hidden := func(key string, field func(*preferences.Visibility) *bool) row {
			return toggle(l.T(key), !*field(&v), func(on bool) error {
				return a.Preferences.ChangeVisibility(id, func(v *preferences.Visibility) { *field(v) = !on })
			})
		}
		var rows []row
		if id != "" {
			rows = append(rows, toggle(l.T("visibility.pin"), a.Preferences.VisibilityPinned(id), func(on bool) error {
				return a.Preferences.PinVisibility(id, on)
			}), words(l.T("visibility.pin_body")))
		}
		filters := l.T("notify.off")
		if v.Filters.Enabled {
			filters = l.T("notify.on")
		}
		rows = append(rows,
			leads(l.T("filters.title"), filters, func() { a.settings.open(a.filtersPage()) }),

			heading(l.T("cli.section_ghost")),
			set("ghost.title", func(v *preferences.Visibility) *bool { return &v.Ghost.On }),
			words(l.T("ghost.body")))
		for i, key := range settingrules.GhostHidden {
			rows = append(rows, hidden("ghost."+key, func(v *preferences.Visibility) *bool { return settingrules.GhostKeeps(&v.Ghost)[i] }))
		}
		when, at := "ghost.send_now", 0
		if v.Ghost.SendLater {
			when, at = "ghost.send_later", 1
		}
		rows = append(rows,
			step(l.T("cli.ghost_sending"), l.T(when), at, 2, func(i int) error {
				return a.Preferences.ChangeVisibility(id, func(v *preferences.Visibility) { v.Ghost.SendLater = i == 1 })
			}),
			words(l.T("ghost.send_body")),
			set("ghost.interact", func(v *preferences.Visibility) *bool { return &v.Ghost.ReadOnInteract }),
			words(l.T("ghost.interact_body")),

			heading(l.T("cli.section_calm")),
			set("visibility.calm", func(v *preferences.Visibility) *bool { return &v.Calm.On }),
			words(l.T("visibility.calm_body")),
			hidden("visibility.calm_online", func(v *preferences.Visibility) *bool { return &v.Calm.KeepOnline }),
			hidden("visibility.calm_read", func(v *preferences.Visibility) *bool { return &v.Calm.KeepRead }),
			set("visibility.calm_mentions", func(v *preferences.Visibility) *bool { return &v.Calm.HideMentions }),
			set("visibility.calm_reactions", func(v *preferences.Visibility) *bool { return &v.Calm.HideReactions }),
			set("visibility.calm_paid", func(v *preferences.Visibility) *bool { return &v.Calm.HidePaid }),

			heading(l.T("nav.archive")),
			set("cli.archive_show", func(v *preferences.Visibility) *bool { return &v.ChatArchive }),
			words(l.T("privacy.chat_archive_body")))
		rows = append(rows, a.archiveMuteRows(l, &saving)...)

		days := slices.Clone(settingrules.JournalDays)
		if !slices.Contains(days, v.Journal.Days) {
			days = append(days, v.Journal.Days)
			slices.Sort(days)
		}
		return append(rows,
			heading(l.T("cli.section_badges")),
			set("badges.hide", func(v *preferences.Visibility) *bool { return &v.HidePeerBadges }),
			hidden("badges.hide_arrows", func(v *preferences.Visibility) *bool { return &v.KeepPeerArrows }),
			hidden("badges.hide_faces", func(v *preferences.Visibility) *bool { return &v.KeepPeerFaces }),
			words(l.T("badges.hide_body")),

			heading(l.T("keep.title")),
			set("keep.deleted", func(v *preferences.Visibility) *bool { return &v.Keep.Deleted }),
			words(l.T("keep.deleted_body")),
			set("keep.edits", func(v *preferences.Visibility) *bool { return &v.Keep.Edits }),

			heading(l.T("journal.title")),
			set("journal.record", func(v *preferences.Visibility) *bool { return &v.Journal.On }),
			step(l.T("cli.journal_days"), l.Count("duration.days", v.Journal.Days, nil), slices.Index(days, v.Journal.Days), len(days), func(i int) error {
				return a.Preferences.ChangeVisibility(id, func(v *preferences.Visibility) { v.Journal.Days = days[i] })
			}),
			words(l.T("journal.body")),
		)
	}
	return p
}

// archiveMuteRows are the rule for new chats of strangers: Telegram's, for who
// has Premium, or Local Premium's.
func (a *App) archiveMuteRows(l localization.Catalog, saving *bool) []row {
	s, ok := storeAs[model.ArchiveMuteStore](a)
	if !ok {
		return nil
	}
	state, parts := s.ArchiveMute(), a.localPremium()
	text := l.T("privacy.archive_mute")
	if !state.CanEnable && !state.Enabled && parts.ArchiveMute {
		return []row{toggle(text, parts.ArchiveMuteEnabled, func(on bool) error {
			parts := a.localPremium()
			parts.ArchiveMuteEnabled = on
			return a.setLocalPremium(parts)
		}), words(l.T("privacy.archive_mute_local_body"))}
	}
	if !state.Known {
		return []row{words(text + ": " + l.T("composer.loading"))}
	}
	return []row{toggle(text, state.Enabled, func(on bool) error {
		if on && !state.CanEnable {
			a.tell(l.T("privacy.archive_mute_premium_required"))
			return nil
		}
		if *saving {
			return nil
		}
		*saving = true
		a.request("archive and mute", func(ctx context.Context) error { return s.SetArchiveMute(ctx, on) }, func(err error) {
			*saving = false
			switch {
			case errors.Is(err, model.ErrArchiveMuteRequiresPremium):
				a.tell(l.T("privacy.archive_mute_premium_required"))
			case err != nil:
				a.tell(l.T("privacy.archive_mute_save_failed"))
			}
		})
		return nil
	}), words(l.T("privacy.archive_mute_body"))}
}

// filtersPage has the switches of the message filters, and their patterns.
func (a *App) filtersPage() *page {
	get := func() preferences.Filters { return a.Preferences.VisibilityOf(a.accountID()).Filters }
	save := func(f preferences.Filters) error {
		return a.Preferences.ChangeVisibility(a.accountID(), func(v *preferences.Visibility) { v.Filters = f })
	}
	return &page{title: titled("filters.title"), rows: func(l localization.Catalog) []row {
		f := get()
		rows := []row{
			words(l.T("filters.body")),
			global(l.T("filters.enable"), get, save, func(f *preferences.Filters) *bool { return &f.Enabled }),
			global(l.T("filters.in_chats"), get, save, func(f *preferences.Filters) *bool { return &f.InChats }),
			global(l.T("filters.blocked"), get, save, func(f *preferences.Filters) *bool { return &f.HideBlocked }),
			words(l.T("filters.channels_only")),
			do(l.T("filters.add"), func() {
				a.settings.ask(question{label: l.T("filters.expression"), done: func(text string) string {
					if text == "" {
						return ""
					}
					if _, err := regexp.Compile(text); err != nil {
						return l.T("filters.error") + ": " + err.Error()
					}
					f := get()
					f.Patterns = append(slices.Clone(f.Patterns), preferences.FilterPattern{Text: text, CaseInsensitive: true})
					return problemOf(save(f))
				}})
			}),
		}
		if len(f.Patterns) == 0 {
			rows = append(rows, words(l.T("filters.empty")))
		}
		for _, pattern := range f.Patterns {
			var how []string
			for _, note := range []struct {
				on  bool
				key string
			}{{pattern.Reversed, "filters.reversed"}, {pattern.CaseInsensitive, "filters.case"}, {pattern.Chat != 0, "filters.one_chat"}} {
				if note.on {
					how = append(how, l.T(note.key))
				}
			}
			rows = append(rows, leads(pattern.Text, joined(how), func() { a.settings.open(a.patternPage(pattern, get, save)) }))
		}
		return rows
	}}
}

// patternPage changes one pattern of the filters, or deletes it.
func (a *App) patternPage(pattern preferences.FilterPattern, get func() preferences.Filters, save func(preferences.Filters) error) *page {
	p := &page{title: named(pattern.Text)}
	// change puts next in the pattern's place, or nothing with none.
	change := func(next ...preferences.FilterPattern) error {
		f := get()
		i := slices.Index(f.Patterns, pattern)
		if i < 0 {
			// Deleted in another client meanwhile.
			a.settings.closePage(p)
			return nil
		}
		f.Patterns = slices.Replace(slices.Clone(f.Patterns), i, i+1, next...)
		err := save(f)
		if err == nil && len(next) > 0 {
			pattern = next[0]
		}
		return err
	}
	p.rows = func(l localization.Catalog) []row {
		return []row{
			toggle(l.T("filters.reversed"), pattern.Reversed, func(on bool) error {
				next := pattern
				next.Reversed = on
				return change(next)
			}),
			toggle(l.T("filters.case"), pattern.CaseInsensitive, func(on bool) error {
				next := pattern
				next.CaseInsensitive = on
				return change(next)
			}),
			{text: l.T("filters.delete"), alert: true, act: func(int) error {
				if err := change(); err != nil {
					return err
				}
				a.settings.closePage(p)
				return nil
			}},
		}
	}
	return p
}
