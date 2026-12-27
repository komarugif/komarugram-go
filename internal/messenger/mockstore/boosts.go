// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"strconv"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.BoostStore = (*Store)(nil)

// demoBoosts are the boosts of the demo's chats and those of the account.
type demoBoosts struct {
	chats map[int64]*model.BoostStatus
	slots []model.BoostSlot
}

// demoBoostStep is how many boosts each level takes.
const demoBoostStep = 15

func (s *Store) demoChat(id int64) model.Chat {
	for _, c := range s.chats {
		if c.ID == id {
			return c
		}
	}
	return model.Chat{}
}

// boosted is the state of boosts, made when first asked for. The caller holds
// the lock.
func (s *Store) boosted() *demoBoosts {
	if s.boosts != nil {
		return s.boosts
	}
	day := 24 * time.Hour
	slot := func(id int, chat int64, wait time.Duration) model.BoostSlot {
		b := model.BoostSlot{ID: id, Chat: s.demoChat(chat), Expires: s.created.Add(time.Duration(20+id) * day)}
		if wait > 0 {
			b.Cooldown = s.created.Add(wait)
		}
		return b
	}
	s.boosts = &demoBoosts{
		chats: map[int64]*model.BoostStatus{},
		slots: []model.BoostSlot{slot(1, 0, 0), slot(2, 7, 0), slot(3, 13, 0), slot(4, 7, 0), slot(5, 10, 23*time.Hour+15*time.Minute)},
	}
	for id, c := range map[int64]model.BoostCounters{
		8: {Level: 6, Boosts: 101, This: 90, Next: 105}, 3: {Next: demoBoostStep},
	} {
		s.boosts.chats[id] = &model.BoostStatus{BoostCounters: c}
	}
	return s.boosts
}

func (s *Store) BoostOffered(chat int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.demoChat(chat)
	return c.Kind == model.KindChannel || c.Kind == model.KindGroup
}

func (s *Store) BoostsAvailable(chat int64) bool { return s.StatsAvailable(chat) }

func (s *Store) BoostStatus(ctx context.Context, chat int64) (model.BoostStatus, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	c := s.demoChat(chat)
	b := s.boosted()
	status := b.chats[chat]
	if status == nil {
		status = &model.BoostStatus{BoostCounters: model.BoostCounters{Level: 2, Boosts: 37, This: 30, Next: 45}}
		b.chats[chat] = status
	}
	out := *status
	out.PerGift = 3
	out.Link = "https://t.me/boost?c=" + strconv.FormatInt(chat, 10)
	if c.Kind == model.KindChannel {
		out.Link = "https://t.me/boost/materialdesign"
	}
	for _, slot := range b.slots {
		if slot.Chat.ID == chat {
			out.Mine++
		}
	}
	if s.StatsAvailable(chat) {
		out.Members = max(c.Members, 1)
		out.Premium = c.Members * 12 / 100
		if chat == 8 {
			out.Prepaid = []model.PrepaidGiveaway{
				{ID: 1, Months: 3, Winners: 5, Boosts: 20, Date: s.created},
				{ID: 2, Stars: 1000, Winners: 2, Boosts: 6, Date: s.created},
			}
		}
	}
	return out, ctx.Err()
}

func (s *Store) BoostFeatures(ctx context.Context, chat int64) (model.BoostFeatures, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	group := s.demoChat(chat).Kind == model.KindGroup
	f := model.BoostFeatures{Group: group, BoostLevels: model.DefaultBoostLevels(group), Wallpapers: 8, ProfileColors: map[int]int{5: 8, 7: 8}}
	if !group {
		f.NameColors, f.LinkStyles = map[int]int{1: 7}, map[int]int{1: 7, 2: 7, 3: 7}
	}
	return f, ctx.Err()
}

func (s *Store) MyBoosts(ctx context.Context, chat int64) (model.MyBoosts, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := model.MyBoosts{Premium: true}
	for _, slot := range s.boosted().slots {
		switch {
		case slot.Chat.ID == 0 && slot.Wait(time.Now()) == 0:
			out.Free = append(out.Free, slot.ID)
		case slot.Chat.ID == chat:
			out.Here = append(out.Here, slot.ID)
		default:
			out.Other = append(out.Other, slot)
		}
	}
	return out, ctx.Err()
}

func (s *Store) ApplyBoosts(ctx context.Context, chat int64, slots []int) error {
	if _, err := s.BoostStatus(ctx, chat); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b := s.boosted()
	for i := range b.slots {
		slot := &b.slots[i]
		if !slices.Contains(slots, slot.ID) || slot.Chat.ID == chat {
			continue
		}
		if from := b.chats[slot.Chat.ID]; from != nil {
			from.Boosts--
		}
		slot.Chat = s.demoChat(chat)
		slot.Cooldown = time.Now().Add(24 * time.Hour)
		to := b.chats[chat]
		if to.Boosts++; to.Boosts >= to.Next {
			to.Level++
			to.This, to.Next = to.Next, to.Next+demoBoostStep
		}
	}
	return nil
}

func (s *Store) Boosters(ctx context.Context, chat int64, gifts bool, offset string) (out model.BoostPage, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	names := []string{"Дмитрий Козлов", "Анна Смирнова", "Екатерина", "Игорь Лебедев", "Мария Орлова", "Павел Соколов", "Ольга Зайцева", "Никита Фролов"}
	total := 34
	if chat == 3 {
		// Nobody boosts the group: its page has no list.
		return out, ctx.Err()
	}
	if gifts {
		total = 6
	}
	from, _ := strconv.Atoi(offset)
	to := min(total, from+10)
	for i := from; i < to; i++ {
		b := model.Boost{
			ID: strconv.Itoa(i), Date: s.created.AddDate(0, 0, -i), Expires: s.created.AddDate(0, 0, 30+3*i), Multiplier: 1,
			User: model.Chat{ID: 9100 + int64(i%len(names)), Kind: model.KindUser, Title: names[i%len(names)]},
		}
		switch {
		case gifts && i == 1:
			b.User, b.Giveaway, b.Multiplier = model.Chat{}, true, 4
		case gifts && i == 2:
			b.User, b.Giveaway, b.Stars, b.Multiplier = model.Chat{}, true, 500, 3
		case gifts && i == 3:
			b.User, b.Giveaway, b.Unclaimed = model.Chat{}, true, true
		case gifts || i == 1:
			b.Gift, b.Multiplier = true, 3
		case i == 2:
			b.User = s.myself()
		case i == 4:
			b.Giveaway = true
		}
		out.Boosts = append(out.Boosts, b)
	}
	out.Total = total
	if to < total {
		out.Next = strconv.Itoa(to)
	}
	return out, ctx.Err()
}
