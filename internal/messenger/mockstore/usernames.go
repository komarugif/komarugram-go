// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

var _ model.ChatUsernameManager = (*Store)(nil)

// demoUsernames are the links of the demo's channels, as Fragment sells
// them: Material Design has one put on the channel and one bought but not
// activated yet, on a channel the account manages.
var demoUsernames = map[int64][]model.Username{
	8: {
		{Name: "material_design", Collectible: true, Active: true},
		{Name: "komaru_gram", Collectible: true},
	},
}

// channelUsernames are the links of chat, as the account changed them; the
// demo's as they began, under s.mu.
func (s *Store) channelUsernames(chat int64) []model.Username {
	if s.usernames == nil {
		s.usernames = map[int64][]model.Username{}
	}
	names, ok := s.usernames[chat]
	if !ok {
		names = slices.Clone(demoUsernames[chat])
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
	return nil
}
