// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/traffic"
)

// dataPage is what is kept on the disk, what went over the network, and which
// media download on their own.
func (a *App) dataPage() *page {
	return &page{title: titled("usage.data"), rows: func(l localization.Catalog) []row {
		rows := []row{}
		if a.storage() != nil {
			rows = append(rows, a.section(l.T("usage.usage"), "", a.usagePage))
		}
		network := l.T("network.missing")
		if s := a.meter().Snapshot(a.accountID(), false); !s.Missing {
			b := s.Counts.Total()
			network = settingrules.UsageSize(l, b.Received+b.Sent)
		}
		rows = append(rows, a.section(l.T("network.title"), network, a.networkPage), heading(l.T("autoload.title")))
		rules := a.Preferences.Global().AutoDownload
		for i, rule := range rules.Rules() {
			rows = append(rows, a.section(l.T(settingrules.AutoPeerKeys[i]), settingrules.AutoText(l, *rule), func() *page { return a.autoDownloadPage(i) }))
		}
		return append(rows, words(l.T("autoload.note")))
	}}
}

// autoDownloadPage is which media of the chats of a type download on their own.
func (a *App) autoDownloadPage(peer int) *page {
	return &page{title: titled(settingrules.AutoPeerKeys[peer]), rows: func(l localization.Catalog) []row {
		change := func(update func(r *preferences.AutoDownloadRule)) error {
			all := a.Preferences.Global().AutoDownload
			update(all.Rules()[peer])
			return a.Preferences.SetAutoDownload(all)
		}
		g := a.Preferences.Global()
		rule := *g.AutoDownload.Rules()[peer]
		rows := []row{words(l.T("autoload.pick"))}
		for i, on := range settingrules.AutoKindFlags(rule) {
			rows = append(rows, toggle(l.T(settingrules.AutoKinds[i]), on, func(on bool) error {
				return change(func(r *preferences.AutoDownloadRule) { settingrules.SetAutoKind(r, i, on) })
			}))
		}
		limit := settingrules.AutoLimitOf(rule)
		limits := settingrules.AutoLimitChoices(limit)
		at := slices.Index(limits, limit)
		rows = append(rows, step(l.T("autoload.limit"), settingrules.AutoUpTo(l, limit), at, len(limits), func(i int) error {
			return change(func(r *preferences.AutoDownloadRule) {
				if r.LimitMB = limits[i]; r.LimitMB == preferences.AutoLimitDefault {
					r.LimitMB = 0
				}
			})
		}))
		if cache := settingrules.LimitBytes(g.MediaRules.MaxGB); cache > 0 && int64(limit)<<20 > cache/2 {
			rows = append(rows, words(l.Format("autoload.over_cache", map[string]string{"size": settingrules.UsageSize(l, cache)})))
		}
		return rows
	}}
}

// meter counts the traffic of the accounts.
func (a *App) meter() *traffic.Meter {
	if demo, ok := storeAs[interface{ DemoTraffic(string) *traffic.Meter }](a); ok {
		if a.demoMeter == nil {
			a.demoMeter = demo.DemoTraffic(a.accountID())
		}
		return a.demoMeter
	}
	return traffic.App
}

// networkPage is what went over the network, of the account or of all.
func (a *App) networkPage() *page {
	all := false
	// Whose traffic it is is no setting.
	finds := func(l localization.Catalog) []row {
		return []row{{text: l.T("network.reset"), alert: true, act: func(int) error { return nil }}}
	}
	return &page{title: titled("network.title"), finds: finds, rows: func(l localization.Catalog) []row {
		s := a.meter().Snapshot(a.accountID(), all)
		rows := []row{a.scopeRow(l, &all, func() {})}
		if s.Missing {
			return append(rows, words(l.T("network.missing")))
		}
		size := func(n int64) string { return settingrules.UsageSize(l, n) }
		total := s.Counts.Total()
		rows = append(rows,
			heading(size(total.Received+total.Sent)),
			words(l.T("network.received")+": "+size(total.Received)+" · "+l.T("network.sent")+": "+size(total.Sent)),
			words(l.T("network.since")+": "+s.Since.Local().Format("02.01.2006 15:04")))
		if s.Mixed {
			rows = append(rows, words(l.T("network.mixed")))
		}
		if s.Unsaved {
			rows = append(rows, warn(l.T("network.unsaved")))
		}
		if total == (traffic.Bytes{}) {
			rows = append(rows, words(l.T("network.empty")))
		}
		for kind, b := range s.Counts {
			if b != (traffic.Bytes{}) {
				rows = append(rows, words(fmt.Sprintf("%s: %s (↓ %s, ↑ %s)", l.T(settingrules.NetworkKeys[kind]), size(b.Received+b.Sent), size(b.Received), size(b.Sent))))
			}
		}
		if shared := s.Shared.Received + s.Shared.Sent; shared > 0 {
			rows = append(rows, words(l.T("network.shared")+" · "+size(shared)))
		}
		return append(rows, words(l.T("network.about")), row{text: l.T("network.reset"), alert: true, act: func(int) error {
			ask, id := "network.ask", a.accountID()
			if all {
				ask = "network.ask_all"
			}
			a.confirm(l.T("network.reset"), []string{l.T(ask)}, l.T("network.confirm"), func() {
				a.meter().Reset(id, all, time.Now())
				a.tell(l.T("network.done"))
			})
			return nil
		}})
	}}
}

// scopeRow chooses between the open account and all of them.
func (a *App) scopeRow(l localization.Catalog, all *bool, changed func()) row {
	text, at := "usage.current", 0
	if *all {
		text, at = "usage.all", 1
	}
	return step(l.T("cli.scope"), l.T(text), at, 2, func(i int) error {
		*all = i == 1
		changed()
		return nil
	})
}

// storage is what tells of the disk and clears it, nil for none.
func (a *App) storage() model.StorageService {
	if a.Storage != nil {
		return a.Storage
	}
	s, _ := storeAs[model.StorageService](a)
	return s
}

// usage is what the pages of the disk show: a scan of it.
type usage struct {
	a    *App
	all  bool
	snap *model.StorageSnapshot
	busy bool
	// picked are the categories to clear, none for all of them.
	picked [model.StorageMisc + 1]bool
	top    *page
}

// scan counts what the disk has again.
func (u *usage) scan() {
	if u.busy {
		return
	}
	u.busy = true
	service, current := u.a.storage(), u.a.accountID()
	u.a.do("storage usage", func(err error) { u.busy = false; u.a.tell(settingrules.ErrorText(err)) }, func() func() {
		snap := service.Storage(u.a.ctx, current)
		return func() { u.busy, u.snap = false, &snap }
	})
}

// accounts are the accounts of the scope that could be read, and whether one
// could not.
func (u *usage) accounts() (out []*model.AccountStorage, partial bool) {
	for i := range u.snap.Accounts {
		s := &u.snap.Accounts[i]
		switch {
		case !u.all && s.ID != u.a.accountID():
		case s.Locked || s.Failed:
			partial = true
		default:
			out = append(out, s)
		}
	}
	return out, partial
}

// usagePage is what the clients keep on the disk, how to clear it, and what
// goes on its own.
func (a *App) usagePage() *page {
	u := &usage{a: a}
	u.scan()
	u.top = &page{title: titled("usage.usage"), rows: func(l localization.Catalog) []row {
		if u.snap == nil {
			if u.busy {
				return []row{words(l.T("usage.loading"))}
			}
			return []row{warn(l.T("usage.failure")), do(l.T("usage.refresh"), u.scan)}
		}
		size := func(n int64) string { return settingrules.UsageSize(l, n) }
		rows := []row{}
		if len(u.snap.Accounts) > 1 {
			rows = append(rows, a.scopeRow(l, &u.all, func() { clear(u.picked[:]) }))
		}
		accounts, partial := u.accounts()
		var totals model.StorageTotals
		var database, messages, index, reusable int64
		chats, exceptions := 0, 0
		for _, s := range accounts {
			totals.Add(s.StorageTotals)
			chats += len(s.Chats)
			exceptions += len(s.Exceptions)
			database, messages, index, reusable = database+s.Database, messages+s.Messages, index+s.Search, reusable+s.Reusable
		}
		if partial || u.snap.Partial {
			rows = append(rows, warn(l.T("usage.failure")))
		}
		rows = append(rows, heading(l.T("usage.cached")+": "+size(totals.Bytes)))
		if totals.Bytes == 0 {
			rows = append(rows, words(l.T("usage.empty")))
		} else {
			rows = append(rows, u.categoryRows(l, &totals, func(l localization.Catalog, categories [model.StorageMisc + 1]bool, kinds string) {
				req := model.CleanupRequest{Current: a.accountID(), Accounts: map[string]map[int64]bool{}, Categories: categories}
				for _, s := range accounts {
					req.Accounts[s.ID] = nil
				}
				u.cleanup(req, kinds, partial)
			})...)
			rows = append(rows, leads(l.T("search.chats"), strconv.Itoa(chats), func() { a.settings.open(u.chatsPage()) }))
		}
		if _, ok := a.storage().(model.StorageKeeper); ok {
			count := l.T("usage.exceptions_none")
			if exceptions > 0 {
				count = l.Count("usage.exceptions_count", exceptions, nil)
			}
			rows = append(rows, u.ruleRows(l, count)...)
		}
		if database > 0 {
			rows = append(rows, heading(l.T("usage.database")+": "+size(database)),
				words(l.T("usage.messages")+": "+size(messages)+" · "+l.T("usage.index")+": "+size(index)+" · "+l.T("usage.reusable")+": "+size(reusable)))
			if _, ok := a.storage().(model.MessagesCleaner); ok {
				rows = append(rows, leads(l.T("messages.clear"), "", func() {
					req := map[string]map[int64]bool{}
					for _, s := range accounts {
						req[s.ID] = nil
					}
					u.chooseMessages(l, req, partial)
				}))
			}
		}
		rows = append(rows, u.shareRows(l)...)
		if u.busy {
			return append(rows, words(l.T("usage.loading")))
		}
		return append(rows, do(l.T("usage.refresh"), u.scan))
	}}
	u.top.finds = func(l localization.Catalog) []row {
		var rows []row
		later := func(key string, alert bool) {
			rows = append(rows, row{text: l.T(key), alert: alert, opens: !alert, act: func(int) error { return nil }})
		}
		if _, ok := a.storage().(model.StorageCleaner); ok {
			later("cleanup.all_button", true)
		}
		if _, ok := a.storage().(model.StorageKeeper); ok {
			rows = append(rows, u.ruleRows(l, "")...)
		}
		if _, ok := a.storage().(model.MessagesCleaner); ok {
			rows = append(rows, heading(l.T("usage.database")))
			later("messages.clear", false)
		}
		return rows
	}
	return u.top
}

// ruleRows are what goes from the disk on its own; exceptions tells how many
// chats have a rule of theirs.
func (u *usage) ruleRows(l localization.Catalog, exceptions string) []row {
	rules := u.a.Preferences.Global().MediaRules
	rows := []row{heading(l.T("usage.rules"))}
	for i, days := range rules.Days() {
		rule := model.StorageRule(i)
		rows = append(rows, leads(l.T(settingrules.RuleKeys[i]), settingrules.KeepText(l, model.KeepMedia(*days)), func() { u.chooseRule(l, rule) }))
	}
	return append(rows, leads(l.T("usage.exceptions"), exceptions, func() { u.a.settings.open(u.exceptionsPage()) }),
		words(l.T("usage.rules_note")),
		leads(l.T("usage.limit"), settingrules.LimitText(l, rules.MaxGB), func() { u.chooseLimit(l) }),
		words(l.T("usage.limit_note")))
}

// categoryRows are the kinds of media of t, to be picked, and what clears
// those picked, or all.
func (u *usage) categoryRows(l localization.Catalog, t *model.StorageTotals, clean func(l localization.Catalog, categories [model.StorageMisc + 1]bool, kinds string)) []row {
	var kinds []int
	for k, amount := range t.Categories {
		if amount.Bytes > 0 {
			kinds = append(kinds, k)
		}
	}
	slices.SortStableFunc(kinds, func(x, y int) int { return cmp.Compare(t.Categories[y].Bytes, t.Categories[x].Bytes) })
	var rows []row
	var names []string
	var categories [model.StorageMisc + 1]bool
	var bytes int64
	for _, k := range kinds {
		amount := t.Categories[k]
		r := toggle(l.T(settingrules.UsageKeys[k]), u.picked[k], func(on bool) error { u.picked[k] = on; return nil })
		r.value = fmt.Sprintf("%s · %.1f%%", settingrules.UsageSize(l, amount.Bytes), 100*float64(amount.Bytes)/float64(t.Bytes))
		rows = append(rows, r)
		if u.picked[k] {
			names, bytes = append(names, r.text), bytes+amount.Bytes
			categories[k] = true
		}
	}
	if _, ok := u.a.storage().(model.StorageCleaner); !ok {
		return rows
	}
	action := "cleanup.title"
	if len(names) == 0 {
		action, bytes, names = "cleanup.all_button", t.Bytes, []string{l.T("cleanup.all")}
		for _, k := range kinds {
			categories[k] = true
		}
	}
	return append(rows, row{text: l.T(action), value: settingrules.UsageSize(l, bytes), alert: true, act: func(int) error {
		clean(l, categories, strings.Join(names, ", "))
		return nil
	}})
}

// chatsPage has the chats by the room their media take.
func (u *usage) chatsPage() *page {
	p := &page{title: titled("search.chats"), filtered: true}
	p.rows = func(l localization.Catalog) []row {
		accounts, _ := u.accounts()
		var chats []model.ChatStorage
		for _, s := range accounts {
			chats = append(chats, s.Chats...)
		}
		slices.SortStableFunc(chats, func(x, y model.ChatStorage) int { return cmp.Compare(y.Bytes, x.Bytes) })
		var rows []row
		for _, c := range chats {
			if title := chatTitle(l, c.Title, c.ID); strings.Contains(strings.ToLower(title), p.query) {
				rows = append(rows, leads(title, settingrules.UsageSize(l, c.Bytes), func() { u.a.settings.open(u.chatPage(c.Account, c.ID, title)) }))
			}
		}
		if len(rows) == 0 {
			rows = append(rows, words(l.T("chat.not_found")))
		}
		return rows
	}
	return p
}

func chatTitle(l localization.Catalog, title string, id int64) string {
	return settingrules.ExceptionTitle(l, model.StorageException{Title: title, Chat: id}, false)
}

// chatPage is what is kept of one chat.
func (u *usage) chatPage(account string, id int64, title string) *page {
	clear(u.picked[:])
	only := map[string]map[int64]bool{account: {id: true}}
	return &page{title: named(title), leave: func() { clear(u.picked[:]) }, rows: func(l localization.Catalog) []row {
		i := slices.IndexFunc(u.snap.Accounts, func(s model.AccountStorage) bool { return s.ID == account })
		if i < 0 {
			return nil
		}
		var rows []row
		s := &u.snap.Accounts[i]
		at := slices.IndexFunc(s.Chats, func(c model.ChatStorage) bool { return c.ID == id })
		if at < 0 {
			rows = append(rows, words(l.T("usage.empty")))
		} else {
			c := &s.Chats[at]
			rows = append(rows, heading(l.T("usage.cached")+": "+settingrules.UsageSize(l, c.Bytes)))
			rows = append(rows, u.categoryRows(l, &c.StorageTotals, func(l localization.Catalog, categories [model.StorageMisc + 1]bool, kinds string) {
				u.cleanup(model.CleanupRequest{Current: u.a.accountID(), Accounts: only, Categories: categories}, title+" · "+kinds, false)
			})...)
			if _, ok := u.a.storage().(model.StorageKeeper); ok {
				rows = append(rows, u.exceptionRow(l, account, model.StorageException{Chat: id, Title: title, Rule: c.Rule}, l.T("usage.rules")),
					words(l.T("usage.rule_chat_note")))
			}
		}
		if _, ok := u.a.storage().(model.MessagesCleaner); ok {
			rows = append(rows, leads(l.T("messages.clear"), "", func() { u.chooseMessages(l, only, false) }))
		}
		return rows
	}}
}

// apply runs change, if any, then what the rules say, which removes media at
// once, and counts again.
func (u *usage) apply(l localization.Catalog, change func(ctx context.Context, k model.StorageKeeper) error) {
	keeper, ok := u.a.storage().(model.StorageKeeper)
	if !ok {
		return
	}
	failed := func(err error) { u.a.tell(l.T("usage.rule_failed") + " " + settingrules.ErrorText(err)) }
	u.a.do("apply the rules of cached media", failed, func() func() {
		// Leaving the page does not stop it: the rule is set.
		if change != nil {
			if err := change(context.Background(), keeper); err != nil {
				return func() { failed(err) }
			}
		}
		keeper.ApplyStoragePolicy(context.Background())
		return u.scan
	})
}

// chooseRule says how long the media of a type of chats stay.
func (u *usage) chooseRule(l localization.Catalog, rule model.StorageRule) {
	prefs := u.a.Preferences
	get := func() (preferences.MediaRules, int) {
		rules := prefs.Global().MediaRules
		return rules, *rules.Days()[rule]
	}
	_, current := get()
	choices, names := keepChoices(l, rule, current)
	u.a.choose(l.T(settingrules.RuleKeys[rule]), names, slices.Index(choices, current), []string{l.T("usage.rules_note")}, func(i int) error {
		rules, now := get()
		if now == choices[i] {
			return nil
		}
		*rules.Days()[rule] = choices[i]
		if err := prefs.SetMediaRules(rules); err != nil {
			return err
		}
		u.apply(l, nil)
		return nil
	})
}

// keepChoices are the days offered for rule beside the one chosen, and their
// texts.
func keepChoices(l localization.Catalog, rule model.StorageRule, current int) (days []int, names []string) {
	for _, k := range rule.Choices() {
		days = append(days, int(k))
	}
	if current >= 0 && !slices.Contains(days, current) {
		days = append(days, current)
	}
	for _, d := range days {
		names = append(names, settingrules.KeepText(l, model.KeepMedia(d)))
	}
	return days, names
}

// chooseLimit sets the maximum size of an account's media.
func (u *usage) chooseLimit(l localization.Catalog) {
	var capacity int64
	for _, v := range u.snap.Volumes {
		capacity = max(capacity, v.Capacity)
	}
	prefs := u.a.Preferences
	current := prefs.Global().MediaRules.MaxGB
	choices := settingrules.LimitChoices(capacity, current)
	var names []string
	for _, gb := range choices {
		names = append(names, settingrules.LimitText(l, gb))
	}
	u.a.choose(l.T("usage.limit"), names, slices.Index(choices, current), []string{l.T("usage.limit_note")}, func(i int) error {
		rules := prefs.Global().MediaRules
		if rules.MaxGB == choices[i] {
			return nil
		}
		rules.MaxGB = choices[i]
		if err := prefs.SetMediaRules(rules); err != nil {
			return err
		}
		u.apply(l, nil)
		return nil
	})
}

// exceptionRow says how long the media of a chat stay, and changes it.
func (u *usage) exceptionRow(l localization.Catalog, account string, chat model.StorageException, text string) row {
	asType := -1
	current := asType
	for _, s := range u.snap.Accounts {
		if s.ID != account {
			continue
		}
		if i := slices.IndexFunc(s.Exceptions, func(e model.StorageException) bool { return e.Chat == chat.Chat }); i >= 0 {
			current = int(s.Exceptions[i].Keep)
		}
	}
	rules := u.a.Preferences.Global().MediaRules
	usual := l.Format("usage.rule_as_type", map[string]string{"type": l.T(settingrules.RuleKeys[chat.Rule]), "age": settingrules.KeepText(l, model.KeepMedia(*rules.Days()[chat.Rule]))})
	value := usual
	if current != asType {
		value = settingrules.KeepText(l, model.KeepMedia(current))
	}
	return leads(text, value, func() {
		choices, names := keepChoices(l, chat.Rule, current)
		choices, names = append([]int{asType}, choices...), append([]string{usual}, names...)
		u.a.choose(chatTitle(l, chat.Title, chat.Chat), names, slices.Index(choices, current), []string{l.T("usage.rule_chat_note")}, func(i int) error {
			if choices[i] == current {
				return nil
			}
			var keep *model.KeepMedia
			if choices[i] != asType {
				keep = new(model.KeepMedia)
				*keep = model.KeepMedia(choices[i])
			}
			u.apply(l, func(ctx context.Context, k model.StorageKeeper) error {
				return k.SetStorageException(ctx, account, chat.Chat, keep)
			})
			return nil
		})
	})
}

// exceptionsPage has the chats with an age of their own.
func (u *usage) exceptionsPage() *page {
	return &page{title: titled("usage.exceptions"), rows: func(l localization.Catalog) []row {
		rows := []row{words(l.T("usage.exceptions_note"))}
		accounts, _ := u.accounts()
		for _, s := range accounts {
			for _, e := range s.Exceptions {
				rows = append(rows, u.exceptionRow(l, s.ID, e, chatTitle(l, e.Title, e.Chat)))
			}
		}
		return append(rows, leads(l.T("usage.exception_add"), "", func() {
			p := &page{title: titled("usage.exception_add"), filtered: true}
			p.rows = func(l localization.Catalog) []row {
				return p.found(l, u.a.peers(l, nil, u.a.dialogs()), func(c peer) row {
					rule := model.RulePrivate
					switch c.Kind {
					case model.KindGroup:
						rule = model.RuleGroups
					case model.KindChannel:
						rule = model.RuleChannels
					}
					r := u.exceptionRow(l, u.a.accountID(), model.StorageException{Chat: c.ID, Title: c.name, Rule: rule}, c.name)
					open := r.act
					r.act = func(dir int) error {
						u.a.settings.closePage(p)
						return open(dir)
					}
					return r
				})
			}
			u.a.settings.open(p)
		}))
	}}
}

// cleanup asks what req would clear, and clears it once it is confirmed.
// Leaving the page stops it.
func (u *usage) cleanup(req model.CleanupRequest, scope string, partial bool) {
	cleaner, ok := u.a.storage().(model.StorageCleaner)
	if !ok {
		return
	}
	a := u.a
	p := &page{title: titled("cleanup.title")}
	var plan *model.CleanupPlan
	var running bool
	var done atomic.Int64
	var total int64
	run := func(l localization.Catalog, protected bool) {
		running, total = true, plan.Ordinary.Count
		if protected {
			total += plan.Protected.Count
		}
		a.long("clear cache", p, func(ctx context.Context, progress func()) func() {
			result := plan.Run(ctx, protected, func(n int64) { done.Store(n); progress() })
			return func() {
				a.tell(settingrules.CleanupText(l, result))
				a.settings.closePage(p)
				u.scan()
			}
		})
	}
	p.rows = func(l localization.Catalog) []row {
		switch {
		case plan == nil:
			return []row{words(l.T("usage.loading")), a.cancelRow(l, p)}
		case running:
			return []row{words(fmt.Sprintf("%s %d / %d", l.T("cleanup.running"), done.Load(), total)), a.cancelRow(l, p)}
		}
		size := func(n int64) string { return settingrules.UsageSize(l, n) }
		rows := []row{heading(scope)}
		if plan.Partial {
			rows = append(rows, warn(l.T("usage.failure")))
		}
		if plan.Ordinary.Bytes > 0 {
			rows = append(rows, words(l.T("cleanup.about")))
		}
		if plan.Shared > 0 {
			rows = append(rows, words(l.T("cleanup.shared")+" · "+size(plan.Shared)))
		}
		if plan.Busy > 0 {
			rows = append(rows, words(l.T("cleanup.busy")+" · "+size(plan.Busy)))
		}
		if plan.Protected.Count > 0 {
			rows = append(rows, words(fmt.Sprintf("%s · %d · %s", l.T("usage.protected"), plan.Protected.Count, size(plan.Protected.Bytes))))
		}
		if plan.Ordinary.Count == 0 && !plan.Partial {
			rows = append(rows, words(l.T("cleanup.nothing")))
		}
		rows = append(rows, a.cancelRow(l, p))
		if plan.Run == nil {
			return rows
		}
		if plan.Ordinary.Count > 0 {
			rows = append(rows, row{text: l.T("cleanup.confirm"), value: size(plan.Ordinary.Bytes), alert: true, act: func(int) error { run(l, false); return nil }})
		}
		if plan.Protected.Count > 0 {
			rows = append(rows, row{text: l.T("cleanup.include"), alert: true, act: func(int) error {
				a.confirm(l.T("cleanup.title"), []string{l.T("cleanup.warning")}, l.T("cleanup.forever")+" · "+size(plan.Ordinary.Bytes+plan.Protected.Bytes), func() { run(l, true) })
				return nil
			}})
		}
		return rows
	}
	a.settings.open(p)
	a.long("plan cleanup", p, func(ctx context.Context, _ func()) func() {
		got := cleaner.PlanCleanup(ctx, req)
		got.Partial = got.Partial || partial
		return func() { plan = &got }
	})
}

// chooseMessages asks how much of the messages of accounts to keep, and what
// would go, before it clears them.
func (u *usage) chooseMessages(l localization.Catalog, accounts map[string]map[int64]bool, partial bool) {
	var names []string
	for _, days := range settingrules.KeepMessageDays {
		names = append(names, l.T(settingrules.KeepMessageKeys[days]))
	}
	u.a.choose(l.T("messages.clear"), names, -1, []string{l.T("messages.about")}, func(i int) error {
		// After the page of the choice is closed.
		u.a.later(func() {
			u.clearMessages(model.MessagesRequest{Accounts: accounts, Days: settingrules.KeepMessageDays[i]}, names[i], partial)
		})
		return nil
	})
}

func (u *usage) clearMessages(req model.MessagesRequest, scope string, partial bool) {
	cleaner, ok := u.a.storage().(model.MessagesCleaner)
	if !ok {
		return
	}
	a := u.a
	p := &page{title: titled("messages.clear")}
	var plan *model.MessagesPlan
	var running bool
	var done atomic.Int64
	count := func(n int64) map[string]string {
		return map[string]string{"count": settingrules.GroupDigits(int(n))}
	}
	p.rows = func(l localization.Catalog) []row {
		switch {
		case plan == nil:
			return []row{words(l.T("usage.loading")), a.cancelRow(l, p)}
		case running:
			return []row{words(l.Format("messages.status", map[string]string{
				"done": settingrules.GroupDigits(int(done.Load())), "total": settingrules.GroupDigits(int(plan.Clear.Count))})), a.cancelRow(l, p)}
		}
		rows := []row{heading(scope)}
		if plan.Partial {
			rows = append(rows, warn(l.T("usage.failure")))
		}
		if plan.Clear.Count == 0 {
			rows = append(rows, words(l.T("messages.nothing")))
		} else {
			rows = append(rows, words(l.Count("messages.ask", int(plan.Clear.Count), count(plan.Clear.Count))),
				words(l.Format("messages.size", map[string]string{"size": settingrules.UsageSize(l, plan.Clear.Bytes)})))
		}
		if plan.Kept > 0 {
			rows = append(rows, words(l.Count("messages.kept", int(plan.Kept), count(plan.Kept))))
		}
		if plan.Gone > 0 {
			rows = append(rows, words(l.Count("messages.gone", int(plan.Gone), count(plan.Gone))))
		}
		rows = append(rows, a.cancelRow(l, p))
		if plan.Clear.Count > 0 && plan.Run != nil {
			rows = append(rows, row{text: l.T("cleanup.confirm"), alert: true, act: func(int) error {
				running = true
				a.long("clear messages", p, func(ctx context.Context, progress func()) func() {
					result := plan.Run(ctx, func(n int64) { done.Store(n); progress() })
					return func() {
						a.tell(settingrules.ClearedText(l, result))
						a.settings.closePage(p)
						u.scan()
					}
				})
				return nil
			}})
		}
		return rows
	}
	a.settings.open(p)
	a.long("plan clearing messages", p, func(ctx context.Context, _ func()) func() {
		got := cleaner.PlanMessages(ctx, req)
		got.Partial = got.Partial || partial
		return func() { plan = &got }
	})
}

// shareRows are what the application keeps beside the accounts' data.
func (u *usage) shareRows(l localization.Catalog) []row {
	kinds := map[model.StorageShareKind]int64{}
	var total int64
	for _, sh := range u.snap.Shares {
		if u.foreign(sh) {
			continue
		}
		kinds[sh.Kind] += sh.Bytes
		total += sh.Bytes
	}
	if total == 0 {
		return nil
	}
	var order []model.StorageShareKind
	for kind := range settingrules.ShareKeys {
		if kinds[model.StorageShareKind(kind)] > 0 {
			order = append(order, model.StorageShareKind(kind))
		}
	}
	slices.SortStableFunc(order, func(x, y model.StorageShareKind) int { return cmp.Compare(kinds[y], kinds[x]) })
	rows := []row{heading(l.T("usage.shared") + ": " + settingrules.UsageSize(l, total))}
	for _, kind := range order {
		name, size := l.T(settingrules.ShareKeys[kind]), settingrules.UsageSize(l, kinds[kind])
		if _, ok := u.a.storage().(model.ProfileCleaner); ok && kind == model.ShareMiniApps {
			rows = append(rows, leads(name, size, func() { u.a.settings.open(u.profilesPage()) }))
			continue
		}
		rows = append(rows, words(name+": "+size))
	}
	return rows
}

// foreign reports whether sh is of an account out of the scope.
func (u *usage) foreign(sh model.StorageShare) bool {
	return sh.Kind == model.ShareMiniApps && !u.all && !sh.Legacy && !sh.Sites && !sh.Gone && sh.Account != u.a.accountID()
}

// profilesPage has the browsers' profiles of Mini Apps, to clear.
func (u *usage) profilesPage() *page {
	return &page{title: titled("usage.share_miniapps"), rows: func(l localization.Catalog) []row {
		var rows []row
		for _, sh := range u.snap.Shares {
			if sh.Kind != model.ShareMiniApps || u.foreign(sh) {
				continue
			}
			name := settingrules.ProfileName(l, sh)
			rows = append(rows, leads(name, settingrules.UsageSize(l, sh.Bytes), func() {
				u.a.confirm(name, []string{l.T("cleanup.signout")}, l.T("cleanup.profile"), func() {
					cleaner, ok := u.a.storage().(model.ProfileCleaner)
					if !ok {
						return
					}
					u.a.do("clear a profile", func(err error) { u.a.tell(settingrules.ErrorText(err)) }, func() func() {
						result := cleaner.ClearProfile(context.Background(), sh)
						return func() {
							u.a.tell(settingrules.ProfileCleanupText(l, result))
							u.scan()
						}
					})
				})
			}))
		}
		if len(rows) == 0 {
			rows = append(rows, words(l.T("usage.empty")))
		}
		return rows
	}}
}
