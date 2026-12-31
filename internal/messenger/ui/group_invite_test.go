// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"strings"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

type missingInviteStore struct {
	*mockstore.Store
	invitee model.Chat
	sends   []model.OutgoingMessage
	to      []int64
	fail    bool
}

func (s *missingInviteStore) ChangePerson(ctx context.Context, id int64, p model.ChannelPerson, action model.PersonAction, r model.AdminRights) error {
	if action != model.InviteSubscriber {
		return s.Store.ChangePerson(ctx, id, p, action, r)
	}
	s.invitee = p.Chat
	return model.ErrInviteMissing
}

func (s *missingInviteStore) Send(_ context.Context, to int64, msg model.OutgoingMessage) error {
	s.to = append(s.to, to)
	s.sends = append(s.sends, msg)
	if s.fail {
		return errors.New("offline")
	}
	return nil
}

func TestGroupInviteLinkDirect(t *testing.T) {
	for _, public := range []bool{false, true} {
		name := "permanent"
		if public {
			name = "public"
		}
		t.Run(name, func(t *testing.T) {
			h := newColumnHarness(t, phoneSize)
			m := h.manageGroup()
			s := &missingInviteStore{Store: m.store.(*mockstore.Store)}
			m.store, m.info.source = s, s
			l := h.a.catalog()
			link := m.draft.Permanent
			if public {
				m.draft.Permanent, m.original.Permanent = "", ""
				m.original.Username, m.draft.Username = "team_group", "team_group"
				link = "https://t.me/team_group"
			}
			members := m.draft.Members
			p := m.people(model.Invite)
			waitFor(t, "invitees", h.frame, func() bool { return p.job == nil && h.shows("Мария") })
			invite := func() {
				h.tap("Мария")
				waitFor(t, "direct invitation prompt", h.frame, m.question.Entered)
				if m.positive != l.T("composer.send") || !strings.Contains(m.prompt, "Мария") || !strings.Contains(m.prompt, link) || m.share.modal.Shown() {
					t.Fatalf("expected a direct send confirmation, got %q with action %q", m.prompt, m.positive)
				}
			}
			invite()
			h.tap(l.T("page.cancel"))
			h.frames(3)
			if len(s.to) != 0 || m.share.modal.Shown() || m.question.Shown() {
				t.Fatal("cancel sent or opened the chat picker")
			}
			invite()
			if _, ok := chatByID(s.Chats(), s.invitee.ID); ok {
				t.Fatal("test needs a user without an existing dialog")
			}
			if public {
				s.fail = true
				h.tap(l.T("composer.send"))
				waitFor(t, "retry confirmation", h.frame, func() bool { return p.job == nil && m.question.Entered() })
				if len(s.to) != 1 {
					t.Fatal("unexpected attempts", s.to)
				}
				s.fail = false
			}
			h.tap(l.T("composer.send"))
			waitFor(t, "link sent", h.frame, func() bool { return p.job == nil && !m.question.Shown() })
			want := 1
			if public {
				want = 2
			}
			if len(s.to) != want || m.share.modal.Shown() || m.draft.Members != members {
				t.Fatal("wrong number of sends, opened picker or counted member", s.to)
			}
			for i, to := range s.to {
				msg := s.sends[i]
				if to != s.invitee.ID || msg.Text != link || msg.RandomID == 0 || msg.RandomID != s.sends[0].RandomID {
					t.Fatal("wrong destination, link or retry ID", to, msg)
				}
			}
		})
	}
}
