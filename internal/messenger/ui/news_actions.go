// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

var (
	iconNewsComment = wdk.RequireIconWidget(icons.CommunicationComment)
	iconNewsReact   = wdk.RequireIconWidget(icons.ImageTagFaces)
)

type newsAction struct {
	item  *surface
	icon  wdk.IconWidget
	title string
	count int
}

func (post *newsPost) actions(a *App) []newsAction {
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
	return actions
}

// Pin the rail to the visible bottom edge until its own card scrolls away.
func (post *newsPost) layoutActions(gtx layout.Context, a *App, x, top int) {
	actions := post.actions(a)
	avatar, step := gtx.Dp(40), gtx.Dp(44)
	slots := max(1, (min(post.height, gtx.Constraints.Max.Y)-avatar)/step)
	visible := len(actions)
	overflow := slots < visible
	if overflow {
		visible = slots - 1
	}
	post.visibleActions = visible
	height := avatar + min(slots, len(actions))*step
	y := max(top, min(top+post.height, gtx.Constraints.Max.Y)-height)
	// Wheel events over a control still reach the list underneath.
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
		return post.avatar.Layout(gtx, image.Pt(avatar, avatar), surfaceStyle{radius: avatar / 2, button: post.channel.Title}, func(gtx layout.Context) layout.Dimensions {
			return a.layoutAvatar(gtx, post.channel.ID, post.channel.Kind, post.channel.Title, 40)
		})
	})
	y += avatar
	for _, act := range actions[:visible] {
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(avatar, step)
			col := scheme(gtx).SurfaceVariant.OnColor
			return act.item.Layout(gtx, size, surfaceStyle{radius: gtx.Dp(12), content: col, button: act.title}, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return exact(gtx, image.Pt(gtx.Dp(20), gtx.Dp(20)), func(gtx layout.Context) layout.Dimensions { return act.icon(gtx, col) })
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, shortCount(act.count), token.TypestyleLabelSmall, col, 1)
						}))
				})
			})
		})
		y += step
	}
	post.anchor = image.Pt(x+avatar, y+gtx.Dp(48))
	if overflow {
		offset(gtx, image.Pt(x, y), func(gtx layout.Context) layout.Dimensions {
			return navigationButton(gtx, &post.overflow, iconMore, a.catalog().T("nav.more")+" · "+post.channel.Title)
		})
	}
}

func (p *newsPage) forwardPost(gtx layout.Context, a *App, post *newsPost) {
	p.actionPost = nil
	a.history.openForwardFrom(gtx, post.channel.ID, post.messages, false)
}

func (p *newsPage) showReactions(post *newsPost) {
	p.actionPost, p.reactionMenu = post, true
	p.strip = reactionStrip{}
}

func (p *newsPage) updatePostMenu(gtx layout.Context, a *App) bool {
	post := p.actionPost
	if _, ok := gtx.Event(pointer.Filter{Target: &p.actionDismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape}); ok {
		p.actionPost = nil
		return true
	}
	if p.reactionMenu {
		if r, ok := p.strip.update(gtx); ok && p.reactionDone == nil {
			m := post.messages[0]
			store := a.store.(model.NewsReactor)
			done := make(chan newsReactionResult, 1)
			p.reactionDone = done
			go func() {
				finish := func(v []model.Reaction, err error) { done <- newsReactionResult{m.Key, v, err}; a.window.Invalidate() }
				defer crash.Recover("react to news", func(err *crash.Panic) { finish(nil, err) })
				v, err := store.ToggleNewsReaction(context.Background(), m, r)
				finish(v, err)
			}()
			p.actionPost = nil
		}
		return true
	}
	// The usual post handlers also consume the menu's action surfaces.
	return false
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
	var footer layout.Widget
	var height int
	if p.reactionMenu {
		available, _, loaded := a.store.(model.NewsReactor).ChatReactions(post.channel.ID)
		p.strip.shown = append(p.strip.shown[:0], available...)
		for i, r := range p.strip.shown {
			for _, old := range post.messages[0].Reactions {
				if old.Same(r) {
					p.strip.shown[i].Chosen = old.Chosen
				}
			}
		}
		height = p.strip.height(gtx)
		if height == 0 {
			height = gtx.Dp(44)
			key := "news.no_reactions"
			if !loaded {
				key = "history.loading"
				gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(500 * time.Millisecond)})
			}
			footer = func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return label(gtx, a.catalog().T(key), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 1)
				})
			}
		} else {
			footer = func(gtx layout.Context) layout.Dimensions {
				p.strip.layout(gtx, a.history, gtx.Constraints.Max.X, a.window.Motion.AnimationsEnabled())
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
		}
	} else {
		actions := post.actions(a)
		for _, act := range actions[min(post.visibleActions, len(actions)):] {
			title := act.title
			if act.item != &post.comments {
				title += " · " + shortCount(act.count)
			}
			items = append(items, infoMenuItem{item: act.item, icon: act.icon, text: title})
		}
	}
	layoutActionMenu(gtx, &p.actionMenu, true, post.anchor, &p.actionDismiss, &p.actionPanel, items, footer, height, nil)
}
