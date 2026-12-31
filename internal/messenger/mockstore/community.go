// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

// The demo has two communities: one shown as one chat, of the demo's Go
// channel and forum, and one shown apart, of its channel of photos, which,
// as Telegram lists them, has no dialog of its own. Each lists chats the
// account is not in too: ones it can read, one it can ask to join, and a
// hidden one; those it can read open from it, not in the list, linked.

const (
	// DemoCommunity is the community shown as one chat.
	DemoCommunity int64 = 900001
	// DemoPhotoCommunity is the community shown apart.
	DemoPhotoCommunity int64 = 900002
)

// demoCommunityPeers are the chats of the communities the account is not
// in, by community.
var demoCommunityPeers = map[int64][]model.CommunityPeer{
	DemoCommunity: {
		{Chat: model.Chat{ID: 900011, Kind: model.KindChannel, Title: "Go: вакансии", Members: 18240, Community: DemoCommunity}, CanView: true},
		{Chat: model.Chat{ID: 900012, Kind: model.KindGroup, Title: "Go-митапы в Москве", Members: 640, Community: DemoCommunity}},
		{Chat: model.Chat{ID: 900013, Kind: model.KindGroup, Title: "Мейнтейнеры", Members: 14, Community: DemoCommunity}, Hidden: true},
		// Hidden, they open all the same, as in Telegram for Android: a bot,
		// and a public channel.
		{Chat: model.Chat{ID: 900014, Kind: model.KindBot, Title: "Бот поддержки Go", Community: DemoCommunity}, Hidden: true},
		{Chat: model.Chat{ID: 900015, Kind: model.KindChannel, Title: "Go: анонсы", Members: 920, Community: DemoCommunity}, Hidden: true, Public: true},
	},
	DemoPhotoCommunity: {
		{Chat: model.Chat{ID: 900021, Kind: model.KindChannel, Title: "Фотокритика", Members: 2210, Community: DemoPhotoCommunity}, CanView: true},
	},
}

// demoCommunityMembers are the demo's chats in its communities.
var demoCommunityMembers = map[int64]int64{4: DemoCommunity, DemoForum: DemoCommunity, 13: DemoPhotoCommunity}

// demoCommunityTitles are the names of the demo's communities.
var demoCommunityTitles = map[int64]string{DemoCommunity: "Сообщество Go", DemoPhotoCommunity: "Фотоклуб"}

// withDemoCommunities is chats with the demo's community shown as one chat,
// and its chats in them linked to them.
func withDemoCommunities(chats []model.Chat) []model.Chat {
	for i := range chats {
		chats[i].Community = demoCommunityMembers[chats[i].ID]
	}
	return append(chats, demoCommunityRow(DemoCommunity))
}

// demoCommunityRow is the dialog of a community shown as one chat.
func demoCommunityRow(community int64) model.Chat {
	return model.Chat{ID: community, Kind: model.KindCommunity, Title: demoCommunityTitles[community], Collapsed: true}
}

// OpenCommunity implements model.CommunitySource: the demo has its
// communities at once.
func (s *Store) OpenCommunity(int64) {}

type demoCommunity struct {
	model.Community
	requests []model.CommunityRequest
	people   []model.ChannelPerson
}

var _ model.CommunityManager = (*Store)(nil)

func (s *Store) initCommunities() {
	if s.communities != nil {
		return
	}
	s.nextCommunityID = 910000
	s.communities = map[int64]*demoCommunity{}
	for id, title := range demoCommunityTitles {
		d := &demoCommunity{Community: model.Community{ID: id, Title: title, OnlyAdmins: true, Admins: 1}}
		if id == DemoCommunity {
			d.About = "Каналы и чаты о Go: новости, обсуждения, работа и встречи."
			d.Admin, d.Creator = true, true
			d.requests = []model.CommunityRequest{{Chat: model.Chat{ID: 900031, Kind: model.KindGroup, Title: "Go: вопросы новичков"}, By: "Мария"}, {Chat: model.Chat{ID: 900032, Kind: model.KindChannel, Title: "Go: дайджест"}, By: "Денис", Hidden: true}}
			d.people = []model.ChannelPerson{{Chat: model.Chat{ID: 900041, Title: "Мария", Kind: model.KindUser}, Admin: true, Member: true, CanEdit: true, Rights: model.AdminLinked}, {Chat: model.Chat{ID: 900042, Title: "Денис", Kind: model.KindUser}, Member: true}, {Chat: model.Chat{ID: 900043, Title: "Иван", Kind: model.KindUser}, Banned: true}}
			d.Admins, d.Kicked, d.Requests = 2, 1, len(d.requests)
		} else {
			d.About = "Фотографии природы и их разбор."
		}
		_, d.Collapsed = chatByID(s.chats, id)
		for _, c := range model.CommunityMembers(s.chats, id) {
			d.Peers = append(d.Peers, model.CommunityPeer{Chat: c, Joined: true, CanView: true})
		}
		d.Peers = append(d.Peers, demoCommunityPeers[id]...)
		s.communities[id] = d
	}
}

func (s *Store) Community(id int64) model.Community {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	if d := s.communities[id]; d != nil {
		return d.Community
	}
	return model.Community{ID: id}
}

func (s *Store) LinkedCommunity(chat int64) int64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	for id, d := range s.communities {
		for _, p := range d.Peers {
			if p.Chat.ID == chat {
				return id
			}
		}
	}
	return 0
}

func (s *Store) SetCommunityCollapsed(ctx context.Context, id int64, collapsed bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	d := s.communities[id]
	if d == nil {
		return errors.New("mockstore: no such community")
	}
	d.Collapsed = collapsed
	s.chats = model.WithCommunityShown(s.chats, model.Chat{ID: id, Title: d.Title}, collapsed)
	return nil
}

func (s *Store) JoinedCommunities(ctx context.Context, chat int64) ([]model.Community, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	var all []model.Community
	for _, d := range s.communities {
		all = append(all, d.Community)
	}
	slices.SortFunc(all, func(a, b model.Community) int { return cmp.Compare(a.ID, b.ID) })
	return all, ctx.Err()
}

func (s *Store) canLink(chat int64) bool {
	if m := s.managed[chat]; m != nil {
		return m.CanLinkCommunity()
	}
	return chat == 3 || chat == 8 || chat == DemoForum
}

func (s *Store) linkDemo(d *demoCommunity, c model.Chat, hidden, joined bool) {
	c.Community = d.ID
	d.Peers = append(slices.Clone(d.Peers), model.CommunityPeer{Chat: c, Joined: joined, Hidden: hidden, CanView: joined})
	s.chats = slices.Clone(s.chats)
	for i, row := range s.chats {
		if row.ID == c.ID {
			s.chats[i].Community = d.ID
		}
	}
}

func (s *Store) CreateCommunity(ctx context.Context, chat int64, title string, hidden bool) (int64, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	c, ok := chatByID(s.chats, chat)
	title = strings.TrimSpace(title)
	if !ok || !s.canLink(chat) || c.Community != 0 || title == "" {
		return 0, model.ErrChatInaccessible
	}
	s.nextCommunityID++
	d := &demoCommunity{Community: model.Community{ID: s.nextCommunityID, Title: title, Admin: true, Creator: true, Admins: 1}}
	s.communities[d.ID] = d
	s.linkDemo(d, c, hidden, true)
	return d.ID, nil
}

func (s *Store) LinkCommunity(ctx context.Context, id, chat int64, hidden bool) (bool, error) {
	if ctx.Err() != nil {
		return false, ctx.Err()
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	d := s.communities[id]
	c, ok := chatByID(s.chats, chat)
	if d == nil || !ok || !s.canLink(chat) || c.Community != 0 {
		return false, model.ErrChatInaccessible
	}
	if d.NeedsApproval() {
		if !slices.ContainsFunc(d.requests, func(r model.CommunityRequest) bool { return r.Chat.ID == chat }) {
			d.requests = append(d.requests, model.CommunityRequest{Chat: c, Hidden: hidden})
		}
		return true, nil
	}
	s.linkDemo(d, c, hidden, true)
	return false, nil
}

func (s *Store) editCommunity(ctx context.Context, id int64, change func(*demoCommunity) error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	d := s.communities[id]
	if d == nil {
		return model.ErrChatInaccessible
	}
	return change(d)
}

func (s *Store) UnlinkCommunity(ctx context.Context, id, chat int64) error {
	return s.editCommunity(ctx, id, func(d *demoCommunity) error {
		if !s.canLink(chat) && !d.Can(model.AdminLinked) {
			return model.ErrChatInaccessible
		}
		d.Peers = slices.DeleteFunc(slices.Clone(d.Peers), func(p model.CommunityPeer) bool { return p.Chat.ID == chat })
		s.chats = slices.Clone(s.chats)
		for i, c := range s.chats {
			if c.ID == chat && c.Community == id {
				s.chats[i].Community = 0
			}
		}
		return nil
	})
}

func (s *Store) CommunityCandidates(ctx context.Context, id int64) ([]model.Chat, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Chat
	for _, c := range s.chats {
		if c.Community == 0 && s.canLink(c.ID) {
			out = append(out, c)
		}
	}
	return out, ctx.Err()
}

func (s *Store) CreateCommunityChat(ctx context.Context, id int64, group bool, title, about string) (model.Chat, error) {
	var c model.Chat
	err := s.editCommunity(ctx, id, func(d *demoCommunity) error {
		s.nextCommunityID++
		c = model.Chat{ID: s.nextCommunityID, Kind: model.KindChannel, Title: strings.TrimSpace(title), Members: 1}
		m := model.ChannelManage{Title: c.Title, About: about, Admin: true, Creator: true, Admins: 1, Members: 1, Limits: model.DefaultChannelLimits()}
		if group {
			c.Kind = model.KindGroup
			m.Kind = model.Supergroup
			m.PaidMessagesAvailable = true
		}
		if s.managed == nil {
			s.managed = map[int64]*managedChat{}
		}
		s.managed[c.ID] = &managedChat{ChannelManage: m}
		s.chats = append(slices.Clone(s.chats), c)
		return nil
	})
	return c, err
}

func (s *Store) SaveCommunity(ctx context.Context, id int64, title string, onlyAdmins bool) error {
	return s.editCommunity(ctx, id, func(d *demoCommunity) error {
		if !d.Can(model.AdminInfo) || strings.TrimSpace(title) == "" {
			return model.ErrChatInaccessible
		}
		d.Title, d.OnlyAdmins = strings.TrimSpace(title), onlyAdmins
		s.chats = model.WithCommunityShown(s.chats, model.Chat{ID: id, Title: d.Title}, d.Collapsed)
		return nil
	})
}

func (s *Store) DeleteCommunity(ctx context.Context, id int64) error {
	return s.editCommunity(ctx, id, func(d *demoCommunity) error {
		if !d.Creator {
			return model.ErrChatInaccessible
		}
		delete(s.communities, id)
		s.chats = model.WithCommunityShown(s.chats, model.Chat{ID: id}, false)
		for i, c := range s.chats {
			if c.Community == id {
				s.chats[i].Community = 0
			}
		}
		return nil
	})
}

func (s *Store) CommunityRequests(ctx context.Context, id int64, offset string) (model.CommunityRequests, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	if d := s.communities[id]; d != nil && d.Can(model.AdminLinked) {
		return model.CommunityRequests{Requests: slices.Clone(d.requests), Total: len(d.requests)}, ctx.Err()
	}
	return model.CommunityRequests{}, model.ErrChatInaccessible
}

func (s *Store) DecideCommunityRequest(ctx context.Context, id, chat int64, reject bool) error {
	return s.editCommunity(ctx, id, func(d *demoCommunity) error {
		if !d.Can(model.AdminLinked) {
			return model.ErrChatInaccessible
		}
		d.requests = slices.DeleteFunc(d.requests, func(r model.CommunityRequest) bool {
			if chat != 0 && chat != r.Chat.ID {
				return false
			}
			if !reject {
				s.linkDemo(d, r.Chat, r.Hidden, false)
			}
			return true
		})
		d.Requests = len(d.requests)
		return nil
	})
}

func (s *Store) CommunityPeople(ctx context.Context, id int64, kind model.PeopleKind, q string, offset int) (model.PeoplePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.initCommunities()
	var page model.PeoplePage
	d := s.communities[id]
	if d == nil || !d.Admin {
		return page, model.ErrChatInaccessible
	}
	if kind == model.Administrators {
		page.People = append(page.People, model.ChannelPerson{Chat: model.Chat{ID: s.me.ID, Title: s.me.Name(), Kind: model.KindUser}, Owner: true, Self: true, Admin: true})
	}
	for _, p := range d.people {
		if (kind == model.Administrators && p.Admin || kind == model.Blacklist && p.Banned || (kind == model.Promote || kind == model.RestrictionPicker) && p.Member && !p.Admin) && strings.Contains(strings.ToLower(p.Chat.Title), strings.ToLower(q)) {
			page.People = append(page.People, p)
		}
	}
	return page, ctx.Err()
}

func (s *Store) SetCommunityAdmin(ctx context.Context, id int64, person model.ChannelPerson, rights model.AdminRights) error {
	return s.editCommunity(ctx, id, func(d *demoCommunity) error {
		for i, p := range d.people {
			if p.Chat.ID == person.Chat.ID && d.CanEditCommunityAdmin(p) {
				if p.Admin {
					d.Admins--
				}
				p.Rights, p.Admin, p.CanEdit = rights, rights != 0, true
				if p.Admin {
					d.Admins++
				}
				d.people[i] = p
				return nil
			}
		}
		return model.ErrChatInaccessible
	})
}

func (s *Store) SetCommunityBan(ctx context.Context, id, user int64, ban bool) error {
	return s.editCommunity(ctx, id, func(d *demoCommunity) error {
		for i, p := range d.people {
			if p.Chat.ID == user && d.Can(model.AdminBlock) && !p.Admin && p.Banned != ban {
				p.Banned, p.Member = ban, false
				if ban {
					d.Kicked++
				} else {
					d.Kicked--
				}
				d.people[i] = p
				return nil
			}
		}
		return model.ErrChatInaccessible
	})
}

// chatByID finds the chat id in chats.
func chatByID(chats []model.Chat, id int64) (model.Chat, bool) {
	for _, c := range chats {
		if c.ID == id {
			return c, true
		}
	}
	return model.Chat{}, false
}

func (s *Store) CommunityBanImpact(ctx context.Context, id, user int64) (model.CommunityBanImpact, error) {
	return model.CommunityBanImpact{Joined: 1}, ctx.Err()
}
