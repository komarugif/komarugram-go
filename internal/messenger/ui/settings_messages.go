// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"strings"
	"sync/atomic"

	"gio-mw/wdk/keynav"

	"gio-mw/widget/indicator"
	"gio-mw/widget/radio"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// clearMessages is the dialog of Storage Usage that clears messages of an
// account, of all, or of a chat: it asks how much to keep, tells what would
// go and what would stay, and only then clears.
type clearMessages struct {
	row    surface
	dialog modal
	scroll layout.List
	// keep chooses among keepMessageDays, 0 to keep none.
	keep                  *radio.Radios[int]
	next, cancel, confirm surface

	accounts map[string]map[int64]bool
	scope    string
	// skipped: an account of the scope could not be asked at all.
	skipped  bool
	planning chan model.MessagesPlan
	plan     model.MessagesPlan
	running  chan model.CleanupResult
	progress *atomic.Int64
	// bar is how far clearing has come, as the saving of a chat's messages
	// shows how far that has.
	bar  *indicator.Indicator
	stop context.CancelFunc
}

var (
	keepMessageDays = []int{30, 91, 365, 0}
	keepMessageKeys = map[int]string{30: "messages.keep_month", 91: "messages.keep_quarter", 365: "messages.keep_year", 0: "messages.keep_none"}
)

// messagesCleaner is what clears messages, nil where nothing does.
func (u *usageView) messagesCleaner() model.MessagesCleaner {
	c, _ := u.service.(model.MessagesCleaner)
	return c
}

// clearMessagesRow opens the dialog; value tells what of.
func (u *usageView) clearMessagesRow(l localization.Catalog, value string) layout.Widget {
	title := l.T("messages.clear")
	return func(gtx layout.Context) layout.Dimensions {
		return u.legendRow(gtx, &u.messages.row, surfaceStyle{button: title + ", " + value}, nil, title, value, func(gtx layout.Context) layout.Dimensions {
			return iconChevron(gtx, scheme(gtx).SurfaceVariant.OnColor)
		})
	}
}

// askMessages opens the dialog for the chat shown, or the accounts shown.
func (p *settingsPage) askMessages(l localization.Catalog) {
	u := &p.usage
	if u.messagesCleaner() == nil || u.snap == nil {
		return
	}
	v := &u.messages
	*v = clearMessages{accounts: map[string]map[int64]bool{}, scroll: layout.List{Axis: layout.Vertical}}
	var names []string
	for i, a := range u.snap.Accounts {
		if u.detail != nil && a.ID != u.detail.Account || u.detail == nil && u.scope == 0 && a.ID != u.current {
			continue
		}
		if a.Locked || a.Failed {
			v.skipped = true
			continue
		}
		v.accounts[a.ID] = nil
		if u.detail != nil {
			v.accounts[a.ID] = map[int64]bool{u.detail.ID: true}
		}
		name := a.Name
		if p.isPrivate() || name == "" {
			name = fmt.Sprintf("%s %d", l.T("settings.account"), i+1)
		}
		names = append(names, name)
	}
	if len(v.accounts) == 0 {
		return
	}
	if u.detail != nil {
		name := l.T("usage.chat")
		if !p.isPrivate() && u.detail.Title != "" {
			name = u.detail.Title
		}
		names = append(names, name)
	}
	v.scope = strings.Join(names, " · ")
	v.keep = radio.NewRadios(keepMessageDays, keepMessageDays[1], func(int) {})
	v.dialog.Open()
}

// dismiss is Cancel, Escape and Back: it stops what goes on, whose end closes
// the dialog, or closes it.
func (v *clearMessages) dismiss() {
	if v.stop != nil {
		v.stop()
	}
	if v.running == nil && v.dialog.Shown() {
		v.dialog.Close()
	}
}

func (p *settingsPage) updateMessages(gtx layout.Context, l localization.Catalog) {
	u := &p.usage
	v := &u.messages
	v.dialog.Update(gtx, v.running != nil)
	if v.dialog.closing {
		if v.stop != nil {
			v.stop()
		}
		return
	}
	select {
	case plan := <-v.planning:
		v.planning, v.plan = nil, plan
		v.scroll.Position = layout.Position{}
	case result := <-v.running:
		v.stop()
		v.running = nil
		v.dialog.Close()
		p.toast.Show(clearedText(l, result))
		p.scanUsage()
		return
	default:
	}
	if v.cancel.Clicked(gtx) {
		v.dismiss()
		return
	}
	if v.planning != nil || v.running != nil {
		return
	}
	cleaner, invalidate := u.messagesCleaner(), u.invalidate
	if invalidate == nil {
		invalidate = func() {}
	}
	if v.plan.Run == nil {
		if !v.next.Clicked(gtx) {
			return
		}
		ctx, stop := context.WithCancel(context.Background())
		ch := make(chan model.MessagesPlan, 1)
		v.planning, v.stop = ch, stop
		req := model.MessagesRequest{Accounts: v.accounts, Days: v.keep.GetValue()}
		skipped := v.skipped
		go func() {
			defer invalidate()
			none := func(context.Context, func(int64)) model.CleanupResult { return model.CleanupResult{Partial: true} }
			defer crash.Recover("plan clearing messages", func(*crash.Panic) { ch <- model.MessagesPlan{Partial: true, Run: none} })
			plan := cleaner.PlanMessages(ctx, req)
			plan.Partial = plan.Partial || skipped
			ch <- plan
		}()
		return
	}
	if v.plan.Clear.Count > 0 && v.confirm.Clicked(gtx) {
		ctx, stop := context.WithCancel(context.Background())
		ch := make(chan model.CleanupResult, 1)
		done := new(atomic.Int64)
		v.running, v.stop, v.progress, v.bar = ch, stop, done, indicator.Linear()
		run := v.plan.Run
		go func() {
			defer invalidate()
			defer crash.Recover("clear messages", func(*crash.Panic) { ch <- model.CleanupResult{Partial: true} })
			ch <- run(ctx, func(n int64) {
				done.Store(n)
				invalidate()
			})
		}()
	}
}

func clearedText(l localization.Catalog, r model.CleanupResult) string {
	text := l.Count("messages.done", int(r.Removed.Count), map[string]string{"count": groupDigits(int(r.Removed.Count))})
	if r.Freed > 0 {
		text += " " + l.T("cleanup.freed") + " " + usageSize(l, r.Freed) + "."
	}
	switch {
	case r.Cancelled:
		return l.T("cleanup.cancelled") + " " + text
	case r.Partial:
		return l.T("messages.partial") + " " + text
	}
	return text
}

func (u *usageView) overlayMessages(gtx layout.Context, l localization.Catalog) {
	v := &u.messages
	if !v.dialog.Shown() {
		return
	}
	v.dialog.confirms(&v.confirm.click, &v.next.click)
	v.dialog.Layout(gtx, v.running != nil, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return v.dialog.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return keynav.PlainList(gtx, &v.scroll, 1, func(gtx layout.Context, _ int) layout.Dimensions { return v.content(gtx, l) })
		}, defaultCardPadding)
	})
}

func (v *clearMessages) content(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	title := l.T("messages.clear")
	cancel := func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.cancel, l.T("account.cancel")) }
	count := func(n int64) map[string]string { return map[string]string{"count": groupDigits(int(n))} }
	switch {
	case v.planning != nil:
		return storageDialog(gtx, title, []string{l.T("usage.loading")}, "", vspace(16), storageButtons(cancel))
	case v.running != nil:
		done, all := v.progress.Load(), max(v.plan.Clear.Count, 1)
		text := l.Format("messages.status", map[string]string{"done": groupDigits(int(done)), "total": groupDigits(int(v.plan.Clear.Count))})
		rows := append([]layout.FlexChild{vspace(12)}, progressRows(v.bar, text, min(1, float32(done)/float32(all)))...)
		return storageDialog(gtx, title, []string{v.scope}, "", append(rows, vspace(8), storageButtons(cancel))...)
	case v.plan.Run == nil:
		labels := map[int]string{}
		for _, days := range keepMessageDays {
			labels[days] = l.T(keepMessageKeys[days])
		}
		v.keep.Update(gtx)
		return storageDialog(gtx, title, []string{v.scope, l.T("messages.about")}, "",
			vspace(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.keep.Layout(gtx, radio.LeadingKind, labels) }),
			vspace(12),
			storageButtons(cancel, func(gtx layout.Context) layout.Dimensions { return tonalButton(gtx, &v.next, l.T("usage.next"), 0) }))
	}
	plan := v.plan
	body := []string{v.scope + " · " + l.T(keepMessageKeys[v.keep.GetValue()])}
	warning := ""
	if plan.Partial {
		warning = l.T("usage.failure")
	}
	if plan.Clear.Count > 0 {
		body = append(body, l.Format("messages.size", map[string]string{"size": usageSize(l, plan.Clear.Bytes)}))
	}
	if plan.Kept > 0 {
		body = append(body, l.Count("messages.kept", int(plan.Kept), count(plan.Kept)))
	}
	if plan.Gone > 0 {
		body = append(body, l.Count("messages.gone", int(plan.Gone), count(plan.Gone)))
	}
	buttons := []layout.Widget{cancel}
	if plan.Clear.Count > 0 {
		title = l.Count("messages.ask", int(plan.Clear.Count), count(plan.Clear.Count))
		buttons = append(buttons, func(gtx layout.Context) layout.Dimensions {
			return textButtonColor(gtx, &v.confirm, l.T("cleanup.confirm"), scheme(gtx).Error.Color)
		})
	} else {
		body = append(body, l.T("messages.nothing"))
	}
	return storageDialog(gtx, title, body, warning, vspace(12), storageButtons(buttons...))
}
