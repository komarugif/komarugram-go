// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"slices"
	"strconv"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/pkg/miniapp"
)

// privacyPage is whom Telegram lets see and do what, and how the data are kept
// on this computer.
func (a *App) privacyPage() *page {
	p := &page{title: titled("settings.privacy")}
	summaries := map[model.PrivacyKey]string{}
	rules, ok := storeAs[model.PrivacyStore](a)
	// load reads a rule for its row; one that does not come has none.
	load := func(key model.PrivacyKey) {
		var rule model.PrivacyRule
		a.request("read privacy", func(ctx context.Context) (err error) {
			rule, err = rules.ReadPrivacySummary(ctx, key)
			return err
		}, func(err error) {
			if err == nil {
				summaries[key] = settingrules.PrivacySummary(a.catalog(), rule)
			}
		})
	}
	if ok {
		for _, key := range settingrules.PrivacyKeys {
			load(key)
		}
	}
	p.rows = func(l localization.Catalog) []row {
		var rows []row
		if ok {
			rows = append(rows, heading(l.T("privacy.rules.title")))
			if b, ok := storeAs[model.Blocker](a); ok {
				value := ""
				if list := b.BlockedPeers(); list.Loaded {
					if value = strconv.Itoa(len(list.Peers)); len(list.Peers) == 0 {
						value = l.T("blocked.none")
					}
				}
				rows = append(rows, leads(l.T("blocked.title"), value, func() { a.settings.open(a.blockedPage(b)) }))
			}
			for _, key := range settingrules.PrivacyKeys {
				rows = append(rows, leads(settingrules.PrivacyTitle(l, key), summaries[key], func() {
					a.settings.open(a.rulePage(rules, key, func() { load(key) }))
				}))
			}
		}
		g := a.Preferences.Global()
		rows = append(rows,
			heading(l.T("cli.section_device")),
			toggle(l.T("privacy.visual"), g.VisualPrivacy, a.Preferences.SetVisualPrivacy),
			words(l.T("privacy.visual_body")))
		if a.Protection != nil {
			value := l.T("security.off")
			if a.Protection.State().Enabled {
				value = l.T("security.on_short")
			}
			rows = append(rows, leads(l.T("security.local_title"), value, func() { a.settings.open(a.protectionPage()) }))
		}
		storages := []miniapp.Storage{miniapp.Ephemeral, miniapp.PerApp, miniapp.Shared}
		at := max(slices.Index(storages, g.MiniAppStorage), 0)
		return append(rows,
			heading(l.T("miniapp.title")),
			step(l.T("cli.miniapp_storage"), settingrules.StorageShort(l)[storages[at]], at, len(storages), func(i int) error {
				return a.Preferences.SetMiniAppStorage(storages[i])
			}),
			leads(l.T("cli.trusted_sites"), strconv.Itoa(len(g.TrustedSites)), func() { a.settings.open(a.trustedPage()) }))
	}
	return p
}

// trustedPage has the sites opened without asking, to stop trusting them.
func (a *App) trustedPage() *page {
	return &page{title: titled("cli.trusted_sites"), rows: func(l localization.Catalog) []row {
		rows := []row{words(l.T("miniapp.trusted_body"))}
		sites := a.Preferences.Global().TrustedSites
		if len(sites) == 0 {
			rows = append(rows, words(l.T("miniapp.trusted_none")))
		}
		for _, host := range sites {
			rows = append(rows, do(host, func() {
				a.confirm(host, []string{l.T("cli.trusted_remove_about")}, l.T("proxy.remove"), func() {
					if err := a.Preferences.RemoveTrustedSite(host); err != nil {
						a.tell(settingrules.ErrorText(err))
					}
				})
			}))
		}
		return rows
	}}
}

// rulePage changes one of Telegram's rules of privacy: a draft, until it is
// saved. saved is called then.
func (a *App) rulePage(s model.PrivacyStore, key model.PrivacyKey, saved func()) *page {
	p := &page{title: func(l localization.Catalog) string { return settingrules.PrivacyTitle(l, key) }}
	var base, draft model.PrivacySettings
	var failed error
	loaded, saving := false, false
	var contacts []model.Chat
	load := func() {
		failed = nil
		var got model.PrivacySettings
		a.request("read privacy", func(ctx context.Context) (err error) {
			got, err = s.ReadPrivacy(ctx, key)
			return err
		}, func(err error) {
			if failed = err; err == nil {
				base, draft, loaded = got, settingrules.PrivacySuggested(key, got), true
				draft.Stars, _ = settingrules.PrivacyPrice(got, s.PrivacyCapabilities())
			}
		})
	}
	load()
	// final is the draft as it is saved, whose price is of messages paid for.
	final := func() model.PrivacySettings {
		out := settingrules.PrivacyPersisted(key, base, draft)
		if draft.Rule.Audience != model.PrivacyPaid {
			out.Stars = base.Stars
			if key == model.PrivacyMessages {
				out.Stars = 0
			}
		}
		return out
	}
	save := func(l localization.Catalog) {
		if saving {
			return
		}
		saving = true
		before, after := base, final()
		a.request("save privacy", func(ctx context.Context) error { return s.SavePrivacy(ctx, key, before, after) }, func(err error) {
			saving = false
			saved()
			switch {
			case errors.Is(err, model.ErrPrivacyRequiresPremium):
				a.tell(l.T("privacy.rules.premium_required"))
			case err != nil:
				a.tell(l.T("privacy.rules.save_failed"))
			default:
				a.settings.closePage(p)
			}
		})
	}
	exceptions := func(l localization.Catalog, allow bool) row {
		title := settingrules.PrivacyExceptionTitle(l, key, allow)
		return leads(title, settingrules.PrivacyExceptionCount(l, draft.Rule, allow), func() {
			chosen := func() []int64 {
				if allow {
					return draft.Rule.Allow
				}
				return draft.Rule.Deny
			}
			premium, bots := settingrules.PrivacyExceptionKinds(key, draft.Rule, allow)
			extra := func(l localization.Catalog) (rows []row) {
				if premium {
					rows = append(rows, toggle(l.T("privacy.rules.premium_users"), draft.Rule.AllowPremium, func(on bool) error {
						draft.Rule.AllowPremium = on
						return nil
					}))
				}
				if bots {
					on := draft.Rule.DenyBots
					if allow {
						on = draft.Rule.AllowBots
					}
					rows = append(rows, toggle(l.T("privacy.rules.bots"), on, func(on bool) error {
						settingrules.SetPrivacyBots(&draft.Rule, allow, on)
						return nil
					}))
				}
				return rows
			}
			offered := func() [][]model.Chat { return [][]model.Chat{draft.Peers, a.dialogs(), contacts} }
			people := func(c model.Chat) bool {
				return c.Kind == model.KindUser || c.Kind == model.KindBot || c.Kind == model.KindGroup || slices.Contains(chosen(), c.ID)
			}
			if contacts == nil {
				var got []model.Chat
				a.request("read contacts", func(ctx context.Context) (err error) {
					got, err = s.PrivacyContacts(ctx)
					return err
				}, func(err error) {
					if contacts = got; err != nil {
						a.tell(l.T("privacy.rules.contacts_failed"))
					}
				})
			}
			a.pickPeers(title, offered, people, chosen, func(ids []int64) { settingrules.SetPrivacyExceptions(&draft.Rule, allow, ids) }, extra)
		})
	}
	p.rows = func(l localization.Catalog) []row {
		switch {
		case !loaded && failed != nil:
			return []row{warn(l.T("privacy.rules.load_failed")), do(l.T("connection.retry"), load)}
		case !loaded:
			return []row{words(l.T("composer.loading"))}
		case saving:
			return []row{words(l.T("page.saving"))}
		}
		caps := s.PrivacyCapabilities()
		rows := []row{heading(l.T("privacy.rules.question." + string(key)))}
		locked := false
		for _, option := range settingrules.PrivacyOptions(key, base.Rule.Audience, caps) {
			text := settingrules.PrivacyAudienceLabel(l, option)
			premium := settingrules.PrivacyLocked(key, option, base.Rule.Audience, caps)
			if premium {
				locked = true
				text = l.Format("privacy.rules.premium_option", map[string]string{"option": text})
			}
			rows = append(rows, row{text: text, mark: radio(option == draft.Rule.Audience), act: func(int) error {
				if premium {
					a.tell(l.T("privacy.rules.premium_required"))
					return nil
				}
				draft.Rule.Audience = option
				return nil
			}})
		}
		if locked {
			rows = append(rows, words(l.T("privacy.rules.premium_required")))
		}
		about := func(key string) { rows = append(rows, words(l.T("privacy.rules."+key))) }
		audience := draft.Rule.Audience
		switch {
		case key == model.PrivacyMessages:
			about("messages_body")
		case key == model.PrivacyForwards:
			about("forwards_body")
		case key == model.PrivacyP2P:
			about("p2p_body")
		case key == model.PrivacyPhone && audience == model.PrivacyContacts:
			about("phone_contacts_body")
		case key == model.PrivacyPhone && audience == model.PrivacyNobody:
			rows = append(rows, heading(l.T("privacy.rules.question.discovery")))
			for _, option := range []model.PrivacyAudience{model.PrivacyEveryone, model.PrivacyContacts} {
				rows = append(rows, row{text: settingrules.PrivacyAudienceLabel(l, option), mark: radio(option == draft.Discovery), act: func(int) error {
					draft.Discovery = option
					return nil
				}})
			}
		}
		if audience == model.PrivacyPaid {
			about("paid_body")
			_, highest := settingrules.PrivacyPrice(base, caps)
			rows = append(rows, leads(l.T("privacy.rules.price"), strconv.FormatInt(draft.Stars, 10), func() {
				a.settings.ask(question{label: l.T("privacy.rules.price"), text: strconv.FormatInt(draft.Stars, 10), done: func(text string) string {
					price, err := strconv.ParseInt(text, 10, 64)
					if err != nil || price < 1 || price > highest {
						return l.Format("privacy.rules.price_invalid", map[string]string{"max": strconv.FormatInt(highest, 10)})
					}
					draft.Stars = price
					return ""
				}})
			}))
		}
		allows, denies := settingrules.PrivacyAllows(draft.Rule), settingrules.PrivacyDenies(key, draft.Rule)
		if (key != model.PrivacyVoice || caps.Premium) && (allows || denies) {
			rows = append(rows, heading(l.T("privacy.rules.exceptions")))
			if allows {
				rows = append(rows, exceptions(l, true))
			}
			if denies {
				rows = append(rows, exceptions(l, false))
			}
			about("exceptions_body")
		}
		if key == model.PrivacyLastSeen && (audience != model.PrivacyEveryone || len(draft.Rule.Deny) != 0) {
			rows = append(rows, toggle(l.T("privacy.rules.hide_read"), draft.HideReadTime, func(on bool) error {
				draft.HideReadTime = on
				return nil
			}))
			about("hide_read_body")
			if !caps.Premium {
				about("last_seen_reciprocity")
			}
		}
		if key == model.PrivacyGifts {
			rows = append(rows, heading(l.T("privacy.rules.gift_types")))
			for i, on := range settingrules.GiftsTaken(draft.Gifts) {
				rows = append(rows, toggle(l.T("privacy.rules."+settingrules.GiftOptions[i]), on, func(on bool) error {
					if !caps.Premium {
						a.tell(l.T("privacy.rules.gifts_premium"))
						return nil
					}
					taken := settingrules.GiftsTaken(draft.Gifts)
					taken[i] = on
					draft.Gifts = settingrules.GiftsOf(taken)
					return nil
				}))
			}
			if !caps.Premium {
				about("gifts_premium")
			}
		}
		if key == model.PrivacyCalls {
			rows = append(rows, leads(settingrules.PrivacyTitle(l, model.PrivacyP2P), "", func() {
				a.settings.open(a.rulePage(s, model.PrivacyP2P, func() {}))
			}))
		}
		if settingrules.PrivacyChanged(key, base, draft) || audience == model.PrivacyPaid && draft.Stars != base.Stars {
			rows = append(rows, heading(l.T("cli.unsaved")), do(l.T("page.save"), func() { save(l) }), a.cancelRow(l, p))
		}
		return rows
	}
	return p
}

// pickPeers opens a page that marks chats, those chosen first: set is told of
// them all as each is marked. extra are rows over them, nil for none.
func (a *App) pickPeers(title string, offered func() [][]model.Chat, keep func(model.Chat) bool, chosen func() []int64, set func(ids []int64), extra func(localization.Catalog) []row) {
	p := &page{title: named(title), filtered: true}
	first := slices.Clone(chosen())
	p.rows = func(l localization.Catalog) []row {
		var rows []row
		if extra != nil && p.query == "" {
			rows = extra(l)
		}
		ids := chosen()
		peers := a.peers(l, keep, offered()...)
		for _, id := range ids {
			// One the account does not know can be let go of.
			if !slices.ContainsFunc(peers, func(c peer) bool { return c.ID == id }) {
				name := l.Format("folders.unknown", map[string]string{"id": strconv.FormatInt(id, 10)})
				peers = append(peers, peer{Chat: model.Chat{ID: id}, name: name, find: query(name)})
			}
		}
		slices.SortStableFunc(peers, func(x, y peer) int {
			switch in, other := slices.Contains(first, x.ID), slices.Contains(first, y.ID); {
			case in == other:
				return 0
			case in:
				return -1
			}
			return 1
		})
		return append(rows, p.found(l, peers, func(c peer) row {
			return row{text: c.name, mark: box(slices.Contains(ids, c.ID)), act: func(int) error {
				next := slices.Clone(chosen())
				if i := slices.Index(next, c.ID); i >= 0 {
					next = slices.Delete(next, i, i+1)
				} else {
					next = append(next, c.ID)
				}
				set(next)
				return nil
			}}
		})...)
	}
	a.settings.open(p)
}

// blockedPage has those the account blocked, and blocks another.
func (a *App) blockedPage(b model.Blocker) *page {
	busy := map[int64]bool{}
	set := func(c model.Chat, blocked bool) {
		if busy[c.ID] {
			return
		}
		busy[c.ID] = true
		a.request("block a user", func(ctx context.Context) error { return b.SetBlocked(ctx, c.ID, blocked) }, func(err error) {
			delete(busy, c.ID)
			if err != nil {
				a.tell(settingrules.ErrorText(err))
			}
		})
	}
	b.ReloadBlocked()
	return &page{title: titled("blocked.title"), rows: func(l localization.Catalog) []row {
		rows := []row{words(l.T("blocked.about")), leads(l.T("blocked.add"), "", func() { a.settings.open(a.blockPage(b, set)) })}
		list := b.BlockedPeers()
		switch {
		case list.Failed:
			return append(rows, do(l.T("connection.retry"), b.ReloadBlocked))
		case !list.Loaded:
			return append(rows, words(l.T("composer.loading")))
		case len(list.Peers) == 0:
			return append(rows, words(l.T("blocked.empty")+". "+l.T("blocked.empty_about")))
		}
		for _, peer := range list.Peers {
			title := l.ChatTitle(peer.Chat)
			about := l.T("blocked.unknown_phone")
			switch {
			case peer.Chat.Kind == model.KindGroup || peer.Chat.Kind == model.KindChannel:
				about = l.T("blocked.group")
			case peer.Phone != "" && !a.Preferences.Global().VisualPrivacy:
				about = peer.Phone
			case peer.Username != "":
				about = "@" + peer.Username
			case peer.Chat.Kind == model.KindBot:
				about = l.T("status.bot")
			}
			if busy[peer.Chat.ID] {
				rows = append(rows, words(title+": "+l.T("page.saving")))
				continue
			}
			rows = append(rows, leads(title, about, func() {
				a.confirm(title, nil, l.T("blocked.unblock"), func() { set(peer.Chat, false) })
			}))
		}
		return rows
	}}
}

// blockPage chooses whom to block, of the chats and the contacts.
func (a *App) blockPage(b model.Blocker, set func(model.Chat, bool)) *page {
	p := &page{title: titled("blocked.add_title"), filtered: true}
	var contacts []model.Chat
	if s, ok := storeAs[model.PrivacyStore](a); ok {
		var got []model.Chat
		a.request("read contacts", func(ctx context.Context) (err error) {
			got, err = s.PrivacyContacts(ctx)
			return err
		}, func(err error) {
			if contacts = got; err != nil {
				a.tell(a.catalog().T("privacy.rules.contacts_failed"))
			}
		})
	}
	can := func(c model.Chat) bool {
		r := b.BlockRights(c.ID)
		return (c.Kind == model.KindUser || c.Kind == model.KindBot) && r.Can && !r.Blocked
	}
	p.rows = func(l localization.Catalog) []row {
		return p.found(l, a.peers(l, can, a.dialogs(), contacts), func(c peer) row {
			return do(c.name, func() {
				a.confirm(c.name, []string{l.T("blocked.about")}, l.T("cli.block"), func() {
					a.settings.closePage(p)
					set(c.Chat, true)
				})
			})
		})
	}
	return p
}
