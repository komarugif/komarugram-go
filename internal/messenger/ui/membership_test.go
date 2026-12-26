// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type membershipTestSource struct {
	model.GiftSender
	model.ConversationStore
	state       model.ChatMembership
	newsChanges chan bool
}

func (s *membershipTestSource) NewsAvailable() bool { return true }
func (s *membershipTestSource) SetNewsMembership(_ context.Context, _ int64, add bool) error {
	s.newsChanges <- add
	return nil
}
func (s *membershipTestSource) MoveChatToNews(context.Context, int64) error { return nil }
func (s *membershipTestSource) Membership(int64) model.ChatMembership       { return s.state }
func (s *membershipTestSource) PrepareLeave(context.Context, int64) (model.LeavePlan, error) {
	return model.LeavePlan{}, nil
}
func (s *membershipTestSource) JoinChat(context.Context, int64) error                   { return nil }
func (s *membershipTestSource) LeaveChat(context.Context, int64, model.LeavePlan) error { return nil }

func newsMembershipHarness(h *composerHarness, inNews bool) *membershipTestSource {
	h.chat, h.kind, h.chatTitle = 13, model.KindChannel, "Фото природы"
	h.withHeader = true
	restrictComposer(h, model.SendPermissions{Unavailable: true, Broadcast: true})
	s := &membershipTestSource{ConversationStore: h.p.source, state: model.ChatMembership{Known: true, Channel: true, Broadcast: true, Left: true, InNews: inNews}, newsChanges: make(chan bool, 1)}
	s.GiftSender = giftsTaken{}
	h.p.source, h.p.sendGift = s, func() {}
	h.p.composer.pickerOpen = false
	h.frame()
	return s
}

func TestNewsMembershipControls(t *testing.T) {
	h := newComposerHarness(t)
	h.still = true
	s := newsMembershipHarness(h, false)
	clickLabel(t, &h.router, "Добавить в Новости", 0)
	h.frame()
	select {
	case add := <-s.newsChanges:
		if !add {
			t.Fatal("add action removed channel")
		}
	case <-time.After(time.Second):
		t.Fatal("add action did not run")
	}
	s.state.InNews = true
	waitFor(t, "add completes", func() { h.frame() }, func() bool { return !h.p.membership.busy })
	if !slices.Contains(h.p.chatMenuActions(), chatMenuRemoveNews) {
		t.Fatal("news-only channel has no removal action")
	}
	clickLabel(t, &h.router, localization.For("ru").T("chat_menu.more"), 0)
	h.frame()
	h.frame()
	clickLabel(t, &h.router, "Убрать из Новостей", 0)
	h.frame()
	select {
	case add := <-s.newsChanges:
		if add {
			t.Fatal("remove action added channel")
		}
	case <-time.After(time.Second):
		t.Fatal("remove action did not run")
	}
	s.state.InNews = false
	if slices.Contains(h.p.chatMenuActions(), chatMenuRemoveNews) {
		t.Fatal("removal still offered")
	}
}
