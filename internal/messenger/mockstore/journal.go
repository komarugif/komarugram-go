// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"time"

	"komarugram/internal/messenger/model"
)

func (s *Store) SetJournal(bool, int) {}

func (s *Store) JournalRevision(int64) uint64 { return 1 }

func (s *Store) AdminRevision(int64) uint64 { return 1 }

func (s *Store) AdminLogAvailable(chat int64) bool {
	return chat == 3 || chat == 8 || chat == DemoForum || chat == DemoUpgradedGroup || chat == DemoLargeGroup || chat == DemoGigaAdmin
}

func (s *Store) journalMessage(chat int64, id model.MessageID, text string, ago time.Duration) *model.Message {
	m := &model.Message{Key: model.MessageKey{ChatID: chat, MessageID: id}, Date: s.created.Add(-ago), Text: text, SenderName: "Игорь", SenderID: 9, Kind: model.MessageText}
	if chat == 2 {
		m.SenderName = "Анна Смирнова"
		m.SenderID = 2
	}
	m.ContentRevision = model.Revision(*m)
	return m
}

func (s *Store) Journal(ctx context.Context, q model.JournalQuery) ([]model.JournalEvent, error) {
	var out []model.JournalEvent
	chats := s.Chats()
	add := func(e model.JournalEvent) {
		if !q.Before.Includes(e) || q.ChatID != 0 && e.ChatID != q.ChatID || len(q.Kinds) > 0 && !slices.Contains(q.Kinds, e.Kind) {
			return
		}
		for _, c := range chats {
			if c.ID == e.ChatID {
				e.Name, e.ChatKind = c.Title, c.Kind
				break
			}
		}
		out = append(out, e)
	}
	ago := func(m int) time.Time { return s.created.Add(-time.Duration(m) * time.Minute) }
	// One person comes and goes, then another, then the first again.
	add(model.JournalEvent{ID: 13, Kind: model.JournalOnline, At: ago(1).Add(20 * time.Second), ChatID: 2})
	add(model.JournalEvent{ID: 12, Kind: model.JournalOnline, At: ago(10), Until: ago(2).Add(11 * time.Second), ChatID: 2})
	add(model.JournalEvent{ID: 11, Kind: model.JournalOnline, At: ago(16).Add(4 * time.Second), Until: ago(15).Add(-9 * time.Second), ChatID: 2})
	for _, chat := range []int64{3, 7} {
		if q.ChatID == chat || chat == 3 {
			add(model.JournalEvent{ID: 7, Kind: model.JournalMention, At: ago(17), ChatID: chat, Message: s.journalMessage(chat, 1, "@purple глянь сборку", 17*time.Minute)})
		}
	}
	add(model.JournalEvent{ID: 10, Kind: model.JournalOnline, At: ago(20).Add(7 * time.Second), Until: ago(19), ChatID: 9})
	add(model.JournalEvent{ID: 9, Kind: model.JournalOnline, At: ago(23), Until: ago(23), ChatID: 9})
	add(model.JournalEvent{ID: 8, Kind: model.JournalOnline, At: ago(30), Until: ago(26).Add(31 * time.Second), ChatID: 2})
	if q.Edits && q.ChatID != 0 {
		before := s.journalMessage(q.ChatID, 2, "Встречаемся в пятницу", 50*time.Minute)
		after := s.journalMessage(q.ChatID, 2, "Встречаемся в четверг", 50*time.Minute)
		after.EditedAt = ago(40)
		add(model.JournalEvent{ID: -1, Kind: model.JournalEdit, At: ago(40), ChatID: q.ChatID, Message: after, Before: before})
	}
	add(model.JournalEvent{ID: 6, Kind: model.JournalChatNew, At: ago(60), ChatID: 9})
	add(model.JournalEvent{ID: 5, Kind: model.JournalChatDeleted, At: ago(1450), ChatID: 101, Name: "Павел Орлов"})
	add(model.JournalEvent{ID: 4, Kind: model.JournalChatCleared, At: ago(1480), ChatID: 5, Own: true})
	add(model.JournalEvent{ID: 3, Kind: model.JournalOnline, At: ago(1500), Until: ago(1500), ChatID: 2})
	return out, ctx.Err()
}

func (s *Store) AdminLog(ctx context.Context, q model.AdminQuery) ([]model.AdminEvent, error) {
	var out []model.AdminEvent
	add := func(id int64, kind model.AdminKind, action string, before, after *model.Message) {
		if q.MaxID != 0 && id >= q.MaxID || id <= q.MinID || len(q.Kinds) > 0 && !slices.Contains(q.Kinds, kind) {
			return
		}
		out = append(out, model.AdminEvent{ID: id, ChatID: q.ChatID, Kind: kind, Actor: "Анна", Target: "Игорь", Action: action, At: s.created.Add(time.Duration(id-10) * 5 * time.Minute), Before: before, After: after})
	}
	msg := func(id model.MessageID, text string) *model.Message {
		return s.journalMessage(q.ChatID, id, text, time.Hour)
	}
	add(6, model.AdminDelete, "delete", msg(3, "Всем привет, сборка упала"), nil)
	next := msg(2, "Релиз в четверг")
	next.EditedAt = s.created.Add(-25 * time.Minute)
	add(5, model.AdminEdit, "edit", msg(2, "Релиз в пятницу"), next)
	add(4, model.AdminPromote, "promote", nil, nil)
	a, b := msg(4, ""), msg(5, "")
	a.Kind, b.Kind, a.Media, b.Media = model.MessagePhoto, model.MessagePhoto, demoPhoto(1), demoPhoto(2)
	for _, m := range []*model.Message{a, b} {
		photo := *m.Media
		photo.Width, photo.Height = 500, 245
		m.Media = &photo
	}
	a.Attachments = []model.Message{*a, *b}
	add(3, model.AdminDelete, "delete", a, nil)
	add(2, model.AdminJoin, "join", nil, nil)
	return out, ctx.Err()
}
