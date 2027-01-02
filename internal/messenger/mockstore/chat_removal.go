// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"

	"komarugram/internal/messenger/model"
)

// Removals implements model.ChatRemover: the demo's groups with an even id
// are basic ones, which go with their history, the others supergroups.
func (s *Store) Removals(chat int64) model.ChatRemovals {
	c, ok := s.chatOf(chat)
	switch {
	case !ok:
	case c.Kind == model.KindUser, c.Kind == model.KindBot, c.Kind == model.KindSaved, c.Kind == model.KindGroup && chat%2 == 0 && !c.Forum:
		return model.ChatRemovals{Clear: true, Delete: true}
	case c.Kind == model.KindGroup:
		return model.ChatRemovals{Clear: !c.Forum, Leave: true}
	case c.Kind == model.KindChannel:
		return model.ChatRemovals{Leave: true}
	}
	return model.ChatRemovals{}
}

// PlanRemoval implements model.ChatRemover: the demo's account created its
// supergroups, one of which goes to Anna when it leaves.
func (s *Store) PlanRemoval(ctx context.Context, chat int64, clear bool) (model.RemovalPlan, error) {
	if err := ctx.Err(); err != nil {
		return model.RemovalPlan{}, err
	}
	c, ok := s.chatOf(chat)
	if !ok {
		return model.RemovalPlan{}, model.ErrChatInaccessible
	}
	plan := model.RemovalPlan{ChatID: chat, Kind: c.Kind, Clear: clear, Bot: c.Kind == model.KindBot, Leave: model.LeavePlan{ChatID: chat}}
	switch {
	case chat == DemoBasicGroup && !clear:
		plan.ForAll, plan.Leave.BasicGroup, plan.Leave.Creator = true, true, true
	case (chat == 8 || chat == DemoForum) && !clear:
		plan.Leave.Creator, plan.ForAll = true, true
	case c.Kind == model.KindUser:
		plan.ForAll = true
	case c.Kind == model.KindGroup && chat%2 != 0:
		plan.ForAll = true
		plan.Leave.Creator, plan.Leave.SuccessorID, plan.Leave.SuccessorName = true, 2, "Анна Смирнова"
	}
	return plan, nil
}

// RemoveChat implements model.ChatRemover in memory.
func (s *Store) RemoveChat(ctx context.Context, plan model.RemovalPlan, choice model.RemovalChoice) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	chat := plan.ChatID
	if plan.Bot && choice.Block {
		if err := s.SetBlocked(ctx, chat, true); err != nil {
			return err
		}
	}
	s.History(chat)
	s.mu.Lock()
	h := s.histories[chat]
	// What came while a clearing could be undone stays.
	h.Messages = slices.DeleteFunc(slices.Clone(h.Messages), func(m model.Message) bool {
		return plan.UpTo == 0 || m.Key.MessageID <= plan.UpTo
	})
	h.HasOlder, h.HasNewer = false, false
	h.Revision++
	s.histories[chat] = h
	s.setLast(chat, h.Messages)
	chats := slices.Clone(s.chats)
	for i := range chats {
		if chats[i].ID == chat {
			chats[i].Unread, chats[i].UnreadMentions, chats[i].UnreadReactions = 0, 0, 0
		}
	}
	if !plan.Clear {
		chats = model.Renumbered(slices.DeleteFunc(chats, func(c model.Chat) bool { return c.ID == chat }))
	}
	s.chats = chats
	delete(s.marked, chat)
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

var _ model.ChatRemover = (*Store)(nil)
