// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"time"

	"gio-mw/token"
	"gioui.org/layout"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type membershipOperation int

const (
	membershipPrepare membershipOperation = iota
	membershipJoin
	membershipLeave
	membershipAddNews
	membershipRemoveNews
	membershipToNews
)

type membershipResult struct {
	operation membershipOperation
	plan      model.LeavePlan
	err       error
}
type membershipControl struct {
	modal                  modal
	chat                   int64
	busy, ready            bool
	broadcast              bool
	plan                   model.LeavePlan
	results                chan membershipResult
	cancel, confirm, retry surface
	loader                 loadingIndicator
}

func (p *chatPage) membershipSource() model.MembershipStore {
	s, _ := p.source.(model.MembershipStore)
	return s
}

// joinKey is the text of the button that joins a chat: Telegram Desktop's
// join_channel, join_group and apply_to_join_group.
func joinKey(m model.ChatMembership) string {
	switch {
	case m.Broadcast:
		return "membership.join"
	case m.Request:
		return "membership.apply"
	}
	return "membership.join_group"
}
func (p *chatPage) canLeaveChat() bool {
	s := p.membershipSource()
	if s == nil || p.threadRoot != 0 || p.frozen.Frozen() {
		return false
	}
	m := s.Membership(p.chat)
	return m.Known && !m.Left
}
func (p *chatPage) newsMembershipAvailable(m model.ChatMembership) bool {
	s, ok := p.source.(model.NewsMembershipStore)
	return m.Known && m.Channel && m.Broadcast && m.Left && !m.Creator && p.threadRoot == 0 && !p.frozen.Frozen() && ok && s.NewsAvailable()
}

// chatToNewsAvailable reports whether the broadcast channel the account
// is in can move its subscription into News: the dialog leaves Chats,
// the posts stay in the Added feed. Telegram Desktop offers it as
// "Remove from Chats" in the channel's menu.
func (p *chatPage) chatToNewsAvailable(m model.ChatMembership) bool {
	s, ok := p.source.(model.NewsMembershipStore)
	return m.Known && m.Channel && m.Broadcast && !m.Left && !m.InNews && !m.Creator && p.threadRoot == 0 && !p.frozen.Frozen() && ok && s.NewsAvailable()
}

func (p *chatPage) startMembership(chat int64, operation membershipOperation) {
	d := &p.membership
	source := p.membershipSource()
	if source == nil || d.busy {
		return
	}
	news, _ := p.source.(model.NewsMembershipStore)
	if operation == membershipAddNews || operation == membershipRemoveNews {
		m := source.Membership(chat)
		if !p.newsMembershipAvailable(m) || m.InNews == (operation == membershipAddNews) {
			return
		}
	}
	if operation == membershipToNews {
		if m := source.Membership(chat); !p.chatToNewsAvailable(m) {
			return
		}
	}
	d.chat, d.busy = chat, true
	d.broadcast = source.Membership(chat).Broadcast
	d.results = make(chan membershipResult, 1)
	results, confirmed := d.results, d.plan
	ctx := context.Background()
	if p.composer != nil {
		ctx = p.composer.ctx
	}
	go func() {
		defer crash.Recover("membership", func(e *crash.Panic) { results <- membershipResult{operation: operation, err: e}; p.invalidate() })
		ctx, cancel := context.WithTimeout(ctx, time.Minute)
		defer cancel()
		result := membershipResult{operation: operation}
		switch operation {
		case membershipAddNews, membershipRemoveNews:
			result.err = news.SetNewsMembership(ctx, chat, operation == membershipAddNews)
		case membershipToNews:
			result.err = news.MoveChatToNews(ctx, chat)
		case membershipJoin:
			result.err = source.JoinChat(ctx, chat)
		case membershipPrepare:
			result.plan, result.err = source.PrepareLeave(ctx, chat)
		case membershipLeave:
			result.err = source.LeaveChat(ctx, chat, confirmed)
		}
		results <- result
		p.invalidate()
	}()
}
func (p *chatPage) askLeave() {
	if !p.canLeaveChat() || p.membership.busy {
		return
	}
	d := &p.membership
	d.ready = false
	d.plan = model.LeavePlan{}
	d.modal.Open()
	p.startMembership(p.chat, membershipPrepare)
}

// membershipError words a failure of joining or leaving; broadcast tells a
// channel from a group in the texts that differ.
func membershipError(err error, broadcast bool, l localization.Catalog) string {
	switch {
	case errors.Is(err, model.ErrJoinVerification):
		return l.T("membership.verification")
	case errors.Is(err, model.ErrJoinRequested):
		if broadcast {
			return l.T("membership.request_sent_channel")
		}
		return l.T("membership.request_sent")
	case errors.Is(err, model.ErrJoinFull):
		return l.T("membership.full")
	case errors.Is(err, model.ErrChatInaccessible):
		if broadcast {
			return l.T("links.channel_not_accessible")
		}
		return l.T("links.group_not_accessible")
	case errors.Is(err, model.ErrLeavePlanChanged):
		return l.T("membership.changed")
	case errors.Is(err, model.ErrOwnerCannotLeave):
		return l.T("membership.owner_blocked")
	default:
		return mediaErrorText(err)
	}
}
func (p *chatPage) updateMembership(chat int64, l localization.Catalog) {
	d := &p.membership
	if d.chat != chat {
		d.modal.Hide()
	}
	if d.results == nil {
		return
	}
	select {
	case result := <-d.results:
		d.busy = false
		d.results = nil
		if result.err == nil && result.operation != membershipPrepare && d.broadcast && p.newsMembershipChanged != nil {
			p.newsMembershipChanged()
		}
		if d.chat != chat {
			return
		}
		if result.err != nil {
			if d.modal.Shown() {
				d.modal.Toast(membershipError(result.err, d.broadcast, l))
			} else {
				p.toast.Show(membershipError(result.err, d.broadcast, l))
			}
			if errors.Is(result.err, model.ErrLeavePlanChanged) {
				d.ready = false
			}
			return
		}
		switch result.operation {
		case membershipPrepare:
			d.plan = result.plan
			d.ready = true
		case membershipLeave:
			d.modal.Close()
			key := "membership.left_group"
			if d.broadcast {
				key = "membership.left_channel"
			}
			if p.membershipNotice != nil {
				p.membershipNotice(l.T(key))
			} else {
				p.toast.Show(l.T(key))
			}
		}
	default:
	}
}
func leaveExplanation(plan model.LeavePlan, l localization.Catalog) string {
	if plan.SuccessorID == 0 {
		return ""
	}
	key := "membership.successor"
	if plan.BasicGroup {
		key += "_basic"
	}
	return l.Format(key, map[string]string{"user": plan.SuccessorName})
}
func (p *chatPage) membershipDialog(gtx layout.Context, l localization.Catalog) {
	d := &p.membership
	if !d.modal.Shown() {
		return
	}
	if !d.busy {
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		if d.ready && d.confirm.Clicked(gtx) {
			p.startMembership(d.chat, membershipLeave)
		}
		if !d.ready && d.retry.Clicked(gtx) {
			p.startMembership(d.chat, membershipPrepare)
		}
	}
	d.modal.Layout(gtx, d.busy, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			key := "membership.sure_group"
			if d.broadcast {
				key = "membership.sure_channel"
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T(key), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 0)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					text := leaveExplanation(d.plan, l)
					if text == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, text, token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 0)
					})
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.busy {
						return d.loader.centered(gtx, l, 24)
					}
					return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.cancel, l.T("history.cancel")) }),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !d.ready {
								return textButton(gtx, &d.retry, l.T("composer.retry"))
							}
							return textButtonColor(gtx, &d.confirm, l.T("membership.leave"), scheme(gtx).Error.Color)
						}),
					)
				}),
			)
		}, defaultCardPadding)
	})
}
