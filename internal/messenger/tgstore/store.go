// SPDX-License-Identifier: Unlicense OR MIT

// Package tgstore is a model.Store backed by a Telegram account.
//
// Load reads what the chat list needs: the account's profile, its chat
// folders and its dialogs. Everything it calls only reads: no message is
// marked as read and no online status is set, so the account looks untouched
// to its other sessions. History and live updates are handled by the
// account-scoped conversation runtime in history.go.
package tgstore

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/constant"
	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historylog"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// pageSize is how many dialogs one messages.getDialogs asks for; 100 is the
// most the server hands out.
const pageSize = 100

// pagePause spaces the pages out, as an official client scrolling its list
// would, instead of asking for everything at once.
const pagePause = 300 * time.Millisecond

// Store holds what Load last read. It is safe to use from any goroutine.
type Store struct {
	hold               storeHold // of the account: see hold.go
	follows            atomic.Bool
	followedMedia      atomic.Uint64
	speech             transcriptions // guarded by mu
	migrationMu        sync.Mutex
	mediaTimers        mediaTimers
	keepSettings       atomic.Pointer[model.Keep]
	secretRevision     atomic.Uint64
	secretConnected    atomic.Bool
	secretInbox        atomic.Pointer[secretchat.Inbox]
	Secrets            *secretchat.Controller
	journal            journalQueue
	mediaActivity      model.MediaActivity
	diskFull           atomic.Bool // see full.go
	auto               autoDownloads
	cacheFaults        cacheFaults
	localInbox         localInbox               // guarded by mu
	migrations         map[int64]groupMigration // old dialog id, guarded by mu
	folderOffers       folderOffers
	folderUpdatePeriod time.Duration // guarded by mu
	outbox             outgoingQueue
	scheduled          scheduledState
	localPremium       atomic.Pointer[model.LocalPremium]
	emojiPaid          sync.Map
	secretForwards     secretForwards
	// sendFailure is the last message that failed, until it is told.
	sendFailure atomic.Pointer[model.SendFailure]
	// paced is what is left to send to several chats; nil for nothing.
	paced           atomic.Pointer[model.QueueWork]
	localMessagesMu sync.Mutex
	// localEmojiIDs are, by chat, the messages the cache keeps local emoji
	// of (hasLocalEmoji); localEmojiMu guards them.
	localEmojiMu  sync.Mutex
	localEmojiIDs map[int64]map[int]bool
	collections   localCollections
	picker        pickerCache
	// inline is what the session knows of inline bots: tgstore/inline.go.
	inline inlineState
	// watch hands the messages of chats watched to their watchers.
	watch   chatWatch
	themes  themeCatalogue
	changed func()
	notices atomic.Pointer[func(model.MessageNotice)]
	// compaction is where the compaction of the cache stands, kept apart
	// from the cache so that a window reads it without waiting for it.
	compaction atomic.Pointer[model.Compaction]
	// editLimit is Telegram's edit_time_limit in seconds, 0 until read;
	// editLimitAsked, that it is being read or was.
	editLimit      atomic.Int64
	editLimitAsked atomic.Bool
	history        *conversation
	// emoji gathers the custom emoji to ask Telegram for together.
	emoji emojiBatch
	// activity is what others do in chats now.
	activity activities
	// stories are the stories over the list of chats.
	stories storyState
	// communities are the communities opened.
	communities communityState
	// profilePages are the pages of profile photos read lately.
	profilePages profilePages
	// fullChannels are the requests of channels' full info.
	fullChannels fullChannels
	// giftSending is what may be sent as gifts, and to whom.
	giftSending giftSending
	giftMarket  giftMarket
	// money is the on-demand wallet section, guarded by history.mu.
	money walletSection
	// walletStaking is set for an account Telegram gives Gram staking to.
	walletStaking       atomic.Bool
	walletChatMu        sync.Mutex
	walletChatQuote     model.WalletChatQuote
	walletChatQuoteTime time.Time
	walletChatGasless   walletGaslessInfo

	themeRevisions map[int64]uint64
	// appearances are the states of the chats' cached appearances.
	appearances  map[int64]uint8
	mu           sync.RWMutex
	me           model.Profile
	dc           int
	sessionEnded model.SessionEnd
	sim          simBind
	// topHints are the chats whose last message is known from a hint alone:
	// see top_hint.go.
	topHints map[int64]topHint
	// connectionErr is what stopped the connection, and reconnect asks for
	// it again: see FailConnection.
	connectionErr error
	reconnect     chan struct{}
	search        searchState
	profiles      profileColors
	peerColors    peerColors
	// music is what the account keeps on its profile's playlist.
	music  savedMusic
	freeze model.Freeze
	// freezeChecked is when a refused request last read the configuration
	// again: see Middleware.
	freezeChecked time.Time
	premium       model.Premium
	megagroupMax  int // server config, guarded by mu
	channelLimits *model.ChannelLimits
	boosts        *boostConfig
	newsAccess    string
	// newsTranslation is what the server gives without Telegram Premium.
	newsTranslation struct{ posts, channels bool }
	newsRead        newsReadState
	newsHeld        newsHeld
	newsSettings    newsSettingsState
	// chatTranslations keeps the chats' translation bars hidden, as read.
	chatTranslations chatTranslations
	newsEvents       newsEvents
	wallet           model.WalletConfig
	folders          []model.Folder
	chats            []model.Chat
	reactions        reactionState
	recent           recentChats
	ghost            ghostState
	presence         presences
	blocked          blockedState
	marks            unreadMarks
	revokePrivate    atomic.Int32 // Whether a private chat clears for both: see canRevokePrivate.
	bots             botState
	// dialogsLoading: loadDialogs runs.
	dialogsLoading atomic.Bool
	// Both main and archived dialogs have been enumerated at least once.
	dialogsComplete     atomic.Bool
	archiveRevision     uint64 // Incremented on a move between the main list and archive.
	archiveWrite        sync.Mutex
	archiveMute         model.ArchiveMute
	privacyCapabilities model.PrivacyCapabilities
	giftConvertPeriod   time.Duration // How long a gift may be converted (stargifts_convert_period_max); 0 before the configuration.
	pinnedGifts         int           // Gifts a profile may pin (stargifts_pinned_to_top_limit); 0 before the configuration.
	giftMarketTerms     model.GiftMarketTerms
	giftMessageLimit    int // Characters of a gift's words (stargifts_message_length_max); 0 before the configuration.
	privacyRevision     uint64
	privacyRevisions    map[model.PrivacyKey]uint64
	globalPrivacy       *tg.GlobalPrivacySettings // guarded by archiveMuteMu
	archiveMuteMu       sync.Mutex                // Serializes reads and writes of global privacy settings.

	// entries is what the folders' rules ask of the chats beyond them, and
	// filters the folders as Telegram tells them: see folderList.
	entries    map[int64]entry
	filterLoad sync.Mutex
	filterSelf int64
	filters    tg.MessagesDialogFilters
}

// New returns an empty store that calls changed whenever Load has read more.
func New(changed func()) *Store {
	if changed == nil {
		changed = func() {}
	}
	s := &Store{changed: changed, history: newConversation(), reconnect: make(chan struct{}, 1)}
	s.Secrets = secretchat.NewController()
	s.Secrets.Notice = s.secretNotice
	s.newsRead.delay = readNewsDebounce
	s.newsEvents.delay = newsEventFlush
	return s
}

func (s *Store) Me() model.Profile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.me
}

// Folders leaves out one removed while that can be undone.
func (s *Store) Folders() []model.Folder { return s.history.withheld.Folders(s.allFolders()) }

// allFolders are the folders Telegram has.
func (s *Store) allFolders() []model.Folder {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.folders) == 0 {
		return []model.Folder{{}}
	}
	return s.folders
}

func (s *Store) Chats() []model.Chat {
	return model.MainDialogs(s.FolderDialogs())
}

func (s *Store) FolderDialogs() []model.Chat {
	return s.history.withheld.Chats(s.allDialogs(), s.lastNotWithheld)
}

// allDialogs are the dialogs with those withheld, whose state goes on.
func (s *Store) allDialogs() []model.Chat {
	s.mu.Lock()
	chats := s.localInbox.dialogs(s.chats)
	s.mu.Unlock()
	return s.withLocalCollections(s.withOutgoingPreviews(s.withForumUnread(chats)))
}

// Load reads the profile, folders, main dialogs and archive,
// publishing each part as soon as it has it.
func (s *Store) Load(ctx context.Context, api *tg.Client) error {
	full, err := api.UsersGetFullUser(ctx, &tg.InputUserSelf{})
	if err != nil {
		return fmt.Errorf("tgstore: profile: %w", err)
	}
	var self *tg.User
	for _, u := range full.Users {
		if user, ok := u.(*tg.User); ok && user.Self {
			self = user
		}
	}
	if self == nil {
		return fmt.Errorf("tgstore: profile: the server did not return the account's user")
	}
	s.rememberPeers(full.Users, nil)
	s.setOwnGiftButton(full.FullUser.DisplayGiftsButton)
	s.publish(func() {
		s.me = profile(self, full.FullUser.About)
		s.me.DC = s.dc
	})
	s.loadAppConfig(ctx, api, self.Premium)
	s.connectWallet(ctx, api)
	if err := s.loadDialogs(ctx, api, self.ID); err != nil {
		return err
	}
	s.goLoadStories(ctx, api)
	s.refreshScheduledQueues()
	s.startOutgoing()
	s.startPins()
	return nil
}

// goLoadStories asks for the stories over the list in the background.
func (s *Store) goLoadStories(ctx context.Context, api *tg.Client) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return
	}
	c.wg.Go(func() {
		defer crash.Recover("stories", nil)
		_ = s.loadStories(ctx, api)
	})
}

// reloadDialogs reads the folders and dialogs again, after updates were
// missed (too long): their unread counts and last messages are old. It
// does nothing before Load, or while a load runs.
func (s *Store) reloadDialogs() {
	c := s.history
	c.mu.Lock()
	api, ctx := c.api, c.ctx
	c.mu.Unlock()
	s.mu.RLock()
	self := s.me.ID
	s.mu.RUnlock()
	if api == nil || self == 0 {
		return
	}
	go func() {
		defer crash.Recover("dialogs reload", nil)
		_ = s.loadDialogs(ctx, api, self)
	}()
	// What changed of the stories meanwhile.
	s.goLoadStories(ctx, api)
}

// loadDialogs reads folders and dialogs from the main list and the archive, and
// then the histories open: see resync. One runs at a time.
func (s *Store) loadDialogs(ctx context.Context, api *tg.Client, self int64) (err error) {
	if !s.dialogsLoading.CompareAndSwap(false, true) {
		historylog.Printf("dialogs: a load runs already, this one is skipped")
		return nil
	}
	defer s.dialogsLoading.Store(false)
	historylog.Printf("dialogs: load")
	defer func() {
		historylog.Printf("dialogs: loaded, err=%v (only a load without one reads the histories again)", err)
	}()
	if err := s.loadDialogFilters(ctx, api, self); err != nil {
		return fmt.Errorf("tgstore: folders: %w", err)
	}

	before := s.journalDialogs()
	mainComplete, err := s.loadDialogPages(ctx, api, self, 0)
	if err != nil {
		return err
	}
	archiveComplete, err := s.loadDialogPages(ctx, api, self, 1)
	if err != nil {
		return err
	}
	s.compareDialogs(before)
	if mainComplete && archiveComplete && !s.dialogsComplete.Swap(true) {
		s.changed()
	}
	if err := ifRoom(s.persistDialogs(ctx)); err != nil {
		return err
	}
	s.dialogsRead()
	s.preloadForums()
	s.resync(0)
	return nil
}

func (s *Store) loadDialogPages(ctx context.Context, api *tg.Client, self int64, folderID int) (bool, error) {
	s.mu.RLock()
	revision := s.archiveRevision
	s.mu.RUnlock()
	l := newList(self)
	offset := page{peer: &tg.InputPeerEmpty{}}
	pinnedCount := 0
	for {
		// A gap in the updates while the page is asked for leaves its
		// chats as they are.
		s.history.mu.Lock()
		liveEpoch := s.history.liveEpoch
		s.history.mu.Unlock()
		read := len(l.chats)
		if offset.id == 0 {
			pinned, err := api.MessagesGetPinnedDialogs(ctx, folderID)
			if err != nil {
				return false, fmt.Errorf("tgstore: pinned dialogs: %w", err)
			}
			if _, err := s.ingestDialogPage(ctx, l, pinned, folderID, true, liveEpoch); err != nil {
				return false, err
			}
			pinnedCount = len(l.chats)
		}
		req := &tg.MessagesGetDialogsRequest{
			ExcludePinned: true,
			OffsetDate:    offset.date,
			OffsetID:      offset.id,
			OffsetPeer:    offset.peer,
			Limit:         pageSize,
		}
		req.SetFolderID(folderID)
		res, err := api.MessagesGetDialogs(ctx, req)
		if err != nil {
			return false, fmt.Errorf("tgstore: dialogs: %w", err)
		}
		dialogs, ok := res.AsModified()
		if !ok {
			break
		}
		batch, err := s.ingestDialogPage(ctx, l, dialogs, folderID, false, liveEpoch)
		if err != nil {
			return false, err
		}
		pageChats := l.chats[read:]
		// The pages after one that tells nothing new are of chats that
		// changed no more: see dialogs_kept.go.
		slice, sliced := dialogs.(*tg.MessagesDialogsSlice)
		complete := !sliced || len(l.chats)-pinnedCount >= slice.Count || len(dialogs.GetDialogs()) == 0
		unchanged, moved := false, false
		s.publish(func() {
			if revision != s.archiveRevision {
				revision = s.archiveRevision
				moved = true
				return
			}
			unchanged = folderID == 0 && s.dialogsComplete.Load() && s.pageUnchanged(pageChats, l) &&
				slices.Equal(model.PinnedOrder(l.chats[:pinnedCount]), model.PinnedOrder(model.MainDialogs(s.chats)))
			chats, entries := s.withKept(l, folderID == 1, complete)
			chats = keepAlbums(chats, s.chats)
			s.chats, s.entries = s.keepReads(chats), entries
			s.folders = folderList(self, s.filters.Filters, entries)
		})
		if moved {
			l = newList(self)
			offset = page{peer: &tg.InputPeerEmpty{}}
			continue
		}
		if unchanged {
			return true, nil
		}

		// A complete list comes as messages.dialogs; only a slice has more,
		// and it says how many dialogs there are in all.
		if complete {
			return true, nil
		}
		if len(pageChats) == 0 {
			break
		}
		next, ok := l.nextPage(batch)
		if !ok {
			break
		}
		offset = next
		select {
		case <-ctx.Done():
			return false, ctx.Err()
		case <-time.After(pagePause):
		}
	}
	// An unpageable tail can still be displayed, but cannot certify a new cache.
	return s.dialogsComplete.Load(), nil
}

// A request's folder is a fallback when the dialog omits its own folder ID.
// Pins are accepted only from getPinnedDialogs, where the folder is required.
func (s *Store) ingestDialogPage(ctx context.Context, l *list, page interface {
	GetDialogs() []tg.DialogClass
	GetMessages() []tg.MessageClass
	GetChats() []tg.ChatClass
	GetUsers() []tg.UserClass
}, folderID int, pinned bool, liveEpoch uint64) (*tg.MessagesDialogs, error) {
	batch := &tg.MessagesDialogs{Messages: page.GetMessages(), Chats: page.GetChats(), Users: page.GetUsers()}
	for _, raw := range page.GetDialogs() {
		switch d := raw.(type) {
		case *tg.Dialog:
			if id, known := d.GetFolderID(); known && id != folderID || d.Pinned && !pinned {
				continue
			}
		case *tg.DialogCommunity:
			if d.Pinned && !pinned {
				continue
			}
		}
		batch.Dialogs = append(batch.Dialogs, raw)
	}
	s.rememberPeers(batch.Users, batch.Chats)
	s.history.mu.Lock()
	tops, pts := map[int64]int{}, map[int64]int{}
	for _, raw := range batch.Dialogs {
		if d, ok := raw.(*tg.Dialog); ok {
			id := peerID(d.Peer)
			s.history.top[id] = max(s.history.top[id], d.TopMessage)
			tops[id] = d.TopMessage
			if p, ok := d.Peer.(*tg.PeerChannel); ok {
				if n, ok := d.GetPts(); ok {
					pts[p.ChannelID] = n
				}
			}
		}
	}
	s.history.mu.Unlock()
	if err := ifRoom(s.keepChannelPts(ctx, l.self, pts)); err != nil {
		return nil, err
	}
	if err := s.liveFromDialogs(ctx, tops, liveEpoch); err != nil {
		return nil, err
	}
	read := len(l.chats)
	l.add(batch)
	if folderID == 1 {
		for i := range l.chats[read:] {
			c := &l.chats[read+i]
			c.Archived, c.Pinned, c.PinRank = true, false, 0
		}
	}
	// Missing thumbnails do not hold back the dialog list.
	_ = s.keepPreviewRefs(ctx, l.refs)
	l.refs = nil
	return batch, nil
}

// keepChannelPts keeps the channels' pts the dialogs tell (pts, by channel
// id), as Telegram Desktop takes them: a channel the updates manager starts
// when an update of it comes asks for its difference from there, not from
// where it stood when the client last ran. What happened before is in the
// dialogs, and in the pages of the histories opened. Only channels kept
// already are: the manager starts any other from its first update.
func (s *Store) keepChannelPts(ctx context.Context, self int64, pts map[int64]int) error {
	cache := s.Cache()
	if cache == nil || len(pts) == 0 {
		return nil
	}
	// The pts not kept yet are kept first: behind them, a channel would seem
	// to have missed what lies between.
	if err := ifRoom(s.keepNow(ctx, false)); err != nil {
		return err
	}
	skipped, err := cache.RaiseChannelPts(ctx, self, pts)
	// What came before the pts raised never comes: their caches cannot be
	// vouched for from here on (history_verified.go).
	s.endChannelChains(skipped)
	return err
}

// keepReads keeps in chats, the dialogs read so far, the reads this client
// told Telegram since: a dialog read before Telegram had the read, its
// ReadInbox older than it, counts the messages read since as unread. The
// pages of a long load, each with every dialog read until then, brought a
// chat read meanwhile its unread count back, and the read, told already,
// was not told again to take it away. The caller holds s.mu.
func (s *Store) keepReads(chats []model.Chat) []model.Chat {
	now := make(map[int64]model.Chat, len(s.chats))
	for _, c := range s.chats {
		now[c.ID] = c
	}
	s.ghost.mu.Lock()
	defer s.ghost.mu.Unlock()
	for i, c := range chats {
		told := s.ghost.read[c.ID]
		if told <= c.ReadInbox {
			continue
		}
		chats[i].ReadInbox = told
		if kept, ok := now[c.ID]; ok {
			chats[i].Unread = kept.Unread
		}
	}
	return chats
}

func (s *Store) publish(update func()) {
	s.mu.Lock()
	update()
	s.mu.Unlock()
	s.changed()
}

func profile(u *tg.User, about string) model.Profile {
	p := model.Profile{ID: u.ID, FirstName: u.FirstName, LastName: u.LastName, Username: userUsername(u), EditableUsername: editableUsername(u), Bio: about,
		Badges: userBadges(u, time.Now())}
	if u.Phone != "" {
		p.Phone = "+" + u.Phone
	}
	return p
}

// peerID is the chat id the model uses: tdlib's, which keeps users, basic
// groups and channels apart although their own ids overlap.
func peerID(p tg.PeerClass) int64 {
	var id constant.TDLibPeerID
	switch p := p.(type) {
	case *tg.PeerUser:
		id.User(p.UserID)
	case *tg.PeerChat:
		id.Chat(p.ChatID)
	case *tg.PeerChannel:
		id.Channel(p.ChannelID)
	}
	return int64(id)
}

// inputPeerID is peerID for the peers a folder names.
func inputPeerID(p tg.InputPeerClass, self int64) int64 {
	var id constant.TDLibPeerID
	switch p := p.(type) {
	case *tg.InputPeerSelf:
		id.User(self)
	case *tg.InputPeerUser:
		id.User(p.UserID)
	case *tg.InputPeerChat:
		id.Chat(p.ChatID)
	case *tg.InputPeerChannel:
		id.Channel(p.ChannelID)
	case *tg.InputPeerUserFromMessage:
		id.User(p.UserID)
	case *tg.InputPeerChannelFromMessage:
		id.Channel(p.ChannelID)
	}
	return int64(id)
}

// entry is what the list knows of a chat beyond model.Chat: what folder
// rules ask about.
type entry struct {
	contact    bool
	unreadMark bool
}

// list gathers dialogs page by page, with the users, chats and messages the
// pages refer to.
type list struct {
	self        int64
	users       map[int64]*tg.User
	groups      map[int64]*tg.Chat
	notifyKnown map[int64]bool
	channels    map[int64]*tg.Channel
	titles      map[int64]string // forbidden chats and channels
	// communities are the communities the pages name.
	communities map[int64]*tg.Community
	messages    map[[2]int64]tg.MessageClass

	chats   []model.Chat
	entries map[int64]entry
	seen    map[int64]bool
	// refs are where the thumbnails of the chats' last messages download
	// from, by their media, until the store keeps them.
	refs map[string]fileLocation
	// pins counts the pinned dialogs seen; they come first, in pin order.
	pins int
}

func newList(self int64) *list {
	return &list{
		self:        self,
		users:       map[int64]*tg.User{},
		groups:      map[int64]*tg.Chat{},
		channels:    map[int64]*tg.Channel{},
		titles:      map[int64]string{},
		communities: map[int64]*tg.Community{},
		messages:    map[[2]int64]tg.MessageClass{},
		entries:     map[int64]entry{},
		seen:        map[int64]bool{},
	}
}

// add takes in one page and returns how many chats it added.
func (l *list) add(page tg.ModifiedMessagesDialogs) int {
	for _, u := range page.GetUsers() {
		if user, ok := u.(*tg.User); ok {
			l.users[user.ID] = user
		}
	}
	for _, c := range page.GetChats() {
		switch c := c.(type) {
		case *tg.Chat:
			l.groups[c.ID] = c
		case *tg.ChatForbidden:
			l.titles[peerID(&tg.PeerChat{ChatID: c.ID})] = c.Title
		case *tg.Channel:
			l.channels[c.ID] = c
		case *tg.ChannelForbidden:
			l.titles[peerID(&tg.PeerChannel{ChannelID: c.ID})] = c.Title
		case *tg.Community:
			l.communities[c.ID] = c
		case *tg.CommunityForbidden:
			l.titles[peerID(&tg.PeerChannel{ChannelID: c.ID})] = c.Title
		}
	}
	for _, m := range page.GetMessages() {
		if peer, ok := messagePeer(m); ok {
			l.messages[[2]int64{peerID(peer), int64(m.GetID())}] = m
		}
	}
	added := 0
	for _, d := range page.GetDialogs() {
		var chat model.Chat
		var e entry
		switch d := d.(type) {
		case *tg.Dialog:
			chat, e = l.chat(d)
		case *tg.DialogCommunity:
			chat = l.community(d)
		default:
			continue // The archive summary is not a chat.
		}
		id := chat.ID
		if l.seen[id] {
			continue
		}
		l.seen[id] = true
		l.chats = append(l.chats, chat)
		l.entries[id] = e
		added++
	}
	return added
}

func messagePeer(m tg.MessageClass) (tg.PeerClass, bool) {
	switch m := m.(type) {
	case *tg.Message:
		return m.PeerID, true
	case *tg.MessageService:
		return m.PeerID, true
	}
	return nil, false
}

// chat turns a dialog into the model's chat.
func (l *list) chat(d *tg.Dialog) (model.Chat, entry) {
	id := peerID(d.Peer)
	chat := model.Chat{
		ID:              id,
		Unread:          d.UnreadCount,
		Archived:        d.FolderID == 1,
		UnreadMentions:  d.UnreadMentionsCount,
		UnreadReactions: d.UnreadReactionsCount,
		Pinned:          d.Pinned && d.FolderID != 1,
		ReadOutbox:      model.MessageID(d.ReadOutboxMaxID),
		ReadInbox:       model.MessageID(d.ReadInboxMaxID),
	}
	chat.Muted = mutedNow(d.NotifySettings)
	chat.Draft = draftOf(d.Draft)
	if chat.Pinned {
		l.pins++
		chat.PinRank = l.pins
	}
	e := entry{unreadMark: d.UnreadMark}

	switch p := d.Peer.(type) {
	case *tg.PeerUser:
		chat.Kind = model.KindUser
		if u := l.users[p.UserID]; u != nil {
			chat.Title = userName(u)
			chat.Badges = userBadges(u, time.Now())
			chat.Community = linkedCommunity(u.GetLinkedCommunityID())
			e.contact = u.Contact || u.Self
			switch {
			case u.Self:
				chat.Kind, chat.Title = model.KindSaved, ""
				chat.Badges = model.Badges{}
			case u.Bot:
				chat.Kind = model.KindBot
			}
		}
	case *tg.PeerChat:
		chat.Kind = model.KindGroup
		if g := l.groups[p.ChatID]; g != nil {
			chat.Title, chat.Members = g.Title, g.ParticipantsCount
		}
	case *tg.PeerChannel:
		if _, known := d.NotifySettings.GetMuteUntil(); known {
			if l.notifyKnown == nil {
				l.notifyKnown = make(map[int64]bool)
			}
			l.notifyKnown[id] = true
		}
		chat.Kind = model.KindGroup
		if c := l.channels[p.ChannelID]; c != nil {
			chat.Title = c.Title
			chat.Badges = channelBadges(c, time.Now())
			chat.Forum, chat.DirectMessages = c.Forum, c.Monoforum
			chat.Community = linkedCommunity(c.GetLinkedCommunityID())
			if c.Broadcast {
				chat.Kind = model.KindChannel
			}
			chat.Members, _ = c.GetParticipantsCount()
		}
	}
	if chat.Title == "" {
		chat.Title = l.titles[id]
	}

	if m, ok := l.messages[[2]int64{id, int64(d.TopMessage)}]; ok {
		chat.Last, chat.LastTime = preview(m)
		if service, ok := m.(*tg.MessageService); ok {
			chat.Last = model.Preview{Service: l.serviceMessage(service), Sent: service.Out}
		}
		chat.Last.ID = model.MessageID(d.TopMessage)
		if msg, ok := m.(*tg.Message); ok {
			chat.Last.Sent = msg.Out
			l.previewContent(&chat.Last, msg)
		}
		if chat.Kind == model.KindGroup {
			chat.Last.Sender, chat.Last.Outgoing = l.sender(m)
		}
	}
	return chat, e
}

// community turns the dialog of a community into the model's chat: it has
// no messages of its own, the list shows those of its chats.
func (l *list) community(d *tg.DialogCommunity) model.Chat {
	chat := model.Chat{
		ID:     peerID(&tg.PeerChannel{ChannelID: d.CommunityID}),
		Kind:   model.KindCommunity,
		Pinned: d.Pinned,
		Muted:  mutedNow(d.NotifySettings),
		Title:  l.titles[peerID(&tg.PeerChannel{ChannelID: d.CommunityID})],
	}
	if c := l.communities[d.CommunityID]; c != nil {
		chat.Title, chat.Collapsed = c.Title, c.CollapsedInDialogs
	}
	if d.Pinned {
		l.pins++
		chat.PinRank = l.pins
	}
	return chat
}

// linkedCommunity is the chat id of the community a user or channel is
// linked to, 0 for none.
func linkedCommunity(id int64, ok bool) int64 {
	if !ok || id == 0 {
		return 0
	}
	return peerID(&tg.PeerChannel{ChannelID: id})
}

// sender names who wrote m, for the line under a group's title, or says
// the account did.
func (l *list) sender(m tg.MessageClass) (name string, outgoing bool) {
	var from tg.PeerClass
	switch m := m.(type) {
	case *tg.Message:
		if m.Out {
			return "", true
		}
		from, _ = m.GetFromID()
	case *tg.MessageService:
		return "", false
	}
	if user, ok := from.(*tg.PeerUser); ok {
		if u := l.users[user.UserID]; u != nil {
			return u.FirstName, false
		}
	}
	return "", false
}

// userName is a user's name, empty for a deleted account: the interface
// names it as a chat's title.
func userName(u *tg.User) string {
	if u.Deleted {
		return ""
	}
	return strings.TrimSpace(u.FirstName + " " + u.LastName)
}

// personName is a user's name where it goes into what the store keeps of
// messages, reactions and the like, a deleted account's in the
// interface's language when it was kept.
func personName(u *tg.User) string {
	if u.Deleted {
		return localization.For(interfaceLanguage()).T("chat.deleted_account")
	}
	return userName(u)
}

// preview is what the chat list shows of m, and its time.
func preview(m tg.MessageClass) (model.Preview, time.Time) {
	switch m := m.(type) {
	case *tg.Message:
		var p model.Preview
		if savedTranscript(m) {
			if m.Media.(*tg.MessageMediaDocument).Voice {
				p.Title, _ = model.PreviewText(m.Message, nil)
			}
		} else {
			p.Text = strings.Join(strings.Fields(m.Message), " ")
		}
		if rich, ok := m.GetRichMessage(); ok {
			page := convertRich(rich)
			p.Text = strings.Join(strings.Fields(page.Summary().Text), " ")
			if p.Text == "" {
				p.Media = page.PreviewMediaKey()
			}
		}
		if media, emoji := mediaKey(m.Media); media != "" || emoji != "" {
			p.Media, p.Emoji = media, emoji
		}
		switch media := m.Media.(type) {
		case *tg.MessageMediaPoll:
			p.Title = strings.Join(strings.Fields(media.Poll.Question.Text), " ")
		case *tg.MessageMediaToDo:
			p.Title = strings.Join(strings.Fields(media.Todo.Title.Text), " ")
		}
		return p, time.Unix(int64(m.Date), 0)
	case *tg.MessageService:
		return model.Preview{Media: "preview.service"}, time.Unix(int64(m.Date), 0)
	}
	return model.Preview{}, time.Time{}
}

// mediaKey is the key of the text naming what a message carries, and an
// emoji shown before it (a sticker's) or alone (a dice's).
func mediaKey(media tg.MessageMediaClass) (key, emoji string) {
	switch media := media.(type) {
	case nil, *tg.MessageMediaEmpty, *tg.MessageMediaWebPage:
		return "", ""
	case *tg.MessageMediaPhoto:
		return "preview.photo", ""
	case *tg.MessageMediaGeo, *tg.MessageMediaGeoLive, *tg.MessageMediaVenue:
		return "preview.location", ""
	case *tg.MessageMediaContact:
		return "preview.contact", ""
	case *tg.MessageMediaPoll:
		return "preview.poll", ""
	case *tg.MessageMediaToDo:
		return "preview.todo", ""
	case *tg.MessageMediaDice:
		return "", media.Emoticon
	case *tg.MessageMediaStory:
		// As the history's previews of a story (messageKindKey): one
		// deleted, or of a kind the history does not show, is expired.
		switch item := media.Story.(type) {
		case *tg.StoryItemDeleted:
			return "preview.story_expired", ""
		case *tg.StoryItem:
			if kind, _ := mediaKey(item.Media); kind != "preview.photo" && kind != "preview.video" {
				return "preview.story_expired", ""
			}
		}
		return "preview.story", ""
	case *tg.MessageMediaDocument:
		doc, ok := media.Document.(*tg.Document)
		if !ok {
			return "preview.file", ""
		}
		// Named by the kind the history shows it as.
		kind, meta, _ := documentMedia(doc)
		switch kind {
		case model.MessageSticker:
			return "preview.sticker", meta.Emoji
		case model.MessageVoice:
			return "preview.voice", ""
		case model.MessageMusic:
			return "preview.music", ""
		case model.MessageRound:
			return "preview.round", ""
		case model.MessageVideo:
			return "preview.video", ""
		case model.MessageGIF:
			return "preview.gif", ""
		}
		return "preview.file", ""
	}
	return "preview.attachment", ""
}

// page is where the next messages.getDialogs starts.
type page struct {
	date, id int
	peer     tg.InputPeerClass
}

// nextPage continues after the last dialog of the page just read.
func (l *list) nextPage(dialogs tg.ModifiedMessagesDialogs) (page, bool) {
	all := dialogs.GetDialogs()
	for i := len(all) - 1; i >= 0; i-- {
		d, ok := all[i].(*tg.Dialog)
		if !ok {
			continue
		}
		m, ok := l.messages[[2]int64{peerID(d.Peer), int64(d.TopMessage)}]
		if !ok {
			continue
		}
		peer, ok := l.inputPeer(d.Peer)
		if !ok {
			continue
		}
		var date int
		switch m := m.(type) {
		case *tg.Message:
			date = m.Date
		case *tg.MessageService:
			date = m.Date
		}
		return page{date: date, id: d.TopMessage, peer: peer}, true
	}
	return page{}, false
}

func (l *list) inputPeer(p tg.PeerClass) (tg.InputPeerClass, bool) {
	switch p := p.(type) {
	case *tg.PeerUser:
		if u := l.users[p.UserID]; u != nil {
			return &tg.InputPeerUser{UserID: u.ID, AccessHash: u.AccessHash}, true
		}
	case *tg.PeerChat:
		return &tg.InputPeerChat{ChatID: p.ChatID}, true
	case *tg.PeerChannel:
		if c := l.channels[p.ChannelID]; c != nil {
			return &tg.InputPeerChannel{ChannelID: c.ID, AccessHash: c.AccessHash}, true
		}
	}
	return nil, false
}

// snapshot returns the chats read so far and the folders over them. The
// slices are fresh: the store hands them to the UI as they are.
func (l *list) snapshot(filters []tg.DialogFilterClass) ([]model.Chat, []model.Folder) {
	chats := append([]model.Chat(nil), l.chats...)
	folders := folderList(l.self, filters, maps.Clone(l.entries))
	return chats, folders
}

// liveFromDialogs marks live the chats whose newest span reaches the newest
// message the dialog list names (tops), read at liveEpoch: the messages
// that come after it come as updates. See conversation.live.
func (s *Store) liveFromDialogs(ctx context.Context, tops map[int64]int, liveEpoch uint64) error {
	c := s.history
	c.mu.Lock()
	cache := c.cache
	c.mu.Unlock()
	if cache == nil {
		return nil
	}
	for chat, top := range tops {
		mark := cache.MarkOf(chat)
		span, ok, _, err := cache.SpanOf(ctx, chat, 0)
		if err != nil {
			return err
		}
		if ok && span.High >= top {
			c.mu.Lock()
			c.startLive(chat, liveEpoch, mark)
			c.mu.Unlock()
		}
	}
	return nil
}

func (s *Store) MediaActivity() *model.MediaActivity { return &s.mediaActivity }
