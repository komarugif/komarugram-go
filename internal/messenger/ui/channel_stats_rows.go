// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type statsHost struct {
	previews previewMedia
	history  *chatPage
	message  func(int64, model.MessageID)
	story    func(int64, int)
	profile  func(model.Chat)
}

type statsRows struct {
	members  []*statsMemberRow
	posts    []*statsPostRow
	forwards []*statsPeerRow
	seen     map[int64]bool
	offsets  map[string]bool
	next     string
	offset   int
	result   chan statsRowsResult
	more     surface
	err      error
	loader   loadingIndicator
}
type statsPostRow struct {
	post   model.StatsPost
	button surface
	hold   menuPress
	line   previewLine
}
type statsPeerRow struct {
	button  surface
	forward model.PublicForward
}
type statsRowsResult struct {
	posts   []model.StatsPost
	fetched int
	public  model.PublicForwards
	err     error
}

func (d *channelStats) startRows() {
	p := d.page
	r := &p.rows
	if p.data.Group != nil {
		r.groupRows(p.data.Group)
		return
	}
	if p.postID.ID != 0 {
		if p.post.PostError == nil {
			r.posts = []*statsPostRow{{post: p.post.Post}}
		}
		r.seen = map[int64]bool{}
		r.offsets = map[string]bool{}
		r.err = p.post.PublicError
		r.appendForwards(p.post.Public)
	} else if len(p.data.Posts) > 0 {
		d.fetchRows()
	}
}

func (r *statsRows) appendForwards(public model.PublicForwards) {
	for _, v := range public.Rows {
		if v.Chat.ID == 0 || r.seen[v.Chat.ID] {
			continue
		}
		r.seen[v.Chat.ID] = true
		r.forwards = append(r.forwards, &statsPeerRow{forward: v})
	}
	r.next = public.Next
	if r.offsets[r.next] {
		r.next = ""
	}
}

func (d *channelStats) fetchRows() {
	p := d.page
	r := &p.rows
	if r.result != nil {
		return
	}
	id, offset := p.postID, r.next
	var posts []model.StatsPost
	if id.ID == 0 {
		n := 30
		if r.offset == 0 {
			n = 10
		}
		posts = p.data.Posts[r.offset:min(len(p.data.Posts), r.offset+n)]
		if len(posts) == 0 {
			return
		}
	}
	result := make(chan statsRowsResult, 1)
	r.result, r.err = result, nil
	store, chat, invalidate := d.store, d.chat.ID, d.invalidate
	ctx, cancel := context.WithTimeout(p.ctx, 35*time.Second)
	go func() {
		defer crash.Recover("statistics rows", func(e *crash.Panic) { result <- statsRowsResult{err: e}; invalidate() })
		defer cancel()
		var res statsRowsResult
		if id.ID > 0 {
			res.public, res.err = store.PublicForwards(ctx, chat, id, offset)
		} else {
			res.posts, res.err = store.StatsPosts(ctx, chat, posts)
			res.fetched = len(posts)
		}
		result <- res
		invalidate()
	}()
}

func (d *channelStats) updateRows(gtx layout.Context, l localization.Catalog) {
	p := d.page
	r := &p.rows
	select {
	case res := <-r.result:
		r.result, r.err = nil, res.err
		if res.err == nil {
			if p.postID.ID == 0 {
				r.offset += res.fetched
				for _, post := range res.posts {
					r.posts = append(r.posts, &statsPostRow{post: post})
				}
			} else {
				r.offsets[r.next] = true
				if r.next == "" {
					p.post.Public = res.public
					p.post.PublicError = nil
				}
				r.appendForwards(res.public)
			}
		}
	default:
	}
	if p.err != nil || p.results != nil || d.modal.closing {
		return
	}
	if r.more.Clicked(gtx) {
		d.fetchRows()
	}
	if p.postID.ID > 0 && r.next != "" && r.err == nil && p.list.Position.First+p.list.Position.Count >= 1+len(p.charts)+len(r.forwards) {
		d.fetchRows()
	}
}

func (p *statsPage) tailCount() int {
	if p.data.Group != nil {
		return len(p.rows.members)
	}
	r := &p.rows
	if p.postID.ID != 0 {
		n := 1 + len(r.forwards)
		if len(r.forwards) == 0 || r.err != nil || r.next != "" {
			n++
		}
		return n
	}
	if len(p.data.Posts) == 0 || len(r.posts) == 0 && r.offset == len(p.data.Posts) {
		return 0
	}
	n := 1 + len(r.posts)
	if r.offset < len(p.data.Posts) {
		n++
	}
	return n
}

func (d *channelStats) tail(gtx layout.Context, l localization.Catalog, i int) layout.Dimensions {
	p := d.page
	r := &p.rows
	if p.data.Group != nil {
		return d.memberRow(gtx, l, r.members[i])
	}
	post := p.postID.ID != 0
	sc := scheme(gtx)
	if i == 0 {
		key := "stats.recent"
		if post {
			key = "stats.public"
		}
		return layout.Inset{Top: 20, Left: 28, Bottom: 8, Right: 20}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T(key), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
		})
	}
	i--
	return layout.Inset{Left: 16, Right: 16, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		switch {
		case !post && i < len(r.posts):
			return d.postRow(gtx, l, r.posts[i])
		case post && i < len(r.forwards):
			row := r.forwards[i]
			v := row.forward
			sub := l.Count("viewer.views", v.Views, nil)
			if v.Chat.Members > 0 {
				key := "status.subscribers"
				if v.Chat.Kind == model.KindGroup {
					key = "status.members"
				}
				sub = l.Count(key, v.Chat.Members, nil) + " · " + sub
			}
			if row.button.Clicked(gtx) {
				d.jump(v.Chat.ID, v.StatsPostID)
			}
			return d.peerRow(gtx, l, &row.button, v.Chat, sub)
		}
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			switch {
			case r.err != nil:
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return centeredLabel(gtx, statsErrorText(l, r.err), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &r.more, l.T("history.retry")) }))
			case r.result != nil || post && r.next != "":
				return r.loader.sized(gtx, l, 32)
			case post:
				return label(gtx, l.T("stats.empty"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
			default:
				return textButton(gtx, &r.more, l.T("rich.show_more"))
			}
		})
	})
}

// statsRowContent draws w in the middle of the height of a row. A Flex hands
// its minimum height down: the words would take the whole row, at its top.
func statsRowContent(gtx layout.Context, size image.Point, pad unit.Dp, w layout.Widget) layout.Dimensions {
	gtx.Constraints = layout.Exact(size)
	return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Pt(size.X, 0)
		return layout.Inset{Left: pad, Right: pad}.Layout(gtx, w)
	})
}

func (d *channelStats) peerRow(gtx layout.Context, l localization.Catalog, button *surface, chat model.Chat, sub string) layout.Dimensions {
	sc := scheme(gtx)
	name := l.ChatTitle(chat)
	height := gtx.Dp(reactedRow)
	if gtx.Constraints.Max.X < gtx.Dp(400) {
		height += gtx.Dp(16)
	}
	size := image.Pt(gtx.Constraints.Max.X, height)
	return button.Layout(gtx, size, surfaceStyle{button: name, radius: gtx.Dp(12), content: sc.Surface.OnColor}, func(gtx layout.Context) layout.Dimensions {
		return statsRowContent(gtx, size, 8, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.host.history.peerAvatar(gtx, chat.ID, name, 36) }),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return statsHeading(gtx, name, sub) }))
		})
	})
}
