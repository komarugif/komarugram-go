// SPDX-License-Identifier: Unlicense OR MIT

// Package mockstore is a model.Store with fixed demo data, used until the
// client talks to a real server.
package mockstore

import (
	"context"
	"math/rand/v2"
	"slices"
	"strings"
	"sync"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/pkg/miniapp"
)

type Store struct {
	communities map[int64]*demoCommunity
	// withheld is what was deleted and may still be undone: see withhold.go.
	withheld        model.Withholding
	nextCommunityID int64
	privateRows     []model.Message
	privateSeq      model.MessageID
	channelPaper    map[int64]model.WallpaperChoice
	paperRevision   map[int64]uint64
	managed         map[int64]*managedChat
	boosts          *demoBoosts
	clearedProfiles map[model.StorageShare]bool
	// clearedMessages are 1 for the accounts whose messages were cleared.
	clearedMessages [2]int64
	exceptions      map[string]map[int64]model.KeepMedia
	clearedMedia    map[model.StorageKey]bool
	recentInline    []model.InlineBot
	// gifts are what the demo's own gifts became: shown or hidden, and
	// those pinned, in their order (gifts.go).
	gifts         demoGifts
	giftSales     demoGiftShop // What the demo sells as gifts (gift_send.go).
	giftResale    demoMarket   // What others sell (gift_market.go).
	newsInterests []int
	newsRead      model.NewsPosition
	newsHeld      map[uint64]model.Message
	newsHeldNext  uint64
	newsSettings  model.NewsSettings
	newsHidden    []model.Chat
	newsHiddenSet bool
	// translationHidden are the chats whose translation bar the demo hid.
	translationHidden map[int64]bool
	folderTags        bool
	dismissedFolder   map[int64]bool
	// ProfileVideos makes the first photo of each profile one that plays a video, as
	// the client's demo has it: tests of profiles do not read and decode it.
	ProfileVideos bool
	// walletDappDisconnected tracks whether the demo wallet is still connected to Fragment.
	walletDappDisconnected bool

	// dir is the directory of files the demo shows, nil for none (UseDir).
	dir *demoDir
	// stickers are those of the chat of stickers, nil for none (UseStickers).
	stickers *stickerChat

	sent              map[int64]bool
	scheduled         map[int64][]model.ScheduledMessage
	scheduledRevision uint64
	scheduledLast     map[int64]model.ScheduledID
	// music is the playlist of the demo's account, as it changed it; nil
	// until it does (ownMusicLocked).
	music []model.MessageMedia
	// usernames are the links of the demo's channels, as the account
	// changed them; nil until it does (channelUsernames).
	usernames            map[int64][]model.Username
	collectibleBackdrops map[string]*model.CollectibleBackdrop
	unreadMarks          map[int64]bool
	// archived are the messages the demo's saving of a chat brought.
	archived map[int64]int
	// downloads are the files downloaded in the demo.
	downloads demoDownloads
	// files are what the voice messages sent in the demo hold, by media ID.
	files map[string][]byte
	// themes are the chats' themes set only here; chatThemes, the emoji of
	// the ones set for all in the chat, as Telegram keeps them.
	themes     map[int64]model.ChatTheme
	chatThemes map[int64]string
	// mu guards histories and views: a media viewer in its own window reads
	// the store from that window's goroutine.
	mu              sync.Mutex
	privacy         map[model.PrivacyKey]model.PrivacySettings
	histories       map[int64]model.History
	chats           []model.Chat
	folders         []model.Folder
	folderLinks     map[int64][]model.FolderLink
	walletSent      []model.WalletTransaction
	walletSpent     uint64
	walletChatQuote model.WalletChatQuote
	linkNumber      int64
	archiveMute     bool
	forumRead       bool
	views           map[int64]model.Viewport
	// plainViews is whether views are of messages without bubbles.
	plainViews bool
	me         model.Profile
	// recent is the search history; query, the search asked for last, and
	// found the messages it found.
	recent []model.Chat
	query  model.SearchQuery
	found  []model.FoundMessage
	// pinnedHidden are the chats whose pinned messages were hidden.
	pinnedHidden map[int64]bool
	// unpinned are the messages of chats unpinned since the start.
	unpinned map[int64]map[model.MessageID]bool
	// pinnedMore are those pinned since, in chats, beside demoPinned.
	pinnedMore map[int64][]model.MessageID
	// pinLists are the chats and topics whose lists of pinned messages were
	// opened, by the lists' ids, and pinEpoch goes up with what is pinned.
	pinLists map[int64]int64
	pinEpoch uint64
	// created is when the store was made, which the times of its forum's
	// topics count back from.
	created time.Time
	// miniApp is the bundled Mini App the demo's bots open, served once asked.
	miniApp *miniapp.Demo
	// appStorage is what the demo's Mini App keeps in the cloud, and botWrites
	// whether the user let its bot message them.
	appStorage map[string]string
	botWrites  bool
	// notices tells of what Receive brings, the received-th message.
	notices  func(model.MessageNotice)
	received int
	// streams are the drafts the demo's bots stream, by chat; changed is
	// told when one goes further.
	streams map[int64]*demoStream
	changed func()
	// presence is when the demo's users were online.
	presence map[int64]model.Presence
	// activities are what others do in the demo's chats now.
	activities map[int64][]model.Activity

	// stories are the demo's stories, by peer, made when first asked for.
	stories map[int64]*demoStories
	// erased are the messages deleted (delete.go).
	erased map[model.MessageKey]bool
	// blocked are the peers blocked, made when first asked for; marked, the
	// messages with unread mentions and reactions, by chat.
	blocked     []model.BlockedPeer
	blockedMade bool
	marked      map[int64][model.UnreadMarks][]model.MessageID

	// gifs are the saved GIFs, once one was saved or deleted; recentGone,
	// the recent stickers taken off the list (composer.go).
	gifs       []model.PickerItem
	gifsKept   bool
	recentGone map[string]bool
	// packsChanged are the sticker sets added or removed since the start.
	packsChanged map[int64]bool
	// gifsMade counts the GIFs made of videos, which name them; gifsOf
	// are those made, by the media ID of their video (gif_maker.go).
	gifsMade int
	gifsOf   map[string]model.Message
}

// New returns a store with demo chats whose times are relative to now, and
// extra generated chats to try the UI with long lists.
func New(now time.Time, extra int) *Store {
	ago := func(d time.Duration) time.Time { return now.Add(-d) }
	day := 24 * time.Hour
	chats := []model.Chat{
		{ID: 1, Kind: model.KindSaved, Last: model.Preview{Text: "Список покупок на выходные"}, LastTime: ago(2 * time.Hour), Pinned: true},
		{ID: 2, Kind: model.KindUser, Title: "Анна Смирнова", Last: model.Preview{Text: "До встречи в субботу!", Entities: []model.Entity{{Kind: "italic", Offset: 13, Length: 7}}}, LastTime: ago(5 * time.Minute), Unread: 2, ReadOutbox: demoReadOutbox, Badges: model.Badges{Premium: true}},
		{ID: 3, Kind: model.KindGroup, Title: "Команда разработки", Last: model.Preview{Sender: "Игорь", Text: "Сборка прошла, можно выкатывать"}, LastTime: ago(20 * time.Minute), Unread: 14, Members: 12},
		{ID: 4, Kind: model.KindChannel, Title: "Новости Go", Last: model.Preview{Text: "Вышел Go 1.27: что нового в стандартной библиотеке"}, LastTime: ago(3 * time.Hour), Unread: 5, Muted: true, Members: 48210, Badges: model.Badges{Verified: true}},
		{ID: 5, Kind: model.KindUser, Title: "Мама", Last: model.Preview{Text: "Позвони, как освободишься"}, LastTime: ago(26 * time.Hour), ReadOutbox: 1 << 20,
			Draft: &model.Draft{Text: "Перезвоню вечером, сейчас на встрече", Date: ago(27 * time.Hour)}},
		{ID: 6, Kind: model.KindBot, Title: "Погодный бот", Last: model.Preview{Text: "Завтра +18° ☀ без осадков", Entities: []model.Entity{{Kind: "emoji", Offset: 12, Length: 1, DocumentID: 1}}}, LastTime: ago(9 * time.Hour), Unread: 1},
		{ID: 7, Kind: model.KindGroup, Title: "Соседи по дому", Last: demoAlbumPreview(), LastTime: ago(2 * day), Unread: 37, Muted: true, Members: 86},
		{ID: 8, Kind: model.KindChannel, Title: "Material Design", Last: model.Preview{Text: "Expressive motion: новые токены пружинных анимаций"}, LastTime: now.AddDate(0, 0, -1), Members: 15320, Badges: model.Badges{Verified: true}},
		{ID: 9, Kind: model.KindUser, Title: "Дмитрий Козлов", Last: model.Preview{Text: "Скинул ссылку на репозиторий", Forwarded: true}, LastTime: ago(4 * day), Badges: model.Badges{Premium: true}},
		{ID: 10, Kind: model.KindGroup, Title: "Книжный клуб", Last: model.Preview{Outgoing: true, Sent: true, ID: 1, Text: "Предлагаю в этот раз фантастику"}, LastTime: ago(6 * day), Members: 9, ReadOutbox: 1},
		{ID: 11, Kind: model.KindBot, Title: "Бот заметок", Last: model.Preview{Text: "Напоминание: оплатить интернет"}, LastTime: ago(8 * day), Badges: model.Badges{Scam: true}},
		{ID: 12, Kind: model.KindUser, Title: "Екатерина", Last: model.Preview{Text: "Спасибо за помощь!"}, LastTime: ago(12 * day)},
		{ID: 13, Kind: model.KindChannel, Title: "Фото природы", Last: model.Preview{Text: "Рассвет над Байкалом", Media: "preview.photo", Thumbs: []model.PreviewThumb{demoThumb(3)}}, LastTime: now, Muted: true, Members: 3021},
		{ID: 14, Kind: model.KindGroup, Title: "Одногруппники", Last: model.Preview{Sender: "Павел", Text: "Встреча выпускников 20 сентября"}, LastTime: ago(20 * day), Members: 27},
		{ID: 15, Kind: model.KindUser, Title: "Сергей Иванов", Last: model.Preview{Sent: true, ID: 1, Text: "Ок"}, LastTime: ago(40 * day), Badges: model.Badges{Fake: true}},
		{ID: DemoForum, Kind: model.KindGroup, Forum: true, Title: "Клуб Go: обсуждения", Last: model.Preview{Sender: "Игорь", Text: "Релиз в пятницу, кто берёт заметки?"}, LastTime: ago(35 * time.Minute), Unread: 9, Members: 240},
	}
	chats = append(chats, generate(now, extra, int64(len(chats)+1))...)
	chats = withDemoCommunities(chats)
	model.Renumbered(chats)
	s := &Store{recentInline: []model.InlineBot{demoInlineBot, demoGalleryBot, demoSwitchBot}, chats: chats, folders: demoFolders(), created: now, presence: demoPresence(now),
		// A chat of the demo has a theme set for all in it, as from Telegram.
		chatThemes: map[int64]string{2: "🌷"}, me: model.Profile{
			ID:               5000000001,
			DC:               2,
			FirstName:        "Алексей",
			LastName:         "Петров",
			Username:         "alexey_petrov",
			EditableUsername: "alexey_petrov",
			Phone:            "+7 900 000-00-00",
			Bio:              "Пишу интерфейсы на Go и Gio.",
			Badges:           model.Badges{Premium: true},
		}}
	s.markDemo()
	return s
}

// demoThumb is the thumbnail of the demo's photo n, as Telegram's store
// makes one: its smallest size.
func demoThumb(n int) model.PreviewThumb {
	return model.PreviewThumb{ID: demoPhoto(n).Variant(48, 48).ID, Message: model.MessageID(n)}
}

// demoAlbumPreview is the last message of an album of three photos, the
// first with a caption, as the list shows it.
func demoAlbumPreview() model.Preview {
	return model.Preview{Sender: "Ольга", Text: "Кто-нибудь видел рыжего кота?", Media: "preview.photo",
		Thumbs: []model.PreviewThumb{demoThumb(4), demoThumb(5), demoThumb(6)},
		Album:  &model.PreviewAlbum{ID: 1, Photos: 3, Captions: 1, Caption: 4, Last: 6}}
}

// Premium implements model.PremiumSource: the demo account has Premium,
// with Telegram Desktop's limits.
func (s *Store) Premium() model.Premium {
	return model.PremiumFromConfig(s.Me().Premium, map[string]any{"premium_purchase_blocked": false, "premium_bot_username": "PremiumBot"})
}

func (s *Store) Me() model.Profile {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.me
}

// EditProfile implements model.ProfileEditor. The demo keeps the edit until
// the window closes; "durov" stands for a username someone else has.
func (s *Store) EditProfile(ctx context.Context, e model.ProfileEdit) error {
	if err := e.ValidateWith(s.Premium().Limit("about_length_limit")); err != nil {
		return err
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(300 * time.Millisecond): // As long as a round trip.
	}
	if strings.EqualFold(e.Username, "durov") {
		return model.ErrUsernameTaken
	}
	s.mu.Lock()
	s.me.FirstName, s.me.LastName, s.me.Bio = e.FirstName, e.LastName, e.Bio
	s.editUsername(e.Username)
	s.mu.Unlock()
	return nil
}

func (s *Store) Folders() []model.Folder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.withheld.Folders(s.folders)
}

func demoFolders() []model.Folder {
	return []model.Folder{
		{},
		{ID: 1, Title: "Личные", FolderTypes: model.FolderTypes{Contacts: true, NonContacts: true}},
		{ID: 2, Title: "Группы", FolderTypes: model.FolderTypes{Groups: true}},
		{ID: 3, Title: "Каналы", FolderTypes: model.FolderTypes{Channels: true}},
		{ID: 4, Title: "Боты", FolderTypes: model.FolderTypes{Bots: true}},
	}
}

// The demo's contacts include the account's own Saved Messages dialog.
func demoDialogFlags(id int64) (bool, bool) {
	return id == 1 || id == 2 || id == 5 || id == 9, false
}

func (s *Store) SuggestedFolders(ctx context.Context) ([]model.Folder, error) {
	return []model.Folder{{Title: "Unread", FolderTypes: model.FolderTypes{Contacts: true, NonContacts: true, Groups: true, Bots: true, Channels: true}, ExcludeRead: true}}, ctx.Err()
}

func (s *Store) SaveFolder(ctx context.Context, previous *model.Folder, f model.Folder) error {
	if previous == nil || previous.Title != f.Title {
		f.Title = strings.TrimSpace(f.Title)
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	premium := s.Premium()
	s.mu.Lock()
	if done, err := model.CheckFolderSave(s.folders, previous, f, premium); done || err != nil {
		s.mu.Unlock()
		return err
	}
	f.Included, f.Pinned, f.Excluded = slices.Clone(f.Included), slices.Clone(f.Pinned), slices.Clone(f.Excluded)
	f = f.WithDialogFlags(demoDialogFlags)
	folders := slices.Clone(s.folders)
	if previous == nil {
		folders = append(folders, f)
	} else {
		i := slices.Index(model.FolderIDs(folders), f.ID)
		f.Color = folders[i].Color
		folders[i] = f
	}
	s.folders = folders
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

func (s *Store) ReorderFolders(ctx context.Context, previous, next []int64) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	folders, err := model.ReorderedFolders(s.folders, s.withheld.FolderOrder(s.folders, previous), s.withheld.FolderOrder(s.folders, next), s.me.Premium)
	if err == nil {
		s.folders = folders
	}
	changed := s.changed
	s.mu.Unlock()
	if err == nil && changed != nil {
		changed()
	}
	return err
}

func (s *Store) DeleteFolder(ctx context.Context, folder model.Folder) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if folder.ID == 0 {
		return model.ErrFolderConflict
	}
	s.mu.Lock()
	i := slices.IndexFunc(s.folders, func(f model.Folder) bool { return f.ID == folder.ID })
	if i < 0 {
		s.mu.Unlock()
		return nil
	}
	if !s.folders[i].SameRules(folder) || s.folders[i].HasMyInvites != folder.HasMyInvites {
		s.mu.Unlock()
		return model.ErrFolderConflict
	}
	delete(s.folderLinks, folder.ID)
	delete(s.dismissedFolder, folder.ID)
	s.folders = slices.Delete(slices.Clone(s.folders), i, i+1)
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

func (s *Store) UnreadInFolder(id int64) []model.FolderReadChat {
	return s.unreadInFolder(id, false)
}

func (s *Store) UnreadInArchivedFolder(id int64) []model.FolderReadChat {
	return s.unreadInFolder(id, true)
}

func (s *Store) unreadInFolder(id int64, archive bool) []model.FolderReadChat {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.folders, func(f model.Folder) bool { return f.ID == id })
	if i < 0 {
		return nil
	}
	matches := s.folders[i].Contains
	if archive {
		matches = s.folders[i].ContainsArchived
	}
	var chats []model.FolderReadChat
	for _, c := range s.chats {
		if c.Kind != model.KindCommunity && (c.Unread > 0 || c.UnreadMentions > 0 || s.unreadMarks[c.ID]) && matches(c) {
			chats = append(chats, model.FolderReadChat{ID: c.ID, Top: c.Last.ID, Unread: c.Unread, Mentions: c.UnreadMentions, Forum: c.Forum, Marked: s.unreadMarks[c.ID]})
		}
	}
	return chats
}

func (s *Store) ReadFolderChats(ctx context.Context, targets []model.FolderReadChat) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	tops := map[int64]model.MessageID{}
	for _, c := range targets {
		tops[c.ID] = c.Top
	}
	s.mu.Lock()
	chats := slices.Clone(s.chats)
	for i, c := range chats {
		if top, ok := tops[c.ID]; ok && c.Last.ID <= top {
			if c.ID == DemoForum {
				s.forumRead = true
			}
			chats[i].Unread, chats[i].UnreadMentions = 0, 0
			delete(s.unreadMarks, c.ID)
			chats[i].ReadInbox = max(c.ReadInbox, top)
		}
	}
	s.chats = chats
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

func (s *Store) Chats() []model.Chat {
	return model.MainDialogs(s.FolderDialogs())
}

func (s *Store) FolderDialogs() []model.Chat {
	s.mu.Lock()
	chats := s.chats
	s.mu.Unlock()
	return s.withheld.Chats(chats, s.lastNotWithheld)
}

func (s *Store) SetChatArchived(ctx context.Context, chat int64, archived bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	for i, c := range s.chats {
		if c.ID == chat && c.Archived != archived {
			chats := slices.Clone(s.chats)
			chats[i].Archived, chats[i].Pinned, chats[i].PinRank = archived, false, 0
			s.chats = model.Renumbered(chats)
			break
		}
	}
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

// PinChat implements model.ChatListActions with the limit of the demo
// account's Premium.
func (s *Store) PinChat(ctx context.Context, chat int64, pin bool) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(200 * time.Millisecond): // As long as a round trip.
	}
	limit := s.Premium().Limit("dialogs_pinned_limit")
	s.mu.Lock()
	defer s.mu.Unlock()
	pinned := false
	for _, c := range s.chats {
		if c.ID == chat {
			pinned = c.Pinned
		}
	}
	if pin && !pinned && model.PinnedCount(s.chats) >= limit {
		return model.ErrPinnedTooMuch
	}
	s.chats = model.WithPinned(s.chats, chat, pin)
	return nil
}

// ReorderPinned implements model.PinReorderer in memory, after as long as a
// round trip.
func (s *Store) ReorderPinned(ctx context.Context, order []int64) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(200 * time.Millisecond):
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !model.SamePinned(s.chats, order) {
		return model.ErrPinnedChanged
	}
	s.chats = model.WithPinOrder(s.chats, order)
	return nil
}

// MarkChatRead implements model.ChatListActions.
func (s *Store) MarkedUnread(chat int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.unreadMarks[chat]
}

func (s *Store) SetMarkedUnread(ctx context.Context, chat int64, unread bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if s.unreadMarks == nil {
		s.unreadMarks = make(map[int64]bool)
	}
	s.unreadMarks[chat] = unread
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	return nil
}

func (s *Store) MarkChatRead(chat int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.unreadMarks, chat)
	chats := append([]model.Chat(nil), s.chats...)
	for i := range chats {
		if chats[i].ID == chat {
			chats[i].Unread = 0
		}
	}
	s.chats = chats
}

var (
	maleNames   = []string{"Андрей", "Иван", "Никита", "Артём", "Михаил", "Роман"}
	femaleNames = []string{"Мария", "Ольга", "Светлана", "Юлия", "Татьяна", "Алина"}
	firstNames  = append(append([]string{}, maleNames...), femaleNames...)
	// Male surnames; the female form adds "а".
	lastNames  = []string{"Соколов", "Волков", "Морозов", "Лебедев", "Попов", "Новиков", "Фёдоров", "Кузнецов", "Орлов", "Зайцев"}
	groupNames = []string{"Проект", "Чат", "Клуб", "Команда", "Сообщество", "Курс"}
	topics     = []string{"велосипедистов", "по Go", "выходного дня", "фотографов", "любителей кофе", "поддержки", "путешественников", "по дизайну"}
	messages   = []string{"Привет! Как дела?", "Скинь, пожалуйста, файл", "Созвонимся завтра?", "Готово, посмотри", "Спасибо!", "Увидимся вечером", "Новый выпуск уже доступен", "Кто со мной?"}
)

// generate returns n chats with ids from firstID, deterministic for n.
func generate(now time.Time, n int, firstID int64) []model.Chat {
	rng := rand.New(rand.NewPCG(1, uint64(n)))
	pick := func(list []string) string { return list[rng.IntN(len(list))] }
	chats := make([]model.Chat, n)
	for i := range chats {
		c := model.Chat{
			ID:   firstID + int64(i),
			Last: model.Preview{Text: pick(messages)},
			// Older and older, a few minutes apart on average.
			LastTime: now.Add(-time.Duration(i+1) * time.Duration(1+rng.IntN(10)) * time.Minute),
		}
		switch kind := rng.IntN(10); {
		case kind < 5:
			c.Kind = model.KindUser
			if rng.IntN(2) == 0 {
				c.Title = pick(maleNames) + " " + pick(lastNames)
			} else {
				c.Title = pick(femaleNames) + " " + pick(lastNames) + "а"
			}
		case kind < 8:
			c.Kind = model.KindGroup
			c.Title = pick(groupNames) + " " + pick(topics)
			c.Last.Sender = pick(firstNames)
			c.Members = 3 + rng.IntN(500)
		case kind < 9:
			c.Kind = model.KindChannel
			c.Title = "Канал " + pick(topics)
			c.Members = 100 + rng.IntN(100000)
		default:
			c.Kind = model.KindBot
			c.Title = "Бот " + pick(topics)
		}
		if rng.IntN(4) == 0 {
			c.Unread = 1 + rng.IntN(120)
			c.Muted = rng.IntN(3) == 0
		}
		chats[i] = c
	}
	return chats
}
