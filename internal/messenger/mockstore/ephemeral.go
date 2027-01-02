// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

const DemoEphemeral int64 = 1100004

// AddEphemeral creates an opt-in group. The public history and its preview
// stay unchanged while the bot updates a private answer.
func (s *Store) AddEphemeral() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.histories[DemoEphemeral]; ok {
		return
	}
	if s.histories == nil {
		s.histories = make(map[int64]model.History)
	}
	s.chats = append(slices.Clone(s.chats), model.Chat{ID: DemoEphemeral, Kind: model.KindGroup, Title: "Велоклуб", Members: 48})
	h := model.History{Revision: 1}
	for i, text := range []string{"В субботу едем вдоль реки. Сбор у моста в 10:00.", "Кто уже записался, проверьте своё место командой /ticket."} {
		h.Messages = append(h.Messages, model.Message{Key: model.MessageKey{AccountID: "demo", ChatID: DemoEphemeral, MessageID: model.MessageID(i + 1)}, Date: s.created.Add(time.Duration(i-4) * time.Minute), SenderID: 2, SenderName: "Анна Смирнова", Text: text, ContentRevision: 1})
	}
	s.histories[DemoEphemeral] = h
	s.setLast(DemoEphemeral, h.Messages)
	model.SortChats(s.chats)
	s.appendPrivate(model.OutgoingMessage{Text: "/ticket"}, s.created.Add(-time.Minute))
}

func (s *Store) PrivateCommand(chat int64, text string) (private, known bool) {
	return demoPrivateCommand(chat, text), true
}

func demoPrivateCommand(chat int64, text string) bool {
	if chat != DemoEphemeral {
		return false
	}
	cmd, user := model.ParseBotCommand(text)
	return strings.EqualFold(cmd, "ticket") && (user == "" || strings.EqualFold(user, "ridebot"))
}

func (s *Store) sendPrivate(out model.OutgoingMessage) error {
	if !out.Schedule.IsZero() || out.Files != nil || out.Item != nil || out.Path != "" || out.Inline != nil || out.Story != nil || len(out.Tasks) > 0 {
		return model.ErrEphemeralUnsupported
	}
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	if out.ReplyTo < 0 && !slices.ContainsFunc(s.privateRows, func(m model.Message) bool { return m.Key.MessageID == out.ReplyTo && !m.Outgoing }) {
		return model.ErrEphemeralGone
	}
	s.appendPrivate(out, time.Now())
	return nil
}

func (s *Store) appendPrivate(out model.OutgoingMessage, now time.Time) {
	const bot = "Велобот"
	s.privateSeq--
	key := model.MessageKey{AccountID: "demo", ChatID: DemoEphemeral, MessageID: s.privateSeq}
	sent := model.Message{Key: key, SenderID: s.me.ID, Outgoing: true, Text: out.Text, Entities: out.Entities, ReplyToMessageID: out.ReplyTo, Date: now, ContentRevision: 1, Ephemeral: &model.Ephemeral{Receiver: bot}}
	s.privateSeq--
	key.MessageID = s.privateSeq
	answer := model.Message{Key: key, SenderID: DemoWeatherBot, SenderName: bot, Text: "Вы записаны на субботу. Ваш номер — 17.", ReplyToMessageID: sent.Key.MessageID, Date: now, ContentRevision: 1, Ephemeral: &model.Ephemeral{CanReply: true}, Buttons: [][]model.MessageButton{{{Text: "Проверить место", Kind: "callback", Data: []byte("check")}}}}
	s.privateRows = append(s.privateRows, sent, answer)
	s.bumpPrivate()
}

func (s *Store) bumpPrivate() {
	h := s.histories[DemoEphemeral]
	h.Revision++
	s.histories[DemoEphemeral] = h
}

func (s *Store) refreshPrivate(key model.MessageKey) (model.BotAnswer, error) {
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, m := range s.privateRows {
		if m.Key == key && !m.Outgoing {
			m.Text = "Место № 17 подтверждено. До встречи у моста!"
			m.Buttons = nil
			m.ContentRevision++
			s.privateRows[i] = m
			s.bumpPrivate()
			return model.BotAnswer{Text: "Место подтверждено"}, nil
		}
	}
	return model.BotAnswer{}, model.ErrEphemeralGone
}

func (s *Store) ReportEphemeral(ctx context.Context, key model.MessageKey, option []byte, comment string) (model.EphemeralReport, error) {
	if err := ctx.Err(); err != nil {
		return model.EphemeralReport{}, err
	}
	if key.ChatID != DemoEphemeral {
		return model.EphemeralReport{}, model.ErrEphemeralGone
	}
	switch string(option) {
	case "":
		return model.EphemeralReport{Title: "Выберите причину", Options: []model.EphemeralOption{{Text: "Спам", Code: []byte("spam")}, {Text: "Другое", Code: []byte("other")}}}, nil
	case "spam", "other":
		return model.EphemeralReport{Comment: []byte("confirm"), Optional: true}, nil
	default:
		return model.EphemeralReport{Reported: true}, nil
	}
}

func (s *Store) deletePrivate(id model.MessageID) error {
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.privateRows = slices.DeleteFunc(s.privateRows, func(m model.Message) bool { return m.Key.MessageID == id })
	s.bumpPrivate()
	return nil
}
