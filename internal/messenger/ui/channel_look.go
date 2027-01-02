// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"strconv"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type lookPage struct {
	*manageSection
	m      *managePage
	store  model.ChannelLook
	colors model.ChannelPalette
	value  model.ChannelStyle
	cover  chatInfo
	quote  surface
}

func (m *managePage) look() *lookPage {
	if !m.draft.CanEditLook() {
		return nil
	}
	v := m.push("look")
	p := &lookPage{manageSection: v, m: m, store: m.store.(model.ChannelLook), value: m.draft.Style}
	p.cover.renderer = m.info.renderer
	p.cover.badges = m.info.badges
	v.reload = func() {
		manageJob(m, func(ctx context.Context) (model.ChannelPalette, error) { return p.store.ChannelPalette(ctx, m.id) }, func(colors model.ChannelPalette, err error, l localization.Catalog) {
			if err != nil {
				m.failed(err, l)
				return
			}
			p.colors = colors
		})
	}
	v.valid = func() bool { return p.value != m.original.Style }
	v.action = "manage.apply"
	v.apply = p.applyStyle
	v.body = p.layout
	v.reload()
	return p
}

func optionFor(colors []model.ColorOption, value model.ChannelColor) model.ColorOption {
	for _, c := range colors {
		if c.Color.Index == value.Index {
			c.Color.Pattern = value.Pattern
			return c
		}
	}
	return model.ColorOption{Color: model.PeerColor{Index: value.Index, Pattern: value.Pattern}}
}

func (p *lookPage) applyStyle() {
	m := p.m
	a, b, limits := m.original.Style, p.value, m.draft.Limits
	var k model.StylePart
	var level int
	switch {
	case !m.draft.Group() && a.Reply != b.Reply:
		k = model.ReplyStyle
		if a.Reply.Index != b.Reply.Index {
			level = optionFor(p.colors.Reply, b.Reply).Level
		}
		if a.Reply.Pattern != b.Reply.Pattern && b.Reply.Pattern != 0 {
			level = max(level, limits.ReplyIcon)
		}
	case a.Profile != b.Profile:
		k = model.ProfileStyle
		if a.Profile.Index != b.Profile.Index {
			level = optionFor(p.colors.Profile, b.Profile).Level
		}
		if a.Profile.Pattern != b.Profile.Pattern && b.Profile.Pattern != 0 {
			level = max(level, limits.Pattern)
		}
	case a.Status != b.Status || a.Gift != b.Gift:
		k = model.StatusStyle
		if b.Status != 0 {
			level = limits.Status
		}
	default:
		m.info.chat.Badges.EmojiStatus = b.Status
		m.info.loadProfile()
		m.back()
		return
	}
	manageWrite(m, func(ctx context.Context) error { return p.store.SetChannelStyle(ctx, m.id, k, b, level) }, func(err error, l localization.Catalog) {
		if err != nil {
			m.toast(err, l)
			return
		}
		switch k {
		case model.ReplyStyle:
			a.Reply = b.Reply
		case model.ProfileStyle:
			a.Profile = b.Profile
		case model.StatusStyle:
			a.Status, a.Gift = b.Status, b.Gift
		}
		m.original.Style, m.draft.Style = a, a
		p.applyStyle()
	})
}

// locked tells whether the channel lacks level n for what kind is, and asks for
// boosts then.
func (m *managePage) locked(l localization.Catalog, kind boostNeedKind, n int) bool {
	if n <= m.draft.Level {
		return false
	}
	if m.info.askBoosts == nil {
		m.info.modal.Toast(levelText(l, n))
		return true
	}
	m.info.askBoosts(m.info.chat, boostNeed{kind, n})
	return true
}

func (p *lookPage) swatches(key string, colors []model.ColorOption, value *model.ChannelColor, l localization.Catalog) layout.Widget {
	return func(gtx layout.Context) layout.Dimensions {
		step := gtx.Dp(48)
		width := gtx.Constraints.Max.X
		cols := max(1, width/step)
		for i, c := range colors {
			n := c.Color.Index
			button := &p.item(key + strconv.Itoa(n)).surface
			if button.Clicked(gtx) && !p.m.locked(l, needColor, c.Level) {
				value.Index = n
			}
			at := image.Pt((width-cols*step)/2+i%cols*step, i/cols*step)
			offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
				tone := colorQuote(gtx, c.Color).accent
				title := l.Format("manage.color", map[string]string{"number": strconv.Itoa(n + 1)})
				locked := c.Level > p.m.draft.Level && value.Index != n
				if locked {
					title = levelText(l, c.Level)
				}
				size := image.Pt(step, step)
				return button.Layout(gtx, size, surfaceStyle{radius: step / 2, background: scheme(gtx).Surface.Color.SetOpacity(0), content: tone, button: title}, func(gtx layout.Context) layout.Dimensions {
					side := gtx.Dp(36)
					dims := image.Pt(side, side)
					return offset(gtx, size.Sub(dims).Div(2), func(gtx layout.Context) layout.Dimensions {
						defer clip.Ellipse{Max: dims}.Push(gtx.Ops).Pop()
						fillRect(gtx, tone, dims)
						gtx.Constraints = layout.Exact(dims)
						return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if value.Index == n {
								return exact(gtx, image.Pt(gtx.Dp(20), gtx.Dp(20)), func(gtx layout.Context) layout.Dimensions { return iconCheck(gtx, scheme(gtx).Primary.OnColor) })
							}
							if locked {
								return label(gtx, strconv.Itoa(c.Level), token.TypestyleLabelMedium, scheme(gtx).Primary.OnColor, 1)
							}
							return layout.Dimensions{}
						})
					})
				})
			})
		}
		return layout.Dimensions{Size: image.Pt(width, ((len(colors)+cols-1)/cols)*step)}
	}
}

func (p *lookPage) preview(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	m := p.m
	look := colorQuote(gtx, optionFor(p.colors.Reply, p.value.Reply).Color)
	if p.value.Reply.Index < 0 {
		look.accent = senderColor(gtx, m.id)
	}
	return layout.UniformInset(12).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return sceneMessages(gtx, gtx, func(gtx layout.Context, text string, out bool) layout.Dimensions {
			if !out {
				return label(gtx, m.draft.Title, token.TypestyleTitleMedium, look.accent, 1)
			}
			size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(100))
			return p.quote.Layout(gtx.Disabled(), size, quoteStyle(gtx.Dp(8), look, ""), func(gtx layout.Context) layout.Dimensions {
				m.info.renderer.drawQuote(gtx, size, look)
				return layout.UniformInset(10).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return manageColumn(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, m.draft.Title, token.TypestyleLabelLarge, look.accent, 1)
					}, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("manage.preview"), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 2)
					}, func(gtx layout.Context) layout.Dimensions {
						link := "telegram.org"
						if name := m.draft.PublicName(); name != "" {
							link = "t.me/" + name
						}
						return label(gtx, link, token.TypestyleBodyMedium, look.accent, 1)
					})
				})
			})
		}, l)
	})
}

func (p *lookPage) header(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	c := optionFor(p.colors.Profile, p.value.Profile).Color
	preview := &p.cover
	preview.chat = p.m.info.chat
	preview.chat.Title = p.m.draft.Title
	preview.chat.Badges.EmojiStatus = p.value.Status
	preview.profile.Cover = model.ProfileCover{Colors: c.Colors, DarkColors: c.DarkColors, Pattern: c.Pattern}
	if p.value.Gift != "" {
		preview.profile.Cover = p.m.info.profile.Cover
	}
	// The profile normally fades into the content below it. Keep the
	// sample inside the header so the palette stays on its own surface.
	record := op.Record(gtx.Ops)
	dims := preview.layoutCover(gtx.Disabled(), l, false)
	cover := record.Stop()
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	cover.Add(gtx.Ops)
	if draw := p.m.info.drawAvatar; draw != nil {
		offset(gtx, preview.cover.avatar.Min, func(gtx layout.Context) layout.Dimensions {
			return draw(gtx, preview.chat.ID, preview.chat.Kind, preview.chat.Title, pageAvatarSize)
		})
	}
	return dims
}

func decorationNeed(key string) boostNeedKind {
	if key == "status" {
		return needStatus
	}
	return needIcon
}

func (p *lookPage) decoration(key string, level int, selected *int64, l localization.Catalog) layout.Widget {
	m := p.m
	icon := iconReacted
	sub := ""
	if level > m.draft.Level && *selected == 0 {
		icon = iconPrivacy
		sub = levelText(l, level)
	}
	if key == "status" && p.value.Gift != "" {
		sub = p.value.Gift
	}
	it := p.item(key)
	it.trailing = nil
	if *selected != 0 {
		it.trailing = func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return m.info.renderer.reactionIcon(gtx, model.Reaction{DocumentID: *selected, Emoji: p.colors.Fallback[*selected]}, true)
			})
		}
	}
	row := p.row(key, icon, l.T("manage."+key), sub, func() {
		if *selected == 0 && m.locked(l, decorationNeed(key), level) {
			return
		}
		p.chooseDecoration(key, level, selected)
	})
	return func(gtx layout.Context) layout.Dimensions { it.trailingPx = gtx.Dp(30); return row(gtx) }
}

func (p *lookPage) chooseDecoration(key string, level int, selected *int64) {
	m := p.m
	v := m.push(key)
	var strip reactionStrip
	strip.expanded = true
	strip.list.Axis = layout.Vertical
	ids := p.colors.Backgrounds
	if key == "status" {
		ids = p.colors.Statuses
	}
	for _, id := range ids {
		if key != "status" || !slices.Contains(p.colors.Restricted, id) {
			strip.shown = append(strip.shown, model.Reaction{DocumentID: id, Emoji: p.colors.Fallback[id], Chosen: id == *selected})
		}
	}
	pick := func(id int64) {
		if id != 0 && m.locked(v.catalog, decorationNeed(key), level) {
			return
		}
		if key == "status" {
			if slices.Contains(p.colors.Restricted, id) {
				m.info.modal.Toast(v.catalog.T("manage.restrictedEmoji"))
				return
			}
			p.value.Gift = ""
		}
		*selected = id
		m.back()
	}
	v.update = func(gtx layout.Context, l localization.Catalog) {
		if r, ok := strip.update(gtx); ok {
			pick(r.DocumentID)
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		var rows []layout.Widget
		if *selected != 0 {
			rows = append(rows, v.row("reset", iconDelete, l.T("manage.reset"), "", func() { pick(0) }))
		}
		if level <= m.draft.Level {
			rows = append(rows, func(gtx layout.Context) layout.Dimensions {
				width := gtx.Constraints.Max.X
				strip.columns = max(1, width/gtx.Dp(reactionCell))
				strip.layout(gtx, m.info.renderer, width, true)
				return layout.Dimensions{Size: image.Pt(width, strip.height(gtx))}
			}, v.row("custom", iconReacted, l.T("manage.chooseCustom"), "", func() {
				m.emoji(l, func(item model.PickerItem) {
					if item.DocumentID == 0 {
						m.info.modal.Toast(l.T("manage.restrictedEmoji"))
						return
					}
					pick(item.DocumentID)
				})
			}))
		}
		return manageColumn(gtx, v.card(0, rows...))
	}
}

func (p *lookPage) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	b, m := &p.value, p.m
	limits := m.draft.Limits
	var level, reset layout.Widget
	group := m.draft.Group()
	if group {
		level = p.row("level", iconBoost, l.Count("boost.level", m.draft.Level, nil), l.T("manage_group.boosts"), func() {
			if d := m.info.renderer.boosts; d != nil {
				if d.available(m.id) {
					d.page.open(m.info.chat)
				} else {
					d.give(m.info.chat)
				}
			}
		})
	}
	if !group || b.Profile.Index >= 0 || b.Profile.Pattern != 0 {
		reset = p.row("reset", iconDelete, l.T("manage.resetProfile"), "", func() { b.Profile = model.ChannelColor{Index: -1} })
	}
	profile := p.card(2,
		func(gtx layout.Context) layout.Dimensions { return p.header(gtx, l) },
		level,
		manageHint(l.T("manage.profileColor")),
		p.swatches("profile", p.colors.Profile, &b.Profile, l),
		p.decoration("pattern", limits.Pattern, &b.Profile.Pattern, l),
		reset,
	)
	status := p.card(3, p.decoration("status", limits.Status, &b.Status, l))
	paperLevel := ""
	if group && m.draft.Level < limits.Wallpaper {
		paperLevel = levelText(l, limits.Wallpaper)
	}
	paper := p.card(1, p.row("wallpaper", iconWallpaper, m.text(l, "wallpaper"), paperLevel, m.wallpaper))
	if group {
		var emoji layout.Widget
		if m.canSetGroupEmoji() {
			sub := m.draft.EmojiSet.Title
			if sub == "" && m.draft.Level < limits.EmojiPack {
				sub = levelText(l, limits.EmojiPack)
			}
			emoji = p.card(4, p.row("emojiSet", iconReacted, m.text(l, "emojiSet"), sub, func() {
				if m.draft.EmojiSet.Ref.ID != 0 || !m.locked(l, needEmojiPack, limits.EmojiPack) {
					m.groupEmoji()
				}
			}), manageHint(m.text(l, "emojiHint")))
		}
		return manageColumn(gtx, profile, status, paper, emoji)
	}
	return manageColumn(gtx,
		p.card(0,
			func(gtx layout.Context) layout.Dimensions { return p.preview(gtx, l) },
			manageHint(l.T("manage.nameColor")),
			p.swatches("name", p.colors.Reply, &b.Reply, l),
			p.decoration("replyIcon", limits.ReplyIcon, &b.Reply.Pattern, l),
		),
		paper, profile, status,
	)
}
