// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"strconv"
	"time"

	"komarugram/internal/messenger/model"
)

const (
	DemoLargeGroup int64 = 1100001 + iota
	DemoGigaAdmin
	DemoGigaMember
)

// AddGigagroups adds the three roles together, only for the gigagroup
// demo. The counts are illustrative, with a small sample of participants.
func (s *Store) AddGigagroups() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.managed[DemoLargeGroup] != nil {
		return
	}
	if s.managed == nil {
		s.managed = make(map[int64]*managedChat)
	}
	if s.histories == nil {
		s.histories = make(map[int64]model.History)
	}
	s.chats = slices.Clone(s.chats)
	for i, title := range []string{"Большая группа · Владелец", "Трансляции · Администратор", "Трансляции · Участник"} {
		id := DemoLargeGroup + int64(i)
		state := &managedChat{ChannelManage: model.ChannelManage{
			Kind: model.Supergroup, Creator: id == DemoLargeGroup, Admin: id != DemoGigaMember,
			Title: title, Members: 215000, Admins: 2, CanViewMembers: true,
			Gigagroup: id != DemoLargeGroup, Limits: model.DefaultChannelLimits(),
			Reactions: model.AllowedReactions{All: true, Enabled: true},
			Permanent: "https://t.me/+demoGroup" + strconv.FormatInt(id, 10),
		}}
		state.Style.Reply.Index, state.Style.Profile.Index = -1, -1
		state.Limits.SetGroupAppearance(model.DefaultBoostLevels(true))
		if state.Creator {
			state.Members = 199500
			state.Rights = state.AdminMask()
		} else if state.Admin {
			state.Rights = model.AdminInfo | model.AdminBlock | model.AdminAdd
		}
		s.initRoster(state)
		if !state.Creator {
			state.roster[0].Owner, state.roster[0].Admin = false, state.Admin
			state.roster[1].Owner, state.roster[1].CanEdit = true, false
			state.roster[1].Rights = state.AdminMask()
			state.roster[1].By = ""
			if !state.Admin {
				state.Admins = 1
			}
		}
		if state.Admin {
			s.initInvites(state)
		}
		for _, p := range state.roster {
			if p.Banned {
				state.Kicked++
			}
			if p.Restricted {
				state.Restricted++
			}
		}
		s.managed[id] = state
		const announcement = "Сегодня в 19:00 встречаемся в голосовом чате."
		h := model.History{Revision: 1}
		add := func(sender model.ChannelPerson, minutesAgo int, text string) {
			h.Messages = append(h.Messages, model.Message{
				Key:      model.MessageKey{AccountID: "demo", ChatID: id, MessageID: model.MessageID(len(h.Messages) + 1)},
				SenderID: sender.Chat.ID, SenderName: sender.Chat.Title, Outgoing: sender.Self,
				Date: s.created.Add(-time.Duration(minutesAgo) * time.Minute), Text: text, ContentRevision: 1,
			})
		}
		if state.Creator {
			add(state.roster[2], 12, "Когда начнётся встреча? Будет запись?")
			add(state.roster[0], 10, "Да, выложим запись здесь.")
		} else {
			add(state.roster[1], 10, "Запись встречи опубликуем в этой группе.")
		}
		add(state.roster[1], 0, announcement)
		s.histories[id] = h
		s.chats = append(s.chats, model.Chat{ID: id, Kind: model.KindGroup, Title: title, Members: state.Members,
			LastTime: s.created, Last: model.Preview{Sender: "Елена", Text: announcement}})
	}
	model.SortChats(s.chats)
}

func (s *Store) ConvertToGigagroup(ctx context.Context, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	state := s.managed[id]
	if state == nil || state.Kind != model.Supergroup || !state.Creator {
		s.mu.Unlock()
		return model.ErrChatInaccessible
	}
	if state.Gigagroup {
		s.mu.Unlock()
		return nil
	}
	if !state.CanConvertToGigagroup() {
		s.mu.Unlock()
		return model.ErrGroupTooSmall
	}
	state.Gigagroup = true
	state.SlowMode, state.BoostsToLift = 0, 0
	delete(s.boosted().toLift, id)
	s.mu.Unlock()
	s.tellChanged()
	return nil
}
