// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strings"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The index shares posts and the pagination cursor with the expanded feed.
// Each tab and the search results keep their own two scroll positions.
func (p *newsPage) layoutIndex(gtx layout.Context, a *App, narrow bool) layout.Dimensions {
	v := p.currentList()
	sc := scheme(gtx)
	fillWindowSurface(gtx, sc.Surface.Color, gtx.Constraints.Max)
	v.index.Axis = layout.Vertical
	dims := v.index.Layout(gtx, len(v.posts), func(gtx layout.Context, i int) layout.Dimensions {
		post := v.posts[i]
		if post.indexRow.Clicked(gtx) {
			v.list.ScrollTo(i)
		}
		caption := post.indexCaption(a.catalog())
		size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(72))
		gtx.Constraints = layout.Exact(size)
		style := surfaceStyle{content: sc.Surface.OnColor, button: post.channel.Title + " · " + caption}
		if i == v.list.Position.First {
			style.background = sc.SecondaryContainer.Color
		}
		return post.indexRow.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: chatAvatarInset, Right: chatAvatarInset}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				avatar := func(gtx layout.Context) layout.Dimensions {
					return a.layoutAvatar(gtx, post.channel.ID, post.channel.Kind, post.channel.Title, chatAvatarSize)
				}
				if narrow {
					return layout.Center.Layout(gtx, avatar)
				}
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(avatar), layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Spacing: layout.SpaceSides}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, post.channel.Title, token.TypestyleTitleSmallEmphasized, sc.Surface.OnColor, 1)
							}),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, caption, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
							}))
					}))
			})
		})
	})
	pos := v.index.Position
	if !p.searching && v.more && v.err == nil && v.result == nil && pos.First+pos.Count >= len(v.posts) {
		v.load(a.store.(model.NewsSource), p.tab, "", a.window.Invalidate)
	}
	return dims
}

func (post *newsPost) indexCaption(l localization.Catalog) string {
	for _, m := range post.messages {
		text, entities := model.PreviewText(m.Text, m.Entities)
		if text == "" {
			continue
		}
		var caption strings.Builder
		for _, run := range model.TextRuns(text, entities) {
			if run.Spoiler {
				caption.WriteString("•••")
			} else {
				caption.WriteString(run.Text)
			}
		}
		return caption.String()
	}
	return newsAttachment(post.messages[0], l)
}
