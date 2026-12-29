// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"slices"
	"strconv"

	"gio-mw/token"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/radio"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// ruleAsType is the choice of a chat without an exception, among the days of
// one.
const ruleAsType = -1

// mediaRules is the part of Storage Usage that says what goes from the cached
// media on its own: how long those of each type of chats stay unused, the
// chats with an age of their own, and the maximum size of an account's cache.
// A dialog changes each, and saves it with a button: what it removes goes at
// once.
type mediaRules struct {
	// prefs keeps the rules; chats are those of the window's account, to
	// add an exception to. Leaving the page keeps both.
	prefs *preferences.Store
	chats func() []model.Chat

	rows                     [model.StorageRules]surface
	exceptions, limit, chat  surface
	add, cancel, save, close surface

	dialog modal
	scroll layout.List
	editing
	// radios choose among options: days, or a MaxGB of the maximum size.
	radios  *radio.Radios[int]
	options []int
	listed  []*surface

	picker  modal
	peers   chatPickerList
	dismiss surface

	// applying is what the change just saved tells when it is done.
	applying chan error
}

// editing is what the dialog changes.
type editing struct {
	kind ruleDialog
	rule model.StorageRule
	// account and chat are the chat of an exception.
	account string
	chat    model.StorageException
	// fromList is set for one opened from the list of the exceptions,
	// where it goes back.
	fromList bool
}

type ruleDialog uint8

const (
	ruleDialogType ruleDialog = iota
	ruleDialogLimit
	ruleDialogChat
	ruleDialogExceptions
)

func (v *mediaRules) shown() bool { return v.dialog.Shown() || v.picker.Shown() }

// keeper is what applies the rules, nil where nothing does.
func (u *usageView) keeper() model.StorageKeeper {
	k, _ := u.service.(model.StorageKeeper)
	if u.rules.prefs == nil {
		return nil
	}
	return k
}

// keepText is how long k is, in words.
func keepText(l localization.Catalog, k model.KeepMedia) string {
	switch k {
	case model.KeepForever:
		return l.T("usage.keep_never")
	case model.KeepDay:
		return l.T("usage.keep_day")
	case model.KeepTwoDays:
		return l.T("usage.keep_two_days")
	case model.KeepWeek:
		return l.T("usage.keep_week")
	case model.KeepMonth:
		return l.T("usage.keep_month")
	}
	return l.Count("duration.days", int(k), nil)
}

var ruleKeys = [model.StorageRules]string{"usage.rule_private", "folders.groups", "folders.channels", "usage.stories"}

// limitText is the maximum size of gb, as preferences.MediaRules.MaxGB.
func limitText(l localization.Catalog, gb int) string {
	switch gb {
	case preferences.MediaNoLimit:
		return l.T("usage.limit_none")
	case 0:
		return "512 " + l.T("size.megabytes")
	}
	return strconv.Itoa(gb) + " " + l.T("usage.gb")
}

// limitChoices are the maximum sizes offered on a disk of capacity bytes, 0
// when not known: Telegram for Android's, and this client's own first one.
func limitChoices(capacity int64, current int) []int {
	out := []int{0}
	for _, gb := range []int{2, 5, 16, 32} {
		if gb == 2 || capacity == 0 || capacity > int64(gb)<<30 {
			out = append(out, gb)
		}
	}
	if current > 0 && !slices.Contains(out, current) {
		out = append(out, current)
		slices.Sort(out)
	}
	return append(out, preferences.MediaNoLimit)
}

// typeKeep is the rule of a type of chats.
func (v *mediaRules) typeKeep(r model.StorageRule) model.KeepMedia {
	rules := v.prefs.Global().MediaRules
	return model.KeepMedia(*rules.Days()[r])
}

// exceptionOf is the exception of chat of account, if it has one.
func (u *usageView) exceptionOf(account string, chat int64) (model.StorageException, bool) {
	for _, a := range u.snap.Accounts {
		if a.ID != account {
			continue
		}
		for _, e := range a.Exceptions {
			if e.Chat == chat {
				return e, true
			}
		}
	}
	return model.StorageException{}, false
}

// exceptionRow is an exception as the dialog lists it.
type exceptionRow struct {
	account, name string
	model.StorageException
}

// exceptionRows are the exceptions of the accounts shown.
func (u *usageView) exceptionRows(l localization.Catalog, private bool) []exceptionRow {
	var out []exceptionRow
	for i, a := range u.snap.Accounts {
		if a.Locked || a.Failed || u.scope == 0 && a.ID != u.current {
			continue
		}
		for _, e := range a.Exceptions {
			name := l.T(ruleKeys[e.Rule]) + " · " + keepText(l, e.Keep)
			if u.scope == 1 {
				account := a.Name
				if private || account == "" {
					account = fmt.Sprintf("%s %d", l.T("settings.account"), i+1)
				}
				name += " · " + account
			}
			out = append(out, exceptionRow{account: a.ID, name: name, StorageException: e})
		}
	}
	return out
}

func exceptionTitle(l localization.Catalog, e model.StorageException, private bool) string {
	switch {
	case private:
		return l.T("usage.chat")
	case e.Title == "":
		return fmt.Sprintf("%s %d", l.T("usage.chat"), e.Chat)
	}
	return e.Title
}

// open shows the dialog for what.
func (v *mediaRules) open(u *usageView, l localization.Catalog, what editing) {
	v.editing = what
	v.scroll = layout.List{Axis: layout.Vertical}
	pick := func(options []int, value int) {
		if !slices.Contains(options, value) {
			options = append(options, value)
		}
		v.options, v.radios = options, radio.NewRadios(options, value, func(int) {})
	}
	days := func(r model.StorageRule) (out []int) {
		for _, k := range r.Choices() {
			out = append(out, int(k))
		}
		return out
	}
	switch what.kind {
	case ruleDialogType:
		pick(days(what.rule), int(v.typeKeep(what.rule)))
	case ruleDialogLimit:
		var capacity int64
		for _, volume := range u.snap.Volumes {
			capacity = max(capacity, volume.Capacity)
		}
		current := v.prefs.Global().MediaRules.MaxGB
		pick(limitChoices(capacity, current), current)
	case ruleDialogChat:
		value := ruleAsType
		if e, ok := u.exceptionOf(what.account, what.chat.Chat); ok {
			value = int(e.Keep)
		}
		pick(append([]int{ruleAsType}, days(what.chat.Rule)...), value)
	default:
		v.radios = nil
	}
	// Escape goes back to the list, as Cancel does.
	v.dialog.back = func() bool {
		if !v.fromList {
			return false
		}
		v.open(u, l, editing{kind: ruleDialogExceptions})
		return true
	}
	if !v.dialog.Shown() || v.dialog.closing {
		v.dialog.Open()
	}
}

// openPicker offers the chats of the window's account for an exception.
func (v *mediaRules) openPicker(l localization.Catalog) {
	v.peers.reset()
	is := func(kinds ...model.ChatKind) func(model.Chat) bool {
		return func(c model.Chat) bool { return slices.Contains(kinds, c.Kind) }
	}
	v.peers.filters = []pickerFilter{
		{title: l.T("reacted.all")},
		{id: 1, title: l.T("folders.private"), match: is(model.KindUser, model.KindBot, model.KindSaved)},
		{id: 2, title: l.T("folders.groups"), match: is(model.KindGroup)},
		{id: 3, title: l.T("folders.channels"), match: is(model.KindChannel)},
	}
	v.picker.field = &v.peers.search
	v.picker.Open()
}

func (v *mediaRules) pickable() []model.Chat {
	if v.chats == nil {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(v.chats()), func(c model.Chat) bool { return c.Kind == model.KindCommunity })
}

// apply runs change, if any, then what the rules say, off the frame.
func (v *mediaRules) apply(keeper model.StorageKeeper, invalidate func(), change func(context.Context) error) {
	done := make(chan error, 1)
	v.applying = done
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer crash.Recover("apply the rules of cached media", func(p *crash.Panic) { done <- p })
		// Leaving the page does not stop it: the rule is set.
		ctx := context.Background()
		if change != nil {
			if err := change(ctx); err != nil {
				done <- err
				return
			}
		}
		keeper.ApplyStoragePolicy(ctx)
		done <- nil
	}()
}

// updateRules handles the dialogs, and the rows under them. It reports
// whether a dialog is over the page.
func (p *settingsPage) updateRules(gtx layout.Context, l localization.Catalog) bool {
	u := &p.usage
	v := &u.rules
	select {
	case err := <-v.applying:
		v.applying = nil
		if err != nil {
			p.toast.Show(l.T("usage.rule_failed") + " " + err.Error())
		}
		p.scanUsage()
	default:
	}
	keeper := u.keeper()
	if keeper == nil || u.snap == nil {
		return false
	}
	if v.picker.Shown() {
		// Its clicks are handled where it is drawn, with the rows found.
		return true
	}
	if v.dialog.Shown() {
		p.updateRuleDialog(gtx, l, keeper)
		return true
	}
	if v.applying != nil {
		return false
	}
	for i := range v.rows {
		if v.rows[i].Clicked(gtx) {
			v.open(u, l, editing{rule: model.StorageRule(i)})
		}
	}
	if v.limit.Clicked(gtx) {
		v.open(u, l, editing{kind: ruleDialogLimit})
	}
	if v.exceptions.Clicked(gtx) {
		v.open(u, l, editing{kind: ruleDialogExceptions})
	}
	if v.chat.Clicked(gtx) && u.detail != nil {
		v.open(u, l, editing{kind: ruleDialogChat, account: u.detail.Account, chat: model.StorageException{Chat: u.detail.ID, Title: u.detail.Title, Rule: u.detail.Rule}})
	}
	return v.dialog.Shown()
}

func (p *settingsPage) updateRuleDialog(gtx layout.Context, l localization.Catalog, keeper model.StorageKeeper) {
	u := &p.usage
	v := &u.rules
	v.dialog.Update(gtx, false)
	if v.dialog.closing {
		return
	}
	leave := func() {
		if v.fromList {
			v.open(u, l, editing{kind: ruleDialogExceptions})
		} else {
			v.dialog.Close()
		}
	}
	if v.kind == ruleDialogExceptions {
		for i, e := range u.exceptionRows(l, p.isPrivate()) {
			if i < len(v.listed) && v.listed[i].Clicked(gtx) {
				v.open(u, l, editing{kind: ruleDialogChat, account: e.account, chat: e.StorageException, fromList: true})
				return
			}
		}
		if v.add.Clicked(gtx) {
			v.openPicker(l)
		} else if v.close.Clicked(gtx) {
			v.dialog.Close()
		}
		return
	}
	if v.cancel.Clicked(gtx) {
		leave()
		return
	}
	if !v.save.Clicked(gtx) {
		return
	}
	value := v.radios.GetValue()
	rules := v.prefs.Global().MediaRules
	switch v.kind {
	case ruleDialogType, ruleDialogLimit:
		if v.kind == ruleDialogLimit {
			rules.MaxGB = value
		} else {
			*rules.Days()[v.rule] = value
		}
		if rules != v.prefs.Global().MediaRules {
			if err := v.prefs.SetMediaRules(rules); err != nil {
				v.dialog.Toast(err.Error())
				return
			}
			v.apply(keeper, u.invalidate, nil)
		}
	case ruleDialogChat:
		account, chat := v.account, v.editing.chat.Chat
		old, had := u.exceptionOf(account, chat)
		var keep *model.KeepMedia
		if value != ruleAsType {
			keep = new(model.KeepMedia)
			*keep = model.KeepMedia(value)
		}
		if had != (keep != nil) || had && old.Keep != *keep {
			v.apply(keeper, u.invalidate, func(ctx context.Context) error {
				return keeper.SetStorageException(ctx, account, chat, keep)
			})
		}
	}
	v.dialog.Close()
}

// layoutRules adds the card of the rules: the ages by type, the exceptions
// and the maximum size.
func (u *usageView) layoutRules(l localization.Catalog, private bool, add func(layout.Widget), heading, note func(string)) {
	v := &u.rules
	row := func(s *surface, title, value string) {
		add(func(gtx layout.Context) layout.Dimensions {
			return u.legendRow(gtx, s, surfaceStyle{button: title + ", " + value}, nil, title, value, func(gtx layout.Context) layout.Dimensions {
				return iconChevron(gtx, scheme(gtx).SurfaceVariant.OnColor)
			})
		})
	}
	heading(l.T("usage.rules"))
	for i := range v.rows {
		rule := model.StorageRule(i)
		row(&v.rows[i], l.T(ruleKeys[rule]), keepText(l, v.typeKeep(rule)))
	}
	count := l.T("usage.exceptions_none")
	if n := len(u.exceptionRows(l, private)); n > 0 {
		count = l.Count("usage.exceptions_count", n, nil)
	}
	row(&v.exceptions, l.T("usage.exceptions"), count)
	note(l.T("usage.rules_note"))
	gb := v.prefs.Global().MediaRules.MaxGB
	row(&v.limit, l.T("usage.limit"), limitText(l, gb))
	note(l.T("usage.limit_note"))
	if limit := limitBytes(gb); limit > 0 && v.applying == nil {
		// Why an account's cache is over it: the rest goes until it is not.
		var held int64
		for _, a := range u.snap.Accounts {
			if (u.scope == 1 || a.ID == u.current) && a.Held > limit {
				held += a.Held
			}
		}
		if held > 0 {
			note(l.Format("usage.limit_held", map[string]string{"size": usageSize(l, held)}))
		}
	}
}

// limitBytes is the maximum of gb, 0 for none.
func limitBytes(gb int) int64 {
	switch gb {
	case preferences.MediaNoLimit:
		return 0
	case 0:
		return model.DefaultMediaLimit
	}
	return int64(gb) << 30
}

// chatRule is the row of a chat's own age, on its page.
func (u *usageView) chatRule(l localization.Catalog) layout.Widget {
	v := &u.rules
	value := v.asType(l, u.detail.Rule)
	if e, ok := u.exceptionOf(u.detail.Account, u.detail.ID); ok {
		value = keepText(l, e.Keep)
	}
	title := l.T("usage.rules")
	return func(gtx layout.Context) layout.Dimensions {
		return u.legendRow(gtx, &v.chat, surfaceStyle{button: title + ", " + value}, nil, title, value, func(gtx layout.Context) layout.Dimensions {
			return iconChevron(gtx, scheme(gtx).SurfaceVariant.OnColor)
		})
	}
}

// asType is the words of a chat that follows the rule of its type.
func (v *mediaRules) asType(l localization.Catalog, r model.StorageRule) string {
	return l.Format("usage.rule_as_type", map[string]string{"type": l.T(ruleKeys[r]), "age": keepText(l, v.typeKeep(r))})
}

// overlayRules draws the dialogs over the page.
func (p *settingsPage) overlayRules(gtx layout.Context, l localization.Catalog) {
	u := &p.usage
	v := &u.rules
	if v.dialog.Shown() && u.snap != nil && v.prefs != nil {
		v.dialog.confirms(&v.save.click)
		v.dialog.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
			return v.dialog.Card(gtx, func(gtx layout.Context) layout.Dimensions {
				return keynav.PlainList(gtx, &v.scroll, 1, func(gtx layout.Context, _ int) layout.Dimensions {
					if v.kind == ruleDialogExceptions {
						return p.layoutExceptions(gtx, l)
					}
					return p.layoutChoice(gtx, l)
				})
			}, defaultCardPadding)
		})
	}
	if v.picker.Shown() {
		p.layoutRulePicker(gtx, l)
	}
}

func (p *settingsPage) layoutChoice(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	v := &p.usage.rules
	v.radios.Update(gtx)
	labels := map[int]string{}
	for _, value := range v.options {
		switch {
		case v.kind == ruleDialogLimit:
			labels[value] = limitText(l, value)
		case value == ruleAsType:
			labels[value] = v.asType(l, v.editing.chat.Rule)
		default:
			labels[value] = keepText(l, model.KeepMedia(value))
		}
	}
	var title, about string
	switch v.kind {
	case ruleDialogType:
		title, about = l.T(ruleKeys[v.rule]), l.T("usage.rules_note")
	case ruleDialogLimit:
		title, about = l.T("usage.limit"), l.T("usage.limit_note")
	case ruleDialogChat:
		title, about = exceptionTitle(l, v.editing.chat, p.isPrivate()), l.T("usage.rule_chat_note")
	}
	return storageDialog(gtx, title, []string{about}, "",
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.radios.Layout(gtx, radio.LeadingKind, labels) }),
		vspace(12),
		storageButtons(
			func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.cancel, l.T("account.cancel")) },
			func(gtx layout.Context) layout.Dimensions { return tonalButton(gtx, &v.save, l.T("page.save"), 0) },
		))
}

func (p *settingsPage) layoutExceptions(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	u := &p.usage
	v := &u.rules
	private := p.isPrivate()
	rows := u.exceptionRows(l, private)
	for len(v.listed) < len(rows) {
		v.listed = append(v.listed, new(surface))
	}
	children := []layout.FlexChild{vspace(8)}
	for i, e := range rows {
		title := exceptionTitle(l, e.StorageException, private)
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return u.legendRow(gtx, v.listed[i], surfaceStyle{button: title + ", " + e.name}, nil, title, e.name, func(gtx layout.Context) layout.Dimensions {
				return iconChevron(gtx, scheme(gtx).SurfaceVariant.OnColor)
			})
		}))
	}
	children = append(children, vspace(12), storageButtons(
		func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.close, l.T("usage.close")) },
		func(gtx layout.Context) layout.Dimensions {
			return tonalButton(gtx, &v.add, l.T("usage.exception_add"), 0)
		},
	))
	return storageDialog(gtx, l.T("usage.exceptions"), []string{l.T("usage.exceptions_note")}, "", children...)
}

// layoutRulePicker draws the list of chats to add an exception to, and opens
// the ages for the one picked.
func (p *settingsPage) layoutRulePicker(gtx layout.Context, l localization.Catalog) {
	u := &p.usage
	v := &u.rules
	targets := v.peers.targets(gtx, v.pickable(), nil, l)
	if !v.picker.closing {
		if c, ok := v.peers.clicked(gtx, targets); ok {
			rule := model.RulePrivate
			switch c.Kind {
			case model.KindGroup:
				rule = model.RuleGroups
			case model.KindChannel:
				rule = model.RuleChannels
			}
			v.picker.Close()
			v.open(u, l, editing{kind: ruleDialogChat, account: u.current, chat: model.StorageException{Chat: c.ID, Title: l.ChatTitle(c), Rule: rule}, fromList: true})
		} else if v.dismiss.Clicked(gtx) {
			v.picker.Close()
		}
	}
	v.picker.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(420)), max(0, min(gtx.Constraints.Max.Y-gtx.Dp(32), gtx.Dp(560)))))
		return v.picker.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("usage.exception_add"), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 1)
				}), vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.peers.searchField(gtx, l) }), vspace(8),
				layout.Rigid(v.peers.layoutFilters),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return v.peers.layoutRows(gtx, l, targets, u.avatar) }), vspace(8),
				storageButtons(func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &v.dismiss, l.T("account.cancel"))
				}))
		}, defaultCardPadding)
	})
}
