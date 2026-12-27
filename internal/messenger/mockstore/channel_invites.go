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

func (s *Store) initInvites() {
	if s.nextInvite != 0 {
		return
	}
	s.nextInvite = 10
	now := int(time.Now().Unix())
	s.linksDemo = []model.ChannelInvite{
		{URL: s.managed.Permanent, Permanent: true, Used: 17},
		{Title: "Material Weekly", Used: 21},
		{Title: "Design team", Limit: 100, Used: 29},
		{Title: "Workshop", Limit: 20, Used: 16},
		{Title: "Conference", Expires: now - 600, Used: 5},
		{Title: "Supporters", Price: 50, Used: 3},
		{Title: "Early access", Approval: true, Requested: 2},
		{Title: "Beta", Revoked: true},
		{Title: "News", Admin: 501, By: "Елена Волкова"},
	}
	for i := range s.linksDemo {
		b := &s.linksDemo[i]
		if b.URL == "" {
			b.URL = "https://t.me/+demoDesign" + strconv.Itoa(i)
		}
		if b.By == "" {
			b.By = s.me.Name()
		}
		b.Date = now - 86400
	}
	s.managed.Owners = []model.InviteOwner{{Chat: model.Chat{ID: 501, Title: "Елена Волкова"}, Count: 1}}
	s.managed.Links = 7
	s.requestsDemo = []model.ChannelPerson{{Chat: model.Chat{ID: 580, Title: "Анна Воронова"}, Date: now - 3600}, {Chat: model.Chat{ID: 581, Title: "Jacob Green"}, Date: now - 7200}}
}

func (s *Store) Invites(ctx context.Context, id, owner int64, revoked bool, last model.ChannelInvite) (out model.InviteList, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range s.linksDemo {
		if b.Admin == owner && b.Revoked == revoked {
			out.Links = append(out.Links, b)
		}
	}
	return out, ctx.Err()
}

func (s *Store) EditInvite(ctx context.Context, id int64, k model.InviteEdit, b model.ChannelInvite) (model.ChannelInvite, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	newLink := func() string { s.nextInvite++; return "https://t.me/+demoDesign" + strconv.Itoa(s.nextInvite) }
	switch k {
	case model.ClearInvites:
		s.linksDemo = slices.DeleteFunc(s.linksDemo, func(x model.ChannelInvite) bool { return x.Revoked && x.Admin == b.Admin })
	case model.CreateInvite:
		b.URL = newLink()
		b.Date = int(time.Now().Unix())
		b.By = s.me.Name()
		s.linksDemo = append(s.linksDemo, b)
		s.managed.Links++
	default:
		for i, x := range s.linksDemo {
			if x.URL != b.URL {
				continue
			}
			switch k {
			case model.UpdateInvite:
				s.linksDemo[i] = b
			case model.DeleteInvite:
				s.linksDemo = slices.Delete(s.linksDemo, i, i+1)
			case model.RevokeInvite:
				s.linksDemo[i].Revoked = true
				if b.Permanent {
					b.URL = newLink()
					b.Used = 0
					b.Date = int(time.Now().Unix())
					s.managed.Permanent = b.URL
					s.linksDemo = append(s.linksDemo, b)
				} else {
					b.Revoked = true
					if b.Admin == 0 {
						s.managed.Links--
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
	s.initRoster()
	people := s.requestsDemo
	if !requested {
		people = s.roster[2:6]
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
	s.initRoster()
	for i, a := range s.requestsDemo {
		if a.Chat.ID == user {
			if approve {
				a.Member = true
				s.roster = append(s.roster, a)
				s.managed.Members++
			}
			s.requestsDemo = slices.Delete(s.requestsDemo, i, i+1)
			s.managed.Requests--
			for i := range s.linksDemo {
				if s.linksDemo[i].Requested > 0 {
					s.linksDemo[i].Requested--
				}
			}
			break
		}
	}
	return ctx.Err()
}
