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
	"gio-mw/wdk"
	"gio-mw/widget/scroll"
	"gio-mw/widget/toggle"
	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const newsColumnGap = 12 // dp between the columns of the news page

type newsPost struct {
	members      map[model.MessageID]*newsMember
	indexPreview model.Preview
	indexLine    previewLine

	channel                                    model.Chat
	messages                                   []model.Message
	title, indexRow                            surface
	comments, react, forward, overflow, avatar surface
	like, dislike                              surface
	undo, translate, dontTranslate             surface
	translation                                newsTranslation
	// lang is the post's language, as the detector told it; langState,
	// whether it told.
	lang                   string
	langState              byte
	collapsed              bool
	held                   uint64
	reactionsOpen          bool
	resize                 heightTransition
	height, visibleActions int
	anchor                 image.Point
}
type newsResult struct {
	batch model.NewsBatch
	err   error
}
type newsAlbum struct{ chat, group int64 }

type newsList struct {
	loader       loadingIndicator
	list, index  scroll.List
	revision     int
	indexActive  *newsPost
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
	settings                    modal
	settingsItem, settingsClose surface
	switches                    *toggle.Toggle[string]
	follow, showReactionsUnder  bool
	wide, panelOpen, indexShown bool
	panelMotion                 wdk.FloatTween
	// slide slides what opens over the panel's discussion.
	slide                                                     pageSlide
	panelClose                                                surface
	sidePost                                                  *newsPost
	site                                                      *siteView
	runtimeSearched                                           bool
	savedDiscussion                                           *commentsView
	followList                                                *newsList
	followFirst, followOffset                                 int
	preview                                                   holdPreview
	previewDismiss                                            byte
	actionPost                                                *newsPost
	actionMenu                                                contextMenu
	actionDismiss, actionPanel                                byte
	reactionDone                                              chan newsReactionResult
	ratingDone                                                chan error
	translated                                                chan newsTranslated
	auto                                                      newsAutoTranslation
	translateDraft                                            newsTranslateDraft
	hydrated                                                  bool
	savedRevisions                                            [2]int
	savedFirst, savedOffset                                   [2]int
	save                                                      *time.Timer
	tab                                                       model.NewsTab
	tabs                                                      tabRow
	lists                                                     [2]newsList
	menu                                                      contextMenu
	menuOpen                                                  bool
	dismiss, panel                                            byte
	more, searchItem, refreshItem, interestsItem, closeSearch surface
	searching                                                 bool
	field                                                     widget.Editor
	fieldClear                                                searchClear
	query                                                     string
	due                                                       time.Time
	results                                                   newsList
	interests                                                 newsInterestDialog
	// sources and hidden are the settings Telegram keeps for the feed:
	// the Added feed's sources and the channels hidden from For You.
	sources        newsSources
	hidden         newsHiddenDialog
	settingsAnswer chan newsSettingsAnswer
	// tabPicked says the user switched tabs since News opened: Telegram's
	// word of the tab no longer moves it.
	tabPicked bool
}

func (a *App) newsAvailable() bool {
	source, ok := a.store.(model.NewsSource)
	return ok && source.NewsAvailable()
}

func (p *newsPage) close(a *App) {
	p.actionPost = nil
	p.closeSite()
	p.stopDetecting()
	p.results.reset()
	p.interests.stop()
	// The cards are gone with the page: their held dislikes are told, as
	// Telegram Desktop sends the held Not interested as the list goes,
	// and the lists are kept as they stand now.
	store, _ := a.store.(model.NewsRater)
	for _, list := range []*newsList{&p.lists[0], &p.lists[1], &p.results} {
		for _, post := range list.posts {
			if post.held != 0 {
				if store != nil {
					store.ReleaseNewsDislike(post.held)
				}
				post.held = 0
			}
		}
	}
	if p.save != nil {
		p.save.Stop()
		p.save = nil
	}
	p.flushSave(a, [2]model.NewsSnapshot{p.snapshotTab(&p.lists[0]), p.snapshotTab(&p.lists[1])})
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
	v.revision++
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
		post.indexPreview = model.Preview{}
	}
	v.more = b.More && (len(v.seen) > before || tab == model.NewsAdded && b.Next != v.offset)
	v.offset = b.Next
}

// remove takes a post the user was not interested in out of the list at
// once. Its messages stay seen, so a page that repeats them does not add
// the post back.
func (v *newsList) remove(post *newsPost) {
	v.revision++
	v.posts = slices.DeleteFunc(v.posts, func(p *newsPost) bool { return p == post })
	if group := post.messages[0].GroupedID; group != 0 {
		delete(v.albums, newsAlbum{chat: post.messages[0].Key.ChatID, group: group})
	}
	if v.indexActive == post {
		v.indexActive = nil
	}
}

func (v *newsList) poll(tab model.NewsTab) {
	select {
	case r := <-v.result:
		v.result, v.cancel = nil, nil
		v.loaded, v.err = true, r.err
		if r.err == nil {
			v.appendBatch(r.batch, tab)
		}
	default:
	}
}

// hydrate restores the saved feed on the page's first frame: the posts
// open where they were left, without a round trip, and refresh only by
// the user's own action. A tab saved empty loads on its own, as the feed
// does before anything is kept.
func (p *newsPage) hydrate(a *App) {
	if p.hydrated {
		return
	}
	p.hydrated = true
	p.restoreTab(a)
	store, ok := a.store.(model.NewsSnapshots)
	if !ok {
		return
	}
	for i := range p.lists {
		saved := store.NewsSnapshot(model.NewsTab(i))
		if len(saved.Messages) == 0 {
			continue
		}
		list := &p.lists[i]
		list.appendBatch(model.NewsBatch{Messages: saved.Messages, Channels: saved.Channels, Next: saved.Next, More: saved.More}, model.NewsTab(i))
		list.loaded = true
		// The list opens where it stood: the chats keep their place the
		// same way, by their saved anchor.
		list.list.Position = layout.Position{First: saved.ScrollFirst, Offset: saved.ScrollOffset}
		p.savedRevisions[i], p.savedFirst[i], p.savedOffset[i] = list.revision, saved.ScrollFirst, saved.ScrollOffset
	}
}

// newsSaveDelay is how long the lists settle before their snapshot is
// written, so one write keeps a page of posts.
const newsSaveDelay = time.Second

// armSave writes the feed's lists to the account's cache a moment after
// the last change, off the frame: the snapshot survives a restart.
func (p *newsPage) armSave(a *App) {
	snapshot := [2]model.NewsSnapshot{p.snapshotTab(&p.lists[0]), p.snapshotTab(&p.lists[1])}
	if p.save != nil {
		p.save.Stop()
	}
	p.save = time.AfterFunc(newsSaveDelay, func() { p.flushSave(a, snapshot) })
}

// flushSave keeps the tabs' lists. An empty list leaves the saved one
// alone: a refresh that finds nothing offline keeps what was.
func (p *newsPage) flushSave(a *App, snapshot [2]model.NewsSnapshot) {
	store, ok := a.store.(model.NewsSnapshots)
	if !ok {
		return
	}
	for i, saved := range snapshot {
		if len(saved.Messages) > 0 {
			store.SaveNewsSnapshot(model.NewsTab(i), saved)
		}
	}
}

// snapshotTab is one tab's saved list. A folded post is on its way out —
// its dislike is released as the page closes, and it does not come back.
func (p *newsPage) snapshotTab(v *newsList) model.NewsSnapshot {
	saved := model.NewsSnapshot{Channels: make(map[int64]model.Chat)}
	for _, post := range v.posts {
		if post.collapsed {
			continue
		}
		saved.Messages = append(saved.Messages, post.messages...)
		saved.Channels[post.channel.ID] = post.channel
	}
	saved.Next, saved.More = v.offset, v.more
	saved.ScrollFirst, saved.ScrollOffset = v.list.Position.First, v.list.Position.Offset
	return saved
}

// refreshFeed drops the lists and asks for the feed again: the only way
// new posts arrive, as no refresh happens on its own.
func (p *newsPage) refreshFeed() {
	for i := range p.lists {
		p.lists[i].reset()
	}
	p.results.reset()
}

func (p *newsPage) update(gtx layout.Context, a *App) {
	p.searchSiteRuntime()
	p.hydrate(a)
	if p.preview.active {
		if _, ok := gtx.Event(pointer.Filter{Target: &p.previewDismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape}); ok {
			p.preview = holdPreview{}
		}
		return
	}
	if p.panelClose.Clicked(gtx) {
		p.panelOpen = false
		p.closeSite()
	}
	a.history.sourceEvents(a.catalog())
	a.history.htmlEvents(a.catalog())
	p.finishReaction(a)
	p.finishRating(a)
	p.finishTranslations(gtx, a)
	p.autoTranslate(gtx, a)
	p.releaseFoldedNews(gtx, a)
	a.history.updateForward(a.catalog())
	if p.settings.Shown() || p.hidden.modal.Shown() || p.interests.modal.Shown() || p.translateDraft.picker.Shown() || a.history.forwarding.modal.Shown() {
		return
	}
	if p.actionPost != nil {
		if _, ok := gtx.Event(pointer.Filter{Target: &p.actionDismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape}); ok {
			p.actionPost = nil
			return
		}
	}
	if p.menuOpen {
		switch {
		case p.refreshItem.Clicked(gtx):
			p.menuOpen = false
			p.refreshFeed()
			return
		case p.searchItem.Clicked(gtx):
			p.menuOpen = false
			p.searching = true
			p.field.SingleLine = true
			p.field.Submit = true
			gtx.Execute(key.FocusCmd{Tag: &p.field})
		case p.settingsItem.Clicked(gtx):
			p.menuOpen = false
			p.openSettings(a)
			return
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
		if idx, ok := p.tabs.Clicked(gtx, int(p.tab), 2); ok {
			p.pickTab(a, model.NewsTab(idx))
		}
	}
	v := p.currentList()
	v.poll(p.tab)
	p.updateOffer(gtx, a)
	if v.result == nil && (!v.loaded || v.next.Clicked(gtx)) {
		v.load(a.store.(model.NewsSource), p.tab, p.query, a.window.Invalidate)
	}
	// The Added feed is read to the newest post it shows: the topmost
	// row's newest message, as Android takes the newest message in the
	// visible range. The store keeps the position and debounces the RPC.
	if p.tab == model.NewsAdded && !p.searching && v.loaded && v.list.Position.Count > 0 {
		if i := v.list.Position.First; i >= 0 && i < len(v.posts) {
			var read model.NewsPosition
			for _, m := range v.posts[i].messages {
				if pos := (model.NewsPosition{Date: int(m.Date.Unix()), ChatID: m.Key.ChatID, ID: m.Key.MessageID}); pos.Newer(read) {
					read = pos
				}
			}
			if source, ok := a.store.(model.NewsSource); ok {
				source.ReadNewsFeed(read)
			}
		}
	}
	// A changed list arms the snapshot's save: the feed opens next time
	// where it was left now — its posts and its place in them.
	for i := range p.lists {
		v := &p.lists[i]
		if v.revision != p.savedRevisions[i] || v.list.Position.First != p.savedFirst[i] || v.list.Position.Offset != p.savedOffset[i] {
			p.savedRevisions[i], p.savedFirst[i], p.savedOffset[i] = v.revision, v.list.Position.First, v.list.Position.Offset
			p.armSave(a)
		}
	}
	for i := v.list.Position.First; i < len(v.posts) && i <= v.list.Position.First+v.list.Position.Count; i++ {
		post := v.posts[i]
		if post.overflow.Clicked(gtx) {
			p.actionPost = post
			return
		}
		if post.react.Clicked(gtx) {
			p.actionPost = nil
			if !p.showReactionsUnder {
				post.reactionsOpen = !post.reactionsOpen
			}
			return
		}
		if post.forward.Clicked(gtx) {
			p.forwardPost(gtx, a, post)
			return
		}
		if post.like.Clicked(gtx) {
			p.actionPost = nil
			p.rateNews(a, post)
			return
		}
		if post.dislike.Clicked(gtx) {
			p.actionPost = nil
			p.collapseNews(a, post)
			return
		}
		if post.translate.Clicked(gtx) {
			p.actionPost = nil
			p.toggleTranslation(a, post)
			return
		}
		if post.dontTranslate.Clicked(gtx) {
			p.actionPost = nil
			p.dontTranslate(a, post.dontTranslateLanguage(a))
			return
		}
		if post.undo.Clicked(gtx) {
			p.actionPost = nil
			p.expandNews(a, post)
			return
		}
		discussion := post.discussion()
		comments := discussion != nil && post.comments.Clicked(gtx)
		if comments && p.wide {
			p.actionPost = nil
			p.closeSite()
			if p.panelOpen && p.sidePost == post {
				p.panelOpen = false
			} else {
				p.panelOpen = true
				p.followList, p.followFirst, p.followOffset = v, v.list.Position.First, v.list.Position.Offset
				p.showDiscussion(a, post)
			}
			return
		}
		for _, m := range post.messages {
			if member := post.members[m.Key.MessageID]; member != nil && m.ReplyToMessageID != 0 && member.row.reply.Clicked(gtx) {
				p.openChannelAt(a, post, m.ReplyToMessageID)
				return
			}
		}
		if comments || post.title.Clicked(gtx) || post.avatar.Clicked(gtx) {
			p.actionPost = nil
			p.openChannel(a, post, comments)
			return
		}
	}
}

func (p *newsPage) openChannel(a *App, post *newsPost, comments bool) {
	p.reportNewsEvent(a, post.messages[0], "open_post", "")
	message := post.messages[0]
	if comments {
		message = *post.discussion()
	}
	p.openChannelAt(a, post, message.Key.MessageID)
	if comments {
		a.openComments(message)
		if a.thread != nil {
			a.thread.fromNews = true
		}
	}
}

func (p *newsPage) openChannelAt(a *App, post *newsPost, id model.MessageID) {
	if a.thread != nil && !a.thread.news {
		a.closeComments()
	}
	a.open(chatPick{ID: post.channel.ID, Chat: &post.channel, Message: id})
	a.returns = []chatReturn{{news: true, chat: post.channel.ID}}
}

// leaveSearch goes from the search back to the feed.
func (p *newsPage) leaveSearch() {
	p.results.reset()
	p.searching = false
	p.query = ""
	p.field.SetText("")
	p.due = time.Time{}
}

// updateSearch lets an empty or superseded query cancel its own result list.
func (p *newsPage) updateSearch(gtx layout.Context) bool {
	_, escape := gtx.Event(key.Filter{Focus: &p.field, Name: key.NameEscape})
	if escape || p.closeSearch.Clicked(gtx) {
		p.leaveSearch()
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

func (p *newsPage) showDiscussion(a *App, post *newsPost) {
	p.savedDiscussion = nil
	p.sidePost = post
	if post == nil || post.discussion() == nil {
		a.closeComments()
		return
	}
	a.openDiscussion(*post.discussion(), post.channel.ID, post.channel.Title, true)
}

func (p *newsPage) layout(gtx layout.Context, a *App) layout.Dimensions {
	p.showReactionsUnder, p.follow, _ = a.preferences.NewsOptions()

	size := gtx.Constraints.Max
	p.wide = size.X >= gtx.Dp(1000)
	if p.savedDiscussion != nil {
		a.closeComments()
		a.thread, p.savedDiscussion = p.savedDiscussion, nil
	}
	if !p.wide && p.panelOpen {
		post := p.sidePost
		p.panelOpen = false
		p.closeSite()
		if post != nil && post.discussion() != nil {
			p.openChannel(a, post, true)
			return a.layoutComments(gtx, a.catalog())
		}
	}
	p.panelMotion.Duration = token.DurationMedium2
	progress := p.panelMotion.AnimateFor(gtx, wdk.AnimationMenu, boolFloat(p.panelOpen))
	gap := gtx.Dp(newsColumnGap)
	width := min(gtx.Dp(680), max(0, (size.X-gap)/2))
	shown := int(float32(width)*progress + .5)
	margin := max(0, int(float32(size.X-2*width-gap)*progress/2+.5))
	gutter := int(float32(gap)*progress + .5)
	if gutter > 0 || margin > 0 {
		fillRect(gtx, scheme(gtx).SurfaceContainerLow, size)
	}
	area := image.Rect(margin, 0, size.X-margin-shown-gutter, size.Y)
	c := clip.Rect(area).Push(gtx.Ops)
	inRect(gtx, area, func(gtx layout.Context) layout.Dimensions { return p.layoutFeed(gtx, a) })
	c.Pop()
	if shown > 0 {
		area = image.Rect(area.Max.X+gutter, 0, size.X-margin, size.Y)
		defer clip.Rect(area).Push(gtx.Ops).Pop()
		inRect(gtx, image.Rect(area.Min.X, 0, area.Min.X+width, size.Y), func(gtx layout.Context) layout.Dimensions {
			fillRect(gtx, scheme(gtx).Surface.Color, gtx.Constraints.Max)
			if p.site != nil {
				return p.layoutSite(gtx, a, area)
			}
			if p.panelOpen && p.sidePost != nil && p.sidePost.discussion() != nil && (a.thread == nil || !a.thread.news) {
				p.showDiscussion(a, p.sidePost)
			}
			if a.thread != nil && a.thread.news {
				return p.slide.layout(gtx, func(gtx layout.Context) pagePath {
					thread := a.thread
					a.layoutComments(gtx, a.catalog())
					return pagePath{thread: thread, over: a.comments.over}
				})
			}
			p.slide.forget()
			navigationButton(gtx, &p.panelClose, iconClose, a.catalog().T("audio.close"))
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, a.catalog().T("news.no_discussion"), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 1)
			})
		})
	} else if !p.panelOpen {
		p.slide.forget()
		p.sidePost = nil
		if a.thread != nil && a.thread.news {
			a.closeComments()
		}
	}
	return layout.Dimensions{Size: size}
}

// newsPanelEdge joins the vertical divider to the header's bottom edge or
// the classic composer's top edge. The exposed corner matches the feed.
func newsPanelEdge(gtx layout.Context, rect image.Rectangle, top bool) {
	if rect.Empty() {
		return
	}
	defer op.Offset(rect.Min).Push(gtx.Ops).Pop()
	size := rect.Size()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	h := float32(size.Y)
	for _, right := range []bool{false, true} {
		point := func(x, y float32) f32.Point {
			if right {
				x = float32(size.X) - x
			}
			if !top {
				y = h - y
			}
			return f32.Pt(x, y)
		}
		r := float32(min(gtx.Dp(8), size.X, size.Y))
		sc := scheme(gtx)
		var corner clip.Path
		corner.Begin(gtx.Ops)
		corner.MoveTo(point(0, 0))
		corner.LineTo(point(r, 0))
		corner.QuadTo(point(0, 0), point(0, r))
		corner.Close()
		paint.FillShape(gtx.Ops, sc.SurfaceContainerLow.AsNRGBA(), clip.Outline{Path: corner.End()}.Op())
		line := float32(max(1, gtx.Dp(1)))
		half := line / 2
		var edge clip.Path
		edge.Begin(gtx.Ops)
		edge.MoveTo(point(float32(size.X)/2, half))
		edge.LineTo(point(r, half))
		edge.QuadTo(point(half, half), point(half, r))
		edge.LineTo(point(half, h))
		paint.FillShape(gtx.Ops, sc.OutlineVariant.AsNRGBA(), clip.Stroke{Path: edge.End(), Width: line}.Op())
	}
}

func (p *newsPage) layoutFeed(gtx layout.Context, a *App) layout.Dimensions {
	a.history.entityMenu.watch(gtx)
	l, sc := a.catalog(), scheme(gtx)
	size := gtx.Constraints.Max
	fillRect(gtx, sc.SurfaceContainerLow, size)
	w := min(size.X, gtx.Dp(680))
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			header := image.Pt(w, gtx.Dp(chatHeaderSize))
			offset(gtx, image.Pt((size.X-w)/2, 0), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(header)
				fillWindowSurface(gtx, sc.Surface.Color, header)
				defer newsPanelEdge(gtx, image.Rectangle{Max: header}, false)
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						if p.searching {
							return layoutSearchFieldHint(gtx, &p.field, &p.fieldClear, l.T("news.search_hint"), l)
						}
						return p.tabs.Layout(gtx, []string{l.T("news.for_you"), l.T("news.added")}, int(p.tab))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if p.searching {
							return navigationButton(gtx, &p.closeSearch, iconClose, l.T("chat_search.close"))
						}
						return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return navigationButton(gtx, &p.more, iconMore, l.T("nav.more"))
						})
					}))
			})
			return layout.Dimensions{Size: image.Pt(size.X, header.Y)}
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return p.layoutList(gtx, a)
		}))
	v := p.currentList()
	if len(v.posts) == 0 && (!v.loaded || v.result != nil) && (!p.searching || p.query != "") {
		layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return v.loader.Layout(gtx, l) })
	}
	a.history.entityMenuLayout(gtx, l)
	p.layoutPostMenu(gtx, a)
	if p.menuOpen || !p.menu.bounds.Empty() {
		items := []infoMenuItem{
			{item: &p.refreshItem, icon: iconRefresh, text: l.T("news.refresh")},
			{item: &p.searchItem, icon: iconSearch, text: l.T("nav.search")},
			{item: &p.interestsItem, icon: iconFilter, text: l.T("news.interests")},
			{item: &p.settingsItem, icon: iconSettings, text: l.T("nav.settings")},
		}
		layoutActionMenu(gtx, &p.menu, p.menuOpen, image.Pt((size.X+w)/2-gtx.Dp(8), gtx.Dp(chatHeaderSize)), &p.dismiss, &p.panel, items, nil, 0, nil)
	}
	return layout.Dimensions{Size: size}
}

func (p *newsPage) searchTag(gtx layout.Context, tag string) {
	p.searching = true
	p.field.SingleLine, p.field.Submit = true, true
	fillField(&p.field, tag)
	if p.query != tag {
		p.results.reset()
	}
	p.query, p.due = tag, time.Time{}
	gtx.Execute(key.FocusCmd{Tag: &p.field})
	gtx.Execute(op.InvalidateCmd{})
}

func (p *newsPage) currentList() *newsList {
	if p.searching {
		return &p.results
	}
	return &p.lists[p.tab]
}

// ratable reports whether the feed shown offers the Interesting / Not
// interested rating: For You without a search, as Telegram Desktop's
// ratesRows and Telegram for Android's post menu do.
func (p *newsPage) ratable() bool {
	return !p.searching && p.tab == model.NewsForYou
}

func (p *newsPage) layoutList(gtx layout.Context, a *App) layout.Dimensions {
	v := p.currentList()
	if p.panelOpen && p.follow && len(v.posts) == 0 {
		p.followList = nil
		if p.sidePost != nil {
			p.showDiscussion(a, nil)
		}
	}
	if p.searching && p.query == "" {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	if len(v.posts) == 0 && (!v.loaded || v.result != nil) {
		return layout.Dimensions{Size: gtx.Constraints.Max}
	}
	viewport := gtx.Constraints.Max.Y
	v.list.Axis = layout.Vertical
	w := min(gtx.Constraints.Max.X, gtx.Dp(680))
	left := (gtx.Constraints.Max.X - w) / 2
	gutter := gtx.Dp(64)
	offerAt := p.offerIndex(a)
	if offerAt < 0 {
		p.auto.offer.height = 0
	}
	defer a.history.boundViewer(gtx, a.window.Motion.AnimationsEnabled())()
	dims := v.list.Layout(gtx, len(v.posts)+1, func(gtx layout.Context, i int) layout.Dimensions {
		return layout.Inset{Top: 12, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			// The offer to translate stands over its post, in the same
			// row: the rows stay the posts.
			above := 0
			if i == offerAt {
				d := offset(gtx, image.Pt(left+gutter, 0), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = max(1, w-gtx.Dp(24)-gutter)
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return p.layoutOffer(gtx, a)
				})
				above = d.Size.Y + gtx.Dp(12)
				p.auto.offer.height = above
				defer op.Offset(image.Pt(0, above)).Push(gtx.Ops).Pop()
			}
			if i < len(v.posts) {
				post := v.posts[i]
				d := offset(gtx, image.Pt(left+gutter, 0), func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = max(1, w-gtx.Dp(24)-gutter)
					gtx.Constraints.Max.X = gtx.Constraints.Min.X
					return post.layout(gtx, a)
				})
				post.height = d.Size.Y
				// The floor keeps the rail's room for a short expanded
				// post; a collapsed card is its channel and its Undo,
				// and the floor would leave the emptied space below it.
				if !post.collapsed {
					post.height = max(d.Size.Y, gtx.Dp(112))
				}
				return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, above+post.height)}
			}
			// Leave enough trailing scroll range for even the last short post to reach the top.
			if p.panelOpen && p.follow {
				gtx.Constraints.Min.Y = max(0, viewport-gtx.Dp(24))
			}
			if p.indexShown && len(v.posts) > 0 {
				gtx.Constraints.Min.Y = max(gtx.Constraints.Min.Y, viewport-v.posts[len(v.posts)-1].height-gtx.Dp(24))
			}
			d := layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return v.footer(gtx, a.catalog(), p.tab, p.searching)
			})
			d.Size.Y += above
			return d
		})
	})
	pos := v.list.Position
	if p.indexShown && len(v.posts) > 0 && v.indexActive != v.posts[min(pos.First, len(v.posts)-1)] {
		gtx.Execute(op.InvalidateCmd{})
	}
	if !p.searching && v.more && v.err == nil && v.result == nil && pos.First+pos.Count+2 >= len(v.posts) {
		v.load(a.store.(model.NewsSource), p.tab, "", a.window.Invalidate)
	}
	if p.panelOpen && p.site == nil && p.follow && len(v.posts) > 0 && (p.followList != v || p.followFirst != pos.First || p.followOffset != pos.Offset) {
		i := min(pos.First, len(v.posts)-1)
		if i+1 < len(v.posts) && pos.Offset >= v.posts[i].height {
			i++
		}
		if candidate := v.posts[i]; candidate != p.sidePost {
			p.showDiscussion(a, candidate)
		}
		p.followList, p.followFirst, p.followOffset = v, pos.First, pos.Offset
	}
	y := -pos.Offset
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	for i := pos.First; i < len(v.posts) && y < gtx.Constraints.Max.Y; i++ {
		y += gtx.Dp(12)
		if i == offerAt {
			y += p.auto.offer.height
		}
		post := v.posts[i]
		post.layoutActions(gtx, a, left+gtx.Dp(12), y, p.ratable())
		y += post.height
	}
	return dims
}

func (v *newsList) footer(gtx layout.Context, l localization.Catalog, tab model.NewsTab, searching bool) layout.Dimensions {
	sc := scheme(gtx)
	switch {
	case v.result != nil || !v.loaded:
		return v.loader.Layout(gtx, l)
	case v.err != nil:
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("news.error"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &v.next, l.T("history.retry")) }))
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
	return p.resize.Card(gtx, func(gtx layout.Context) layout.Dimensions {
		// A post the user is not interested in folds down to its channel
		// and an Undo beside the title, as Telegram Desktop's hidden
		// card: the rail keeps the avatar, the actions go.
		if p.collapsed {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return clickTarget(gtx, &p.title.click, gtx.Dp(4), func(gtx layout.Context) layout.Dimensions {
						semantic.Button.Add(gtx.Ops)
						semantic.LabelOp(p.channel.Title).Add(gtx.Ops)
						pointer.CursorPointer.Add(gtx.Ops)
						return label(gtx, p.channel.Title, token.TypestyleTitleMediumEmphasized, sc.Surface.OnColor, 1)
					})
				}),
				// The Undo hugs the card's right edge, where the title
				// leaves it free.
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &p.undo, a.catalog().T("news.undo"))
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				return clickTarget(gtx, &p.title.click, gtx.Dp(4), func(gtx layout.Context) layout.Dimensions {
					semantic.Button.Add(gtx.Ops)
					semantic.LabelOp(p.channel.Title).Add(gtx.Ops)
					pointer.CursorPointer.Add(gtx.Ops)
					return label(gtx, p.channel.Title, token.TypestyleTitleMediumEmphasized, sc.Surface.OnColor, 1)
				})
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return newsMetadata(gtx, p.messages[0], a.catalog())
			}),
			vspace(10),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.content(gtx, a) }))
	}, 16)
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
	row *messageRow
}

func (p *newsPost) member(gtx layout.Context, m model.Message, l localization.Catalog) *newsMember {
	if p.members == nil {
		p.members = make(map[model.MessageID]*newsMember)
	}
	member := p.members[m.Key.MessageID]
	if member == nil {
		member = &newsMember{row: newMessageRow(m, l, gtx.Now)}
		member.row.news = true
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
			} else if m.Media != nil {
				parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if m.Kind == model.MessageRound {
						return a.history.roundLayout(gtx, member.row, m, l, animate)
					}
					return a.history.fileLayout(gtx, member.row, m, l)
				}))
			} else if m.Text == "" {
				parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, newsAttachment(m, l), token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 0)
				}))
			}
		}
		if m.ReplyToMessageID != 0 {
			parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return a.history.replyQuote(gtx, member.row, m, l, width, p.channel.Title)
			}))
		}
		if t, ok := p.translated(m.Key.MessageID); ok {
			if len(parts) > 0 {
				parts = append(parts, vspace(6))
			}
			parts = append(parts, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				t.row.refreshDates(gtx, t.message, l)
				return a.history.richText(gtx, t.row, l, animate)
			}))
		} else if member.row.article != nil {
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
	// The post says it is translated, or being translated.
	if note := p.translationNote(l); note != "" {
		parts = append(parts, vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, note, token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 1)
		}))
	}
	if (a.news.showReactionsUnder || p.reactionsOpen) && len(p.messages[0].Reactions) > 0 {
		m := p.messages[0]
		row := p.member(gtx, m, l).row
		parts = append(parts, vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return a.history.reactions(gtx, row, m, animate) }))
	} else if p.reactionsOpen && !a.news.showReactionsUnder {
		parts = append(parts, vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("news.no_reactions"), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 1)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, parts...)
}

func (member *newsMember) tile(gtx layout.Context, a *App, m model.Message, size image.Point) layout.Dimensions {
	if m.Media == nil {
		return layout.Dimensions{Size: size}
	}
	if m.Kind == model.MessageSticker {
		target := &member.row.media
		if m.Media.StickerSet != nil {
			target = &member.row.sticker.click
		}
		if target.Clicked(gtx) {
			a.news.preview = holdPreview{active: true, item: model.PickerItem{Media: m}}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	return a.history.mediaTile(gtx, member.row, m, size, m.Kind == model.MessagePhoto, a.catalog(), a.window.Motion.AnimationsEnabled())
}

func (p *newsPage) layoutPreview(gtx layout.Context, a *App) {
	if !p.preview.active {
		return
	}
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &p.previewDismiss)
	p.preview.Layout(gtx, a.history)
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
