// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/settingrules"
)

// proxyTime is what is known of the time of a connection.
type proxyTime struct {
	busy bool
	took time.Duration
	err  error
}

// proxyPage chooses what Telegram is reached through.
func (a *App) proxyPage() *page {
	times := map[string]proxyTime{}
	measure := func(id string, p *proxy.Proxy) {
		if a.Ping == nil || times[id].busy {
			return
		}
		times[id] = proxyTime{busy: true}
		var took time.Duration
		a.request("ping a proxy", func(ctx context.Context) (err error) {
			took, err = a.Ping(ctx, p)
			return err
		}, func(err error) { times[id] = proxyTime{took: took, err: err} })
	}
	own := proxy.Telegram()
	all := func() {
		measure(proxy.DirectID, nil)
		measure(own.ID(), &own)
		for _, p := range a.Proxies.List() {
			measure(p.ID(), &p)
		}
	}
	all()
	adding := false
	add := func(l localization.Catalog) {
		a.settings.ask(question{label: l.T("proxy.link"), hint: l.T("proxy.link_hint"), done: func(text string) string {
			if _, err := proxy.Parse(text); err != nil {
				return settingrules.ProxyErrorText(err, l)
			}
			adding = true
			var p proxy.Proxy
			// It may ask the network which side of the link is the address.
			a.request("add a proxy", func(context.Context) (err error) {
				if p, err = proxy.ParseLookup(text, settingrules.ProxyLookup); err == nil {
					err = a.Proxies.Add(p)
				}
				return err
			}, func(err error) {
				if adding = false; err != nil {
					a.tell(settingrules.ErrorText(err))
					return
				}
				measure(p.ID(), &p)
			})
			return ""
		}})
	}
	return &page{title: titled("proxy.title"), rows: func(l localization.Catalog) []row {
		active, forced := a.Proxies.ActiveID(), a.Proxies.Forced()
		var rows []row
		if forced {
			rows = append(rows, words(l.T("proxy.forced")))
		}
		choice := func(id, title string) row {
			value := ""
			switch t, ok := times[id]; {
			case !ok:
			case t.busy:
				value = l.T("proxy.checking")
			case t.err != nil:
				value = settingrules.ProxyFailText(t.err, l)
			default:
				value = settingrules.ProxyTime(t.took, l)
			}
			return row{text: title, value: value, waits: times[id].busy, mark: radio(id == active), act: func(int) error {
				if forced {
					return nil
				}
				return a.Proxies.Select(id)
			}}
		}
		rows = append(rows, choice(proxy.DirectID, l.T("proxy.direct")), choice(own.ID(), l.T("proxy.websocket")))
		list := a.Proxies.List()
		for _, p := range list {
			rows = append(rows, choice(p.ID(), settingrules.ProxyTitle(p, l)+" ("+settingrules.ProxyKind(p, l)+")"))
		}
		rows = append(rows, words(l.T("proxy.note")))
		if adding {
			rows = append(rows, words(l.T("proxy.checking")))
		} else {
			rows = append(rows, do(l.T("cli.proxy_add"), func() { add(l) }))
		}
		if len(list) > 0 {
			rows = append(rows, leads(l.T("cli.proxy_remove"), "", func() { a.settings.open(a.removeProxyPage()) }))
		}
		if a.Ping != nil {
			rows = append(rows, do(l.T("proxy.check"), all))
		}
		return rows
	}}
}

// removeProxyPage forgets a proxy.
func (a *App) removeProxyPage() *page {
	return &page{title: titled("cli.proxy_remove"), rows: func(l localization.Catalog) []row {
		var rows []row
		for _, p := range a.Proxies.List() {
			title := settingrules.ProxyTitle(p, l)
			rows = append(rows, do(title, func() {
				a.confirm(title, nil, l.T("proxy.remove"), func() {
					if err := a.Proxies.Remove(p.ID()); err != nil {
						a.tell(settingrules.ErrorText(err))
					}
				})
			}))
		}
		if len(rows) == 0 {
			rows = append(rows, words(l.T("settings.proxy_none")))
		}
		return rows
	}}
}

// devicesPage has the sessions of the account.
func (a *App) devicesPage() *page {
	var list []model.Session
	var failed error
	loading, loaded := false, false
	load := func() {
		s, ok := storeAs[model.SessionsSource](a)
		if !ok || loading {
			return
		}
		loading = true
		var got []model.Session
		a.request("sessions", func(ctx context.Context) (err error) {
			got, err = s.Sessions(ctx)
			return err
		}, func(err error) {
			loading = false
			if failed = err; err == nil {
				list, loaded = got, true
			}
		})
	}
	load()
	return &page{title: titled("settings.devices"), rows: func(l localization.Catalog) []row {
		var rows []row
		if failed != nil {
			rows = append(rows, warn(l.T("sessions.failed")+": "+settingrules.ErrorText(failed)))
		}
		if !loaded {
			if loading {
				return append(rows, words(l.T("composer.loading")))
			}
			return append(rows, do(l.T("history.retry"), load))
		}
		current, others, incomplete := settingrules.SplitSessions(list)
		group := func(title string, of []model.Session, about string) {
			rows = append(rows, heading(l.T(title)))
			for _, s := range of {
				if a.Preferences.Global().VisualPrivacy {
					s.IP = ""
				}
				rows = append(rows, leads(s.Device+" · "+s.App, settingrules.SessionPlace(s, a.Now(), l), func() { a.settings.open(sessionPage(s)) }))
			}
			if about != "" {
				rows = append(rows, words(l.T(about)))
			}
		}
		if current != nil {
			group("sessions.this", []model.Session{*current}, "")
		}
		if len(incomplete) > 0 {
			group("sessions.incomplete", incomplete, "sessions.incomplete_about")
		}
		about := ""
		if len(others) == 0 {
			about = "sessions.other_none"
		}
		group("sessions.other", others, about)
		return append(rows, do(l.T("usage.refresh"), load))
	}}
}

// sessionPage is what Telegram knows of a session.
func sessionPage(s model.Session) *page {
	return &page{title: named(s.Device), rows: func(l localization.Catalog) []row {
		when, official := l.T("sessions.online"), l.T("sessions.no")
		if !s.Current {
			when = s.Active.Local().Format("02.01.2006 15:04")
		}
		if s.Official {
			official = l.T("sessions.yes")
		}
		rows := []row{words(when), heading(l.T("sessions.info"))}
		for _, about := range [][2]string{
			{"sessions.application", s.App}, {"sessions.system", s.System}, {"sessions.official", official},
			{"sessions.ip", s.IP}, {"sessions.location", s.Country},
		} {
			if about[1] != "" {
				rows = append(rows, words(l.T(about[0])+": "+about[1]))
			}
		}
		if s.Country != "" {
			rows = append(rows, words(l.T("sessions.location_about")))
		}
		return rows
	}}
}
