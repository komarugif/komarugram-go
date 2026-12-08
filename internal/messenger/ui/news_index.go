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
	rowHeight := gtx.Dp(72)
	if len(v.posts) > 0 {
		active := min(v.list.Position.First, len(v.posts)-1)
		if post := v.posts[active]; post != v.indexActive {
			v.indexActive = post
			pos := v.index.Position
			top := (active-pos.First)*rowHeight - pos.Offset
			if top < 0 {
				v.index.ScrollTo(active)
			} else if top+rowHeight > gtx.Constraints.Max.Y {
				first := max(0, active+1-max(1, gtx.Constraints.Max.Y/rowHeight))
				v.index.ScrollTo(first)
			}
		}
	}
	dims := v.index.Layout(gtx, len(v.posts), func(gtx layout.Context, i int) layout.Dimensions {
		post := v.posts[i]
		if post.indexRow.Clicked(gtx) {
			v.list.ScrollTo(i)
		}
		caption := post.indexCaption(a.catalog())
		size := image.Pt(gtx.Constraints.Max.X, rowHeight)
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
								return post.layoutIndexPreview(gtx, a, caption)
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

func (post *newsPost) layoutIndexPreview(gtx layout.Context, a *App, caption string) layout.Dimensions {
	if post.indexPreview.ID == 0 {
		m := post.messages[0]
		p := model.Preview{ID: m.Key.MessageID, Media: m.PreviewMediaKey(), Forwarded: !m.ForwardDate.IsZero()}
		if m.Poll != nil {
			p.Title = m.Poll.Question
		} else if m.Todo != nil {
			p.Title = m.Todo.Title
		}
		for _, member := range post.messages {
			if thumb, ok := member.PreviewThumbnail(); ok {
				p.Thumbs = append(p.Thumbs, thumb)
				if len(p.Thumbs) == 3 {
					break
				}
			}
		}
		post.indexPreview = p
	}
	c := model.Chat{ID: post.channel.ID, Kind: model.KindChannel, Last: post.indexPreview}
	post.indexLine.update(c, post.channel.Title, a.catalog(), previewEmojiPx(gtx))
	sc := scheme(gtx)
	return layout.Flex{}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			width := post.indexLine.layoutPrefix(gtx, a.chats.previews, sc.SurfaceVariant.OnColor, sc.Primary.Color, sc.Primary.Color)
			return layout.Dimensions{Size: image.Pt(width, gtx.Dp(previewThumbSize))}
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, caption, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
		}))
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
	if todo := post.messages[0].Todo; todo != nil && todo.Title != "" {
		return todo.Title
	}
	return newsAttachment(post.messages[0], l)
}
