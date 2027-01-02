package mockstore

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf16"

	"komarugram/internal/messenger/model"
)

func (s *Store) OpenChat(id int64) {}
func (s *Store) LoadOlder(int64)   {}
func (s *Store) LoadNewer(int64)   {}
func (s *Store) Viewport(id int64) (model.Viewport, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.views[id]
	return v, ok
}
func (s *Store) SaveView(v model.Viewport, ls []model.MessageLayout) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.views == nil {
		s.views = map[int64]model.Viewport{}
	}
	s.views[v.ChatID] = v
}

// KeepLayouts implements model.LayoutKeeper: the demo keeps the views alone.
func (s *Store) KeepLayouts(plain bool) (changed, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.plainViews == plain {
		return false, true
	}
	s.plainViews = plain
	clear(s.views)
	return true, true
}

// Reveal implements model.MessageRevealer: the whole history is there, and
// only its viewport starts at the message.
func (s *Store) Reveal(chat int64, id model.MessageID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.views == nil {
		s.views = map[int64]model.Viewport{}
	}
	s.views[chat] = model.Viewport{AccountID: "demo", ChatID: chat, AnchorMessageID: id, UpdatedAt: time.Now()}
}
func (s *Store) Layouts(int64, model.RenderEnvironment) []model.MessageLayout { return nil }
func (s *Store) History(chat int64) model.History {
	if h, ok := s.pinnedHistory(chat); ok {
		return h
	}
	h := s.history(chat)
	s.withheld.History(chat, &h)
	return h
}

// demoHistoryStart is when the demo's chats begin.
var demoHistoryStart = time.Date(2026, 9, 18, 12, 0, 0, 0, time.Local)

// history is the history of chat with what is withheld.
func (s *Store) history(chat int64) model.History {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.histories[chat]; ok {
		return h
	}
	if chat == DemoNotesBot && s.isBot(chat) {
		// A bot nobody has written to: its chat is empty, and starts with
		// the Start button.
		h := model.History{Revision: 1}
		if s.histories == nil {
			s.histories = map[int64]model.History{}
		}
		s.histories[chat] = h
		return h
	}
	start := demoHistoryStart
	messages := make([]model.Message, 0, 328)
	for i := 1; i <= 320; i++ {
		m := model.Message{Key: model.MessageKey{AccountID: "demo", ChatID: chat, MessageID: model.MessageID(i)}, Date: start.Add(time.Duration(i/80)*24*time.Hour + time.Duration(i)*time.Minute), SenderID: 42, SenderName: "Анна", SenderBoosts: demoSenderBoosts(chat, i), Text: fmt.Sprintf("Сообщение %d. История сохраняет положение при переключении чатов. 👋", i), ContentRevision: 1, Outgoing: i%4 == 0}
		if i%7 == 0 {
			m.Text = strings.Repeat("Длинный абзац для проверки переноса строк и прокрутки. ", 5)
		}
		if i%10 == 0 {
			m.Reactions = []model.Reaction{{Emoji: "❤", Count: 3}, {Emoji: "👍", Count: 1, Chosen: i%20 == 0}}
		}
		if i%35 == 0 {
			n := i / 35
			m.Kind, m.Media, m.Text = model.MessagePhoto, demoPhoto(n), fmt.Sprintf("Фото %d — откройте, чтобы листать все фото чата", n)
		}
		if i%45 == 22 {
			// GIFs between the photos, which the viewer goes through apart.
			m.Kind, m.Media, m.Text = model.MessageGIF, &model.MessageMedia{ID: "demo/gif", MIMEType: "image/gif", Width: 240, Height: 140, Duration: 1440 * time.Millisecond}, fmt.Sprintf("GIF %d — откройте, чтобы листать все GIF чата", i/45+1)
		}
		messages = append(messages, m)
	}
	add := func(text string, kind model.MessageKind, media *model.MessageMedia, entities []model.Entity, buttons [][]model.MessageButton) {
		messages = append(messages, model.Message{Key: model.MessageKey{AccountID: "demo", ChatID: chat, MessageID: model.MessageID(len(messages) + 1)}, Date: start.Add(4*24*time.Hour + time.Duration(len(messages))*time.Minute), SenderID: 42, SenderName: "Демонстрация", SenderBoosts: demoSenderBoosts(chat, 0), Text: text, Kind: kind, Media: media, Entities: entities, Buttons: buttons, ContentRevision: 1})
	}

	// Edited once: its first words are in its edits history.
	add(demoRichText, model.MessageText, nil, demoEntities(demoRichText, [][2]string{{"bold", "Жирный"}, {"italic", "курсив"}, {"code", "код"}, {"spoiler", "спойлер"}, {"url", "Telegram"}}), nil)
	messages[len(messages)-1].EditedAt = messages[len(messages)-1].Date.Add(3 * time.Minute)
	messages[len(messages)-1].WebPage = &model.WebPreview{URL: "https://telegram.org", Title: "Telegram", Description: "Telegram Messenger", Photo: &model.MessageMedia{ID: "demo/photo", MIMEType: "image/png", Width: 640, Height: 360}}
	// Polls, a quiz and checklists, to vote in and mark.
	for _, poll := range demoPolls() {
		add("", poll.Kind, nil, nil, nil)
		m := &messages[len(messages)-1]
		m.Poll, m.Todo, m.Outgoing = poll.Poll, poll.Todo, poll.Outgoing
	}

	add(demoPhotoCaption, model.MessagePhoto, &model.MessageMedia{ID: "demo/photo", MIMEType: "image/png", Width: 640, Height: 360}, demoEntities(demoPhotoCaption, [][2]string{{"bold", "Изображение"}, {"italic", "кеша"}, {"spoiler", "сюрприз"}, {"emoji", "☀"}}), nil)
	// A GIF, as Telegram keeps them: a silent MP4, assets/video.mp4, 720×1280.
	add("GIF воспроизводится прямо в чате", model.MessageGIF, &model.MessageMedia{ID: "demo/gifv", MIMEType: "video/mp4", Width: 720, Height: 1280, Size: 7789765, Duration: 36 * time.Second, Thumbnail: &model.MessageMedia{ID: "demo/portrait", MIMEType: "image/png", Width: 180, Height: 320}}, nil, nil)
	add("", model.MessageSticker, &model.MessageMedia{ID: "demo/tgs", MIMEType: "application/x-tgsticker", Width: 512, Height: 512, StickerSet: demoSetRef(1)}, nil, nil)
	add("", model.MessageSticker, &model.MessageMedia{ID: "demo/webm", MIMEType: "video/webm", Width: 512, Height: 512, StickerSet: demoSetRef(demoVideoPack)}, nil, nil)
	add("Видео играет в просмотрщике", model.MessageVideo, &model.MessageMedia{ID: "demo/video", MIMEType: "video/mp4", Width: 720, Height: 1280, Size: 7789765, Duration: 36 * time.Second, Thumbnail: &model.MessageMedia{ID: "demo/portrait", MIMEType: "image/png", Width: 180, Height: 320}}, nil, nil)
	// Voice messages: one with the waveform Telegram sends, one without,
	// whose waveform the player works out.
	add("", model.MessageVoice, &model.MessageMedia{ID: "demo/voice", MIMEType: "audio/ogg", Size: int64(len(demoVoice)), Duration: 7 * time.Second, Waveform: demoVoiceWaveform}, nil, nil)
	add("", model.MessageVoice, &model.MessageMedia{ID: "demo/voice-bare", MIMEType: "audio/ogg", Size: int64(len(demoVoice)), Duration: 7 * time.Second}, nil, nil)
	messages[len(messages)-1].MediaUnread = true
	// An MP3 voice message, as some bots send, without a waveform.
	add("", model.MessageVoice, &model.MessageMedia{ID: "demo/voice-mp3", MIMEType: "audio/mpeg", Size: int64(len(demoVoiceMP3)), Duration: 5 * time.Second}, nil, nil)
	// Music, which plays in the client as voice messages do, its button on
	// its cover.
	add("", model.MessageMusic, &model.MessageMedia{ID: "demo/music", MIMEType: "audio/mpeg", Size: int64(len(demoVoiceMP3)), Duration: 5 * time.Second, Title: "Ночной трамвай", Performer: "Демо-оркестр", Thumbnail: &model.MessageMedia{ID: "demo/cover", MIMEType: "image/png", Width: 320, Height: 320}}, nil, nil)
	// An M4A voice message, as one sent from a file; its decoder is fetched.
	add("", model.MessageVoice, &model.MessageMedia{ID: "demo/voice-m4a", MIMEType: "audio/mp4", Size: int64(len(demoVoiceM4A)), Duration: 5 * time.Second}, nil, nil)
	// A video message, assets/video.mp4 with its sound, in a circle: it
	// plays in the chat, after the voice messages, and its decoder is
	// fetched.
	add("", model.MessageRound, &model.MessageMedia{ID: "demo/round", MIMEType: "video/mp4", Width: 720, Height: 1280, Size: 7789765, Duration: 36 * time.Second, Thumbnail: &model.MessageMedia{ID: "demo/portrait", MIMEType: "image/png", Width: 180, Height: 320}}, nil, nil)
	messages[len(messages)-1].MediaUnread = true
	// The same in the other shapes of Telegram 7.6, and in all of them by
	// turns: Telegram offers none to record yet.
	for i, shapes := range demoRoundShapes() {
		add("", model.MessageRound, &model.MessageMedia{ID: "demo/round", MIMEType: "video/mp4", Width: 720, Height: 1280, Size: 7789765, Duration: 36 * time.Second, Thumbnail: &model.MessageMedia{ID: "demo/portrait", MIMEType: "image/png", Width: 180, Height: 320}, RoundShapes: shapes}, nil, nil)
		messages[len(messages)-1].Outgoing = i%2 == 1
	}
	add("Кнопки бота: ссылки и обратные вызовы работают.", model.MessageText, nil, nil, [][]model.MessageButton{{{Text: "Telegram", Kind: "url", URL: "https://telegram.org"}, {Text: "Обновить", Kind: "callback", Data: []byte("refresh")}}})
	messages[len(messages)-1].Buttons = append(messages[len(messages)-1].Buttons, []model.MessageButton{
		{Text: "Искать здесь", Kind: "switch_inline", Switch: &model.InlineQueryButton{SamePeer: true, Query: "пример"}},
		{Text: "Выбрать чат", Kind: "switch_inline", Switch: &model.InlineQueryButton{Query: "пример", Peers: model.InlinePM | model.InlineChat | model.InlineMegagroup}},
	})
	// Sent through an inline bot, as its messages with buttons often are.
	messages[len(messages)-1].ViaBotID, messages[len(messages)-1].ViaBot = DemoInlineBot, demoInlineBot.Username
	// The bot changed its buttons, and the album after it a photo and its
	// caption (MessageEdits).
	messages[len(messages)-1].EditedAt = messages[len(messages)-1].Date.Add(5 * time.Minute)
	for i := 0; i < 3; i++ {
		add("Альбом: несколько вложений в одном сообщении", model.MessagePhoto, demoPhoto(len(demoPhotoSizes)-3+i), nil, nil)
		messages[len(messages)-1].GroupedID = 99
	}
	messages[len(messages)-3].EditedAt = messages[len(messages)-3].Date.Add(8 * time.Minute)
	// Stories in the history: forwarded, one gone, a mention of the
	// account, and a reply to one; the viewer goes through those there.
	for _, story := range s.demoChatStories() {
		add("", model.MessageText, nil, nil, nil)
		m := &messages[len(messages)-1]
		key := m.Key
		*m = story
		m.Key, m.Date, m.ContentRevision = key, start.Add(4*24*time.Hour+time.Duration(len(messages))*time.Minute), 1
	}
	// A lone emoji is drawn large, without a bubble; two stay in one.
	add("🔥", model.MessageText, nil, nil, nil)
	add("❤", model.MessageText, nil, nil, nil)
	messages[len(messages)-1].Outgoing = true
	add("😀😀", model.MessageText, nil, nil, nil)
	add("", model.MessageSticker, &model.MessageMedia{ID: "demo/tgs", MIMEType: "application/x-tgsticker", Width: 512, Height: 512, StickerSet: demoSetRef(1)}, nil, nil)
	messages[len(messages)-1].ReplyToMessageID = messages[len(messages)-2].Key.MessageID
	add("Следующая дата остаётся у верхнего края при прокрутке.", model.MessageText, nil, nil, nil)
	// Service messages: what happened in the chat, worded by the UI.
	service := func(a model.ServiceAction, reply model.MessageID) {
		add("", model.MessageService, nil, nil, nil)
		messages[len(messages)-1].Service = &a
		messages[len(messages)-1].ReplyToMessageID = reply
	}
	service(model.ServiceAction{Kind: model.ServiceAddUser, Peers: []model.ServicePeer{{ID: 7, Name: "Ольга"}, {ID: 8, Name: "Павел"}}}, 0)
	service(model.ServiceAction{Kind: model.ServicePin}, demoPinned[len(demoPinned)-1])
	service(model.ServiceAction{Kind: model.ServiceEditTitle, Title: "Команда разработки"}, 0)
	service(model.ServiceAction{Kind: model.ServiceTTL, Count: 7 * 86400}, 0)
	service(model.ServiceAction{Kind: model.ServicePhoneCall, Count: 754}, 0)
	spoiler := "Спойлер на нескольких строках: " + strings.Repeat("Нажмите здесь — текст откроется волной от места клика. ", 4)
	add(spoiler, model.MessageText, nil, []model.Entity{{Kind: "spoiler", Offset: 0, Length: len(utf16.Encode([]rune(spoiler)))}}, nil)
	add("Выделите часть этого текста и нажмите Ctrl/Cmd+C. Для выборки сообщений проведите по свободному месту рядом с пузырьками. Escape отменяет выделение.", model.MessageText, nil, nil, nil)
	page := RichExample(true)
	summary := page.Summary()
	add(summary.Text, model.MessageText, nil, summary.Entities, nil)
	messages[len(messages)-1].Rich = &page
	add("Статья с мгновенным просмотром: https://telegram.org/blog/instant-view", model.MessageText, nil, []model.Entity{{Kind: "url", Offset: 32, Length: 38, URL: "https://telegram.org/blog/instant-view"}}, nil)
	messages[len(messages)-1].WebPage = &model.WebPreview{URL: "https://telegram.org/blog/instant-view", DisplayURL: "telegram.org/blog/instant-view", Site: "Telegram", Title: "Instant View", Description: "Статьи из интернета открываются мгновенно, прямо в клиенте, даже без подключения.", InstantView: true}
	add("https://www.youtube.com/watch?v=demo", model.MessageText, nil, []model.Entity{{Kind: "url", Offset: 0, Length: 36}}, nil)
	messages[len(messages)-1].WebPage = &model.WebPreview{URL: "https://www.youtube.com/watch?v=demo", Site: "YouTube", Title: "Видео со ссылки", Description: "Telegram хранит видео страницы, и оно играет, как видео сообщения.", VideoKind: model.MessageVideo, Video: &model.MessageMedia{ID: "demo/video", MIMEType: "video/mp4", Width: 720, Height: 1280, Size: 7789765, Duration: 36 * time.Second, Thumbnail: &model.MessageMedia{ID: "demo/portrait", MIMEType: "image/png", Width: 180, Height: 320}}}
	add("", model.MessageFile, &model.MessageMedia{ID: "demo/markdown", FileName: "Пример.md", MIMEType: "text/markdown", Size: int64(len(demoMarkdown))}, nil, nil)
	blocksText, blocksEntities := TextBlocksExample()
	add(blocksText, model.MessageText, nil, blocksEntities, nil)
	entitiesText, entities := EntitiesExample(time.Now())
	add(entitiesText, model.MessageText, nil, entities, nil)
	// Timestamps: in a reply to a video, a voice message, a video message
	// or a GIF they play it from their time, and by a YouTube link they
	// open the video at it.
	replyTo := func(id string) model.MessageID {
		for _, m := range messages {
			if m.Media != nil && m.Media.ID == id {
				return m.Key.MessageID
			}
		}
		return 0
	}
	add("Самое интересное — на 0:12, а потом на 0:30", model.MessageText, nil, nil, nil)
	messages[len(messages)-1].ReplyToMessageID = replyTo("demo/video")
	add("Послушайте с 0:03", model.MessageText, nil, nil, nil)
	messages[len(messages)-1].ReplyToMessageID = replyTo("demo/voice")
	add("В кружке с 0:20 — самое смешное", model.MessageText, nil, nil, nil)
	messages[len(messages)-1].ReplyToMessageID = replyTo("demo/round")
	add("А в GIF — с 0:25", model.MessageText, nil, nil, nil)
	messages[len(messages)-1].ReplyToMessageID = replyTo("demo/gifv")
	add("https://youtu.be/demo — смотрите с 1:23 и с 4:05", model.MessageText, nil, []model.Entity{{Kind: "url", Offset: 0, Length: 21}}, nil)
	messages[len(messages)-1].WebPage = &model.WebPreview{URL: "https://youtu.be/demo", Site: "YouTube", Type: "video", Duration: 300, Title: "Видео на YouTube", Description: "Тайм-коды рядом со ссылкой открывают его с их времени."}
	// Of a chat, not of a channel, whose posts these would not be.
	if !s.isChannel(chat) {
		// Gifts: one received, a limited one sent with words, and a unique
		// one; before the messages that end the history, whose cards would
		// fill the screen a chat opens on.
		sticker := &model.MessageMedia{ID: "demo/tgs", MIMEType: "application/x-tgsticker", Width: 512, Height: 512, StickerSet: demoSetRef(1)}
		gift := func(g model.Gift, stars int64, outgoing bool) {
			add("", model.MessageService, nil, nil, nil)
			m := &messages[len(messages)-1]
			g.Sticker = sticker
			if g.ConvertStars > 0 && !outgoing {
				g.MsgID = int(m.Key.MessageID)
			}
			m.Service, m.Gift, m.Outgoing = &model.ServiceAction{Kind: model.ServiceStarGift, Count: stars}, &g, outgoing
		}
		gift(model.Gift{ID: "1", Title: "Мишка", Stars: 15, ConvertStars: 13, SenderID: 42, SenderName: "Демонстрация"}, 15, false)
		gift(model.Gift{ID: "2", Title: "Ракета", Stars: 50, ConvertStars: 40, Total: 10000, Issued: 4210, Message: &model.RichText{Text: "С днём рождения! 🎉"}}, 50, true)
		gift(model.Gift{ID: "3", Title: "Плюшевый мишка", Slug: "PlushPepe-42", Number: 42, Unique: true, Issued: 3000, Total: 5000,
			Model: "Космонавт", ModelRarity: 12, Symbol: "Звезда", SymbolRarity: 8, Backdrop: "Сапфир", BackdropRarity: 15,
			HasBackdrop: true, CenterColor: 0x5b8fd6, EdgeColor: 0x2a4d8c, PatternColor: 0x1b3366, TextColor: 0xc8dcff,
			Pattern: sticker, SenderID: 42, SenderName: "Демонстрация"}, 0, false)
		// A location, a live one, a venue, and contacts: one Telegram knows,
		// whose chat opens, and one it does not.
		place := func(p model.Place) {
			add("", model.MessageText, nil, nil, nil)
			messages[len(messages)-1].Place = &p
		}
		place(model.Place{Lat: 55.751244, Long: 37.618423})
		place(model.Place{Lat: 59.938784, Long: 30.314997, Live: 15 * time.Minute})
		place(model.Place{Lat: 55.760186, Long: 37.618711, Title: "Большой театр", Address: "Театральная площадь, 1, Москва"})
		add("", model.MessageText, nil, nil, nil)
		messages[len(messages)-1].Contact = &model.Contact{FirstName: "Дмитрий", LastName: "Козлов", Phone: "+7 900 123-45-67", UserID: 9}
		add("", model.MessageText, nil, nil, nil)
		messages[len(messages)-1].Contact = &model.Contact{FirstName: "Сантехник", Phone: "+7 495 000-00-00"}
		messages[len(messages)-1].Outgoing = true
		// A reply to a part of a long message, quoted, as Telegram Desktop
		// marks it.
		add("Вот именно, про перенос строк", model.MessageText, nil, nil, nil)
		messages[len(messages)-1].Outgoing = true
		messages[len(messages)-1].ReplyToMessageID = 7
		messages[len(messages)-1].ReplyQuote = "Длинный абзац для проверки переноса строк и прокрутки. Длинный абзац для проверки переноса строк и прокрутки."
		messages[len(messages)-1].ReplyQuoted = true
	}
	if s.isChannel(chat) {
		for _, channel := range s.chats {
			if channel.ID != chat || channel.Last.Text == "" {
				continue
			}
			var photo *model.MessageMedia
			kind := model.MessageText
			if channel.Last.Media == "preview.photo" {
				kind = model.MessagePhoto
				photo = demoPhoto(3)
			}
			add(channel.Last.Text, kind, photo, nil, nil)
			messages[len(messages)-1].Date = channel.LastTime
			if chat == 13 {
				first := &messages[len(messages)-1]
				first.GroupedID = 701
				first.Text += "\nУтром здесь совсем тихо.\nМаршрут и место съёмки."
				first.Entities = demoEntities(first.Text, [][2]string{{"bold", "Рассвет"}, {"quote", "Утром здесь совсем тихо."}, {"spoiler", "место съёмки"}})
				add("", model.MessagePhoto, demoPhoto(4), nil, nil)
				last := &messages[len(messages)-1]
				last.GroupedID, last.MediaSpoiler, last.Date = 701, true, channel.LastTime
			} else if chat == 8 {
				last := &messages[len(messages)-1]
				last.Text += "\nПример: spring()\nhttps://m3.material.io/"
				last.Entities = demoEntities(last.Text, [][2]string{{"italic", "Expressive motion"}, {"code", "spring()"}, {"url", "https://m3.material.io/"}})
			}
			break
		}
		// A channel's posts have no sender and a discussion: the last ones
		// have comments, the others wait for the first one.
		for i := range messages {
			m := &messages[i]
			m.Post, m.Outgoing, m.SenderName, m.SenderID = true, false, "", 0
			m.Views = 1200 + 37*i
			m.Forwards = i % 24
			m.CommentsOpen = true
			if i%3 != 0 {
				m.Comments = 1 + i%17
				m.Commenters = []int64{2, 5, 9}[:min(3, m.Comments)]
			}
		}
	}
	if s.isBot(chat) {
		messages = append(messages, demoBotMenu(chat, messages[len(messages)-1].Key.MessageID+1, start.Add(30*24*time.Hour)))
	}
	s.dir.fit(messages)
	h := model.History{Messages: messages, Revision: 1}
	if s.histories == nil {
		s.histories = map[int64]model.History{}
	}
	s.histories[chat] = h
	return h
}

// Media implements model.ConversationStore: as Telegram's store, it reads
// whole no more than model.MaxMediaBytes, which MediaStream streams.
func (s *Store) Media(ctx context.Context, m model.Message) ([]byte, error) {
	if !m.Media.Whole() {
		return nil, model.ErrMediaTooLarge
	}
	return s.media(ctx, m)
}

// MediaStream streams m's media, of any size, as Telegram's store does a
// video or a file to open.
func (s *Store) MediaStream(ctx context.Context, m model.Message) (io.ReaderAt, int64, func(), error) {
	// A file of the demo's directory may be larger than is held whole.
	if f, err := s.dir.open(m.Media.ID); err != nil {
		return nil, 0, nil, err
	} else if f != nil {
		info, err := f.Stat()
		if err != nil {
			f.Close()
			return nil, 0, nil, err
		}
		return f, info.Size(), func() { f.Close() }, nil
	}
	data, err := s.media(ctx, m)
	if err != nil {
		return nil, 0, nil, err
	}
	return bytes.NewReader(data), int64(len(data)), func() {}, nil
}

func (s *Store) media(ctx context.Context, m model.Message) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	var b bytes.Buffer
	if n, size, ok := parseDemoPhoto(m.Media.ID); ok {
		return demoPhotoJPEG(n, size.X, size.Y)
	}
	s.mu.Lock()
	sent, ok := s.files[m.Media.ID]
	s.mu.Unlock()
	if ok {
		return sent, nil
	}
	id := m.Media.ID
	// Model remote stickers in the offline demo with its own test animation.
	if m.Kind == model.MessageSticker && m.Media.StickerSet != nil && m.Media.MIMEType == "application/x-tgsticker" && !s.dir.has(id) {
		id = "demo/tgs"
	}
	if strings.HasPrefix(id, demoSavedGIF) {
		// The picker's saved GIFs, each of its own ID, are all the one.
		id = "demo/gif"
	}
	if file, ok := strings.CutPrefix(id, demoStickerFile); ok && s.stickers != nil {
		return os.ReadFile(filepath.Join(s.stickers.dir, filepath.Base(file)))
	}
	if f, err := s.dir.open(id); err != nil {
		return nil, err
	} else if f != nil {
		defer f.Close()
		return io.ReadAll(f)
	}
	switch id {
	case "demo/markdown":
		return []byte(demoMarkdown), nil
	case "demo/voice", "demo/voice-bare":
		return demoVoice, nil
	case "demo/voice-mp3", "demo/music":
		return demoVoiceMP3, nil
	case "demo/voice-m4a":
		return demoVoiceM4A, nil
	case "demo/tgs":
		return demoSticker(assetTGS)
	case "demo/webm":
		return demoSticker(assetWebM)
	case "demo/video", "demo/gifv", "demo/round":
		return os.ReadFile("assets/" + assetVideo)
	case "demo/photo":
		e := png.Encode(&b, gradient(640, 360))
		return b.Bytes(), e
	case "demo/cover":
		// Light, as many covers are: the button's white icon must show on it.
		im := image.NewRGBA(image.Rect(0, 0, 320, 320))
		for y := range 320 {
			for x := range 320 {
				im.SetRGBA(x, y, color.RGBA{uint8(255 - x/8), uint8(225 + y/12), uint8(150 + x/4), 255})
			}
		}
		e := png.Encode(&b, im)
		return b.Bytes(), e
	case "demo/portrait":
		// The thumbnail of assets/video.mp4, which is upright.
		e := png.Encode(&b, gradient(180, 320))
		return b.Bytes(), e
	case "demo/gif":
		g := &gif.GIF{}
		palette := color.Palette{color.RGBA{35, 48, 75, 255}, color.RGBA{130, 190, 250, 255}, color.RGBA{245, 184, 120, 255}}
		for n := 0; n < 24; n++ {
			im := image.NewPaletted(image.Rect(0, 0, 240, 140), palette)
			for y := 35; y < 105; y++ {
				for x := n * 8; x < min(n*8+48, 240); x++ {
					im.SetColorIndex(x, y, 1+uint8(n%2))
				}
			}
			g.Image = append(g.Image, im)
			g.Delay = append(g.Delay, 6)
		}
		e := gif.EncodeAll(&b, g)
		return b.Bytes(), e
	}
	return nil, errors.New("demo media unavailable")
}

// gradient is the demo's picture w×h, a gradient across it.
func gradient(w, h int) *image.RGBA {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			im.SetRGBA(x, y, color.RGBA{uint8(30 + x*160/w), uint8(80 + y*120/h), 150, 255})
		}
	}
	return im
}

// Deterministic fixtures also exercise profile images and the energy policy.
func (s *Store) Avatar(id int64) (model.Message, bool) {
	meta := &model.MessageMedia{ID: "demo/photo", MIMEType: "image/png", Width: 640, Height: 360}
	if id%3 == 0 {
		meta.Thumbnail = &model.MessageMedia{ID: "demo/gif", MIMEType: "image/gif", Width: 240, Height: 140}
	}
	return model.Message{Kind: model.MessagePhoto, Media: meta}, true
}

func (s *Store) HistorySince(chat int64, revision uint64) (model.History, bool) {
	h := s.History(chat)
	if revision == h.Revision {
		h.Messages = nil
		return h, false
	}
	s.mu.Lock()
	h.Messages = append(slices.Clone(h.Messages), s.streamedDrafts(chat)...)
	if chat == DemoEphemeral {
		h.Messages = append(h.Messages, s.privateRows...)
		slices.SortStableFunc(h.Messages, func(a, b model.Message) int { return a.Date.Compare(b.Date) })
	}
	s.mu.Unlock()
	return h, true
}

// demoVoice is 7.3 s of a tone that rises and falls as speech does, Opus
// in OGG as Telegram's voice messages; demoVoiceWaveform is its waveform:
//
//	ffmpeg -f lavfi -i "aevalsrc=0.6*sin(2*PI*(180+40*sin(2*PI*0.5*t))*t)*abs(sin(2*PI*0.9*t))*(0.35+0.65*abs(sin(2*PI*2.7*t))):s=48000:d=7.3" \
//	  -ac 1 -c:a libopus -b:a 24k -application voip voice.ogg
//
//go:embed voice.ogg
var demoVoice []byte

// demoVoiceMP3 is 4.6 s of another such tone, MP3 at 44.1 kHz:
//
//	ffmpeg -f lavfi -i "aevalsrc=0.6*sin(2*PI*(160+30*sin(2*PI*0.4*t))*t)*abs(sin(2*PI*1.1*t))*(0.3+0.7*abs(sin(2*PI*2.1*t))):s=44100:d=4.6" \
//	  -ac 1 -c:a libmp3lame -b:a 32k voice.mp3
//
//go:embed voice.mp3
var demoVoiceMP3 []byte

// demoVoiceM4A is 5.2 s of a third such tone, AAC-LC in M4A at 44.1 kHz:
//
//	ffmpeg -f lavfi -i "aevalsrc=0.6*sin(2*PI*(200+50*sin(2*PI*0.3*t))*t)*abs(sin(2*PI*0.8*t))*(0.3+0.7*abs(sin(2*PI*1.9*t))):s=44100:d=5.2" \
//	  -ac 1 -c:a aac -b:a 48k voice.m4a
//
//go:embed voice.m4a
var demoVoiceM4A []byte

var demoVoiceWaveform = []byte{0x2b, 0x4e, 0xdf, 0x63, 0x2c, 0x4f, 0xea, 0x7e, 0xd9, 0x9, 0xe6, 0x6c, 0x1e, 0x65, 0x72, 0xf2, 0x7a, 0x1e, 0x61, 0x89, 0xb2, 0xff, 0xfa, 0x82, 0x92, 0xd2, 0x7b, 0x19, 0x4d, 0x89, 0xda, 0x67, 0xf9, 0x8e, 0x94, 0xde, 0x47, 0x99, 0x18, 0x94, 0xbe, 0xcb, 0x48, 0xa2, 0xe4, 0xde, 0x2e, 0xa6, 0x64, 0xf4, 0x5e, 0xca, 0xf3, 0x64, 0xf6, 0x3a, 0x1a, 0x13, 0xa5, 0xf7, 0x52, 0xaa, 0x6}

// demoVideoClock is the clock of the picture in assets/video.mp4, in ticks
// of a second, which the changes of a video message's shape are told in.
const demoVideoClock = 11988

// demoRoundShapes are the shapes of the demo's video messages: a heart, a
// hexagon and a squircle from start to end, and one that takes another shape
// every four seconds.
func demoRoundShapes() [][]model.RoundShapeEvent {
	shapes := []model.RoundShape{model.RoundHeart, model.RoundHexagon, model.RoundSquircle}
	var out [][]model.RoundShapeEvent
	for _, shape := range shapes {
		out = append(out, []model.RoundShapeEvent{{Shape: shape, Instant: true}})
	}
	shapes = append(shapes, model.RoundCircle)
	var turns []model.RoundShapeEvent
	for i := range 9 {
		turns = append(turns, model.RoundShapeEvent{PTS: int64(i) * 4 * demoVideoClock, Shape: shapes[i%len(shapes)], Instant: i == 0})
	}
	return append(out, turns)
}
