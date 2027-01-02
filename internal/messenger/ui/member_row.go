// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// memberRow is shared by channel subscribers and both views of a group.
// Keep the action on top of the full row so it receives its own clicks.
func (p *peoplePage) memberRow(gtx layout.Context, l localization.Catalog, a model.ChannelPerson, b *personButtons) layout.Dimensions {
	m := p.m
	sc := scheme(gtx)
	title := l.ChatTitle(a.Chat)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(pickerRowHeight))
	style := surfaceStyle{radius: gtx.Dp(10), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
	open := &b.open
	var button layout.Widget
	var locked, menu bool
	var progress float32
	tag := a.Rank
	if !m.draft.Group() {
		tag = ""
	}
	if tag == "" {
		if a.Owner {
			tag = l.T("manage.owner")
		} else if a.Admin {
			tag = l.T("manage_group.admin")
		}
	}
	switch {
	case p.picking():
		bans, id := p.bans, a.Chat.ID
		r := bans.list.rows[id]
		if r == nil {
			r = new(chatPickerRow)
			bans.list.rows[id] = r
		}
		open = &r.surface
		locked = !bans.canPick(m.draft, a)
		if open.Clicked(gtx) && !locked {
			bans.toggle(a)
		}
		style.role, style.checkable, style.selected = semantic.CheckBox, true, bans.list.selection[id]
		r.selection.Duration = token.DurationShort3
		progress = r.selection.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(style.selected))
	case p.directory != nil:
		edit := a.Self && m.original.CanEditTag(a)
		if edit {
			action := "editMyTag"
			if a.Rank == "" {
				action = "addMyTag"
				if tag == "" {
					tag = m.text(l, action)
				}
			}
			button = func(gtx layout.Context) layout.Dimensions {
				return navigationButtonColor(gtx, &b.more, iconEdit, m.text(l, action), sc.Primary.Color)
			}
		}
		if open.Clicked(gtx) || b.more.Clicked(gtx) {
			if edit {
				p.editTag(a)
			} else {
				m.profile(a.Chat)
			}
		}
	default:
		if open.Clicked(gtx) {
			if m.draft.CanRestrict(a) {
				p.restrict(a)
			} else {
				m.profile(a.Chat)
			}
		}
		menu = b.more.Clicked(gtx)
		if b.remove.Clicked(gtx) {
			p.removePerson(a, l)
		}
		if m.draft.Group() {
			button = func(gtx layout.Context) layout.Dimensions {
				return navigationButtonColor(gtx, &b.more, iconMore, l.T("manage.menu"), sc.SurfaceVariant.OnColor)
			}
		} else if p.removable(a) {
			button = func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &b.remove, l.T("manage.kick")) }
		}
	}
	inset, px := gtx.Dp(6), gtx.Dp(40)
	left := inset + px + gtx.Dp(12)
	right := size.X - gtx.Dp(12)
	var action op.CallOp
	var at image.Point
	if button != nil {
		btn := gtx
		btn.Constraints = layout.Constraints{Max: size}
		macro := op.Record(gtx.Ops)
		dims := button(btn)
		action = macro.Stop()
		at = image.Pt(size.X-inset-dims.Size.X, (size.Y-dims.Size.Y)/2)
		right = at.X - gtx.Dp(6)
		if b.more.click.Hovered() || b.remove.click.Hovered() {
			style.background = style.content.SetOpacity(token.OpacityLevel2)
		}
	}
	content := func(gtx layout.Context) layout.Dimensions {
		offset(gtx, image.Pt(inset, (size.Y-px)/2), func(gtx layout.Context) layout.Dimensions {
			return pickerAvatar(gtx, a.Chat, title, m.info.drawAvatar, progress, locked)
		})
		if right > left {
			col := sc.Surface.OnColor
			if locked {
				col = sc.SurfaceVariant.OnColor
			} else if style.selected {
				col = sc.Primary.Color
			}
			source, _ := m.info.source.(model.PresenceSource)
			status, active := cachedPresenceLine(gtx, source, a.Chat, false, l)
			offset(gtx, image.Pt(left, 0), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Constraints{Max: image.Pt(right-left, size.Y)}
				return memberLabels(gtx, title, status, tag, col, active, a.Owner || a.Admin)
			})
		}
		return layout.Dimensions{Size: size}
	}
	if locked {
		return content(gtx)
	}
	open.Layout(gtx, size, style, content)
	if button != nil {
		move := op.Offset(at).Push(gtx.Ops)
		action.Add(gtx.Ops)
		move.Pop()
	}
	if p.directory == nil && !p.picking() && (b.context(gtx, size) || menu) {
		p.actions(a, l)
	}
	return layout.Dimensions{Size: size}
}

// Measure the name at the full available width. A long name keeps the
// first line, and only the status has to make room for the tag below.
func memberLabels(gtx layout.Context, title, status, tag string, nameColor token.MatColor, active, admin bool) layout.Dimensions {
	size := gtx.Constraints.Max
	sc := scheme(gtx)
	secondary := sc.SurfaceVariant.OnColor
	macro := op.Record(gtx.Ops)
	name := label(gtx, title, token.TypestyleBodyLarge, nameColor, 1)
	nameCall := macro.Stop()
	var badge layout.Dimensions
	var badgeCall op.CallOp
	if tag != "" {
		part := gtx
		part.Constraints.Max.X = max(0, size.X-gtx.Dp(40))
		macro = op.Record(gtx.Ops)
		if admin {
			green := token.NewMatColorFromHexRGB(0x19733B)
			if token.IsDarkColorSet(sc.Surface) {
				green = token.NewMatColorFromHexRGB(0x77D99B)
			}
			badge = coloredInfoBadge(part, tag, green)
		} else {
			badge = label(part, tag, token.TypestyleBodySmall, secondary, 1)
		}
		badgeCall = macro.Stop()
		gtx.Constraints.Max.X = max(0, size.X-badge.Size.X-gtx.Dp(8))
	}
	col := secondary
	if active {
		col = sc.Primary.Color
	}
	macro = op.Record(gtx.Ops)
	line := label(gtx, status, token.TypestyleBodySmall, col, 1)
	statusCall := macro.Stop()
	top := (size.Y - name.Size.Y - line.Size.Y) / 2
	draw := func(x, y int, call op.CallOp) {
		tr := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		tr.Pop()
	}
	draw(0, top, nameCall)
	draw(0, top+name.Size.Y, statusCall)
	if tag != "" {
		y := (size.Y - badge.Size.Y) / 2
		if name.Size.X > gtx.Constraints.Max.X || line.Size.X >= gtx.Constraints.Max.X {
			y = top + name.Size.Y + (line.Size.Y-badge.Size.Y)/2
		}
		draw(size.X-badge.Size.X, y, badgeCall)
	}
	return layout.Dimensions{Size: size}
}
