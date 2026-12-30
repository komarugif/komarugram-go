// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"strings"
	"unicode/utf8"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// editTag writes just the tag, leaving admin rights and the home draft alone.
func (p *peoplePage) editTag(a model.ChannelPerson) *textField {
	m := p.m
	key := "tagTitle"
	if a.Rank == "" {
		key = "addMyTag"
		if !a.Self {
			key = "addMemberTag"
		}
	}
	v := m.push(key)
	f := manageField("", model.MemberTagLimit)
	fillField(&f.editor, a.Rank)
	value := func() string { return strings.TrimSpace(f.Text()) }
	v.valid = func() bool { return value() != a.Rank }
	v.apply = func() {
		tag, id := value(), m.id
		manageWrite(m, func(ctx context.Context) error { return p.store.SetMemberTag(ctx, id, a, tag) }, func(err error, l localization.Catalog) {
			if err != nil {
				m.toast(err, l)
				return
			}
			if a.Self && p.directory != nil {
				p.self.Rank = tag
			}
			// Preserve the search and scroll position, including on later pages.
			for i, x := range p.people {
				if x.Chat.ID == a.Chat.ID {
					p.people[i].Rank = tag
				}
			}
			m.back()
		})
	}
	var remove surface
	focus := true
	last := f.Text()
	v.update = func(gtx layout.Context, l localization.Catalog) {
		if focus {
			f.Focus(gtx)
			focus = false
		}
		if remove.Clicked(gtx) {
			f.Clear()
			f.Focus(gtx)
		}
		submit := f.Submitted(gtx)
		if raw := f.Text(); raw != last {
			if clean := model.FilterMemberTag(raw); clean != raw {
				start, _ := f.editor.Selection()
				caret := utf8.RuneCountInString(model.FilterMemberTag(string([]rune(raw)[:start])))
				f.editor.SetText(clean)
				f.editor.SetCaret(caret, caret)
			}
		}
		last = f.Text()
		if submit && v.valid() {
			v.apply()
		}
	}
	v.body = func(gtx layout.Context, l localization.Catalog) layout.Dimensions {
		title := l.ChatTitle(a.Chat)
		hint := m.format(l, "tagAbout", map[string]string{"name": title})
		if a.Self {
			hint = m.text(l, "tagAboutSelf")
		}
		preview := func(gtx layout.Context) layout.Dimensions {
			tag := value()
			if tag == "" && a.Admin {
				tag = m.text(l, "admin")
				if a.Owner {
					tag = l.T("manage.owner")
				}
			}
			return layout.Inset{Top: 8, Bottom: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.End}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						draw := m.info.drawAvatar
						if draw == nil {
							draw = avatar
						}
						return draw(gtx, a.Chat.ID, a.Chat.Kind, title, 40)
					}),
					layout.Rigid(layout.Spacer{Width: 8}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return cardIn(gtx, scheme(gtx).SurfaceContainerHigh, func(gtx layout.Context) layout.Dimensions {
							return tagMessage(gtx, a.Chat.ID, title, tag)
						}, 12)
					}))
			})
		}
		field := func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 12, Right: 12, Top: 6, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return f.Layout(gtx, fmt.Sprintf("%s · %d/%d", m.text(l, "tagField"), f.editor.Len(), model.MemberTagLimit), false)
			})
		}
		var clear layout.Widget
		if a.Rank != "" && value() != "" {
			clear = func(gtx layout.Context) layout.Dimensions {
				return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return textIconButton(gtx, &remove, m.text(l, "clearTag"), scheme(gtx).Error.Color, iconDelete)
				})
			}
		}
		return manageColumn(gtx, preview, v.card(0, field, manageHint(hint)), clear)
	}
	return f
}

// tagMessage previews the sender line over placeholders, so no message
// from the actual group is needed to edit a tag.
func tagMessage(gtx layout.Context, id int64, title, tag string) layout.Dimensions {
	header := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, title, token.TypestyleTitleSmall, senderColor(gtx, id), 2)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if tag == "" {
					return layout.Dimensions{}
				}
				gtx.Constraints.Max.X = gtx.Constraints.Max.X * 3 / 5
				return layout.Inset{Left: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return infoBadge(gtx, tag) })
			}))
	}
	line := func(percent int) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(gtx.Constraints.Max.X*percent/100, gtx.Dp(6))
			fillRounded(gtx, scheme(gtx).Surface.OnColor.SetOpacity(.13), size, size.Y/2)
			return layout.Dimensions{Size: size}
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, layout.Rigid(header), vspace(10), line(100), vspace(6), line(85), vspace(6), line(65), vspace(6), line(40))
}
