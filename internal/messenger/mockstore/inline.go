// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.InlineBotSource = (*Store)(nil)

// DemoInlineBot is the demo's bot of inline mode, @demo_bot: it is no chat
// of the list, as most bots one asks inline are not.
const DemoInlineBot = 900100

// demoGIFSearchBot is the bot of the demo's GIF search, @gif as Telegram's.
const demoGIFSearchBot = 900101

// demoInlineBot is DemoInlineBot as InlineBot finds it.
var demoInlineBot = model.InlineBot{ID: DemoInlineBot, Username: "demo_bot", Placeholder: "Поиск…"}

var demoEmptyBot = model.InlineBot{ID: 900102, Username: "empty_bot", Placeholder: "Ничего не найдено"}

func (s *Store) InlineBot(ctx context.Context, chat int64, username string) (model.InlineBot, error) {
	if err := ctx.Err(); err != nil {
		return model.InlineBot{}, err
	}
	if strings.EqualFold(strings.TrimPrefix(username, "@"), demoInlineBot.Username) {
		return demoInlineBot, nil
	}
	if strings.EqualFold(strings.TrimPrefix(username, "@"), demoEmptyBot.Username) {
		return demoEmptyBot, nil
	}
	return model.InlineBot{}, model.ErrNotInlineBot
}

// The demo reuses its history's media and cards, without their sender,
// message id or date. Each page has its own query id as on Telegram.
func (s *Store) InlineResults(ctx context.Context, q model.InlineQuery) (model.InlineAnswer, error) {
	if err := ctx.Err(); err != nil {
		return model.InlineAnswer{}, err
	}
	a := model.InlineAnswer{QueryID: 1, Bot: q.Bot, Until: time.Now().Add(time.Minute)}
	if q.Bot == demoEmptyBot.ID {
		return a, nil
	}
	if q.Bot != DemoInlineBot {
		return model.InlineAnswer{}, model.ErrNotInlineBot
	}
	history := s.History(LandmarkChat)
	add := func(kind model.InlineResultKind, name, title string) {
		r := model.InlineResult{Kind: kind, ID: name, Title: title}
		for _, m := range history.Messages {
			if !landmarks[name](m) {
				continue
			}
			r.Message = model.Message{Kind: m.Kind, Media: m.Media, Place: m.Place, Contact: m.Contact}
			r.Content, r.ContentKind = m.Media, m.Kind
			if m.Media != nil {
				r.Thumb = m.Media.Thumbnail
			}
			break
		}
		a.Results = append(a.Results, r)
	}
	switch q.Offset {
	case "":
		a.Next = "more"
		text := "Как работают инлайн-боты"
		if q.Query != "" {
			text = "Ответ на запрос «" + q.Query + "»"
		}
		a.Results = []model.InlineResult{{ID: "article", Title: "Telegram API", Description: text, URL: "https://core.telegram.org/api/bots/inline", Message: model.Message{Text: text}}}
		add(model.InlinePhoto, "photo", "Фотография")
		add(model.InlineGIF, "gif", "GIF")
		add(model.InlineVideo, "video", "Видео")
		add(model.InlineSticker, "sticker", "Стикер")
		add(model.InlineAudio, "music", "Ночной трамвай")
		add(model.InlineAudio, "voice", "Голосовое сообщение")
		add(model.InlineFile, "file", "")
	case "more":
		a.QueryID = 2
		add(model.InlineContact, "contact", "")
		add(model.InlineGeo, "location", "")
		add(model.InlineVenue, "venue", "")
		a.Results = append(a.Results, model.InlineResult{ID: "game", Kind: model.InlineGame, Title: "Игра"}, model.InlineResult{ID: "invoice", Invoice: true, Title: "Счёт"}, model.InlineResult{ID: "widget", Kind: model.InlineWidget, Title: "Виджет"})
	}
	return a, nil
}
