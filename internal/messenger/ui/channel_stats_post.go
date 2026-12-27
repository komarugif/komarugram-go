// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (d *channelStats) head(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	title := "stats.title"
	if d.page.postID.Story {
		title = "stats.story_title"
	} else if d.page.postID.ID != 0 {
		title = "stats.post_title"
	}
	left := giftSendPadding
	if d.previous != nil {
		left = 8
	}
	return layout.Inset{Left: left, Right: 8, Top: 8, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if d.previous == nil {
					return layout.Dimensions{}
				}
				return navigationButton(gtx, &d.backButton, iconBack, l.T("page.back"))
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				style := token.TypestyleTitleLarge
				if gtx.Constraints.Max.X < gtx.Dp(245) {
					style = token.TypestyleTitleMedium
				}
				return label(gtx, l.T(title), style, scheme(gtx).Surface.OnColor, 2)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if d.page.results != nil || d.page.err != nil {
					return layout.Dimensions{}
				}
				if d.page.export.busy() {
					return d.page.export.loader.sized(gtx, l, 24)
				}
				return navigationButton(gtx, &d.menu.more, iconMore, l.T("nav.more"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, &d.close, iconClear, l.T("viewer.close"))
			}))
	})
}

func postMetrics(post model.PostStats) []statsMetric {
	var metrics []statsMetric
	add := func(key string, n int) {
		metrics = append(metrics, statsMetric{key, model.StatsValue{Current: float64(n)}})
	}
	if post.PostError == nil {
		add("post_views", post.Post.Views)
	}
	if post.PublicError == nil {
		add("public", post.Public.Count)
	}
	if post.PostError == nil {
		add("post_reactions", post.Post.Reactions)
		if post.PublicError == nil {
			add("private", post.PrivateForwards())
		}
	}
	return metrics
}

func (d *channelStats) postOverview(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	p := d.page
	return statsGrid(gtx, l, postMetrics(p.post), func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if len(p.rows.posts) > 0 {
					return d.postRow(gtx, l, p.rows.posts[0])
				}
				return label(gtx, statsErrorText(l, p.post.PostError), token.TypestyleBodyMedium, scheme(gtx).Error.Color, 2)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if p.post.GraphError != nil {
					return label(gtx, statsErrorText(l, p.post.GraphError), token.TypestyleBodyMedium, scheme(gtx).Error.Color, 2)
				}
				return layout.Dimensions{}
			}))
	})
}

func (r *statsPostRow) preview() model.Preview {
	v := r.post.Preview
	if r.post.Story {
		v = model.Preview{Media: "preview.story", Thumbs: v.Thumbs}
		for i := range v.Thumbs {
			v.Thumbs[i].Round = true
		}
	}
	return v
}

func (d *channelStats) postRow(gtx layout.Context, l localization.Catalog, r *statsPostRow) layout.Dimensions {
	post := r.post
	preview := r.preview()
	_, title := l.Preview(preview, d.chat.Title, true)
	date := post.Message.Date.Local()
	stamp := statsDate(l, date, false) + ", " + date.Format("15:04")
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(64))
	if _, ok := r.hold.Update(gtx, &r.hold); ok {
		d.menu.open = true
		d.menu.post = post.StatsPostID
	} else if r.button.Clicked(gtx) && !d.menu.open {
		if d.page.postID.ID == 0 {
			d.nextPost = post.StatsPostID
		} else {
			d.jump(d.chat.ID, post.StatsPostID)
		}
	}
	dims := r.button.Layout(gtx, size, surfaceStyle{button: title, radius: gtx.Dp(12), content: sc.Surface.OnColor}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Inset{Left: 10, Right: 10}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							r.line.update(model.Chat{ID: d.chat.ID, Kind: model.KindChannel, Last: preview}, d.chat.Title, l, previewEmojiPx(gtx))
							return r.line.layout(gtx, &d.host.previews, sc.Surface.OnColor, sc.Primary.Color, sc.Error.Color, false)
						}),
						vspace(4),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, stamp, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
						}))
				}),
				layout.Rigid(layout.Spacer{Width: 8}.Layout),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.page.postID.ID != 0 {
						return layout.Dimensions{}
					}
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.End}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.Count("viewer.views", post.Views, nil), token.TypestyleLabelMedium, sc.Surface.OnColor, 1)
						}),
						vspace(4),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							var items []layout.FlexChild
							count := func(icon wdk.IconWidget, n int) {
								if n <= 0 {
									return
								}
								if len(items) > 0 {
									items = append(items, layout.Rigid(layout.Spacer{Width: 8}.Layout))
								}
								items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(14), gtx.Dp(14)))
									return icon(gtx, sc.SurfaceVariant.OnColor)
								}), layout.Rigid(layout.Spacer{Width: 3}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return label(gtx, strconv.Itoa(n), token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
								}))
							}
							count(iconForward, post.Forwards)
							count(iconHeart, post.Reactions)
							return layout.Flex{Alignment: layout.Middle}.Layout(gtx, items...)
						}))
				}))
		})
	})
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &r.hold)
	return dims
}

type statsMenu struct {
	open             bool
	post             model.StatsPostID
	menu             contextMenu
	area, dismiss    byte
	at               image.Point
	jump, more, save surface
}

func (d *channelStats) jump(chat int64, id model.StatsPostID) {
	d.modal.Close()
	if id.Story {
		d.host.story(chat, id.ID)
	} else {
		d.host.message(chat, model.MessageID(id.ID))
	}
}

func (d *channelStats) updateMenu(gtx layout.Context) {
	m := &d.menu
	if m.more.Clicked(gtx) && d.page.err == nil && d.page.results == nil && !d.page.export.busy() {
		m.open = true
		m.post = model.StatsPostID{}
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.area, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			m.at = e.Position.Round()
		}
	}
	if !m.open {
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Kind == pointer.Press {
			m.open = false
		}
	}
	if m.post.ID == 0 && m.save.Clicked(gtx) {
		m.open = false
		d.page.export.pending = true
	}
	if m.post.ID != 0 && m.jump.Clicked(gtx) {
		m.open = false
		d.jump(d.chat.ID, m.post)
	}
}

func (d *channelStats) layoutMenu(gtx layout.Context, l localization.Catalog) {
	m := &d.menu
	size := gtx.Constraints.Max
	if !m.open {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
		event.Op(gtx.Ops, &m.area)
	} else {
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &m.dismiss)
		area.Pop()
	}
	at := m.at
	if m.post.ID == 0 {
		at = image.Pt(size.X-gtx.Dp(48), gtx.Dp(50))
	}
	rect, corner := m.menu.Place(gtx, at, size, image.Pt(min(gtx.Dp(menuWidth), size.X), gtx.Dp(menuItemHeight+2*menuPadding)))
	radius := gtx.Dp(12)
	m.menu.Layout(gtx, m.open, rect, corner, radius, func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, scheme(gtx).SurfaceContainerHigh, gtx.Constraints.Max, radius)
		event.Op(gtx.Ops, &m.menu)
		return layout.Inset{Top: menuPadding, Bottom: menuPadding}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if m.post.ID == 0 {
				return menuRow(gtx, &m.save, iconDownload, l.T("stats.export"), false)
			}
			key := "menu.go_to_message"
			if m.post.Story {
				key = "stats.go_story"
			}
			return menuRow(gtx, &m.jump, iconViewInChat, l.T(key), false)
		})
	})
}
