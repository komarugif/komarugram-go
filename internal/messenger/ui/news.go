// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"context"
	"image"
	"slices"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/widget/button"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type newsPost struct {
	members map[model.MessageID]*newsMember

	channel                                    model.Chat
	messages                                   []model.Message
	row                                        surface
	comments, react, forward, overflow, avatar surface
	height, visibleActions                     int
	anchor                                     image.Point
}
type newsResult struct {
	batch model.NewsBatch
	err   error
}
type newsAlbum struct{ chat, group int64 }

type newsList struct {
	list         layout.List
	posts        []*newsPost
	seen         map[model.MessageKey]bool
	albums       map[newsAlbum]*newsPost
	result       chan newsResult
	cancel       context.CancelFunc
	offset       model.NewsPosition
	loaded, more bool
	err          error
	next         surface
}
type newsPage struct {
	actionPost                                   *newsPost
	reactionMenu                                 bool
	strip                                        reactionStrip
	actionMenu                                   contextMenu
	actionDismiss, actionPanel                   byte
	reactionDone                                 chan newsReactionResult
	tab                                          model.NewsTab
	tabs                                         tabRow
	lists                                        [2]newsList
	menu                                         contextMenu
	menuOpen                                     bool
	dismiss, panel                               byte
	more, searchItem, interestsItem, closeSearch surface
	searching                                    bool
	field                                        widget.Editor
	query                                        string
	due                                          time.Time
	results                                      newsList
	interests                                    newsInterestDialog
}

func (a *App) newsAvailable() bool {
	source, ok := a.store.(model.NewsSource)
	return ok && source.NewsAvailable()
}

func (p *newsPage) close() {
	p.actionPost = nil
	p.results.reset()
	p.interests.stop()
	for i := range p.lists {
		if cancel := p.lists[i].cancel; cancel != nil {
			cancel()
		}
	}
}

func (v *newsList) reset() {
	if v.cancel != nil {
		v.cancel()
	}
	*v = newsList{}
}

func (v *newsList) load(source model.NewsSource, tab model.NewsTab, query string, invalidate func()) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	results := make(chan newsResult, 1)
	v.result, v.cancel, v.err = results, cancel, nil
	offset := v.offset
	go func() {
		defer cancel()
		finish := func(batch model.NewsBatch, err error) {
			results <- newsResult{batch, err}
			invalidate()
		}
		defer crash.Recover("load news", func(p *crash.Panic) { finish(model.NewsBatch{}, p) })
		var batch model.NewsBatch
		var err error
		if query != "" {
			batch, err = source.SearchNews(ctx, query)
		} else {
			batch, err = source.News(ctx, tab, offset)
		}
		finish(batch, err)
	}()
}

func (v *newsList) appendBatch(b model.NewsBatch, tab model.NewsTab) {
	if v.seen == nil {
		v.seen = make(map[model.MessageKey]bool)
		v.albums = make(map[newsAlbum]*newsPost)
	}
	before := len(v.seen)
	for _, m := range b.Messages {
		channel, ok := b.Channels[m.Key.ChatID]
		if !ok || channel.Kind != model.KindChannel || m.Deleted || m.Kind == model.MessageService || v.seen[m.Key] {
			continue
		}
		v.seen[m.Key] = true
		var post *newsPost
		album := newsAlbum{chat: m.Key.ChatID, group: m.GroupedID}
		if m.GroupedID != 0 {
			post = v.albums[album]
		}
		if post == nil {
			post = &newsPost{channel: channel}
			v.posts = append(v.posts, post)
			if m.GroupedID != 0 {
				v.albums[album] = post
			}
		}
		post.messages = append(post.messages, m)
		if len(post.messages) > 1 {
			slices.SortFunc(post.messages, func(a, b model.Message) int {
				return cmp.Compare(a.Key.MessageID, b.Key.MessageID)
			})
		}
	}
	v.more = b.More && (tab == model.NewsAdded || len(v.seen) > before)
	v.offset = b.Next
}

func (p *newsPage) update(gtx layout.Context, a *App) {
	p.finishReaction(a)
	a.history.updateForward(a.catalog())
	if p.interests.modal.Shown() || a.history.forwarding.modal.Shown() {
		return
	}
	if p.actionPost != nil && p.updatePostMenu(gtx, a) {
		return
	}
	if p.menuOpen {
		switch {
		case p.searchItem.Clicked(gtx):
			p.menuOpen = false
			p.searching = true
			p.field.SingleLine = true
			p.field.Submit = true
			gtx.Execute(key.FocusCmd{Tag: &p.field})
		case p.interestsItem.Clicked(gtx):
			p.menuOpen = false
			p.interests.open(a)
			return
		default:
			if _, ok := gtx.Event(pointer.Filter{Target: &p.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape}); ok {
				p.menuOpen = false
			}
			return
		}
	}
	if p.searching {
		if !p.updateSearch(gtx) {
			return
		}
	} else {
		if p.more.Clicked(gtx) {
			p.menuOpen = true
			return
		}
		idx, _ := p.tabs.Clicked(gtx, int(p.tab), 2)
		p.tab = model.NewsTab(idx)
	}
	v := p.currentList()
	select {
	case r := <-v.result:
		v.result, v.cancel = nil, nil
		v.loaded, v.err = true, r.err
		if r.err == nil {
			v.appendBatch(r.batch, p.tab)
		}
	default:
	}
	if v.result == nil && (!v.loaded || v.next.Clicked(gtx)) {
		v.load(a.store.(model.NewsSource), p.tab, p.query, a.window.Invalidate)
	}
	for i := v.list.Position.First; i < len(v.posts) && i <= v.list.Position.First+v.list.Position.Count; i++ {
		post := v.posts[i]
		if post.overflow.Clicked(gtx) {
			p.actionPost = post
			p.reactionMenu = false
			return
		}
		if post.react.Clicked(gtx) {
			p.showReactions(post)
			return
		}
		if post.forward.Clicked(gtx) {
			p.forwardPost(gtx, a, post)
			return
		}
		discussion := post.discussion()
		comments := discussion != nil && post.comments.Clicked(gtx)
		if comments || post.row.Clicked(gtx) || post.avatar.Clicked(gtx) {
			p.actionPost = nil
			a.closeComments()
			message := post.messages[0]
			if comments {
				message = *discussion
			}
			a.open(chatPick{ID: post.channel.ID, Chat: &post.channel, Message: message.Key.MessageID})
			a.returns = []chatReturn{{news: true, chat: post.channel.ID}}
			if a.returnBack == nil {
				a.returnBack = button.Text()
			}
			if comments {
				a.openComments(message)
			}
			return
		}
	}
}

// updateSearch lets an empty or superseded query cancel its own result list.
func (p *newsPage) updateSearch(gtx layout.Context) bool {
	_, escape := gtx.Event(key.Filter{Focus: &p.field, Name: key.NameEscape})
	if escape || p.closeSearch.Clicked(gtx) {
		p.results.reset()
		p.searching = false
		p.query = ""
		p.field.SetText("")
		p.due = time.Time{}

		return true
	}
	submit := false
	for {
		ev, ok := p.field.Update(gtx)
		if !ok {
			break
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submit = true
		}
	}
	text := strings.TrimSpace(p.field.Text())
	if text != p.query {
		p.query = text
		p.results.reset()
		p.due = gtx.Now.Add(500 * time.Millisecond)
	}
	if text == "" {
		return false
	}
	if !submit && gtx.Now.Before(p.due) {
		gtx.Execute(op.InvalidateCmd{At: p.due})
		return false
	}
	p.due = time.Time{}
	return true
}

func (p *newsPage) layout(gtx layout.Context, a *App) layout.Dimensions {
	l, sc := a.catalog(), scheme(gtx)
	size := gtx.Constraints.Max
	fillRect(gtx, sc.SurfaceContainerLow, size)
	w := min(size.X, gtx.Dp(680))
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			offset(gtx, image.Pt((size.X-w)/2, 0), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(w, gtx.Dp(48)))
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if p.searching {
							return layoutSearchFieldHint(gtx, &p.field, l.T("news.search_hint"))
						}
						return p.tabs.Layout(gtx, []string{l.T("news.for_you"), l.T("news.added")}, int(p.tab))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if p.searching {
							return navigationButton(gtx, &p.closeSearch, iconClose, l.T("chat_search.close"))
						}
						return navigationButton(gtx, &p.more, iconMore, l.T("nav.more"))
					}))
			})
			return layout.Dimensions{Size: image.Pt(size.X, gtx.Dp(48))}
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return p.layoutList(gtx, a)
		}))
	p.layoutPostMenu(gtx, a)
	if p.menuOpen || !p.menu.bounds.Empty() {
		items := []infoMenuItem{{item: &p.searchItem, icon: iconSearch, text: l.T("nav.search")}, {item: &p.interestsItem, icon: iconFilter, text: l.T("news.interests")}}
		layoutActionMenu(gtx, &p.menu, p.menuOpen, image.Pt((size.X+w)/2-gtx.Dp(8), gtx.Dp(48)), &p.dismiss, &p.panel, items, nil, 0, nil)
	}
	return layout.Dimensions{Size: size}
}

func (p *newsPage) currentList() *newsList {
	if p.searching {
		return &p.results
	}
	return &p.lists[p.tab]
}

func (p *newsPage) layoutList(gtx layout.Context, a *App) layout.Dimensions {
	v := p.currentList()
	if p.searching && p.query == "" {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	v.list.Axis = layout.Vertical
	w := min(gtx.Constraints.Max.X, gtx.Dp(680))
	left := (gtx.Constraints.Max.X - w) / 2
	gutter := gtx.Dp(50)
	dims := v.list.Layout(gtx, len(v.posts)+1, func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Top: 12, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if i < len(v.posts) {
				post := v.posts[i]
				d := offset(gtx, image.Pt(left+gutter, 0), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = max(1, w-gtx.Dp(24)-gutter)
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return post.layout(gtx, a)
				})
				post.height = d.Size.Y
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, post.height)}
			}
			return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return v.footer(gtx, a.catalog(), p.tab, p.searching)
			})
		})
	})
	pos := v.list.Position
	y := -pos.Offset
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	for i := pos.First; i < len(v.posts) && y < gtx.Constraints.Max.Y; i++ {
		y += gtx.Dp(12)
		post := v.posts[i]
		post.layoutActions(gtx, a, left+gtx.Dp(12), y)
		y += post.height
	}
	return dims
}

func (v *newsList) footer(gtx layout.Context, l localization.Catalog, tab model.NewsTab, searching bool) layout.Dimensions {
	sc := scheme(gtx)
	switch {
	case v.result != nil || !v.loaded:
		return label(gtx, l.T("history.loading"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
	case v.err != nil:
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("news.error"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.next, l.T("history.retry")) }))
	case v.more:
		return textButton(gtx, &v.next, l.T("news.more"))
	case len(v.posts) == 0:
		key := "news.empty_for_you"
		if searching {
			key = "news.search_empty"
		} else if tab == model.NewsAdded {
			key = "news.empty_added"
		}
		return label(gtx, l.T(key), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
	}
	return layout.Dimensions{}
}

func (p *newsPost) layout(gtx layout.Context, a *App) layout.Dimensions {
	sc := scheme(gtx)
	rec := op.Record(gtx.Ops)
	d := layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		w := gtx.Constraints.Max.X
		gtx.Constraints.Min.X = w
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, p.channel.Title, token.TypestyleTitleMediumEmphasized, sc.Surface.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return newsMetadata(gtx, p.messages[0], a.catalog())
			}),
			vspace(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.content(gtx, a) }))
	})
	call := rec.Stop()

	size := d.Size
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(16)).Push(gtx.Ops).Pop()
	fillRect(gtx, sc.Surface.Color, size)
	p.row.Layout(gtx, d.Size, surfaceStyle{content: sc.Surface.OnColor, button: p.channel.Title}, nil)
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: size}
}

// Telegram can attach discussion information to just one member of an album.
func (p *newsPost) discussion() *model.Message {
	for i := range p.messages {
		if p.messages[i].Post && p.messages[i].CommentsOpen {
			return &p.messages[i]
		}
	}
	return nil
}

func newsMetadata(gtx layout.Context, m model.Message, l localization.Catalog) layout.Dimensions {
	col := scheme(gtx).SurfaceVariant.OnColor
	when := m.Date.Local()
	stamp := when.Format("15:04")
	if !sameDay(when, gtx.Now.Local()) {
		stamp = dayOfMonth(l, when, gtx.Now.Local(), true) + ", " + stamp
	}
	var parts []layout.FlexChild
	if m.Views > 0 {
		parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(gtx.Dp(14), gtx.Dp(14)), func(gtx layout.Context) layout.Dimensions { return iconViews(gtx, col) })
		}), layout.Rigid(layout.Spacer{Width: 3}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, shortCount(m.Views), token.TypestyleLabelMedium, col, 1)
		}), layout.Rigid(layout.Spacer{Width: 8}.Layout))
	}
	parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, stamp, token.TypestyleLabelMedium, col, 1)
	}))
	return layout.Flex{Alignment: layout.Middle}.Layout(gtx, parts...)
}

type newsMember struct {
	row   *messageRow
	cover spoiler
}

func (p *newsPost) member(gtx layout.Context, m model.Message, l localization.Catalog) *newsMember {
	if p.members == nil {
		p.members = make(map[model.MessageID]*newsMember)
	}
	member := p.members[m.Key.MessageID]
	if member == nil {
		member = &newsMember{row: newMessageRow(m, l, gtx.Now)}
		member.row.openNewsPost = p.row.click.Click
		p.members[m.Key.MessageID] = member
	}
	member.row.refreshDates(gtx, m, l)
	return member
}

func (p *newsPost) content(gtx layout.Context, a *App) layout.Dimensions {
	l := a.catalog()
	animate := a.window.Motion.AnimationsEnabled()
	width := gtx.Constraints.Max.X
	grid := len(p.messages) > 1 && tiledAlbum(p.messages)
	var parts []layout.FlexChild
	if grid {
		sizes := make([]image.Point, len(p.messages))
		for i, m := range p.messages {
			if m.Media != nil {
				sizes[i] = image.Pt(m.Media.Width, m.Media.Height)
			}
		}
		tiles, size := albumTilesAtWidth(gtx.Metric, width, sizes, nil)
		parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			for i, tile := range tiles {
				m := p.messages[i]
				offset(gtx, tile.Min, func(gtx layout.Context) layout.Dimensions { return p.member(gtx, m, l).tile(gtx, a, m, tile.Size()) })
			}
			return layout.Dimensions{Size: size}
		}))
	}
	for _, m := range p.messages {
		member := p.member(gtx, m, l)
		visual := m.Media != nil && tiledAlbum([]model.Message{m})
		if !grid {
			if m.Media != nil && (m.Kind == model.MessageSticker || m.Kind == model.MessageGIF) {
				size := mediaBox(gtx.Metric, m.Kind, m.Media.Width, m.Media.Height, width)
				parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return member.tile(gtx, a, m, size) }))
			} else if visual {
				size := image.Pt(width, max(1, min(gtx.Dp(360), int(float64(width)*float64(max(1, m.Media.Height))/float64(max(1, m.Media.Width))))))
				parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return member.tile(gtx, a, m, size) }))
			} else if m.Media != nil || m.Text == "" {
				parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, newsAttachment(m, l), token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 0)
				}))
			}
		}
		if m.ReplyToMessageID != 0 {
			parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.history.replyQuote(gtx, member.row, m, l, width) }))
		}
		if member.row.article != nil {
			parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.history.articleLayout(gtx, member.row, m, l, animate)
			}))
		} else if m.Text != "" {
			if len(parts) > 0 {
				parts = append(parts, vspace(6))
			}
			parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.history.richText(gtx, member.row, l, animate) }))
		}
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

func (member *newsMember) tile(gtx layout.Context, a *App, m model.Message, size image.Point) layout.Dimensions {
	if m.Kind == model.MessageSticker || m.Kind == model.MessageGIF || m.Kind == model.MessageVideo {
		return a.history.mediaTile(gtx, member.row, m, size, false, a.catalog(), a.window.Motion.AnimationsEnabled())
	}
	defer clip.UniformRRect(image.Rectangle{Max: size}, gtx.Dp(8)).Push(gtx.Ops).Pop()
	if m.MediaSpoiler && !member.cover.shown {
		semantic.LabelOp(a.catalog().T("format.spoiler")).Add(gtx.Ops)
	}
	return member.cover.Layout(gtx, m.MediaSpoiler, a.window.Motion.AnimationsEnabled(), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, scheme(gtx).SurfaceContainerHigh, size)
		media := m.Media
		if media != nil && m.Kind != model.MessagePhoto {
			media = media.Thumbnail
		}
		if media != nil {
			pic := model.Message{Key: m.Key, Kind: model.MessagePhoto, Media: media}
			if im := a.history.media.StatusFit(pic, false, size, true).Frame; im != nil {
				gtx.Constraints = layout.Exact(size)
				widget.Image{Src: a.images.Op(im), Fit: widget.Cover}.Layout(gtx)
			}
		}
		return layout.Dimensions{Size: size}
	})
}

func newsAttachment(m model.Message, l localization.Catalog) string {
	if m.Poll != nil {
		return m.Poll.Question
	}
	if m.Media != nil && m.Media.FileName != "" {
		return m.Media.FileName
	}
	key := m.PreviewMediaKey()
	if key == "" {
		key = "preview.message"
	}
	return l.T(key)
}
