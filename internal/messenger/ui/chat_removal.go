// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/widget/checkbox"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// chatRemoval is the dialog that asks before a chat's history is cleared, or
// the chat is deleted or left, as Telegram Desktop's DeleteMessagesBox and
// DeleteChatBox: what goes, for whom, and who a group is left to. The menus of
// the list and of the chat's header open it.
type chatRemoval struct {
	deleteChannel bool
	store         model.ChatRemover
	invalidate    func()
	avatar        avatarLayout
	// removed is told of what was done, once it was.
	removed func(chat model.Chat, plan model.RemovalPlan)

	modal modal
	chat  model.Chat
	clear bool
	// ready: plan has come. busy: a request is on its way.
	ready, busy bool
	plan        model.RemovalPlan
	results     chan removalResult
	// all and block are the boxes: for the others too, and the bot.
	all, block             *checkbox.Checkboxes[string]
	cancel, confirm, retry surface
	loader                 loadingIndicator
}

// removalResult is an answer to the dialog's request: a plan, or what doing it
// came to.
type removalResult struct {
	plan model.RemovalPlan
	done bool
	err  error
}

// open asks about chat: clear, its history alone.
func (d *chatRemoval) open(chat model.Chat, clear bool) {
	if d.store == nil || d.busy {
		return
	}
	d.deleteChannel = false
	d.chat, d.clear, d.ready, d.plan = chat, clear, false, model.RemovalPlan{}
	d.all = checkbox.NewCheckboxes([]string{"all"}, nil, nil)
	d.block = checkbox.NewCheckboxes([]string{"block"}, nil, nil)
	d.modal.Open()
	d.prepare()
}

func (d *chatRemoval) prepare() {
	store, chat, clear := d.store, d.chat.ID, d.clear
	d.run(func(ctx context.Context) removalResult {
		plan, err := store.PlanRemoval(ctx, chat, clear)
		return removalResult{plan: plan, err: err}
	})
}

func (d *chatRemoval) remove() {
	store, plan := d.store, d.plan
	choice := model.RemovalChoice{ForAll: d.forAll(), Block: plan.Bot && !plan.Clear && checked(d.block)}
	d.run(func(ctx context.Context) removalResult {
		return removalResult{done: true, plan: plan, err: store.RemoveChat(ctx, plan, choice)}
	})
}

func (d *chatRemoval) run(ask func(context.Context) removalResult) {
	d.busy = true
	results := make(chan removalResult, 1)
	d.results = results
	invalidate := d.invalidate
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer crash.Recover("remove a chat", func(e *crash.Panic) { results <- removalResult{err: e} })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		results <- ask(ctx)
	}()
}

func checked(box *checkbox.Checkboxes[string]) bool { return box != nil && len(box.GetValues()) > 0 }

// forAll reports whether the others are to lose the chat too.
func (d *chatRemoval) forAll() bool {
	return d.plan.OnlyForAll || d.plan.ForAll && checked(d.all)
}

// update takes the answers and the clicks. It runs before what the dialog is
// over, which would take its Escape.
func (d *chatRemoval) update(gtx layout.Context, l localization.Catalog) {
	select {
	case r := <-d.results:
		d.busy, d.results = false, nil
		switch {
		case r.err != nil:
			d.modal.Toast(membershipError(r.err, d.chat.Kind == model.KindChannel, l))
			if errors.Is(r.err, model.ErrLeavePlanChanged) {
				d.ready = false
			}
		case r.done:
			d.modal.Close()
			if d.removed != nil {
				d.removed(d.chat, r.plan)
			}
		default:
			if d.deleteChannel {
				if !r.plan.ForAll || !r.plan.Leave.Creator {
					d.modal.Toast(l.T("manage.denied"))
					return
				}
				r.plan.OnlyForAll, r.plan.ForAll = true, false
			}
			d.ready, d.plan = true, r.plan
		}
	default:
	}
	if !d.modal.Shown() {
		return
	}
	d.modal.Update(gtx, d.busy)
	// The boxes want it before every layout of theirs.
	d.all.Update(gtx)
	d.block.Update(gtx)
	if d.busy || d.modal.closing {
		return
	}
	switch {
	case d.cancel.Clicked(gtx):
		d.modal.Close()
	case d.ready && d.confirm.Clicked(gtx):
		d.remove()
	case !d.ready && d.retry.Clicked(gtx):
		d.prepare()
	}
}

// removalText is a text of Telegram's that marks a part bold: the dialog's
// words are all of one weight.
func removalText(text string) string { return strings.ReplaceAll(text, "**", "") }

// title names what the dialog does.
func (d *chatRemoval) title(l localization.Catalog) string {
	if d.deleteChannel {
		return manageText(l, d.chat.Kind, "delete")
	}
	switch {
	case d.clear:
		return l.T("removal.clear")
	}
	return removalLabel(d.chat.Kind, d.store.Removals(d.chat.ID).Leave, l)
}

// question is what the dialog asks.
func (d *chatRemoval) question(l localization.Catalog) string {
	if d.deleteChannel {
		return manageText(l, d.chat.Kind, "sure_delete")
	}
	title := l.ChatTitle(d.chat)
	switch d.chat.Kind {
	case model.KindSaved:
		return removalText(l.T("removal.sure_saved"))
	case model.KindUser, model.KindBot:
		return removalText(l.Format("removal.sure_history", map[string]string{"contact": title}))
	case model.KindChannel:
		if d.clear {
			return removalText(l.Format("removal.sure_channel_history", map[string]string{"channel": title}))
		}
		return l.T("membership.sure_channel")
	}
	if d.clear {
		return removalText(l.Format("removal.sure_group_history", map[string]string{"group": title}))
	}
	return l.T("membership.sure_group")
}

// note is what more there is to know: who else keeps the history, and who the
// group is left to.
func (d *chatRemoval) note(l localization.Catalog) string {
	switch {
	case !d.ready || d.forAll():
		return ""
	case d.clear && d.chat.Kind == model.KindGroup && !d.plan.ForAll:
		return l.T("removal.for_me")
	case !d.clear:
		return leaveExplanation(d.plan.Leave, l)
	}
	return ""
}

// action is the text of the button that does it.
func (d *chatRemoval) action(l localization.Catalog) string {
	if d.deleteChannel {
		return manageText(l, d.chat.Kind, "delete")
	}
	if d.clear || privateChat(d.chat) || d.forAll() {
		return l.T("delete.confirm")
	}
	return l.T("membership.leave")
}

func (d *chatRemoval) layout(gtx layout.Context, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	d.modal.confirms(&d.confirm.click, &d.retry.click)
	d.modal.Layout(gtx, d.busy, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							draw := d.avatar
							if draw == nil {
								draw = avatar
							}
							gtx.Constraints.Min = image.Point{}
							return draw(gtx, d.chat.ID, d.chat.Kind, l.ChatTitle(d.chat), 40)
						}),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, d.title(l), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
						}),
					)
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, d.question(l), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
			}
			if note := d.note(l); note != "" {
				children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, note, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}))
			}
			box := func(b *checkbox.Checkboxes[string], key, text string) {
				children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.busy {
						gtx = gtx.Disabled()
					}
					return b.Layout(gtx, map[string]string{key: text})
				}))
			}
			if d.ready && d.plan.ForAll {
				text := l.T("removal.for_all")
				if d.chat.Kind == model.KindUser {
					text = removalText(l.Format("removal.for_user", map[string]string{"user": l.ChatTitle(d.chat)}))
				}
				box(d.all, "all", text)
			}
			if d.ready && d.plan.Bot && !d.clear {
				box(d.block, "block", l.T("block.bot"))
			}
			children = append(children, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if d.busy {
					return d.loader.centered(gtx, l, 24)
				}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.cancel, l.T("history.cancel")) }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if !d.ready {
							return textButton(gtx, &d.retry, l.T("composer.retry"))
						}
						return textButtonColor(gtx, &d.confirm, d.action(l), sc.Error.Color)
					}),
				)
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
}

// removalLabel names the taking away of a chat of kind in a menu: leave, of a
// channel or a supergroup; a private chat is deleted, and a basic group left
// with its history.
func removalLabel(kind model.ChatKind, leave bool, l localization.Catalog) string {
	switch {
	case leave && kind == model.KindChannel:
		return l.T("membership.leave_channel")
	case leave:
		return l.T("membership.leave_group")
	case kind == model.KindGroup:
		return l.T("removal.delete_leave")
	}
	return l.T("removal.delete")
}

// removalNotice words what was done to chat.
func removalNotice(c model.Chat, plan model.RemovalPlan, l localization.Catalog) string {
	switch {
	case plan.Clear:
		return l.T("removal.cleared")
	case c.Kind == model.KindChannel:
		return l.T("membership.left_channel")
	case c.Kind == model.KindGroup:
		return l.T("membership.left_group")
	}
	return l.T("removal.deleted")
}

// chatRemoved follows a chat removed, in the window: a chat deleted or left
// closes, and takes what was begun in its field with it, which kept as a draft
// would bring the chat back to the list.
func (a *App) chatRemoved(c model.Chat, plan model.RemovalPlan) {
	if !plan.Clear {
		if a.history != nil && a.history.composer != nil {
			a.history.composer.dropDraft(c.ID)
		}
		if a.selected == c.ID {
			a.leaveChat()
		}
		if plan.Kind == model.KindChannel && a.history != nil && a.history.newsMembershipChanged != nil {
			a.history.newsMembershipChanged()
		}
	} else if a.history != nil && a.history.chat == c.ID {
		a.history.forget()
	}
	a.chats.toast.Show(removalNotice(c, plan, a.catalog()))
	a.window.Invalidate()
}

// removals are the ways the open chat can be taken away from here.
func (p *chatPage) removals() model.ChatRemovals {
	s, ok := p.source.(model.ChatRemover)
	if !ok || p.removeChat == nil || p.threadRoot != 0 || p.frozen.Frozen() {
		return model.ChatRemovals{}
	}
	return s.Removals(p.chat)
}
