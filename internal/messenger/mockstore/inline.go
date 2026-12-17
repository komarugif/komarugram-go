// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"strconv"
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

var demoGalleryBot = model.InlineBot{ID: 900103, Username: "gallery_bot", Placeholder: "Поиск медиа…"}

var demoEmptyBot = model.InlineBot{ID: 900102, Username: "empty_bot", Placeholder: "Ничего не найдено"}

func (s *Store) InlineBot(ctx context.Context, chat int64, username string) (model.InlineBot, error) {
	if err := ctx.Err(); err != nil {
		return model.InlineBot{}, err
	}
	for _, bot := range []model.InlineBot{demoInlineBot, demoGalleryBot, demoEmptyBot} {
		if strings.EqualFold(strings.TrimPrefix(username, "@"), bot.Username) {
			return bot, nil
		}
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
	a.Gallery = q.Bot == demoGalleryBot.ID
	if q.Bot != DemoInlineBot && !a.Gallery {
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
		if kind == model.InlineGIF {
			r.DocumentID = 1
		}
		a.Results = append(a.Results, r)
	}
	if a.Gallery {
		switch q.Offset {
		case "":
			a.Next = "more"
		case "more":
			a.QueryID = 2
		default:
			return a, nil
		}
		add(model.InlinePhoto, "photo", "Фотография")
		add(model.InlineGIF, "gif", "GIF")
		add(model.InlineSticker, "sticker", "Стикер")
		add(model.InlineVideo, "video", "Видео")
		add(model.InlineSticker, "video-sticker", "Видеостикер")
		gif := demoGIF("demo/gif", 240).Media
		a.Results = append(a.Results, model.InlineResult{Kind: model.InlineGIF, Title: "Анимация", Content: gif.Media, ContentKind: gif.Kind, DocumentID: 2, Message: gif})
		add(model.InlineAudio, "music", "Ночной трамвай")
		if q.Offset == "" {
			add(model.InlinePhoto, "photo", "Закат")
			add(model.InlineSticker, "sticker", "Стикер")
			add(model.InlinePhoto, "photo", "Градиент")
			add(model.InlineVideo, "video", "Видео")
			add(model.InlineAudio, "music", "Ночной трамвай")
			add(model.InlineGIF, "gif", "GIF")
			add(model.InlinePhoto, "photo", "Рассвет")
			add(model.InlineSticker, "video-sticker", "Видеостикер")
			add(model.InlineSticker, "sticker", "Стикер")
		} else {
			add(model.InlinePhoto, "photo", "Пейзаж")
		}
		for i := range a.Results {
			a.Results[i].ID = q.Offset + strconv.Itoa(i)
		}
		return a, nil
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
