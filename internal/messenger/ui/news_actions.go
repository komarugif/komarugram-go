// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

var (
	iconNewsComment = wdk.RequireIconWidget(icons.CommunicationComment)
	iconNewsReact   = wdk.RequireIconWidget(icons.ImageTagFaces)
	iconNewsLike    = wdk.RequireIconWidget(icons.ActionThumbUp)
	iconNewsDislike = wdk.RequireIconWidget(icons.ActionThumbDown)
)

type newsAction struct {
	item  *surface
	icon  wdk.IconWidget
	title string
	count int
}

func (post *newsPost) actions(a *App, ratable bool) []newsAction {
	// A collapsed card keeps the rail's avatar; its actions are gone.
	if post.collapsed {
		return nil
	}
	l := a.catalog()
	var actions []newsAction
	if m := post.discussion(); m != nil && a.comments != nil {
		actions = append(actions, newsAction{&post.comments, iconNewsComment, l.Count("comments.open", m.Comments, nil), m.Comments})
	}
	m := post.messages[0]
	n := 0
	for _, r := range m.Reactions {
		n += r.Count
	}
	if _, ok := a.store.(model.NewsReactor); ok && a.history.canReact(m) {
		actions = append(actions, newsAction{&post.react, iconNewsReact, l.T("news.reactions"), n})
	}
	if a.history.rightsForChat(post.channel.ID, post.messages).Forward {
		actions = append(actions, newsAction{&post.forward, iconForward, l.T("menu.forward"), m.Forwards})
	}
	if ratable {
		if _, ok := a.store.(model.NewsRater); ok {
			actions = append(actions,
				newsAction{&post.like, iconNewsLike, l.T("news.interesting"), -1},
				newsAction{&post.dislike, iconNewsDislike, l.T("news.not_interested"), -1},
			)
		}
	}
	// Translation comes last: it is the first to go to the menu when
	// the rail is short.
	if post.translatable(a) {
		title := l.T("menu.translate")
		if post.translationShown() {
			title = l.T("news.show_original")
		}
		actions = append(actions, newsAction{&post.translate, iconTranslate, title, -1})
	}
	if lang := post.dontTranslateLanguage(a); lang != "" {
		title := strings.ReplaceAll(l.T("translate.dont"), "{name}", settingrules.LanguageInText(l, lang))
		actions = append(actions, newsAction{&post.dontTranslate, iconFrozenTerms, title, -1})
	}
	return actions
}

// Pin the rail to the visible bottom edge until its own card scrolls away.
func (post *newsPost) layoutActions(gtx layout.Context, a *App, x, top int, ratable bool) {
	actions := post.actions(a, ratable)
	avatar, step := gtx.Dp(54), gtx.Dp(54)+gtx.Dp(4)
	slots := max(1, (min(post.height, gtx.Constraints.Max.Y)-avatar)/step)
	visible := len(actions)
	overflow := slots < visible
	if overflow {
		visible = slots - 1
	}
	post.visibleActions = visible
	height := avatar + min(slots, len(actions))*step
	y := max(top+height, min(top+post.height, gtx.Constraints.Max.Y)) - avatar
	// A collapsed card carries nothing above the avatar: it sits at the
	// card's top beside the title, not pinned to its bottom edge.
	if post.collapsed {
		y = top
	}
	// Wheel events over a control still reach the list underneath.
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
		return post.avatar.Layout(gtx, image.Pt(avatar, avatar), surfaceStyle{radius: avatar / 2, button: post.channel.Title}, func(gtx layout.Context) layout.Dimensions {
			defer clip.Ellipse{Max: image.Pt(avatar, avatar)}.Push(gtx.Ops).Pop()
			return a.layoutAvatar(gtx, post.channel.ID, post.channel.Kind, post.channel.Title, 54)
		})
	})
	actions = actions[:visible]
	if overflow {
		actions = append(actions, newsAction{&post.overflow, iconMore, a.catalog().T("nav.more") + " · " + post.channel.Title, -1})
	}
	post.anchor = image.Pt(x+avatar, y+gtx.Dp(48))
	for _, act := range actions {
		y -= step
		if act.item == &post.overflow {
			post.anchor = image.Pt(x+avatar, y+gtx.Dp(48))
		}
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(avatar, avatar)
			col := scheme(gtx).SurfaceVariant.OnColor
			return act.item.Layout(gtx, size, surfaceStyle{radius: avatar / 2, content: col, button: act.title}, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return exact(gtx, image.Pt(gtx.Dp(24), gtx.Dp(24)), func(gtx layout.Context) layout.Dimensions { return act.icon(gtx, col) })
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if act.count < 0 {
								return layout.Dimensions{}
							}
							return label(gtx, shortCount(act.count), token.TypestyleLabelSmall, col, 1)
						}))
				})
			})
		})
	}
}

func (p *newsPage) forwardPost(gtx layout.Context, a *App, post *newsPost) {
	p.actionPost = nil
	p.reportNewsEvent(a, post.messages[0], "forward", "")
	a.history.openForwardFrom(gtx, post.channel.ID, post.messages, false)
	a.history.forwarding.origin.Name = post.channel.Title
}

func (p *newsPage) toggleReaction(a *App, m model.Message, r model.Reaction) {
	store, ok := a.store.(model.NewsReactor)
	if !ok || p.reactionDone != nil {
		return
	}
	done := make(chan newsReactionResult, 1)
	p.reactionDone = done
	go func() {
		finish := func(v []model.Reaction, err error) { done <- newsReactionResult{m.Key, v, err}; a.window.Invalidate() }
		defer crash.Recover("react to news", func(err *crash.Panic) { finish(nil, err) })
		v, err := store.ToggleNewsReaction(context.Background(), m, r)
		finish(v, err)
	}()
}

type newsReactionResult struct {
	key       model.MessageKey
	reactions []model.Reaction
	err       error
}

func (p *newsPage) finishReaction(a *App) {
	select {
	case r := <-p.reactionDone:
		p.reactionDone = nil
		if r.err != nil {
			a.toast.Show(r.err.Error())
			return
		}
		for _, v := range []*newsList{&p.results, &p.lists[0], &p.lists[1]} {
			for _, post := range v.posts {
				for i, m := range post.messages {
					if m.Key == r.key {
						post.messages[i].Reactions = r.reactions
					}
				}
			}
		}
	default:
	}
}

func (p *newsPage) layoutPostMenu(gtx layout.Context, a *App) {
	post := p.actionPost
	if post == nil {
		return
	}
	var items []infoMenuItem
	actions := post.actions(a, p.ratable())
	for _, act := range actions[min(post.visibleActions, len(actions)):] {
		title := act.title
		if act.item != &post.comments && act.count >= 0 {
			title += " · " + shortCount(act.count)
		}
		items = append(items, infoMenuItem{item: act.item, icon: act.icon, text: title})
	}
	layoutActionMenu(gtx, &p.actionMenu, true, post.anchor, &p.actionDismiss, &p.actionPanel, items, nil, 0, nil)
}

// rateNews tells Telegram the user found a recommended post interesting.
// A disliked post folds away instead, as Telegram Desktop's hidden card
// does: the dislike waits in the store's queue until the card releases
// or undoes it.
func (p *newsPage) rateNews(a *App, post *newsPost) {
	store, ok := a.store.(model.NewsRater)
	if !ok || p.ratingDone != nil {
		return
	}
	message := post.messages[0]
	done := make(chan error, 1)
	p.ratingDone = done
	go func() {
		finish := func(err error) { done <- err; a.window.Invalidate() }
		defer crash.Recover("rate news", func(err *crash.Panic) { finish(err) })
		finish(store.RateNewsPost(context.Background(), message, true))
	}()
}

func (p *newsPage) finishRating(a *App) {
	select {
	case err := <-p.ratingDone:
		p.ratingDone = nil
		if err != nil {
			a.toast.Show(err.Error())
			return
		}
		a.toast.Show(a.catalog().T("news.interesting_done"))
	default:
	}
}

// reportNewsEvent tells the feed's telemetry of an interaction with a
// post, when the user turned the reporting on in the News settings: the
// events are what tunes an algorithmic feed and helps authors promote
// their posts. The recommendation that showed the post rides on the
// message, and the surface names where the user acted.
func (p *newsPage) reportNewsEvent(a *App, m model.Message, action, kind string) {
	if !a.preferences.Global().NewsTelemetry {
		return
	}
	surface := model.NewsSurfaceFeed
	switch {
	case p.searching:
		surface = model.NewsSurfaceSearch
	case p.tab == model.NewsAdded:
		surface = model.NewsSurfaceAdded
	}
	if store, ok := a.store.(model.NewsReporter); ok {
		store.ReportNewsEvent(m, action, kind, surface)
	}
}

// collapseNews folds a post the user is not interested in down to its
// channel and an Undo, holding the answer in the store's queue.
func (p *newsPage) collapseNews(a *App, post *newsPost) {
	if store, ok := a.store.(model.NewsRater); ok && post.held == 0 {
		post.held = store.HoldNewsDislike(post.messages[0])
	}
	post.collapsed = true
	post.reactionsOpen = false
	if p.sidePost == post {
		p.panelOpen = false
	}
}

// expandNews undoes the dislike of a folded post: it comes back, and the
// held answer is dropped without a request, as Telegram Desktop's Undo.
func (p *newsPage) expandNews(a *App, post *newsPost) {
	if post.held != 0 {
		if store, ok := a.store.(model.NewsRater); ok {
			store.DropNewsDislike(post.held)
		}
		post.held = 0
	}
	post.collapsed = false
}

// releaseFoldedNews sends the held dislikes of the posts that left the
// visible range: their Undo is gone with them, and the cards go quietly.
func (p *newsPage) releaseFoldedNews(gtx layout.Context, a *App) {
	v := p.currentList()
	count := v.list.Position.Count
	if count <= 0 || !p.ratable() {
		return
	}
	for i := 0; i < len(v.posts); i++ {
		first := v.list.Position.First // It moves with those removed above.
		if post := v.posts[i]; post.held != 0 && (i < first || i >= first+count) {
			v.remove(post)
			if store, ok := a.store.(model.NewsRater); ok {
				store.ReleaseNewsDislike(post.held)
			}
			post.held = 0
			i--
		}
	}
}
