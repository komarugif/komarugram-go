// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"maps"
	"strings"
	"sync/atomic"

	"gio-mw/wdk/keynav"

	"gioui.org/layout"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type cleanupView struct {
	scroll                                 layout.List
	profile                                bool
	clear, chats, cancel, confirm, include surface
	dialog                                 modal
	stop                                   context.CancelFunc
	planning                               chan model.CleanupPlan
	running                                chan model.CleanupResult
	progress                               *atomic.Int64
	plan                                   model.CleanupPlan
	scope, kinds                           string
	irreversible                           bool
}

func (u *usageView) clearButton(l localization.Catalog, chats bool) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		if _, ok := u.service.(model.StorageCleaner); !ok {
			return layout.Dimensions{}
		}
		button, n := &u.cleanup.clear, int64(0)
		action := "cleanup.title"
		if chats {
			button, n = &u.cleanup.chats, u.selectedBytes
			action = "cleanup.chats"
		} else {
			for k, a := range u.summary().Categories {
				if u.picked[k] {
					n += a.Bytes
				}
			}
			if n == 0 {
				n = u.summary().Bytes
				action = "cleanup.all_button"
			}
		}
		if u.pending != nil {
			gtx = gtx.Disabled()
		}
		draw := func(gtx layout.Context) layout.Dimensions {
			return textButton(gtx, button, l.T(action)+" · "+usageSize(l, n))
		}
		if chats {
			return layout.Center.Layout(gtx, draw)
		}
		return draw(gtx)
	}
}

func (p *settingsPage) askCleanup(l localization.Catalog, chats bool) {
	u := &p.usage
	cleaner, ok := u.service.(model.StorageCleaner)
	if !ok || u.pending != nil || u.snap == nil {
		return
	}
	req := model.CleanupRequest{Current: u.current, Accounts: map[string]map[int64]bool{}}
	var names, kinds []string
	count := 0
	partial := false
	for i, a := range u.snap.Accounts {
		if a.Locked || a.Failed {
			if !chats && u.detail == nil && (u.scope == 1 || a.ID == u.current) {
				partial = true
			}
			continue
		}
		if u.detail != nil {
			if a.ID != u.detail.Account {
				continue
			}
			req.Accounts[a.ID] = map[int64]bool{u.detail.ID: true}
		} else if chats {
			if len(u.selected[a.ID]) == 0 {
				continue
			}
			req.Accounts[a.ID] = maps.Clone(u.selected[a.ID])
			count += len(u.selected[a.ID])
		} else if u.scope == 1 || a.ID == u.current {
			req.Accounts[a.ID] = nil
		} else {
			continue
		}
		if !p.isPrivate() && a.Name != "" {
			names = append(names, a.Name)
		} else {
			names = append(names, fmt.Sprintf("%s %d", l.T("settings.account"), i+1))
		}
	}
	if len(req.Accounts) == 0 {
		return
	}
	scope := strings.Join(names, ", ")
	if scope == "" {
		scope = l.T("usage.current")
		if u.scope == 1 {
			scope = l.T("usage.all")
		}
	}
	if chats {
		scope += fmt.Sprintf(" · %s %d", l.T("search.chats"), count)
	}
	if u.detail != nil {
		name := l.T("usage.chat")
		if !p.isPrivate() && u.detail.Title != "" {
			name = u.detail.Title
		}
		scope += " · " + name
	}
	if !chats {
		for _, k := range u.categories {
			if u.picked[k] {
				req.Categories[k] = true
				kinds = append(kinds, l.T(usageKeys[k]))
			}
		}
	}
	if len(kinds) == 0 {
		for k, a := range u.summary().Categories {
			req.Categories[k] = a.Bytes > 0
		}
		kinds = []string{l.T("cleanup.all")}
	}
	p.startCleanup(cleaner, req, scope, strings.Join(kinds, ", "), partial)
}

func (p *settingsPage) askFileCleanup(l localization.Catalog) {
	u := &p.usage
	cleaner, ok := u.service.(model.StorageCleaner)
	if !ok {
		return
	}
	req := model.CleanupRequest{Current: u.current, Accounts: map[string]map[int64]bool{}, Objects: map[model.StorageKey]bool{}}
	for key, item := range u.browser.selected {
		req.Objects[key] = true
		req.Categories[item.Category] = true
		req.Accounts[key.Account] = nil
		if u.detail != nil {
			req.Accounts[key.Account] = map[int64]bool{u.detail.ID: true}
		}
	}
	var names, kinds []string
	for i, a := range u.snap.Accounts {
		if _, ok := req.Accounts[a.ID]; !ok {
			continue
		}
		name := a.Name
		if p.isPrivate() || name == "" {
			name = fmt.Sprintf("%s %d", l.T("settings.account"), i+1)
		}
		names = append(names, name)
	}
	if u.detail != nil && !p.isPrivate() {
		names = append(names, u.detail.Title)
	}
	for k, selected := range req.Categories {
		if selected {
			kinds = append(kinds, l.T(usageKeys[k]))
		}
	}
	scope := fmt.Sprintf("%s · %s %d", strings.Join(names, ", "), l.T("usage.selected"), len(req.Objects))
	p.startCleanup(cleaner, req, scope, strings.Join(kinds, ", "), false)
}

func (p *settingsPage) startCleanup(cleaner model.StorageCleaner, req model.CleanupRequest, scope, kinds string, partial bool) {
	u := &p.usage
	ctx, stop := context.WithCancel(context.Background())
	ch := make(chan model.CleanupPlan, 1)
	v := &u.cleanup
	v.profile = false
	v.planning, v.stop, v.scope, v.kinds, v.irreversible = ch, stop, scope, kinds, false
	v.plan = model.CleanupPlan{}
	v.open()
	invalidate := u.invalidate
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer crash.Recover("plan cleanup", func(*crash.Panic) { ch <- model.CleanupPlan{Partial: true} })
		plan := cleaner.PlanCleanup(ctx, req)
		plan.Partial = plan.Partial || partial
		ch <- plan
	}()
}

func (v *cleanupView) open() {
	v.scroll = layout.List{Axis: layout.Vertical}
	v.dialog.Open()
}

func (v *cleanupView) dismiss() {
	if v.stop != nil {
		v.stop()
	}
	if v.running == nil {
		v.dialog.Close()
	}
}

func (p *settingsPage) updateCleanup(gtx layout.Context, l localization.Catalog) {
	v := &p.usage.cleanup
	v.dialog.Update(gtx, v.running != nil)
	if v.dialog.closing {
		if v.stop != nil {
			v.stop()
		}
		v.plan.Run = nil
		return
	}
	select {
	case plan := <-v.planning:
		v.planning = nil
		v.plan = plan
		v.stop()
	case result := <-v.running:
		v.stop()
		v.running = nil
		v.dialog.Close()
		v.plan.Run = nil
		msg := l.T("cleanup.removed") + " " + usageSize(l, result.Removed.Bytes) + " · " + l.T("cleanup.freed") + " " + usageSize(l, result.Freed)
		if result.Cancelled {
			msg = l.T("cleanup.cancelled") + " " + msg
		} else if result.Partial {
			msg = l.T("cleanup.partial") + " " + msg
		}
		if v.profile {
			msg = l.T("cleanup.freed") + " " + usageSize(l, result.Freed)
			if result.Partial {
				msg = l.T("cleanup.profile_failed")
				if result.Err != nil {
					msg = l.T("cleanup.profile_error") + " " + result.Err.Error()
				}
			}
		}
		p.toast.Show(msg)
		p.scanUsage()
		return
	default:
	}
	if v.cancel.Clicked(gtx) {
		v.dismiss()
		return
	}
	if v.planning != nil || v.running != nil || v.plan.Run == nil {
		return
	}
	if v.include.Clicked(gtx) && v.plan.Protected.Count > 0 {
		v.irreversible = true
		v.scroll.Position = layout.Position{}
		return
	}
	if v.confirm.Clicked(gtx) && (v.irreversible || v.plan.Ordinary.Count > 0) {
		ctx, stop := context.WithCancel(context.Background())
		ch := make(chan model.CleanupResult, 1)
		done := new(atomic.Int64)
		v.running, v.stop, v.progress = ch, stop, done
		run, include, invalidate := v.plan.Run, v.irreversible, p.usage.invalidate
		go func() {
			if invalidate != nil {
				defer invalidate()
			}
			defer crash.Recover("clear cache", func(*crash.Panic) { ch <- model.CleanupResult{Partial: true} })
			ch <- run(ctx, include, func(n int64) {
				done.Store(n)
				if invalidate != nil {
					invalidate()
				}
			})
		}()
	}
}

func (v *cleanupView) overlay(gtx layout.Context, l localization.Catalog) {
	v.dialog.confirms(&v.confirm.click)
	v.dialog.Layout(gtx, v.running != nil, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return v.dialog.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			cancel := func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.cancel, l.T("account.cancel")) }
			title := l.T("cleanup.title")
			if v.profile {
				title = l.T("cleanup.profile")
			}
			plan := v.plan
			if v.planning != nil || v.running != nil {
				msg := l.T("usage.loading")
				if v.running != nil {
					n := plan.Ordinary.Count
					if v.irreversible {
						n += plan.Protected.Count
					}
					msg = fmt.Sprintf("%s %d / %d", l.T("cleanup.running"), v.progress.Load(), n)
				}
				return storageDialog(gtx, title, []string{msg}, "", vspace(16), storageButtons(cancel))
			}
			body := []string{v.scope + " · " + v.kinds}
			var warning string
			var actions []layout.FlexChild
			amount := plan.Ordinary.Bytes
			if amount > 0 && !v.irreversible {
				body = append(body, l.T("cleanup.about"))
			}
			if plan.Shared > 0 {
				body = append(body, l.T("cleanup.shared")+" · "+usageSize(l, plan.Shared))
			}
			if plan.Busy > 0 {
				body = append(body, l.T("cleanup.busy")+" · "+usageSize(l, plan.Busy))
			}
			if plan.Partial {
				warning = l.T("usage.failure")
			}
			confirm := "cleanup.confirm"
			if plan.Protected.Count > 0 {
				body = append(body, fmt.Sprintf("%s · %d · %s", l.T("usage.protected"), plan.Protected.Count, usageSize(l, plan.Protected.Bytes)))
				if v.irreversible {
					amount += plan.Protected.Bytes
					warning = l.T("cleanup.warning")
					confirm = "cleanup.forever"
				} else {
					actions = append(actions, vspace(8), storageButtons(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.include, l.T("cleanup.include")) }))
				}
			}
			if v.profile {
				body = []string{v.scope}
				warning = l.T("cleanup.signout")
			}
			buttons := []layout.Widget{cancel}
			if amount > 0 {
				title += " · " + usageSize(l, amount)
				buttons = append(buttons, func(gtx layout.Context) layout.Dimensions {
					return textButtonColor(gtx, &v.confirm, l.T(confirm), scheme(gtx).Error.Color)
				})
			} else if !plan.Partial {
				body = append(body, l.T("cleanup.nothing"))
			}
			actions = append(actions, vspace(12), storageButtons(buttons...))
			return keynav.PlainList(gtx, &v.scroll, 1, func(gtx layout.Context, _ int) layout.Dimensions {
				return storageDialog(gtx, title, body, warning, actions...)
			})
		}, defaultCardPadding)
	})
}
