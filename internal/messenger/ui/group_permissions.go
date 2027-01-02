// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/slider"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// permissionSwitches are the switches of what the members of a group, or one
// of them, may do. The editors and the dialog that deletes messages have them.
type permissionSwitches struct {
	*manageSection
	rules              model.ChannelManage
	value              model.GroupRestrictions
	personal, expanded bool
	expand             surface
	// tell shows why a switch is locked.
	tell func(string)
	// changed, if set, is told of each switch the user moved.
	changed func()
}

// permissionEditor is shared by the default and individual editors. Only
// the former has paid messages, slow mode, boosts and the member lists.
type permissionEditor struct {
	permissionSwitches
	m     *managePage
	price *groupMessagePrice
	slow  *slider.Slider
	boost *boostControls
}

func (m *managePage) permissions() *permissionEditor {
	v := m.push("permissions")
	b := m.original
	e := &permissionEditor{m: m, permissionSwitches: permissionSwitches{manageSection: v, rules: b, value: b.Restrictions, tell: m.tell}}
	e.price = newGroupMessagePrice(b)
	options := model.SlowModeValues()
	if !model.ValidSlowMode(b.SlowMode) {
		options = append(options, b.SlowMode)
		slices.Sort(options)
	}
	e.slow = slider.StandardSlider(options, b.SlowMode, func(int) {})
	e.boost = newBoostControls(min(model.MaxBoostsToLift, max(0, b.BoostsToLift)))
	v.body = e.layout
	v.update = e.update
	v.valid = func() bool { return e.price.valid() && m.original.NextEdit(e.draft()) != model.ChannelClean }
	v.apply = func() {
		if v.valid() {
			e.save(e.draft())
		}
	}
	return e
}

// A switch can change another row above it, including the media counter.
// Apply the input before building any of the rows for this frame.
func (e *permissionSwitches) update(gtx layout.Context) {
	for _, t := range e.toggles {
		t.Update(gtx)
	}
	if e.expand.Clicked(gtx) {
		e.expanded = !e.expanded
	}
}

func (e *permissionEditor) update(gtx layout.Context, _ localization.Catalog) {
	e.permissionSwitches.update(gtx)
	if e.price != nil && e.price.enabled {
		e.price.update(gtx)
	}
	if e.boost != nil {
		e.boost.on.Update(gtx)
	}
}

// Start with the acknowledged snapshot, so saving here never sends the
// title or username still being edited on the page behind this one.
func (e *permissionEditor) draft() model.ChannelManage {
	b := e.m.original
	b.Restrictions, b.SlowMode = e.value, e.slow.GetValue()
	b.BoostsToLift = e.boost.want
	if e.price != nil {
		b.StarsPerMessage = e.price.value()
	}
	if !b.HasSendRestrictions() {
		b.BoostsToLift = 0
	}
	return b
}

func (e *permissionEditor) save(b model.ChannelManage) {
	m := e.m
	step := m.original.NextEdit(b)
	if step == model.ChannelMigrate {
		m.upgrade(func() {
			// Newly restricted permissions in the supergroup are not
			// edits from the basic group's form.
			selected := e.value.Flags.Expanded()
			changed := e.rules.Restrictions.Flags.Expanded() ^ selected
			e.rules = m.original
			e.price = newGroupMessagePrice(e.rules)
			e.value = e.rules.Restrictions
			if changed != 0 {
				e.value.Flags = e.value.Flags.Expanded()&^changed | selected&changed
			}
			e.save(e.draft())
		})
		return
	}
	if step == model.ChannelClean {
		m.back()
		return
	}
	manageWrite(m, func(ctx context.Context) error {
		return m.store.SaveChannel(ctx, m.id, step, b)
	}, func(err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		m.original.Accept(step, b)
		m.draft.Accept(step, b)
		e.save(b)
	})
}

var permissionKeys = map[model.Restriction]string{
	model.RestrictText: "sendText", model.MediaPermissions: "sendMedia",
	model.RestrictPhotos: "photos", model.RestrictVideos: "videos", model.RestrictRoundVideos: "roundVideos",
	model.RestrictMusic: "music", model.RestrictVoice: "voices", model.RestrictFiles: "files",
	model.StickerPermissions: "stickers", model.RestrictLinks: "embedLinks", model.RestrictPolls: "polls", model.RestrictReactions: "sendReactions",
	model.RestrictInvite: "right8", model.RestrictTopics: "createTopics", model.RestrictPin: "pin",
	model.RestrictRank: "ownTag", model.RestrictInfo: "right0",
}

func (e *permissionSwitches) permission(l localization.Catalog, bit model.Restriction) layout.Widget {
	key := permissionKeys[bit]
	if e.personal && bit == model.RestrictRank {
		key = "ownTagSingle"
	}
	text := func(key string) string { return manageText(l, model.KindGroup, key) }
	title := text(key)
	flags := e.rules.EffectiveRestrictions(e.value, e.personal)
	on := flags&bit == 0
	lock := e.rules.PermissionLock(bit, e.personal)
	if bit == model.MediaPermissions {
		on = flags&bit != bit
	}
	if lock == model.PermissionOpen {
		return e.toggle(key, title, on, func(value bool) {
			e.rules.SetPermission(&e.value, bit, value, e.personal)
			if e.changed != nil {
				e.changed()
			}
		})
	}
	reason := map[model.PermissionLock]string{
		model.PermissionPublic: "publicLock", model.PermissionLinked: "linkedLock",
		model.PermissionAdmin: "cantEdit", model.PermissionEveryone: "defaultLock",
	}[lock]
	return e.lockedToggle(key, title, on, text(reason), e.tell)
}

// Leave the switch disabled and offer its explanation on the entire row.
func (v *manageSection) lockedToggle(key, title string, on bool, why string, tell func(string)) layout.Widget {
	button := &v.item("lock-" + key).surface
	draw := v.toggle(key, title, on, nil)
	return func(gtx layout.Context) layout.Dimensions {
		if button.Clicked(gtx) {
			tell(why)
		}
		rec := op.Record(gtx.Ops)
		d := draw(gtx)
		call := rec.Stop()
		area := image.Rectangle{Max: d.Size}.Inset(gtx.Dp(2))
		return button.Layout(gtx, d.Size, surfaceStyle{button: title, content: scheme(gtx).Surface.OnColor, area: area, radius: gtx.Dp(10)}, func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return d
		})
	}
}

func (m *managePage) tell(text string) { m.info.modal.Toast(text) }

func permissionFraction(on, total int) string { return fmt.Sprintf("%d/%d", on, total) }

func (e *permissionSwitches) media(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	icon, action := iconExpandMore, "expandMedia"
	if e.expanded {
		icon, action = iconExpandLess, "collapseMedia"
	}
	flags := e.rules.EffectiveRestrictions(e.value, e.personal)
	media := model.MediaPermissionRows()
	count := permissionFraction(model.AllowedPermissions(flags, media), len(media))
	rows := []layout.Widget{func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, e.permission(l, model.MediaPermissions)),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, count, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButtonColor(gtx, &e.expand, icon, manageText(l, model.KindGroup, action), scheme(gtx).Primary.Color)
			}))
	}}
	if e.expanded {
		for _, bit := range media {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 20}.Layout(gtx, e.permission(l, bit))
			})
		}
	}
	return manageColumn(gtx, rows...)
}

func (e *permissionSwitches) controls(l localization.Catalog) layout.Widget {
	var other []layout.Widget
	for _, bit := range e.rules.OtherPermissionRows() {
		other = append(other, e.permission(l, bit))
	}
	return func(gtx layout.Context) layout.Dimensions {
		return manageColumn(gtx, e.card(0, e.permission(l, model.RestrictText), func(gtx layout.Context) layout.Dimensions {
			return e.media(gtx, l)
		}), e.card(1, other...))
	}
}

func (e *permissionEditor) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m := e.m
	b := e.draft()
	if b.Kind == model.BasicGroup && !b.Creator {
		return manageColumn(gtx, manageHint(m.text(l, "permissionsHint")), e.controls(l))
	}
	e.slow.Label = m.text(l, "slow")
	e.boost.boosts.Label = l.T("boost.free")
	interval := l.T("manage.off")
	if b.SlowMode > 0 {
		interval = waitText(time.Duration(b.SlowMode)*time.Second, l)
		if !model.ValidSlowMode(b.SlowMode) {
			interval = l.Count("duration.seconds", b.SlowMode, nil)
		}
	}
	slow := e.card(2, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: 14, Right: 14, Top: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, m.text(l, "slow"), token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 0)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, interval, token.TypestyleBodyMedium, scheme(gtx).Primary.Color, 1)
				}))
		})
	}, func(gtx layout.Context) layout.Dimensions {
		d := layout.Inset{Left: 16, Right: 16}.Layout(gtx, e.slow.Layout)
		if b.SlowMode != e.slow.GetValue() {
			gtx.Execute(op.InvalidateCmd{})
		}
		return d
	}, manageHint(m.text(l, "slowHint")))
	var boosts layout.Widget
	if b.HasSendRestrictions() {
		boosts = e.card(3, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return e.boost.layout(gtx, l) })
		})
	}
	var lists layout.Widget
	if b.Kind != model.BasicGroup {
		lists = e.card(4, e.row("exceptions", iconEdit, m.text(l, "exceptions"), settingrules.GroupDigits(b.Restricted), func() { m.people(model.Exceptions) }),
			e.row("blacklist", iconBlock, m.text(l, "blacklist"), settingrules.GroupDigits(b.Kicked), func() { m.people(model.Blacklist) }))
	}
	var offer layout.Widget
	if converter, ok := m.store.(model.GigagroupConverter); ok && m.original.CanConvertToGigagroup() {
		offer = e.card(5, e.row("gigagroup", iconNews, m.text(l, "gigagroup"), "", func() {
			m.gigagroup(converter)
		}), manageHint(m.text(l, "gigaAbout")))
	}
	return manageColumn(gtx, manageHint(m.text(l, "permissionsHint")), e.controls(l), e.priceCard(l), slow, boosts, offer, lists)
}
