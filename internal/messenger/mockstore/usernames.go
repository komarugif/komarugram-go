// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

var (
	_ model.ChatUsernameManager = (*Store)(nil)
	_ model.UsernameLinker      = (*Store)(nil)
)

// demoOwnName is the collectible username in the demo's wallet, which leads to
// the account's profile until it is linked elsewhere.
const demoOwnName = "komo"

// demoUsernames are the links of the demo's channels, as Fragment sells
// them: Material Design has one put on the channel and one bought but not
// activated yet, on a channel the account manages.
var demoUsernames = map[int64][]model.Username{
	8: {
		{Name: "material_design", Collectible: true, Active: true},
		{Name: "komaru_gram", Collectible: true},
	},
}

// channelUsernames are the links of chat, the account's own among them, as the
// account changed them; the demo's as they began, under s.mu.
func (s *Store) channelUsernames(chat int64) []model.Username {
	if s.usernames == nil {
		s.usernames = map[int64][]model.Username{}
	}
	names, ok := s.usernames[chat]
	if !ok {
		names = slices.Clone(demoUsernames[chat])
		if chat == s.me.ID {
			names = []model.Username{{Name: demoOwnName, Collectible: true, Active: true}}
			if own := s.me.EditableUsername; own != "" {
				names = slices.Insert(names, 0, model.Username{Name: own, Active: true})
			}
		}
		s.usernames[chat] = names
	}
	return names
}

// ToggleChatUsername implements model.ChatUsernameManager.
func (s *Store) ToggleChatUsername(_ context.Context, chat int64, username string, active bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.channelUsernames(chat)
	if i := slices.IndexFunc(names, func(u model.Username) bool { return u.Name == username }); i >= 0 && names[i].Active != active {
		link := names[i]
		link.Active = active
		names = slices.Delete(names, i, i+1)
		at := len(names)
		if active {
			if first := slices.IndexFunc(names, func(u model.Username) bool { return !u.Active }); first >= 0 {
				at = first
			}
		}
		s.usernames[chat] = slices.Insert(names, at, link)
		s.nameSelf()
	}
	return nil
}

// ReorderChatUsernames implements model.ChatUsernameManager: the active
// links take the order given, the inactive ones follow them.
func (s *Store) ReorderChatUsernames(_ context.Context, chat int64, order []string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := s.channelUsernames(chat)
	var active, inactive []model.Username
	for _, name := range order {
		if i := slices.IndexFunc(names, func(u model.Username) bool { return u.Name == name && u.Active }); i >= 0 {
			active = append(active, names[i])
		}
	}
	for _, u := range names {
		if !slices.ContainsFunc(active, func(a model.Username) bool { return a.Name == u.Name }) {
			inactive = append(inactive, u)
		}
	}
	s.usernames[chat] = append(active, inactive...)
	s.nameSelf()
	return nil
}

// nameSelf shows the account by the first of its active usernames, under s.mu.
func (s *Store) nameSelf() {
	s.me.Username = ""
	for _, u := range s.channelUsernames(s.me.ID) {
		if u.Active {
			s.me.Username = u.Name
			return
		}
	}
}

// editUsername puts name in place of the username the account chose, under
// s.mu.
func (s *Store) editUsername(name string) {
	names := s.channelUsernames(s.me.ID)
	i := slices.IndexFunc(names, func(u model.Username) bool { return !u.Collectible })
	switch {
	case i < 0 && name != "":
		names = slices.Insert(names, 0, model.Username{Name: name, Active: true})
	case i >= 0 && name == "":
		names = slices.Delete(names, i, i+1)
	case i >= 0:
		names[i].Name = name
	}
	s.usernames[s.me.ID], s.me.EditableUsername = names, name
	s.nameSelf()
}

// demoNameHolder is the chat a collectible username of the demo leads to, 0
// for none, under s.mu.
func (s *Store) demoNameHolder(name string) int64 {
	for _, chat := range []int64{s.me.ID, 8, DemoForum} {
		if slices.ContainsFunc(s.channelUsernames(chat), func(u model.Username) bool { return u.Name == name }) {
			return chat
		}
	}
	return map[string]int64{"anna": 2, "smirnova": 2, "gonews": 4}[name]
}

// demoNameChat is the chat id as the links of usernames show it, under s.mu.
func (s *Store) demoNameChat(id int64) *model.Chat {
	if id == s.me.ID {
		return &model.Chat{ID: id, Kind: model.KindUser, Title: s.me.Name()}
	}
	for _, c := range s.chats {
		if c.ID == id {
			return &c
		}
	}
	return nil
}

// UsernameTargets implements model.UsernameLinker: a channel, a group, and a
// bot, which the demo's username may not lead to without a payment.
func (s *Store) UsernameTargets(ctx context.Context) ([]model.UsernameTarget, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.UsernameTarget
	for _, id := range []int64{8, DemoForum, DemoWeatherBot} {
		if c := s.demoNameChat(id); c != nil {
			out = append(out, model.UsernameTarget{Chat: *c, Username: usernames[id]})
		}
	}
	return out, ctx.Err()
}

// LinkUsername implements model.UsernameLinker.
func (s *Store) LinkUsername(ctx context.Context, username string, chat int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if username != demoOwnName {
		return model.ErrUsernameNotOwned
	}
	if chat == DemoWeatherBot {
		return model.ErrUsernameFee
	}
	if from := s.demoNameHolder(username); from != 0 {
		s.usernames[from] = slices.DeleteFunc(s.channelUsernames(from), func(u model.Username) bool { return u.Name == username })
	}
	names := s.channelUsernames(chat)
	at := slices.IndexFunc(names, func(u model.Username) bool { return !u.Active })
	if at < 0 {
		at = len(names)
	}
	s.usernames[chat] = slices.Insert(names, at, model.Username{Name: username, Collectible: true, Active: true})
	s.nameSelf()
	return ctx.Err()
}
