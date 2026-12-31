// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/widget/checkbox"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// A group or channel whose owner would change needs its own leave dialog.
// The bulk "both sides" option applies only to private conversations.
type chatBatchConfirm struct {
	modal
	action       chatRowAction
	chats        []model.Chat
	plans        []model.RemovalPlan
	prepare      chan chatPlans
	cancel       context.CancelFunc
	problem      string
	err          error
	all, bots    *checkbox.Checkboxes[string]
	back, accept surface
	loader       loadingIndicator
}

type chatPlans struct {
	plans   []model.RemovalPlan
	problem string
	err     error
}

func (d *chatBatchConfirm) stop() {
	if d.cancel != nil {
		d.cancel()
	}
	*d = chatBatchConfirm{}
}

func (d *chatBatchConfirm) open(chats []model.Chat, action chatRowAction, m *chatRowMenu) {
	d.stop()
	d.chats, d.action = chats, action
	d.Open()
	if action == chatRowBlock {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	reply := make(chan chatPlans, 1)
	d.prepare, d.cancel = reply, cancel
	store, invalidate := m.remover, m.invalidate
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer cancel()
		defer crash.Recover("plan chat removals", func(e *crash.Panic) { reply <- chatPlans{err: e} })
		var r chatPlans
		for _, c := range chats {
			plan, err := store.PlanRemoval(ctx, c.ID, action == chatRowClear)
			if err != nil {
				r.err = err
				break
			}
			if plan.OnlyForAll || plan.Leave.Creator {
				r.problem = "chat_selection.separate"
				break
			}
			r.plans = append(r.plans, plan)
		}
		reply <- r
	}()
}

func (d *chatBatchConfirm) question(l localization.Catalog) string {
	switch {
	case d.err != nil:
		return mediaErrorText(d.err)
	case d.problem != "":
		return l.T(d.problem)
	case d.action == chatRowBlock:
		return l.Count("chat_selection.block_sure", len(d.chats), nil)
	case d.action == chatRowClear:
		return l.Count("chat_selection.clear_sure", len(d.chats), nil)
	case slices.ContainsFunc(d.chats, func(c model.Chat) bool { return c.Kind == model.KindGroup || c.Kind == model.KindChannel }):
		return l.Count("chat_selection.leave_sure", len(d.chats), nil)
	default:
		return l.Count("chat_selection.delete_sure", len(d.chats), nil)
	}
}

func (s *chatSelection) layoutConfirm(gtx layout.Context, m *chatRowMenu, l localization.Catalog) {
	d := &s.confirm
	if !d.Shown() {
		return
	}
	select {
	case r := <-d.prepare:
		d.prepare, d.plans, d.problem, d.err = nil, r.plans, r.problem, r.err
		if d.problem == "" && d.err == nil {
			for _, p := range d.plans {
				if p.Kind == model.KindUser && p.ForAll && d.all == nil {
					d.all = checkbox.NewCheckboxes([]string{"all"}, nil, nil)
				}
				if p.Bot && !p.Clear && d.bots == nil {
					d.bots = checkbox.NewCheckboxes([]string{"bots"}, nil, nil)
				}
			}
		}
	default:
	}
	if d.all != nil {
		d.all.Update(gtx)
	}
	if d.bots != nil {
		d.bots.Update(gtx)
	}
	ready := d.prepare == nil && d.problem == "" && d.err == nil
	if !d.closing {
		switch {
		case d.back.Clicked(gtx):
			d.Close()
		case ready && d.accept.Clicked(gtx):
			if slices.Contains(s.actions(m), d.action) && !s.dirty {
				s.submit(m)
			}
			d.Close()
		}
	}
	shown := d.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(420), gtx.Constraints.Max.X)
		return d.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			title := chatRowLabel(d.action, l)
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				vspace(14),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, d.question(l), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
			}
			box := func(b *checkbox.Checkboxes[string], key string) {
				if b != nil {
					children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return b.Layout(gtx, map[string]string{key: l.T("chat_selection." + key)})
					}))
				}
			}
			box(d.all, "all")
			box(d.bots, "bots")
			children = append(children, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.back, l.T("history.cancel")) }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if d.prepare != nil {
							return d.loader.sized(gtx, l, 24)
						}
						if !ready {
							return layout.Dimensions{}
						}
						text := l.T("delete.confirm")
						if d.action == chatRowBlock {
							text = l.T("block.confirm")
						}
						return textButtonColor(gtx, &d.accept, text, sc.Error.Color)
					}),
				)
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
	if !shown {
		d.stop()
	}
}

func (s *chatSelection) submit(m *chatRowMenu) {
	d := &s.confirm
	if d.action == chatRowBlock {
		store := m.blocker
		s.each(m, func(ctx context.Context, c model.Chat) error {
			if rights := store.BlockRights(c.ID); !rights.Can || rights.Contact || rights.Blocked {
				return model.ErrChatInaccessible
			}
			return store.SetBlocked(ctx, c.ID, true)
		})
		return
	}
	store, plans := m.remover, d.plans
	all, bots := checked(d.all), checked(d.bots)
	s.start(m, func(ctx context.Context, r *chatBatchResult) {
		for _, p := range plans {
			choice := model.RemovalChoice{ForAll: all && p.Kind == model.KindUser && p.ForAll, Block: bots && p.Bot && !p.Clear}
			if r.err = store.RemoveChat(ctx, p, choice); r.err != nil {
				return
			}
			r.removed = append(r.removed, p)
		}
	})
}
