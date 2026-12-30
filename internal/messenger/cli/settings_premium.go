// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/settingrules"
)

// joined has several notes of a row in one.
func joined(notes []string) string { return strings.Join(notes, " · ") }

// localPremium is what Local Premium has on for the account.
func (a *App) localPremium() model.LocalPremium {
	return model.LocalPremium(a.Preferences.LocalPremiumOf(a.accountID()))
}

func (a *App) setLocalPremium(parts model.LocalPremium) error {
	return a.Preferences.SetLocalPremiumOf(a.accountID(), preferences.LocalPremium(parts.Consistent()))
}

func (a *App) premiumText(l localization.Catalog, p model.Premium) string {
	switch {
	case p.Active:
		return l.T("premium.on")
	case a.localPremium().Any():
		return l.T("premium.on_local")
	}
	return l.T("premium.off")
}

// premiumPage is the account's Premium, what the client does of it on its own,
// and the limits it raises.
func (a *App) premiumPage() *page {
	return &page{title: titled("premium.title"), rows: func(l localization.Catalog) []row {
		s, ok := storeAs[model.PremiumSource](a)
		if !ok {
			return nil
		}
		premium, parts := s.Premium(), a.localPremium()
		status := "premium.inactive"
		switch {
		case premium.Active:
			status = "premium.active"
		case parts.Any():
			status = "premium.local_active"
		}
		part := func(key string, on bool, set func(p *model.LocalPremium, on bool)) row {
			return toggle(l.T(key), on, func(on bool) error {
				was := a.localPremium()
				next := was
				set(&next, on)
				if err := a.setLocalPremium(next); err != nil {
					return err
				}
				if next.Consistent().AsksForChannel(was) {
					a.findStorageChannel()
				}
				return nil
			})
		}
		rows := []row{
			words(l.T(status)),
			heading(l.T("premium.local")),
			words(l.T("premium.local_body")),
			part("premium.local_star", parts.Star, func(p *model.LocalPremium, on bool) { p.Star = on }),
			part("premium.local_media", parts.Media, func(p *model.LocalPremium, on bool) { p.Media = on }),
			part("premium.local_gifs", parts.GIFs, func(p *model.LocalPremium, on bool) { p.GIFs = on }),
			part("premium.local_pins", parts.Pins, func(p *model.LocalPremium, on bool) { p.Pins = on }),
		}
		if parts.CanSync() {
			// It has nothing to share without either.
			rows = append(rows, part("premium.local_sync", parts.Sync, func(p *model.LocalPremium, on bool) { p.Sync = on }))
			if s, ok := storeAs[model.StorageChannels](a); ok {
				if pass := s.StoragePassState(); pass.Active {
					rows = append(rows, words(l.Format("storage.progress", map[string]string{"done": strconv.Itoa(pass.Done), "total": strconv.Itoa(pass.Total)})))
				}
			}
		}
		if !premium.Active {
			rows = append(rows,
				part("folder_tags.local", parts.FolderTags, func(p *model.LocalPremium, on bool) { p.FolderTags = on }),
				part("premium.local_archive_mute", parts.ArchiveMute, func(p *model.LocalPremium, on bool) { p.ArchiveMute = on }))
		}
		if a.Proxies != nil && premium.Active {
			// The address is the WebSocket's, and Telegram's own.
			if p, ok := a.Proxies.Active(); ok && p == proxy.Telegram() {
				id := a.accountID()
				rows = append(rows, toggle(l.T("premium.media"), a.Preferences.PremiumMediaOf(id), func(on bool) error {
					return a.Preferences.SetPremiumMediaOf(id, on)
				}), words(l.T("premium.media_body")))
			}
		}
		rows = append(rows, heading(l.T("premium.limits")), words(l.T("premium.limits_note")))
		for _, limit := range premium.Limits {
			rows = append(rows, words(l.T("premium.limit."+limit.Key)+": "+
				settingrules.PremiumLimit(limit.Key, limit.Default, l)+" · "+settingrules.PremiumLimit(limit.Key, limit.Premium, l)))
		}
		return rows
	}}
}

// channelTime is how long finding or making the channel may take.
const channelTime = time.Minute

// findStorageChannel looks for the channel Local Premium keeps its lists in,
// once their sync is on, and offers to choose one where there is none: without
// it the sync is off again, or it would be on doing nothing.
func (a *App) findStorageChannel() {
	s, ok := storeAs[model.StorageChannels](a)
	if !ok {
		return
	}
	a.choosing = true
	a.askChannel(nil, s.FindStorageChannel)
}

// askChannel asks the store of the channel, and goes on from what it told; p is
// the page that asked, nil for none.
func (a *App) askChannel(p *page, ask func(context.Context) (model.StorageFound, error)) {
	id := a.accountID()
	var found model.StorageFound
	a.do("storage channel", func(err error) { a.channelFound(id, p, found, err) }, func() func() {
		ctx, cancel := context.WithTimeout(a.ctx, channelTime)
		defer cancel()
		found, err := ask(ctx)
		return func() { a.channelFound(id, p, found, err) }
	})
}

// unsync turns the sync off for want of a channel.
func (a *App) unsync() {
	a.choosing = false
	parts := a.localPremium()
	parts.Sync = false
	if err := a.setLocalPremium(parts); err != nil {
		a.tell(settingrules.ErrorText(err))
	}
}

func (a *App) channelFound(id string, p *page, found model.StorageFound, err error) {
	if a.accountID() != id {
		return
	}
	l := a.catalog()
	switch {
	case err != nil:
		a.tell(l.T("storage.failed") + ": " + settingrules.ErrorText(err))
		if p == nil {
			a.unsync()
		} else if p.failed != nil {
			p.failed()
		}
		return
	case !found.Bound:
		a.settings.open(a.channelPage(found.Candidates))
		a.panel, a.screen = nil, screenSettings
		a.setFocus()
		return
	}
	a.choosing = false
	if p != nil {
		// It is bound: closing the page is no refusal.
		p.leave = nil
		a.settings.closePage(p)
	}
	if found.SendAll > 0 {
		s, _ := storeAs[model.StorageChannels](a)
		a.confirm(l.T("storage.send_title"), []string{
			l.Format("storage.send_body", map[string]string{"count": strconv.Itoa(found.SendAll)}), l.T("storage.send_warning"),
		}, l.T("storage.send"), func() {
			a.request("send the saved GIFs", s.SendAllGIFs, func(err error) {
				if err != nil {
					a.tell(l.T("storage.failed") + ": " + settingrules.ErrorText(err))
				}
			})
		})
	} else if found.Title != "" {
		a.tell(l.Format("storage.bound", map[string]string{"title": found.Title}))
	}
}

// channelPage chooses the channel among the account's private ones, or makes
// one. Closed without it, there is no sync.
func (a *App) channelPage(candidates []model.StorageChannel) *page {
	p := &page{title: titled("storage.choose"), leave: a.unsync}
	busy := false
	bind := func(id int64) func() {
		return func() {
			s, ok := storeAs[model.StorageChannels](a)
			if !ok || busy {
				return
			}
			busy = true
			a.askChannel(p, func(ctx context.Context) (model.StorageFound, error) { return s.BindStorageChannel(ctx, id) })
		}
	}
	p.failed = func() { busy = false }
	p.rows = func(l localization.Catalog) []row {
		rows := []row{
			words(l.T("storage.body")),
			words(l.Format("storage.choose_body", map[string]string{"title": model.StorageChannelTitle})),
		}
		for _, c := range candidates {
			rows = append(rows, do(c.Title, bind(c.ID)))
		}
		if len(candidates) == 0 {
			rows = append(rows, words(l.T("storage.no_channels")))
		}
		return append(rows, do(l.T("storage.create"), bind(0)), do(l.T("storage.later"), func() { a.settings.closePage(p) }))
	}
	return p
}

// watchStorageChannel turns the sync off once the store tells that there is no
// channel, or no more, and says so.
func (a *App) watchStorageChannel(l localization.Catalog) {
	if s, ok := storeAs[model.StorageChannels](a); ok && s.StorageMissing() && !a.choosing {
		a.tell(l.T("storage.missing_title") + ". " + l.T("storage.missing_body"))
		a.later(a.unsync)
	}
}
