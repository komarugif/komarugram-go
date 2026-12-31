// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"strconv"
	"strings"

	"gio-mw/widget/slider"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (m *managePage) discussion() {
	v := m.push("discussion")
	s := m.store.(model.ChannelDiscussions)
	var groups []model.DiscussionGroup
	var picker chatPickerList
	picker.reset()
	v.reload = func() {
		manageJob(m, func(ctx context.Context) ([]model.DiscussionGroup, error) { return s.DiscussionGroups(ctx, m.id) }, func(list []model.DiscussionGroup, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			groups = list
		})
	}
	if !m.draft.Group() && m.draft.Discussion.Chat.ID == 0 {
		v.reload()
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		if c := m.draft.Discussion.Chat; c.ID != 0 {
			icon, title := iconGroups, c.Title
			if m.draft.Group() {
				icon = iconKindChannel
				if title == "" {
					title = m.text(l, "addGroup")
				}
			}
			rows := []layout.Widget{manageHint(m.text(l, "linked")), v.row("group", icon, title, "", func() { m.leave(func() { p := m.info; p.Close(); p.manageOpen(c, false) }) })}
			if m.draft.CanEdit(model.ChannelLink) {
				rows = append(rows, v.row("unlink", iconBlock, m.text(l, "unlink"), "", func() {
					m.ask(m.text(l, "unlinkAsk"), m.text(l, "unlink"), func() {
						m.draft.Discussion = model.DiscussionGroup{}
						if m.draft.Group() {
							m.draft.Linked = false
							m.draft.JoinToSend = m.original.JoinToSend
						}
						m.back()
					})
				}))
			}
			return manageColumn(gtx, v.card(0, rows...))
		}
		rows := []layout.Widget{manageHint(l.T("manage.chooseGroup"))}
		if len(groups) >= 10 {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions { return manageSearch(gtx, &picker.search, &picker.clear, l) })
		}
		query := strings.ToLower(strings.TrimSpace(picker.search.Text()))
		count := 0
		for _, g := range groups {
			if !strings.Contains(strings.ToLower(g.Chat.Title+" @"+g.Username), query) {
				continue
			}
			count++
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				if r := picker.rows[g.Chat.ID]; r != nil && r.Clicked(gtx) {
					m.selectDiscussion(g, l)
				}
				sub := "@" + g.Username
				if g.Username == "" {
					sub = l.T("manage.privateGroup")
				}
				return picker.row(gtx, g.Chat, g.Chat.Title, sub, m.info.drawAvatar, false, false)
			})
		}
		if count == 0 {
			rows = append(rows, manageHint(l.T("chat.not_found")))
		}
		return manageColumn(gtx, v.card(0, rows...))
	}
}

func (m *managePage) selectDiscussion(g model.DiscussionGroup, l localization.Catalog) {
	if g.Forum {
		m.info.modal.Toast(l.T("manage.forum"))
		return
	}
	manageJob(m, func(ctx context.Context) (model.DiscussionGroup, error) {
		return m.store.(model.ChannelDiscussions).DiscussionDetails(ctx, m.id, g)
	}, func(g model.DiscussionGroup, err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		if g.Forum {
			m.info.modal.Toast(l.T("manage.forum"))
			return
		}
		text := l.Format("manage.linkAsk", map[string]string{"group": g.Chat.Title, "channel": m.draft.Title})
		if m.draft.PublicName() == "" {
			text += "\n" + l.T("manage.channelPrivate")
		}
		if g.Username == "" {
			text += "\n" + l.T("manage.groupPrivate")
		}
		if g.Basic {
			text += "\n" + l.T("manage.basic")
		}
		if g.Hidden || g.Basic {
			text += "\n" + l.T("manage.history")
		}
		m.ask(text, l.T("manage.link"), func() { m.draft.Discussion = g; m.back() })
	})
}

func channelPrices(maximum, current int) []int {
	var values []int
	// One-Star steps to 100, tens to 1,000, hundreds to 10,000.
	// Keep the number of stops bounded even for larger server limits.
	for n, step := int64(0), int64(1); n <= int64(maximum); n += step {
		values = append(values, int(n))
		if n == 100*step {
			step *= 10
		}
	}
	values = append(values, current, maximum)
	slices.Sort(values)
	return slices.Compact(values)
}

func (m *managePage) directRow(l localization.Catalog) layout.Widget {
	d, v := m.draft.Direct, m.top()
	value := l.T("manage.off")
	if d.Enabled {
		value = l.T("manage.free")
	}
	if !d.Enabled || d.Price == 0 {
		return v.row("direct", iconDirectMessages, l.T("manage.direct"), value, m.direct)
	}
	it := v.item("direct")
	return func(gtx layout.Context) layout.Dimensions {
		if it.click.Clicked(gtx) {
			m.direct()
		}
		it.alignValue = true
		n := gtx.Dp(24)
		return it.layoutWith(gtx, func(gtx layout.Context) layout.Dimensions { return iconDirectMessages(gtx, scheme(gtx).Primary.Color) }, n, l.T("manage.direct"), func(gtx layout.Context) layout.Dimensions { return giftPrice(gtx, int64(d.Price)) })
	}
}

func (m *managePage) direct() {
	v := m.push("direct")
	d, limits := m.draft.Direct, m.draft.Limits
	if !d.Enabled {
		d.Price = min(limits.PriceDefault, limits.PriceMax)
	}
	values := channelPrices(limits.PriceMax, d.Price)
	price := slider.StandardSlider(values, d.Price, func(n int) { d.Price = n })
	v.apply = func() {
		if !d.Enabled {
			d.Price = 0
		}
		m.draft.Direct = d
		m.back()
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		rows := []layout.Widget{v.toggle("allow", l.T("manage.allow"), d.Enabled, func(on bool) { d.Enabled = on })}
		if d.Enabled {
			rows = append(rows, manageHint(l.T("manage.price")), func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if d.Price == 0 {
						return manageHint(l.T("manage.free"))(gtx)
					}
					return giftPrice(gtx, int64(d.Price))
				})
			}, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 16, Right: 16}.Layout(gtx, price.Layout)
			}, manageHint(l.Format("manage.share", map[string]string{"percent": strconv.FormatFloat(float64(limits.Commission)/10, 'f', -1, 64) + "%"})))
		}
		var link layout.Widget
		if name := m.draft.PublicName(); name != "" {
			link = v.card(1, m.linkRows(gtx, l, "https://t.me/"+name+"?direct")...)
		}
		return manageColumn(gtx, v.card(0, rows...), link)
	}
}
