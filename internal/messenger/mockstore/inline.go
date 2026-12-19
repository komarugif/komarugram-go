// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"slices"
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
var demoInlineBot = model.InlineBot{Name: "Демо-бот", ID: DemoInlineBot, Username: "demo_bot", Placeholder: "Поиск…"}

var demoGalleryBot = model.InlineBot{Name: "Галерея", ID: 900103, Username: "gallery_bot", Placeholder: "Поиск медиа…"}

var demoSwitchBot = model.InlineBot{Name: "Погодный бот", ID: DemoWeatherBot, Username: "weather_bot", Placeholder: "Город…"}

var demoEmptyBot = model.InlineBot{Name: "Пустой ответ", ID: 900102, Username: "empty_bot", Placeholder: "Поиск…"}

// demoSaveBot is the demo's track downloader, @komarusavebot, the bot a
// track link pasted alone into the field asks.
var demoSaveBot = model.InlineBot{Name: "Трек-бот", ID: 900104, Username: "komarusavebot", Placeholder: "Ссылка или название…"}

func (s *Store) InlineBot(ctx context.Context, chat int64, username string) (model.InlineBot, error) {
	if err := ctx.Err(); err != nil {
		return model.InlineBot{}, err
	}
	for _, bot := range []model.InlineBot{demoInlineBot, demoGalleryBot, demoSwitchBot, demoEmptyBot, demoSaveBot} {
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
	if q.Bot == demoSaveBot.ID {
		// The save bot answers a link, as the client asks for one pasted
		// into the field, or a name typed after it, with a row whose
		// click sends the track, as the real bot's article row does.
		a.Results = []model.InlineResult{{
			Kind:        model.InlineArticle,
			ID:          "track",
			Title:       "Ночной трамвай",
			Description: q.Query,
			Thumb:       demoPhoto(1),
			Message:     model.Message{Text: "Ночной трамвай"},
		}}
		return a, nil
	}
	if q.Bot == DemoWeatherBot {
		if q.Query == "app" {
			a.Switch = &model.InlineSwitch{Text: "Открыть Mini App", URL: DemoMiniAppURL}
		} else {
			a.Switch = &model.InlineSwitch{Text: "Настроить прогноз в боте", StartParam: "forecast"}
			a.Results = []model.InlineResult{{ID: "weather", Title: "Прогноз погоды", Description: q.Query, Message: model.Message{Text: "Прогноз " + q.Query + " · +18 °C"}}}
		}
		return a, nil
	}
	a.Gallery = q.Bot == demoGalleryBot.ID
	if q.Bot != DemoInlineBot && !a.Gallery {
		return model.InlineAnswer{}, model.ErrNotInlineBot
	}
	if q.Bot == DemoInlineBot && q.Query == "links" {
		// Like @vid, the first row sends a URL as text and has only a poster.
		a.Results = []model.InlineResult{
			{ID: "video-link", Kind: model.InlineVideo, Title: "Закат над озером", Thumb: demoPhoto(1), Message: model.Message{Text: "https://example.com/video"}},
			{ID: "article-link", Kind: model.InlineArticle, Title: "Горные маршруты", URL: "https://example.com/trails", Thumb: demoPhoto(2), Message: model.Message{Text: "https://example.com/trails"}},
		}
		return a, nil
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
	if q.Bot == DemoInlineBot && q.Query == "audio" {
		if q.Offset == "" {
			a.Next = "more"
			add(model.InlineAudio, "voice", "Голосовое сообщение")
			add(model.InlineAudio, "music", "Ночной трамвай")
			add(model.InlineFile, "voice", "Запись репетиции")
			a.Results[2].ID = "rehearsal"
		} else {
			a.QueryID = 2
			add(model.InlineAudio, "music", "Утренний рейс")
			song := *a.Results[0].Content
			song.Thumbnail, song.Title = nil, a.Results[0].Title
			a.Results[0].Content, a.Results[0].Message.Media, a.Results[0].Thumb = &song, &song, nil
			add(model.InlineAudio, "voice", "После концерта")
			a.Results[0].ID, a.Results[1].ID = "morning", "concert"
		}
		return a, nil
	}
	if q.Bot == DemoInlineBot && q.Query == "round" {
		add(model.InlineVideo, "round", "Видеосообщение")
		return a, nil
	}
	if q.Bot == DemoInlineBot && q.Query == "rounds" {
		start := 1
		if q.Offset == "" {
			a.Next = "more"
			for _, name := range []string{"trails", "lakes"} {
				url := "https://example.com/" + name
				a.Results = append(a.Results, model.InlineResult{ID: name, Kind: model.InlineArticle, Title: name, URL: url, Thumb: demoPhoto(1), Message: model.Message{Text: url}})
			}
		} else {
			start, a.QueryID = 8, 2
		}
		for i := start; i < start+7; i++ {
			add(model.InlineVideo, "round", "Кружок "+strconv.Itoa(i))
			r := &a.Results[len(a.Results)-1]
			if i == 3 {
				r.Description = "Закат над озером"
			}
			content := *r.Content
			content.Thumbnail = &demoPhoto(i).Variants[0]
			r.ID, r.Content, r.Thumb, r.Message.Media = strconv.Itoa(i), &content, content.Thumbnail, &content
		}
		return a, nil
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

func (s *Store) StartInlineBot(ctx context.Context, bot int64, param string) (model.Chat, error) {
	if bot == DemoWeatherBot && param == "forecast" {
		for _, chat := range s.Chats() {
			if chat.ID == bot {
				return chat, s.Send(ctx, bot, model.OutgoingMessage{Text: "/start " + param, RandomID: time.Now().UnixNano()})
			}
		}
	}
	return model.Chat{}, model.ErrNotInlineBot
}

func (s *Store) PreparedInlineMessage(ctx context.Context, bot int64, id string) (model.PreparedInline, error) {
	if err := ctx.Err(); err != nil {
		return model.PreparedInline{}, err
	}
	if id != "forecast" || bot != DemoWeatherBot {
		return model.PreparedInline{}, model.ErrInlineExpired
	}
	m := model.Message{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "demo/photo", MIMEType: "image/png", Width: 640, Height: 360}, Text: "Москва · +18 °C, без осадков"}
	choice := &model.InlineChoice{Bot: bot, BotName: demoSwitchBot.Username, QueryID: 44, ResultID: "forecast", Prepared: true, Shown: &m}
	return model.PreparedInline{Choice: choice, Peers: model.InlinePM | model.InlineChat | model.InlineMegagroup}, nil
}

func (s *Store) RecentInlineBots() []model.InlineBot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.recentInline)
}

func (s *Store) RemoveRecentInlineBot(ctx context.Context, id int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.recentInline = slices.DeleteFunc(s.recentInline, func(b model.InlineBot) bool { return b.ID == id })
	return nil
}

func (s *Store) bumpInlineLocked(id int64) {
	for _, bot := range []model.InlineBot{demoInlineBot, demoGalleryBot, demoSwitchBot} {
		if bot.ID == id {
			s.recentInline = slices.DeleteFunc(s.recentInline, func(b model.InlineBot) bool { return b.ID == id })
			s.recentInline = slices.Insert(s.recentInline, 0, bot)
			break
		}
	}
}
