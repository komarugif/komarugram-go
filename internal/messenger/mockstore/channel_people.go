// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"strings"

	"komarugram/internal/messenger/model"
)

// myself is the account as a person of a list. The caller holds the lock.
func (s *Store) myself() model.Chat {
	return model.Chat{ID: s.me.ID, Kind: model.KindUser, Title: s.me.Name(), Badges: s.me.Badges}
}

func (s *Store) initRoster(state *managedChat) {
	if state.roster != nil {
		return
	}
	for i, name := range []string{"Алексей", "Елена Волкова", "Анна Смирнова", "Дарья Петрова", "Антон Ким", "Леонид", "Sarah Smith", "Максим", "Кирилл", "Ирина", "Яна", "Nicole", "Мария", "Злата", "Алиса", "Макар", "Ангелина", "Тимур", "Артём", "Валерия", "Михаил", "Daniel", "Вика", "Артур", "Иван", "Emma"} {
		p := model.ChannelPerson{Chat: model.Chat{ID: int64(500 + i), Title: name, Kind: model.KindUser}, Member: true}
		if i == 0 {
			// The account itself, as in the lists of its own channel.
			p.Chat = s.myself()
			p.Owner, p.Self, p.Admin, p.Rights = true, true, true, model.AdminVisible
		}
		if i == 1 {
			p.Admin, p.By, p.Rights = true, s.me.Name(), model.AdminInfo|model.AdminPost|model.AdminRanks
		}
		if i == 2 {
			p.Chat.ID = 2
		}
		if i == 24 {
			p.Member = false
			p.Banned = true
			p.By = "Елена Волкова"
		}
		if i == 25 {
			p.Member = false
		}
		if state.Group() {
			switch i {
			case 0:
				p.Rights = state.Rights
			case 1:
				p.CanEdit, p.Rank = true, "Координатор"
				p.Rights = model.AdminInfo | model.AdminDeletePosts | model.AdminAdd | model.AdminBlock | model.AdminRanks
			case 2:
				p.Rank = "Дизайнер"
			}
			if state.Kind == model.BasicGroup {
				p.Member, p.Banned = i < state.Members, false
				if i == 1 {
					p.Rights = model.BasicAdminRights
				}
			}
			if i >= state.Members && p.Member {
				p.Member = false
			}
		}
		state.roster = append(state.roster, p)
	}
	if state.Kind == model.BasicGroup {
		state.roster = append(state.roster, model.ChannelPerson{Member: true, Chat: model.Chat{ID: 679, Title: "Ольга", Kind: model.KindUser}}, model.ChannelPerson{Chat: model.Chat{ID: 680, Title: "Марина", Kind: model.KindUser}})
		return
	}
	if state.Group() {
		for i, flags := range []model.Restriction{model.RestrictPhotos, model.StickerPermissions} {
			p := &state.roster[i+3]
			p.Restricted, p.By = true, "Елена Волкова"
			p.Restrictions.Flags = flags
			if i > 0 {
				p.Restrictions.Until = int(s.created.Unix()) + i*7*86400
			}
		}
		state.roster = append(state.roster, model.ChannelPerson{Restricted: true, By: "Елена Волкова", Restrictions: model.GroupRestrictions{Flags: model.RestrictVoice}, Chat: model.Chat{ID: 680, Title: "Чат сообщества", Kind: model.KindGroup}})
		state.roster = append(state.roster, model.ChannelPerson{Banned: true, By: "Елена Волкова", Chat: model.Chat{ID: 681, Title: "Лента событий", Kind: model.KindChannel}})
	}
	for i, name := range []string{"Валентин", "Настя Иванова", "Fiona", "Олег Громов", "Mark", "Игорь", "Елизавета", "Mia", "Михаил Петров", "Марина", "Sam", "Марта", "Ксения", "Victor", "Марат", "Ольга", "Max"} {
		state.roster = append(state.roster, model.ChannelPerson{
			Chat: model.Chat{ID: int64(650 + i), Title: name, Kind: model.KindUser},
			By:   "Елена Волкова", Banned: true,
		})
	}
}

func (s *Store) People(ctx context.Context, id int64, k model.PeopleKind, q string, offset int) (model.PeoplePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.CanList(k) || offset < 0 {
		return model.PeoplePage{}, model.ErrChatInaccessible
	}
	s.initRoster(state)
	var all []model.ChannelPerson
	for _, p := range state.roster {
		match := p.Member
		switch k {
		case model.Administrators:
			match = p.Admin
		case model.Exceptions:
			match = p.Restricted
		case model.RestrictionPicker:
			match = p.Member && state.CanRestrict(p)
		case model.Blacklist:
			match = p.Banned
		case model.Promote:
			match = p.Chat.Kind == model.KindUser && (p.Member || q != "" && (!state.Group() || state.CanAddMembers()))
		case model.Invite:
			match = p.Chat.Kind == model.KindUser && !p.Member && !p.Banned
		}
		if match && strings.Contains(strings.ToLower(p.Chat.Title), strings.ToLower(q)) {
			all = append(all, p)
		}
	}
	n := min(offset+200, len(all))
	if offset == 0 {
		n = min(n, 16)
	}
	maximum := 200
	if state.Kind == model.BasicGroup {
		return model.PeoplePage{People: all[min(offset, len(all)):], Offset: len(all), Max: maximum}, ctx.Err()
	}
	if state.Group() {
		maximum = 200000
	}
	return model.PeoplePage{People: all[min(offset, n):n], Offset: n, More: n > offset, Max: maximum}, ctx.Err()
}

func (s *Store) ChannelPerson(ctx context.Context, id int64, c model.Chat) (model.ChannelPerson, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil {
		return model.ChannelPerson{}, model.ErrChatInaccessible
	}
	s.initRoster(state)
	for _, p := range state.roster {
		if p.Chat.ID == c.ID {
			return p, ctx.Err()
		}
	}
	return model.ChannelPerson{Chat: c}, ctx.Err()
}

func (s *Store) ChangePerson(ctx context.Context, id int64, p model.ChannelPerson, a model.PersonAction, r model.AdminRights) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.Allows(p, a) {
		return model.ErrChatInaccessible
	}
	for i, x := range state.roster {
		if x.Chat.ID != p.Chat.ID {
			continue
		}
		if state.Group() && !state.Allows(x, a) {
			return model.ErrChatInaccessible
		}
		switch a {
		case model.GrantAdmin:
			if state.Kind == model.BasicGroup && r|model.AdminOther != model.BasicAdminRights {
				return model.ErrChatInaccessible
			}
			if x.Restricted {
				x.Restricted, x.Restrictions = false, model.GroupRestrictions{}
				state.Restricted = max(0, state.Restricted-1)
			}
			if !x.Admin {
				state.Admins++
			}
			if !x.Member {
				state.Members++
			}
			x.Admin, x.Member, x.CanEdit, x.By, x.Rights = true, true, true, s.me.Name(), state.AdminGrantFor(p, r)
		case model.RemoveAdmin:
			state.Admins--
			x.Admin = false
			x.Rights = 0
			if state.Group() {
				x.Rank, x.By, x.CanEdit = "", "", false
			}
		case model.ClearException:
			x.Restricted, x.By, x.Restrictions = false, "", model.GroupRestrictions{}
			state.Restricted = max(0, state.Restricted-1)
		case model.UnbanSubscriber:
			x.Banned = false
			if state.Group() {
				x.By, x.Restrictions = "", model.GroupRestrictions{}
			}
			state.Kicked--
		case model.BanSubscriber:
			if x.Member {
				state.Members--
			}
			if x.Restricted {
				state.Restricted = max(0, state.Restricted-1)
				x.Restricted = false
			}
			x.Member = false
			if state.Kind != model.BasicGroup {
				x.Banned = true
				x.By = s.me.Name()
				state.Kicked++
			}
		case model.InviteSubscriber:
			x.Member = true
			state.Members++
		}
		state.roster[i] = x
		return ctx.Err()
	}
	return model.ErrChatInaccessible
}

func (s *Store) SetGroupOption(ctx context.Context, id int64, k model.GroupOption, on bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || !state.CanSetGroupOption(k, on) {
		return model.ErrChatInaccessible
	}
	state.SetGroupOption(k, on)
	return nil
}

func (s *Store) SetMemberRestrictions(ctx context.Context, id int64, a model.ChannelPerson, next model.GroupRestrictions) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || state.Kind != model.Supergroup || next.Flags&model.RestrictView != 0 {
		return model.ErrChatInaccessible
	}
	for i := range state.roster {
		p := &state.roster[i]
		if p.Chat.ID != a.Chat.ID {
			continue
		}
		if !state.CanRestrict(*p) || p.Admin {
			return model.ErrChatInaccessible
		}
		r, ok := state.MergePermissions(p.Restrictions, next, true)
		if !ok {
			return model.ErrChatInaccessible
		}
		if (r.Flags != 0) != p.Restricted {
			if p.Restricted {
				state.Restricted--
			} else {
				state.Restricted++
			}
		}
		p.Restrictions, p.Restricted, p.By = r, r.Flags != 0, ""
		if p.Restricted {
			p.By = s.me.Name()
		}
		return nil
	}
	return model.ErrChatInaccessible
}

func (s *Store) SetMemberTag(ctx context.Context, id int64, a model.ChannelPerson, tag string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	state := s.managed[id]
	if state == nil || tag != strings.TrimSpace(model.FilterMemberTag(tag)) {
		return model.ErrChatInaccessible
	}
	for i, x := range state.roster {
		if x.Chat.ID == a.Chat.ID && state.CanEditTag(x) {
			state.roster[i].Rank = tag
			return nil
		}
	}
	return model.ErrChatInaccessible
}

// The neighbours and the book club exercise membership without admin rights.
func (s *Store) HasGroupRoster(id int64) bool {
	if id == DemoGigaMember {
		s.mu.Lock()
		defer s.mu.Unlock()
		return s.managed[id] != nil
	}
	if id == 7 || id == 10 {
		return true
	}
	kind, ok := s.ManageKind(id)
	return ok && kind == model.KindGroup
}

func (s *Store) GroupRoster(ctx context.Context, id int64) (model.GroupRoster, error) {
	if !s.HasGroupRoster(id) {
		return model.GroupRoster{}, model.ErrChatInaccessible
	}
	if s.CanManage(id) {
		if _, err := s.ChannelManage(ctx, id); err != nil {
			return model.GroupRoster{}, err
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.managed == nil {
		s.managed = make(map[int64]*managedChat)
	}
	state := s.managed[id]
	if state == nil {
		for _, chat := range s.chats {
			if chat.ID != id {
				continue
			}
			kind := model.Supergroup
			if id == 10 {
				kind = model.BasicGroup
			}
			state = &managedChat{ChannelManage: model.ChannelManage{Kind: kind, Title: chat.Title, Members: chat.Members, CanViewMembers: true}}
			state.Restrictions.Flags = model.RestrictInfo | model.RestrictInvite
			s.initRoster(state)
			state.roster[0] = model.ChannelPerson{Chat: s.myself(), Member: true, Self: true}
			state.roster[1].Owner = true
			state.roster[1].CanEdit = false
			state.roster[1].By = ""
			s.managed[id] = state
			break
		}
	}
	if state == nil {
		return model.GroupRoster{}, model.ErrChatInaccessible
	}
	s.initRoster(state)
	return model.GroupRoster{Group: state.ChannelManage, Self: state.roster[0]}, ctx.Err()
}
