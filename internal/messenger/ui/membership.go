// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type membershipOperation int

const (
	membershipJoin membershipOperation = iota
	membershipAddNews
	membershipRemoveNews
	membershipToNews
)

type membershipResult struct {
	operation membershipOperation
	err       error
}

// membershipControl joins the open chat, and moves a channel's subscription
// between Chats and News. Leaving is chatRemoval's.
type membershipControl struct {
	chat      int64
	busy      bool
	broadcast bool
	results   chan membershipResult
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
	results := d.results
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
		}
		results <- result
		p.invalidate()
	}()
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
	select {
	case result := <-d.results:
		d.busy = false
		d.results = nil
		if result.err == nil && d.broadcast && p.newsMembershipChanged != nil {
			p.newsMembershipChanged()
		}
		if d.chat == chat && result.err != nil {
			p.toast.Show(membershipError(result.err, d.broadcast, l))
		}
	default:
	}
}

// leaveExplanation tells who the group is left to, empty when to nobody.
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
