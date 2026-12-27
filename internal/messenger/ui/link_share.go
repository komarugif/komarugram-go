// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// linkShare sends a link to a chat picked over the dialog that has it.
type linkShare struct {
	forwardPicker
	store model.Store
	// sent are the ids of the messages by chat: one sent again after an error
	// is the same message to Telegram.
	sent map[int64]int64
}

func (s *linkShare) begin(gtx layout.Context, store model.Store, url string) {
	*s = linkShare{forwardPicker: forwardPicker{folders: store.Folders, shareURL: url}, store: store, sent: map[int64]int64{}}
	s.usernames, _ = store.(model.UsernameSource)
	s.presence, _ = store.(model.PresenceSource)
	s.open(gtx)
}

// draw draws the picker while it is shown; told says that the link was sent.
func (s *linkShare) draw(gtx layout.Context, l localization.Catalog, avatar avatarLayout, told func(string), invalidate func()) {
	if text, done := s.result(l); done && text != "" {
		told(l.T("folder_links.sent"))
	}
	rights, _ := s.store.(model.RightsSource)
	chats := s.recipients(gtx, s.store.Chats(), rights, l)
	if !s.layout(gtx, l, chats, avatar) || s.modal.closing {
		return
	}
	sender, ok := s.store.(model.ComposerStore)
	if !ok {
		s.modal.Toast(l.T("history.forward_failed"))
		return
	}
	to := s.chosen[0].ID
	if s.sent[to] == 0 {
		s.sent[to] = randomMessageID()
	}
	msg := model.OutgoingMessage{RandomID: s.sent[to], Text: s.shareURL}
	s.send(context.Background(), func(ctx context.Context, to int64) error { return sender.Send(ctx, to, msg) }, invalidate)
}
