// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"strconv"
	"strings"

	"gio-mw/widget/radio"
	"gio-mw/widget/slider"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

func (m *managePage) emoji(l localization.Catalog, choose func(model.PickerItem)) {
	v := m.push("emoji")
	c := newMessageComposer(m.info.renderer.source, m.info.invalidate)
	c.chat, c.tab, c.pickerOpen = m.id, model.PickerEmoji, true
	var chosen *model.PickerItem
	c.pick = func(item model.PickerItem) { chosen = &item }
	c.request(l, false)
	v.dispose = c.cancel
	v.listBody = true
	v.update = func(gtx layout.Context, l localization.Catalog) {
		c.updatePick(gtx, l)
		if chosen != nil {
			m.back()
			choose(*chosen)
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return c.pickerLayout(gtx, l, m.info.renderer, true, image.Point{})
		})
	}
}

func (m *managePage) reactionRow(l localization.Catalog) layout.Widget {
	a := m.draft.Reactions
	state := l.T("manage.off")
	if a.Enabled {
		if a.All {
			state = l.T("manage.all")
		} else {
			state = settingrules.GroupDigits(len(a.Selected))
		}
	}
	return m.top().row("reactions", iconReacted, l.T("manage.reactions"), state, func() { m.reactions() })
}

func (m *managePage) reactions() {
	v := m.push("reactions")
	store := m.store.(model.ChannelReactions)
	var a model.AllowedReactions
	var limit *slider.Slider
	var mode *radio.Radios[string]
	// standard are Telegram's own reactions, which take no level, all of them
	// in sight; custom are the emoji chosen besides, which take one each.
	var standard, custom reactionStrip
	standard.expanded, custom.expanded = true, true
	v.reload = func() {
		manageJob(m, func(ctx context.Context) (model.AllowedReactions, error) { return store.AllowedReactions(ctx, m.id) }, func(data model.AllowedReactions, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			a = data
			if m.draft.Group() {
				selected := "some"
				if !a.Enabled {
					selected = "none"
				} else if a.All {
					selected = "all"
				}
				if selected != "some" {
					a.Selected = nil
					for _, item := range a.Standard {
						if item.Emoji == "👍" || item.Emoji == "👎" {
							a.Selected = append(a.Selected, item)
						}
					}
				}
				mode = radio.NewRadios([]string{"all", "some", "none"}, selected, func(value string) {
					a.All, a.Enabled = value == "all", value != "none"
				})
				return
			}
			values := make([]int, max(1, m.draft.Limits.ReactionMax))
			for i := range values {
				values[i] = i + 1
			}
			a.Limit = max(1, min(len(values), a.Limit))
			limit = slider.StandardSlider(values, a.Limit, func(n int) { a.Limit = n })
		})
	}
	v.valid = func() bool { return !a.Enabled || mode != nil && a.All || len(a.Selected) > 0 || a.Paid }
	v.apply = func() {
		b := a
		if mode == nil {
			b.All = a.OnlyStandard() && !a.Paid
		} else if b.All || !b.Enabled {
			b.Selected = nil
		}
		manageWrite(m, func(ctx context.Context) error { return store.SetAllowedReactions(ctx, m.id, b) }, func(err error, l localization.Catalog) {
			if errors.Is(err, model.ErrReactionInvalid) {
				m.info.modal.Toast(l.T("manage.staleReactions"))
				v.reload()
				return
			}
			if err != nil {
				m.toast(err, l)
				return
			}
			m.original.Reactions, m.draft.Reactions = b, b
			m.back()
		})
	}
	v.update = func(gtx layout.Context, l localization.Catalog) {
		if mode != nil {
			mode.Update(gtx)
			if mode.GetValue() != "some" {
				return
			}
		}
		if r, ok := standard.update(gtx); ok {
			a.Toggle(r)
		}
		if r, ok := custom.update(gtx); ok {
			a.Toggle(r)
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var rows []layout.Widget
		if mode != nil {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				return mode.Layout(gtx, radio.LeadingKind, map[string]string{
					"all": l.T("manage_group.all"), "some": l.T("manage_group.some"), "none": l.T("manage_group.none"),
				})
			}, manageHint(l.T("manage_group."+mode.GetValue()+"Hint")))
			if mode.GetValue() != "some" {
				return manageColumn(gtx, v.card(0, rows...))
			}
		} else {
			rows = append(rows, v.toggle("enable", l.T("manage.enableReactions"), a.Enabled, func(on bool) {
				a.Enabled = on
				if on && len(a.Selected) == 0 {
					a.Selected = slices.Clone(a.Standard)
				}
			}))
		}
		if a.Enabled {
			add := func() {
				if m.locked(l, needReactions, a.CustomCount()+1) {
					return
				}
				m.emoji(l, func(item model.PickerItem) {
					r := model.Reaction{DocumentID: item.DocumentID}
					if item.DocumentID == 0 {
						i := slices.IndexFunc(a.Standard, func(v model.Reaction) bool {
							return strings.TrimSuffix(v.Emoji, "️") == strings.TrimSuffix(item.Emoji, "️")
						})
						if i < 0 {
							m.info.modal.Toast(l.T("manage.notReaction"))
							return
						}
						r = a.Standard[i]
					}
					if a.Has(r) {
						return
					}
					if r.DocumentID != 0 && m.locked(l, needReactions, a.CustomCount()+1) {
						return
					}
					a.Toggle(r)
				})
			}
			grid := func(strip *reactionStrip, shown []model.Reaction) layout.Widget {
				strip.shown = shown
				return func(gtx layout.Context) layout.Dimensions {
					w := gtx.Constraints.Max.X
					strip.columns = max(1, w/gtx.Dp(reactionCell))
					strip.layout(gtx, m.info.renderer, w, true)
					return layout.Dimensions{Size: image.Pt(w, strip.height(gtx))}
				}
			}
			free, own := a.Choices()
			if mode != nil {
				choices := []layout.Widget{manageHint(l.T("manage_group.allowed")), grid(&standard, free)}
				if len(own) > 0 {
					choices = append(choices, grid(&custom, own))
				}
				return manageColumn(gtx, v.card(0, rows...), v.card(1, choices...))
			}
			rows = append(rows, manageHint(l.T("manage.freeReactions")), grid(&standard, free))
			if a.EveryStandard() {
				rows = append(rows, v.row("none", iconClear, l.T("manage.noneReactions"), "", a.ClearStandard))
			} else {
				rows = append(rows, v.row("all", iconCheck, l.T("manage.allReactions"), "", a.AddStandard))
			}
			icon, why := iconAddNews, l.Format("manage.customCount", map[string]string{"count": strconv.Itoa(len(own)), "limit": strconv.Itoa(m.draft.Level)})
			if len(own) >= m.draft.Level {
				icon, why = iconPrivacy, levelText(l, len(own)+1)
			}
			if len(own) > 0 {
				rows = append(rows, manageHint(l.T("manage.tapRemove")), grid(&custom, own))
			}
			rows = append(rows, v.row("add", icon, l.T("manage.addReaction"), why, add), manageHint(l.Format("manage.reactionLimit", map[string]string{"count": strconv.Itoa(a.Limit)})), func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 16, Right: 16}.Layout(gtx, limit.Layout)
			}, v.toggle("paid", l.T("manage.paidReactions"), a.Paid, func(on bool) { a.Paid = on }))
		}
		return manageColumn(gtx, v.card(0, rows...))
	}
	v.reload()
}
