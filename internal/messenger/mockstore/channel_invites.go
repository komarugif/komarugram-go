// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

func (s *Store) initInvites(state *managedChat) {
	state.nextInvite = 10
	now := int(time.Now().Unix())
	state.linksDemo = []model.ChannelInvite{
		{URL: state.Permanent, Permanent: true, Used: 17},
		{Title: "Material Weekly", Used: 21},
		{Title: "Design team", Limit: 100, Used: 29},
		{Title: "Workshop", Limit: 20, Used: 16},
		{Title: "Conference", Expires: now - 600, Used: 5},
		{Title: "Supporters", Price: 50, Used: 3},
		{Title: "Early access", Approval: true, Requested: 2},
		{Title: "Beta", Revoked: true},
		{Title: "News", Admin: 501, By: "Елена Волкова"},
	}
	if state.Group() {
		state.linksDemo[1].Title = "Go Meetup"
		state.linksDemo[5].Price = 0
	}
	for i := range state.linksDemo {
		b := &state.linksDemo[i]
		if b.URL == "" {
			b.URL = state.inviteURL(i)
		}
		if b.By == "" {
			b.By = s.me.Name()
		}
		b.Date = now - 86400
	}
	state.Owners = []model.InviteOwner{{Chat: model.Chat{ID: 501, Title: "Елена Волкова"}, Count: 1}}
	state.Links = 7
	state.requestsDemo = []model.ChannelPerson{{Chat: model.Chat{ID: 580, Title: "Анна Воронова"}, Date: now - 3600}, {Chat: model.Chat{ID: 581, Title: "Jacob Green"}, Date: now - 7200}}
}

func (s *Store) Invites(ctx context.Context, id, owner int64, revoked bool, last model.ChannelInvite) (out model.InviteList, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.Can(model.AdminAdd) {
		return out, model.ErrChatInaccessible
	}
	for _, b := range state.linksDemo {
		if b.Admin == owner && b.Revoked == revoked {
			out.Links = append(out.Links, b)
		}
	}
	return out, ctx.Err()
}

func (s *Store) EditInvite(ctx context.Context, id int64, k model.InviteEdit, b model.ChannelInvite) (model.ChannelInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.Can(model.AdminAdd) || state.Group() && b.Price != 0 {
		return model.ChannelInvite{}, model.ErrChatInaccessible
	}
	newLink := func() string { state.nextInvite++; return state.inviteURL(state.nextInvite) }
	switch k {
	case model.ClearInvites:
		state.linksDemo = slices.DeleteFunc(state.linksDemo, func(x model.ChannelInvite) bool { return x.Revoked && x.Admin == b.Admin })
	case model.CreateInvite:
		b.URL = newLink()
		b.Date = int(time.Now().Unix())
		b.By = s.me.Name()
		state.linksDemo = append(state.linksDemo, b)
		state.Links++
	default:
		for i, x := range state.linksDemo {
			if x.URL != b.URL {
				continue
			}
			switch k {
			case model.UpdateInvite:
				state.linksDemo[i] = b
			case model.DeleteInvite:
				state.linksDemo = slices.Delete(state.linksDemo, i, i+1)
			case model.RevokeInvite:
				state.linksDemo[i].Revoked = true
				if b.Permanent {
					b.URL = newLink()
					b.Used = 0
					b.Date = int(time.Now().Unix())
					state.Permanent = b.URL
					state.linksDemo = append(state.linksDemo, b)
				} else {
					b.Revoked = true
					if b.Admin == 0 {
						state.Links--
					}
				}
			}
			break
		}
	}
	return b, ctx.Err()
}

func (s *Store) Importers(ctx context.Context, id int64, link string, requested bool, q string, last model.ChannelPerson) (out model.PeoplePage, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.Can(model.AdminAdd) {
		return out, model.ErrChatInaccessible
	}
	s.initRoster(state)
	people := state.requestsDemo
	if !requested {
		people = state.roster[2:6]
	}
	for _, a := range people {
		if strings.Contains(strings.ToLower(a.Chat.Title), strings.ToLower(q)) {
			out.People = append(out.People, a)
		}
	}
	return out, ctx.Err()
}

func (s *Store) JoinRequest(ctx context.Context, id, user int64, approve bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.Can(model.AdminAdd) {
		return model.ErrChatInaccessible
	}
	s.initRoster(state)
	for i, a := range state.requestsDemo {
		if a.Chat.ID == user {
			if approve {
				a.Member = true
				state.roster = append(state.roster, a)
				state.Members++
			}
			state.requestsDemo = slices.Delete(state.requestsDemo, i, i+1)
			state.Requests--
			for i := range state.linksDemo {
				if state.linksDemo[i].Requested > 0 {
					state.linksDemo[i].Requested--
				}
			}
			break
		}
	}
	return ctx.Err()
}

func (state *managedChat) inviteURL(n int) string {
	prefix := "https://t.me/+demoDesign"
	if state.Group() {
		base, _, _ := strings.Cut(state.Permanent, "-")
		prefix = base + "-"
	}
	return prefix + strconv.Itoa(n)
}
