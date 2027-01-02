// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/historylog"
	"komarugram/internal/messenger/langpack"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/security"
	"komarugram/pkg/dcpool"
	"komarugram/pkg/middlewares/readonly"
	"komarugram/pkg/middlewares/retry"

	"github.com/gotd/td/telegram"
	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

type peerRecord struct {
	Migrated bool `json:",omitempty"`
	// Forbidden: a channel the account lost.
	Forbidden  bool `json:",omitempty"`
	NonContact bool `json:",omitempty"` // Confirmed by a full user object; older snapshots default to unknown.
	ID, Hash   int64
	Kind       string
	Name       string
	// First is a user's first name, which an action in a group is told
	// with; Name where there is none.
	First string `json:",omitempty"`
	Photo *avatarRecord
	// Rights is what the account may do in a group or channel.
	Rights   peerRights   `json:",omitempty"`
	Metadata peerMetadata `json:",omitempty"`
	// Username is a user's, or a public channel's or supergroup's, for
	// links and "via @bot".
	Username string `json:",omitempty"`
	// Contact: a user among the account's contacts, as the last full user
	// object told.
	Contact bool `json:",omitempty"`
	// Color is the color of the peer's name and quotes it chose, nil for
	// none (model.PeerColor; its Index -1 when it chose a pattern only).
	Color *model.PeerColor `json:",omitempty"`
	// InlinePlaceholder is a bot's of inline mode, empty for any other:
	// what the field shows greyed after `@bot `.
	InlinePlaceholder string `json:",omitempty"`
	// StoriesHidden: the account moved the peer's stories to the archive,
	// out of the list over the chats.
	StoriesHidden bool `json:",omitempty"`
	// StoriesMax is the latest of the peer's stories now, 0 for none, as
	// Telegram tells it with the peer (stories_max_id): whether it has
	// stories, before they are asked for.
	StoriesMax int `json:",omitempty"`
	// Community is the chat id of the community a channel or user is linked
	// to, 0 for none: also of those not in the list, found or opened by a
	// link.
	Community int64 `json:",omitempty"`
	// Collapsed: a community shown as one chat.
	Collapsed         bool                 `json:",omitempty"`
	OwnedBot          bool                 `json:"-"`
	CommunityDefaults *tg.ChatBannedRights `json:",omitempty"`
}

// key is the chat id of the peer p records.
func (p peerRecord) key() int64 {
	switch p.Kind {
	case "user":
		return peerID(&tg.PeerUser{UserID: p.ID})
	case "chat":
		return peerID(&tg.PeerChat{ChatID: p.ID})
	}
	return peerID(&tg.PeerChannel{ChannelID: p.ID})
}

// peerRights are what MessageRights and CanSend need of a peer.
type peerRights struct {
	BoostLevel            int                    `json:",omitempty"`
	PaidMessagesAvailable bool                   `json:",omitempty"`
	CanSetStickers        bool                   `json:",omitempty"`
	EmojiSet              *model.GroupStickerSet `json:",omitempty"`
	Stickers              *model.GroupStickerSet `json:",omitempty"`

	SlowModeSeconds                       int               `json:",omitempty"`
	SlowModeUntil                         int64             `json:",omitempty"`
	GroupDefaultsUntil                    int               `json:",omitempty"`
	GroupDefaults                         model.Restriction `json:",omitempty"`
	TagBlocked                            bool              `json:",omitempty"`
	PinBlocked                            bool              `json:",omitempty"`
	InviteBlocked                         bool              `json:",omitempty"`
	Megagroup, Forum, InfoBlocked         bool              `json:",omitempty"`
	HasGeo, ForumTabs, ForumSidebar       bool              `json:",omitempty"`
	HiddenHistory, CanSetUsername         bool              `json:",omitempty"`
	Management                            model.AdminRights `json:",omitempty"`
	CanViewStats                          bool              `json:",omitempty"`
	StatsDC                               int               `json:",omitempty"`
	Known, Admin, Gigagroup, Unrestricted bool
	// BoostsToLift is how many boosts more would make it Unrestricted.
	BoostsToLift        int `json:",omitempty"`
	Creator             bool
	Default, Personal   model.SendKind
	Until, DiscussionID int64
	HasDiscussion       bool
	// NoForwards: the chat protects its content.
	NoForwards bool `json:",omitempty"`
	// Broadcast: a channel, not a supergroup.
	Broadcast bool `json:",omitempty"`
	// Bot and Self tell users apart.
	Bot, Self bool `json:",omitempty"`
	// Delete: the account may delete anyone's messages (creator or admin).
	Delete bool `json:",omitempty"`
	// Post: the account may post to the channel.
	Post bool `json:",omitempty"`
	// ChangeInfo: the account may change the chat's photo, title and about
	// (Telegram Desktop's canEditInformation).
	ChangeInfo bool `json:",omitempty"`
	// Muted: the account may not send messages (banned, left, or members
	// may not write).
	Muted bool `json:",omitempty"`
	// DirectMessagesID is the chat of a channel's direct messages, 0 for
	// none; Monoforum marks that chat.
	DirectMessagesID int64 `json:",omitempty"`
	Monoforum        bool  `json:",omitempty"`
	// AutoTranslation: a channel whose owner turned autotranslation on,
	// translated without Premium.
	AutoTranslation bool `json:",omitempty"`
	// A news-only participant has both Left and InNews set.
	InNews bool `json:",omitempty"`
	Left   bool `json:",omitempty"`
	// Banned: the account may not send even as a member; JoinToSend, a
	// discussion group takes comments only from members.
	Banned     bool `json:",omitempty"`
	JoinToSend bool `json:",omitempty"`
	// JoinRequest: joining a supergroup waits for an admin's approval.
	JoinRequest bool `json:",omitempty"`
}

func (p peerRecord) input() tg.InputPeerClass {
	if p.Rights.Self {
		return &tg.InputPeerSelf{}
	}
	switch p.Kind {
	case "user":
		return &tg.InputPeerUser{UserID: p.ID, AccessHash: p.Hash}
	case "chat":
		return &tg.InputPeerChat{ChatID: p.ID}
	case "channel", "community":
		// A community is a channel of a kind: its photo is asked for so.
		return &tg.InputPeerChannel{ChannelID: p.ID, AccessHash: p.Hash}
	}
	return &tg.InputPeerEmpty{}
}

type conversation struct {
	topFetch topFetch
	// withheld is what was deleted and may still be undone: see withhold.go.
	withheld   model.Withholding
	ephemeral  ephemeralState
	manageView map[int64]memberAccess
	manageRev  map[int64]uint64
	welcomeRev map[int64]uint64
	// mediaDir is where the cache keeps large media, beside it when empty.
	mediaDir string
	// mediaLimit is the maximum of the media (SetMediaLimit).
	mediaLimit int64
	// serverOffset tells Telegram's clock minus this device's, nil before
	// the account connected.
	serverOffset  func() time.Duration
	persist       sync.Mutex
	avatars       map[int64]avatarSnapshot
	goneAvatars   map[int64]bool        // photos Telegram no longer has: avatarGone
	floodUntil    map[string]floodState // media Telegram refused: noteFloodWait
	top           map[int64]int
	globalDeleted map[int]bool
	mu            sync.Mutex
	apply         sync.Mutex
	ctx           context.Context
	account       string
	cache         *historycache.Cache
	api           *tg.Client
	pool          dcpool.Pool
	// peers are set with setPeer. newPeers are those changed since all were
	// kept, and peersKept is set while what is kept is what they are; names
	// and usernames are peerNames'. See kept_later.go.
	peers            map[int64]peerRecord
	newPeers         map[int64]bool
	peersKept        bool
	names, usernames map[int64]string
	later            keptLater
	histories        map[int64]*model.History
	// recent are the chats shown whose histories are loaded, the one shown
	// last at the end: see letGoHistories.
	recent []int64
	// epochs count the times a chat's history was started again at another
	// message (see Reveal); a page asked for in an earlier epoch is dropped.
	epochs map[int64]uint64
	// forbidden counts the channels lost (peerRecord.Forbidden).
	forbidden uint64
	// reveals are the messages the next history of a chat opens at.
	reveals map[int64]model.MessageID
	views   map[int64]model.Viewport
	refs    map[string]fileLocation
	touched map[model.MessageKey]uint64
	// touchedBefore is the last change of touched at touchedChecked: see touch.
	touchedBefore  uint64
	touchedChecked time.Time
	deleted        map[model.MessageKey]bool
	generation     uint64
	// cleared are the chats whose histories were cleared: see historyCleared.
	cleared        map[int64]clearedHistory
	deletedThrough map[deletionScope]int
	wg             sync.WaitGroup
	saves          chan viewSave
	closing        bool
	// watch polls the channels on screen that push no updates.
	watch channelPolls
	// threads are the discussions of channel posts, by their chat ids, and
	// threadIDs those ids by post.
	threads   map[int64]*thread
	threadIDs map[model.MessageKey]int64
	// lookups are single messages found apart from their history's pages.
	lookups map[model.MessageKey]*lookup
	// pinned are the chats' pinned messages.
	pinned map[int64]*pinned
	// pinLists are the lists of pinned messages opened, threads, by the chat
	// or the topic they are of.
	pinLists map[int64]int64
	// pinQueue is what is to be pinned and unpinned.
	pinQueue pinQueue
	// forums are the topics of the forums opened.
	forums map[int64]*forum
	// live are the chats whose newest span (historycache.Span) reaches
	// their newest message, so each new message that comes as an update
	// extends it: the updates come in order and without gaps, or say they
	// cannot (too long), and liveEpoch counts those times. The mark is the
	// cache's when the span reached it: clearing the span ends it too.
	live      map[int64]historycache.Mark
	liveEpoch uint64
	// firsts are the chats' first messages, when known: see noteFirst.
	firsts map[int64]int
	// unrevealed are the histories Reveal replaced, with their views, until
	// the history started again has messages: when it fails with none, the
	// one replaced comes back (finishPageAt).
	unrevealed map[int64]unrevealed
	// pace spaces the pages Telegram is asked for: see historyPacer.
	pace historyPacer
	// commonChain is the chain of the common box's chats, kept in the
	// cache; channelChain that of the channels whose own did not end in
	// this run, channelChains theirs, and chainSeq the last chain given
	// out: see chainOf.
	commonChain, channelChain, chainSeq int64
	// uncounted is set when the run could not be counted in the cache: the
	// channels have no chain then. It is guarded by mu.
	uncounted bool
	// held is set once an update was not kept, for want of room on the
	// disk: the state of the updates kept stays before it (full.go).
	held          atomic.Bool
	channelChains map[int64]int64
	// checks are the ranges shown before they were checked: see
	// history_check.go.
	checks historyChecks
	// pageNormal and pageActive are how many messages a page has, alone
	// and in a scroll that goes on: see pageLimit.
	pageNormal, pageActive int
	// drafts are the messages bots stream: see drafts.go.
	drafts streamedDrafts
	// pending are the account's messages on their way.
	pending       pendingMessages
	localStickers []model.Message
	// showLocalStickers: Local Premium's media is on. Off, they stay kept.
	showLocalStickers bool
	// previewFrom and previewLast are what preview, the list with the previews
	// of the messages on their way, was made of.
	previewFrom, preview []model.Chat
	previewLast          map[int64]model.Message
}

// unrevealed is a history Reveal replaced, and where it was viewed.
type unrevealed struct {
	history *model.History
	view    model.Viewport
	viewed  bool
}

type viewSave struct {
	view    model.Viewport
	layouts []model.MessageLayout
}

func newConversation() *conversation {
	c := &conversation{pageNormal: pageNormal, pageActive: pageActive, top: map[int64]int{}, globalDeleted: map[int]bool{}, ctx: context.Background(), peers: map[int64]peerRecord{}, histories: map[int64]*model.History{}, epochs: map[int64]uint64{}, reveals: map[int64]model.MessageID{}, views: map[int64]model.Viewport{}, refs: map[string]fileLocation{}, touched: map[model.MessageKey]uint64{}, deleted: map[model.MessageKey]bool{}, saves: make(chan viewSave, 64), live: map[int64]historycache.Mark{}, firsts: map[int64]int{}}
	return c
}

// SetMediaLimit sets the maximum size of the account's cached media, as
// model.StoragePolicy.Limit has it; it is called before Configure, or a write
// would hold them to the default.
func (s *Store) SetMediaLimit(limit int64) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mediaLimit = limit
	if c.cache != nil {
		c.cache.SetMediaLimit(limit)
	}
}

// SetMediaDir keeps the account's large media in dir; it is called before
// Configure.
func (s *Store) SetMediaDir(dir string) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	c.mediaDir = dir
}

func (s *Store) Configure(ctx context.Context, account, path string, p *security.Manager) error {
	if err := s.configureCache(ctx, account, func() (*historycache.Cache, error) {
		return historycache.OpenWithMediaDir(path, s.history.mediaDir, account, p)
	}); err != nil {
		return err
	}
	s.restoreTrialBalance(ctx)
	if err := s.restoreMediaTimers(ctx); err != nil {
		return err
	}
	if err := s.restoreOutgoing(ctx); err != nil {
		return err
	}
	if err := s.restorePins(ctx); err != nil {
		return err
	}
	return s.restoreLocalCollections(ctx)
}

// configureCache takes the cache that open opens, unless it has one, and what
// it keeps of the account.
func (s *Store) configureCache(ctx context.Context, account string, open func() (*historycache.Cache, error)) error {
	c := s.history
	c.mu.Lock()
	defer func() { c.mu.Unlock(); s.changed() }()
	// Configure runs again when the connection is made again: the cache
	// stays open, and what it holds is read anew.
	cache, e := c.cache, error(nil)
	if cache == nil {
		if cache, e = open(); e != nil {
			return e
		}
		cache.SetMediaLimit(c.mediaLimit)
		// The notices come on goroutines of their own, in any order: each
		// reads the state as it is then, and the last one keeps the last.
		var compactionMu sync.Mutex
		cache.OnCompaction(func() {
			compactionMu.Lock()
			state := cache.Compaction()
			s.compaction.Store(&state)
			compactionMu.Unlock()
			s.changed()
		})
		cache.OnFull(s.diskChanged)
		var rating inlineRating
		if _, e = cache.Get(ctx, inlineRatingKey, &rating); e != nil {
			cache.Close()
			return e
		}
		s.inline.recent.mu.Lock()
		s.inline.recent.data = rating
		s.inline.recent.mu.Unlock()
		c.cache = cache
		if k := s.keepSettings.Load(); k != nil {
			cache.SetKeep(k.Deleted, k.Edits)
		}
		j := &s.journal
		j.mu.Lock()
		j.wake, j.stop = make(chan struct{}, 1), make(chan struct{})
		if j.days > 0 {
			j.wake <- struct{}{}
		}
		j.mu.Unlock()
		if !cache.ReadOnly() {
			c.wg.Go(func() { s.journalWriter(cache) })
		}
		c.wg.Go(func() {
			for save := range c.saves {
				saveCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				start := diagnostics.Start()
				err := cache.SaveView(saveCtx, save.view, save.layouts)
				s.profileHistory("cache.save-view.written", save.view.ChatID, 0, int(save.view.AnchorMessageID), len(save.layouts), start, err)
				cancel()
				if err != nil {
					s.historyError(save.view.ChatID, err)
				}
			}
		})
	}
	c.account = account
	c.ctx = ctx
	if e = c.loadChains(ctx); e != nil {
		return e
	}
	historylog.Printf("configure account %s: histories kept %d", account, len(c.histories))
	chats, e := cachedDialogs(ctx, cache)
	if e != nil {
		return e
	}
	if c.peers, c.newPeers, e = keptPeers(ctx, cache); e != nil {
		return e
	}
	c.names, c.peersKept = nil, true
	if _, e = cache.Get(ctx, "tops", &c.top); e != nil {
		return e
	}
	var complete bool
	if _, e = cache.Get(ctx, "dialog-lists-complete", &complete); e != nil {
		return e
	}
	var recent []model.Chat
	if _, e = cache.Get(ctx, recentKey, &recent); e != nil {
		return e
	}
	var localInbox map[int64]inboxFlags
	if _, e = cache.Get(ctx, localInboxKey, &localInbox); e != nil {
		return e
	}
	var migrations map[int64]groupMigration
	if _, e = cache.Get(ctx, "group-migrations", &migrations); e != nil {
		return e
	}
	var entries map[int64]keptEntry
	if _, e = cache.Get(ctx, "dialog-entries", &entries); e != nil {
		return e
	}
	filterSelf, filters, e := cachedDialogFilters(ctx, cache)
	if e != nil {
		return e
	}
	var stories keptStoryState
	if _, e = cache.Get(ctx, storiesKey, &stories); e != nil {
		return e
	}
	s.stories.mu.Lock()
	if s.stories.peers == nil {
		s.stories.state, s.stories.peers = stories.State, stories.Peers
		s.stories.changedLocked()
	}
	s.stories.mu.Unlock()
	s.recent.mu.Lock()
	s.recent.list = recent
	s.recent.mu.Unlock()
	s.mu.Lock()
	if s.chats == nil {
		s.localInbox.flags = localInbox
		s.migrations = migrations
		s.chats, s.entries = chats, readEntries(entries)
		s.dialogsComplete.Store(complete)
	}
	if s.filterSelf == 0 && filterSelf != 0 {
		s.filterSelf, s.filters = filterSelf, filters
		s.folders = folderList(filterSelf, filters.Filters, s.entries)
	}
	s.mu.Unlock()
	return nil
}
func (s *Store) Close() (err error) {
	s.stopOutgoing()
	s.stopPins()
	s.stopOffline()
	c := s.history
	c.mu.Lock()
	if c.closing {
		c.mu.Unlock()
		return nil
	}
	c.closing = true
	if t := c.ephemeral.timer; t != nil {
		t.Stop()
	}
	c.ephemeral = ephemeralState{}
	if s.mediaTimers.stop != nil {
		close(s.mediaTimers.stop)
	}
	s.money.disconnect()
	s.stopChecks()
	langpack.Unwatch(s)
	c.watch.stopPolls()
	close(c.saves)
	if s.journal.stop != nil {
		close(s.journal.stop)
	}
	pool, cache := c.pool, c.cache
	c.mu.Unlock()
	// The account is another's to take once nothing is written any more.
	defer s.hold.close()
	c.wg.Wait()

	if pool != nil {
		err = errors.Join(err, pool.Close())
	}
	if cache != nil && cache.ReadOnly() {
		return errors.Join(err, cache.Close())
	}
	if cache != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// The peers whole, for a build of before to have them all.
		err = errors.Join(err, ifRoom(s.keepNow(ctx, true)))
		for _, v := range c.views {
			err = errors.Join(err, cache.SaveView(ctx, v, nil))
		}
		err = errors.Join(err, cache.Close())
	}
	return err
}

// Compaction implements model.CacheCompaction.
func (s *Store) Compaction() model.Compaction {
	if state := s.compaction.Load(); state != nil {
		return *state
	}
	return model.Compaction{}
}

func (s *Store) Cache() *historycache.Cache {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	return s.history.cache
}
func (s *Store) Attach(client *telegram.Client) {
	s.mu.Lock()
	cfg := client.Config()
	s.dc, s.megagroupMax = cfg.ThisDC, cfg.MegagroupSizeMax
	s.me.DC = s.dc
	self := s.me.ID
	s.mu.Unlock()
	s.endChainsWithoutState(self)
	s.ghost.mu.Lock()
	silent := s.ghost.silent
	s.ghost.mu.Unlock()
	c := s.history
	c.mu.Lock()
	c.api = client.API()
	c.serverOffset = client.ServerTimeOffset
	c.pool = dcpool.NewObservedPool(client, 4, func(dc int) []telegram.Middleware {
		chain := append([]telegram.Middleware{retry.Middleware()}, diagnostics.Middleware(c.account, dc)...)
		if silent {
			chain = append([]telegram.Middleware{readonly.Middleware()}, chain...)
		}
		return chain
	})
	c.mu.Unlock()
	historylog.Printf("attach: connected to DC %d", client.Config().ThisDC)
}

func (s *Store) Updates() *updates.Manager {
	return updates.New(s.updateConfig())
}

// UpdatesWithInbox is the account's update path once a protected secret
// inbox is available. The host must create a fresh manager on reconnect.
func (s *Store) UpdatesWithInbox(inbox *secretchat.Inbox) *secretchat.Manager {
	s.ghost.mu.Lock()
	readOnly := s.ghost.silent
	s.ghost.mu.Unlock()
	m := secretchat.NewManager(s.updateConfig(), inbox, readOnly)
	m.OnTyping = s.secretTyping
	return m
}

func (s *Store) RunSecrets(ctx context.Context, api secretchat.ExchangeAPI, inbox *secretchat.Inbox) error {
	s.secretConnected.Store(true)
	s.secretChanged()
	defer func() { s.secretConnected.Store(false); s.secretChanged() }()
	return s.Secrets.Run(ctx, api, inbox, s.secretChanged)
}

func (s *Store) updateConfig() updates.Config {
	// It starts from the state kept, and brings what was missed since.
	s.history.held.Store(false)
	return updates.Config{Handler: telegram.UpdateHandlerFunc(s.Handle), Storage: s.newUpdateStates(), AccessHasher: s.Cache(), MaxChannelDifferenceConcurrency: 2,
		OnTooLong: func() {
			s.endLive(0)
			s.refreshScheduledQueues()
			s.reloadDialogs()
		},
		OnChannelTooLong: func(id int64) {
			chat := peerID(&tg.PeerChannel{ChannelID: id})
			s.endLive(chat)
			s.history.mu.Lock()
			s.requestSchedule(chat)
			s.history.mu.Unlock()
			s.resync(chat)
			// Mentions and reactions may be among what was missed.
			s.refreshMarks(chat)
			// So is the chat's last message: no update brings it.
			s.fetchTops([]int64{chat}, true)
		}}
}

// endLive ends the live span of chat, or of every chat for 0: updates were
// missed, and the next message may not follow the newest one kept.
func (s *Store) endLive(chat int64) {
	c := s.history
	c.mu.Lock()
	c.liveEpoch++
	historylog.Printf("end live chat=%d (0: all)", chat)
	if chat == 0 {
		clear(c.live)
	} else {
		delete(c.live, chat)
	}
	// What was missed may have changed what the cache holds too.
	c.endChain(chat)
	historylog.Printf("chain chat=%d (0: all) ended: common chain %d", chat, c.commonChain)
	c.mu.Unlock()
	if chat == 0 {
		s.keepCommonChain()
	}
}

// startLive marks chat live when the history read at liveEpoch epoch
// reached its newest message: see conversation.live. A channel the account
// is not in sends no updates, and is never live.
func (c *conversation) startLive(chat int64, epoch uint64, mark historycache.Mark) {
	if c.liveEpoch == epoch && !c.peers[chat].Rights.Left {
		c.live[chat] = mark.Tail()
	}
}

// extendLive adds new messages that came as updates to their chats' live
// spans.
func (s *Store) extendLive(ctx context.Context, msgs []model.Message) error {
	for _, m := range msgs {
		c := s.history
		c.mu.Lock()
		mark, live := c.live[m.Key.ChatID]
		cache, epoch := c.cache, c.liveEpoch
		chain, chained := c.chainOf(m.Key.ChatID)
		c.mu.Unlock()
		if !live || cache == nil {
			continue
		}
		id := int(m.Key.MessageID)
		top, ok, _, e := cache.SpanOf(ctx, m.Key.ChatID, 0)
		if e != nil {
			return s.unkept("read a span", e)
		}
		low := id
		if ok {
			low = min(top.High, id)
		}
		c.mu.Lock()
		_, still := c.live[m.Key.ChatID]
		still = still && c.liveEpoch == epoch
		c.mu.Unlock()
		if !still {
			continue
		}
		if _, e = cache.AddSpanSince(ctx, mark, low, max(id, low)); errors.Is(e, historycache.ErrCut) || s.unkept("keep a span", e) != nil {
			// Cleared, or not kept, the span is not there to be extended.
			c.mu.Lock()
			if c.live[m.Key.ChatID] == mark {
				delete(c.live, m.Key.ChatID)
			}
			c.mu.Unlock()
			continue
		} else if e != nil {
			return e
		}
		// A live span verified up to its newest message stays verified:
		// the message follows it.
		if chained && ok {
			if verified, e := cache.Verified(ctx, m.Key.ChatID, top.High, top.High, chain); e != nil {
				return e
			} else if verified {
				if e = s.verify(ctx, cache, mark, m.Key.ChatID, low, max(id, low), chain); e != nil {
					return e
				}
			}
		}
	}
	return nil
}
func (s *Store) historyError(chat int64, e error) {
	c := s.history
	c.mu.Lock()
	h := c.histories[chat]
	if h != nil {
		h.Err = e
	}
	historylog.Printf("history error chat=%d (not of a page): %v; %s", chat, e, historyState(h))
	c.mu.Unlock()
	s.changed()
}
func (s *Store) rememberPeers(users []tg.UserClass, chats []tg.ChatClass) {
	c := s.history
	c.mu.Lock()
	var moves []groupMove
	defer func() {
		c.mu.Unlock()
		for _, move := range moves {
			s.moveGroup(move)
		}
	}()
	for _, u := range users {
		if u, ok := u.(*tg.User); ok {
			key := peerID(&tg.PeerUser{UserID: u.ID})
			// Set once it is whole: what it is halfway is not what it was.
			p, ok := c.peers[key]
			if !u.Min || !ok {
				p = peerRecord{ID: u.ID, Hash: u.AccessHash, Kind: "user", NonContact: !u.Min && !u.Contact && !u.MutualContact && !u.Deleted, Name: personName(u), Rights: peerRights{Known: true, Bot: u.Bot, Self: u.Self, Muted: u.Deleted}, Username: userUsername(u), InlinePlaceholder: u.BotInlinePlaceholder, Metadata: peerMetadata{Known: true, Badges: userBadges(u, time.Now())}, OwnedBot: p.OwnedBot}
			} else {
				p.Name = personName(u)
				if name := userUsername(u); name != "" {
					p.Username = name
				}
			}
			if u.Status != nil {
				s.setPresence(u.ID, u.Status)
			}
			if color, ok := u.GetColor(); ok {
				p.Color = colorOf(color)
			} else if !u.Min {
				p.Color = nil
			}
			if !u.Min {
				p.Contact = u.Contact
			}
			if u.Contact || u.MutualContact {
				p.NonContact = false
			}
			p.First = strings.TrimSpace(u.FirstName)
			if !u.Min {
				p.StoriesHidden = u.StoriesHidden
				p.Community = linkedCommunity(u.GetLinkedCommunityID())
				p.StoriesMax = storiesMax(u.GetStoriesMaxID())
				if u.StoriesUnavailable {
					p.StoriesMax = 0
				}
			}
			if photo, ok := u.Photo.(*tg.UserProfilePhoto); ok {
				p.Photo = &avatarRecord{photo.PhotoID, photo.DCID, photo.HasVideo, photo.StrippedThumb}
			} else if !u.Min {
				p.Photo = nil
			}
			c.setPeer(key, p)
		}
	}
	for _, ch := range chats {
		switch ch := ch.(type) {
		case *tg.Chat:
			id := peerID(&tg.PeerChat{ChatID: ch.ID})
			if to, ok := ch.MigratedTo.(*tg.InputChannel); ok && to.ChannelID != 0 {
				moves = append(moves, groupMove{id, to.ChannelID, to.AccessHash, ch.Title})
			}
			rights := groupRights(ch)
			if c.peers[id].Migrated {
				rights.Left, rights.Muted, rights.ChangeInfo = true, true, false
			}
			c.setPeer(id, peerRecord{ID: ch.ID, Kind: "chat", Name: ch.Title, Photo: chatAvatar(ch.Photo), Rights: rights, Migrated: c.peers[id].Migrated, Metadata: peerMetadata{Known: true, MembersKnown: true, Members: ch.ParticipantsCount}})
		case *tg.ChatForbidden:
			key := peerID(&tg.PeerChat{ChatID: ch.ID})
			c.setPeer(key, peerRecord{ID: ch.ID, Kind: "chat", Name: ch.Title, Rights: peerRights{Muted: true}, Migrated: c.peers[key].Migrated, Metadata: c.peers[key].Metadata})
		case *tg.ChannelForbidden:
			key := peerID(&tg.PeerChannel{ChannelID: ch.ID})
			c.setPeer(key, peerRecord{ID: ch.ID, Hash: ch.AccessHash, Kind: "channel", Name: ch.Title, Forbidden: true, Rights: peerRights{Muted: true, Broadcast: ch.Broadcast}, Metadata: c.peers[key].Metadata})
		case *tg.Channel:
			key := peerID(&tg.PeerChannel{ChannelID: ch.ID})
			p, ok := c.peers[key]
			if old := p; !ch.Min || !ok {
				p = peerRecord{ID: ch.ID, Hash: ch.AccessHash, Kind: "channel", Name: ch.Title, Rights: channelRights(ch), Username: channelUsername(ch), Metadata: old.Metadata}
				p.Rights.Unrestricted, p.Rights.BoostsToLift = old.Rights.Unrestricted, old.Rights.BoostsToLift
				if ch.SlowmodeEnabled {
					p.Rights.SlowModeSeconds, p.Rights.SlowModeUntil = old.Rights.SlowModeSeconds, old.Rights.SlowModeUntil
				}
				p.Rights.CanViewStats, p.Rights.StatsDC = old.Rights.CanViewStats, old.Rights.StatsDC
				p.Rights.HiddenHistory, p.Rights.CanSetUsername = old.Rights.HiddenHistory, old.Rights.CanSetUsername
				if ch.Megagroup && !ch.Left {
					p.Rights.Stickers = old.Rights.Stickers
					p.Rights.EmojiSet = old.Rights.EmojiSet
					p.Rights.CanSetStickers = old.Rights.CanSetStickers && p.Rights.Admin
					p.Rights.PaidMessagesAvailable = old.Rights.PaidMessagesAvailable
				}
				if ch.HasLink {
					p.Rights.DiscussionID = old.Rights.DiscussionID
				}
			}
			if color, ok := ch.GetColor(); ok {
				p.Color = colorOf(color)
			} else if !ch.Min {
				p.Color = nil
			}
			if level, ok := ch.GetLevel(); ok {
				p.Rights.BoostLevel = level
			}
			p.rememberChannelMetadata(ch)
			if !ch.Min && !ch.StoriesHiddenMin {
				p.StoriesHidden = ch.StoriesHidden
			}
			if !ch.Min {
				p.Community = linkedCommunity(ch.GetLinkedCommunityID())
				p.StoriesMax = storiesMax(ch.GetStoriesMaxID())
				if ch.StoriesUnavailable {
					p.StoriesMax = 0
				}
			}
			if ch.Min && p.Rights.Known {
				p.Rights.Forum, p.Rights.ForumTabs, p.Rights.ForumSidebar = ch.Forum, ch.ForumTabs, ch.ForumSidebar
				p.Rights.HasGeo = ch.HasGeo
				p.Rights.Default = bannedKinds(ch.DefaultBannedRights)
				if _, ok := ch.GetDefaultBannedRights(); ok {
					p.Rights.setChangeInfo(ch.DefaultBannedRights.ChangeInfo)
					if p.Rights.Megagroup {
						p.Rights.GroupDefaults = groupRestrictions(ch.DefaultBannedRights).Flags
						p.Rights.GroupDefaultsUntil = ch.DefaultBannedRights.UntilDate
					}
				}
				p.Rights.JoinToSend = ch.JoinToSend
				p.Rights.JoinRequest = ch.JoinRequest
				p.Rights.Gigagroup = p.Rights.Gigagroup || ch.Gigagroup
				p.Rights.HasDiscussion = ch.HasLink
				if !ch.HasLink {
					p.Rights.DiscussionID = 0
				}
			}
			if !ch.Min || ch.Photo != nil {
				p.Photo = chatAvatar(ch.Photo)
			}
			c.setPeer(key, p)
		case *tg.Community:
			key := peerID(&tg.PeerChannel{ChannelID: ch.ID})
			if old, ok := c.peers[key]; ch.Min && ok {
				// A min community has no access hash of its own.
				old.Name, old.Photo = ch.Title, chatAvatar(ch.Photo)
				c.setPeer(key, old)
				continue
			}
			_, admin := ch.GetAdminRights()
			c.setPeer(key, peerRecord{
				ID: ch.ID, Hash: ch.AccessHash, Kind: "community", Name: ch.Title, Photo: chatAvatar(ch.Photo),
				CommunityDefaults: &ch.DefaultBannedRights, Collapsed: ch.CollapsedInDialogs,
				Rights: peerRights{Known: true, Left: ch.Left, Creator: ch.Creator, Admin: ch.Creator || admin,
					ChangeInfo: ch.Creator || ch.AdminRights.ChangeInfo, Management: adminRights(ch.AdminRights), Muted: true},
			})
		case *tg.CommunityForbidden:
			key := peerID(&tg.PeerChannel{ChannelID: ch.ID})
			c.setPeer(key, peerRecord{ID: ch.ID, Hash: ch.AccessHash, Kind: "community", Name: ch.Title, Rights: peerRights{Muted: true}})
		}
	}
}
func (s *Store) OpenChat(chat int64) {
	if isThread(chat) {
		// OpenComments loads it.
		return
	}
	c := s.history
	c.mu.Lock()
	if c.closing || c.cache == nil || c.histories[chat] != nil {
		c.mu.Unlock()
		return
	}
	c.histories[chat] = &model.History{LoadingOlder: true, HasOlder: true}
	epoch := c.epochs[chat]
	reveal, revealing := c.reveals[chat]
	// The supergroup joins the end of the basic group, regardless of
	// where the latter was left before the conversion.
	if !revealing && c.peers[chat].Migrated {
		revealing = true
	}
	delete(c.reveals, chat)
	connected := c.api != nil
	// A store that follows keeps where its own window left a chat to itself.
	own, left := c.views[chat]
	left = left && s.Following()
	c.mu.Unlock()
	historylog.Printf("open chat=%d epoch=%d reveal=%d revealing=%t online=%t", chat, epoch, reveal, revealing, connected)
	c.wg.Go(func() {
		start := diagnostics.Start()
		var v model.Viewport
		unread := false
		found, e := c.cache.Get(c.ctx, fmt.Sprintf("viewport/%d", chat), &v)
		if e = s.spare("read where a chat was left", e); e != nil {
			s.finishPageAt(epoch, chat, 0, nil, false, e)
			return
		}
		if left {
			v, found = own, true
		}
		if revealing {
			v = model.Viewport{AccountID: c.account, ChatID: chat, AnchorMessageID: reveal, AtEnd: reveal == 0, UpdatedAt: time.Now()}
			found = true
		} else if !found || v.AtEnd {
			// Not opened here, or left at its end: at its first unread.
			if u, ok := s.unreadView(chat, true); ok {
				v, found, unread = u, true, true
			}
		}
		anchor := 0
		if found && !v.AtEnd {
			anchor = int(v.AnchorMessageID)
		}
		msgs, e := c.cache.Around(c.ctx, chat, anchor, 200)
		e = s.spare("read a history", e)
		for i, m := range msgs {
			msgs[i] = s.applyLocalEmoji(c.ctx, m)
		}
		s.profileHistory("cache.open-around", chat, 0, anchor, len(msgs), start, e)
		c.mu.Lock()
		online := c.api != nil
		c.mu.Unlock()
		// Offline the cache is all there is to show.
		if (revealing && reveal != 0 || unread && online) && !slices.ContainsFunc(msgs, func(m model.Message) bool { return m.Key.MessageID == model.MessageID(anchor) }) {
			// The cache does not have the message, so what it has around
			// it is from elsewhere in the history, as the last message
			// alone of a chat never opened: wait for Telegram's page.
			msgs = nil
		}
		c.mu.Lock()
		if c.epochs[chat] != epoch {
			historylog.Printf("open chat=%d epoch=%d dropped: the history is of epoch %d now", chat, epoch, c.epochs[chat])
			c.mu.Unlock()
			return
		}
		if found {
			c.views[chat] = v
		}
		h := c.histories[chat]
		h.Messages = msgs
		h.Revision++
		h.HasNewer = anchor != 0
		historylog.Printf("open chat=%d from the cache: anchor=%d view=%t atEnd=%t unread=%t online=%t err=%v; %s", chat, anchor, found, v.AtEnd, unread, online, e, historyState(h))
		c.mu.Unlock()
		s.changed()
		if e != nil {
			s.finishPageAt(epoch, chat, 0, nil, false, e)
			return
		}
		s.fetchAt(epoch, chat, 0, anchor)
	})
}

// unreadView is where a chat not opened here before opens: at its first
// message not read, when it has any. Opened at its end, it would be read
// whole, and the account's other devices would lose where it stopped
// reading.
func (s *Store) unreadView(chat int64, ask bool) (model.Viewport, bool) {
	var read model.MessageID
	unread := false
	for _, ch := range s.allDialogs() {
		if ch.ID == chat && ch.Unread > 0 {
			read, unread = ch.ReadInbox, true
		}
	}
	if unread && read == 0 && ask {
		// Dialogs kept before they had it, or not loaded yet, lack it.
		read = s.readInbox(chat)
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	// Without what was read nothing tells where the unread messages begin.
	if read <= 0 || int(read) >= c.top[chat] {
		return model.Viewport{}, false
	}
	return model.Viewport{AccountID: c.account, ChatID: chat, AnchorMessageID: read + 1, UpdatedAt: time.Now()}, true
}

// OpenUnread implements model.UnreadOpener for a history kept from before:
// OpenChat opens one not loaded at its first unread itself. Left at its end,
// it opens at its first unread message; elsewhere it stays where it was.
func (s *Store) OpenUnread(chat int64) {
	if isThread(chat) {
		return
	}
	c := s.history
	c.mu.Lock()
	h := c.histories[chat]
	v, ok := c.views[chat]
	c.mu.Unlock()
	if h == nil || ok && !v.AtEnd {
		return
	}
	u, ok := s.unreadView(chat, false)
	if !ok {
		return
	}
	c.mu.Lock()
	if c.histories[chat] == h && slices.ContainsFunc(h.Messages, func(m model.Message) bool { return m.Key.MessageID == u.AnchorMessageID }) {
		c.views[chat] = u
		c.mu.Unlock()
		return
	}
	c.mu.Unlock()
	s.reveal(chat, u.AnchorMessageID, false)
}

// readInbox asks Telegram what chat was read up to, which it keeps in the
// chat's dialog; 0 without a connection or on an error.
func (s *Store) readInbox(chat int64) model.MessageID {
	c := s.history
	c.mu.Lock()
	api, ctx, peer := c.api, c.ctx, c.peers[chat]
	c.mu.Unlock()
	if api == nil || peer.ID == 0 {
		return 0
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := api.MessagesGetPeerDialogs(ctx, []tg.InputDialogPeerClass{&tg.InputDialogPeer{Peer: peer.input()}})
	if err != nil {
		return 0
	}
	var read model.MessageID
	for _, d := range res.Dialogs {
		if d, ok := d.(*tg.Dialog); ok && peerID(d.Peer) == chat {
			read = model.MessageID(d.ReadInboxMaxID)
		}
	}
	if read == 0 {
		return 0
	}
	s.mu.Lock()
	chats := append([]model.Chat(nil), s.chats...)
	for i := range chats {
		if chats[i].ID == chat {
			chats[i].ReadInbox = max(chats[i].ReadInbox, read)
		}
	}
	s.chats = chats
	s.mu.Unlock()
	return read
}

// Reveal implements model.MessageRevealer. The chat's history is dropped
// and loaded again around the message the next time the chat is opened;
// pages already asked for are of the old history, and are dropped too.
func (s *Store) Reveal(chat int64, id model.MessageID) {
	if isThread(chat) {
		s.revealThreadAt(chat, id)
		return
	}
	s.reveal(chat, id, false)
}

// RevealFirst implements model.HistoryEnds: Telegram is asked for the
// messages from id 1 on, which are the oldest the chat has. A thread's
// history, which is not kept, is replaced at once: see revealThread.
func (s *Store) RevealFirst(chat int64) bool {
	if isThread(chat) {
		return s.revealThread(chat, true)
	}
	s.reveal(chat, 1, false)
	return true
}

// RevealLast implements model.HistoryEnds.
func (s *Store) RevealLast(chat int64) bool {
	if isThread(chat) {
		return s.revealThread(chat, false)
	}
	s.reveal(chat, 0, true)
	return true
}

// reveal drops chat's history to load it again around id, or at its end.
func (s *Store) reveal(chat int64, id model.MessageID, atEnd bool) {
	c := s.history
	c.mu.Lock()
	c.epochs[chat]++
	historylog.Printf("reveal chat=%d at=%d atEnd=%t epoch=%d; dropped %s", chat, id, atEnd, c.epochs[chat], historyState(c.histories[chat]))
	// The history shown is kept until the one started again has messages:
	// see unrevealed. A reveal while another is on its way keeps the one
	// the first replaced.
	if _, pending := c.unrevealed[chat]; !pending {
		if old := c.histories[chat]; old != nil && len(old.Messages) > 0 {
			if c.unrevealed == nil {
				c.unrevealed = map[int64]unrevealed{}
			}
			view, viewed := c.views[chat]
			c.unrevealed[chat] = unrevealed{history: old, view: view, viewed: viewed}
		}
	}
	delete(c.histories, chat)
	c.reveals[chat] = id
	c.views[chat] = model.Viewport{AccountID: c.account, ChatID: chat, AnchorMessageID: id, AtEnd: atEnd, UpdatedAt: time.Now()}
	c.mu.Unlock()
	s.changed()
}

func (s *Store) History(chat int64) model.History {
	if model.IsSecretDialog(chat) {
		return model.History{}
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if h := c.histories[chat]; h != nil {
		out := *h
		out.Messages = c.shownMessages(chat, h)
		c.withhold(chat, &out, true)
		return out
	}
	return model.History{LoadingOlder: true}
}
func (s *Store) Viewport(chat int64) (model.Viewport, bool) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	v, ok := c.views[chat]
	return v, ok
}
func (s *Store) SaveView(v model.Viewport, ls []model.MessageLayout) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.cache == nil || c.closing || isThread(v.ChatID) {
		// A thread's id lasts only for the session: there is nothing to
		// keep.
		return
	}
	v.AccountID = c.account
	c.views[v.ChatID] = v
	if c.cache.ReadOnly() {
		return
	}
	// UI callers coalesce writes; bounded queue applies backpressure only by dropping
	// intermediate measurements, never the in-memory authoritative anchor.
	select {
	case c.saves <- viewSave{v, append([]model.MessageLayout(nil), ls...)}:
		s.profileHistory("cache.save-view.queued", v.ChatID, 0, int(v.AnchorMessageID), len(ls), time.Time{}, nil)
	default:
		s.profileHistory("cache.save-view.dropped", v.ChatID, 0, int(v.AnchorMessageID), len(ls), time.Time{}, nil)
		historylog.Printf("save chat=%d DROPPED, the queue full: %d layouts lost", v.ChatID, len(ls))
	}
}
func (s *Store) Layouts(chat int64, env model.RenderEnvironment) []model.MessageLayout {
	if isThread(chat) {
		return nil
	}
	c := s.history
	c.mu.Lock()
	cache := c.cache
	c.mu.Unlock()
	if cache == nil {
		return nil
	}
	start := diagnostics.Start()
	ls, e := cache.Layouts(c.ctx, chat, env)
	s.profileHistory("cache.layout-read", chat, 0, 0, len(ls), start, e)
	// The history lays its rows out without the heights kept, while the
	// cache is compacted.
	if e != nil && !errors.Is(e, historycache.ErrBusy) {
		s.historyError(chat, e)
	}
	return ls
}
func (s *Store) LoadOlder(chat int64) {
	if model.IsSecretDialog(chat) {
		return
	}
	if isThread(chat) {
		s.loadOlderComments(chat)
		return
	}
	s.page(chat, -1)
}
func (s *Store) LoadNewer(chat int64) {
	if model.IsSecretDialog(chat) {
		return
	}
	if isThread(chat) {
		s.loadNewerComments(chat)
		return
	}
	s.page(chat, 1)
}
func (s *Store) page(chat int64, dir int) {
	c := s.history
	c.mu.Lock()
	h := c.histories[chat]
	if c.closing || h == nil || h.LoadingOlder || h.LoadingNewer || len(h.Messages) == 0 {
		why := "closing"
		switch {
		case c.closing:
		case h == nil:
			why = "no history"
		case h.LoadingOlder || h.LoadingNewer:
			why = "loading"
		default:
			why = "no messages"
		}
		refusals.refuse(chat, dir, why, h)
		c.mu.Unlock()
		return
	}
	anchor := int(h.Messages[0].Key.MessageID)
	if dir > 0 {
		if !h.HasNewer {
			refusals.refuse(chat, dir, "no newer", h)
			c.mu.Unlock()
			return
		}
		anchor = int(h.Messages[len(h.Messages)-1].Key.MessageID)
		h.LoadingNewer = true
	} else {
		if !h.HasOlder {
			refusals.refuse(chat, dir, "no older", h)
			c.mu.Unlock()
			return
		}
		h.LoadingOlder = true
	}
	refusals.refuse(chat, dir, "", h)
	if h.Err != nil {
		historylog.Printf("page chat=%d dir=%d clears err=%v", chat, dir, h.Err)
	}
	h.Err = nil
	epoch := c.epochs[chat]
	c.mu.Unlock()
	c.wg.Go(func() { ; s.guardedFetch(epoch, chat, dir, anchor) })
}

// resync reads chat's history again from Telegram, or every chat's for 0:
// updates were missed, or the dialogs were read again. A history on screen
// is read again where it is; one opened before and hidden now is dropped,
// to be read when it is opened again (UI asks for it on each frame), since
// reading every chat opened in the session at once floods Telegram. The
// threads of a chat, shown or not, only learn that messages may follow
// theirs: see missedInThread.
func (s *Store) resync(chat int64) {
	c := s.history
	c.mu.Lock()
	c.missedPins(chat)
	var ids, empty []int64
	dropped := false
	for id, h := range c.histories {
		if t := c.threads[id]; t != nil && t.pins != 0 {
			// It follows the pinned messages, asked for again.
			continue
		}
		if isThread(id) {
			if group, _ := c.threadChat(id); chat == 0 || group == chat {
				if c.missedInThread(id, h) {
					empty = append(empty, id)
				}
				dropped = true
			}
			continue
		}
		if chat != 0 && id != chat {
			continue
		}
		if c.watch.shown(id) {
			if !h.LoadingOlder && !h.LoadingNewer {
				ids = append(ids, id)
				historylog.Printf("resync chat=%d shown: read again; %s", id, historyState(h))
			} else {
				historylog.Printf("resync chat=%d shown and loading: LEFT AS IT IS; %s", id, historyState(h))
			}
			continue
		}
		historylog.Printf("resync chat=%d hidden: dropped; %s", id, historyState(h))
		delete(c.unrevealed, id)
		c.epochs[id]++
		delete(c.histories, id)
		dropped = true
	}
	c.mu.Unlock()
	for _, id := range ids {
		s.Reload(id)
	}
	for _, id := range empty {
		s.revealThread(id, false)
	}
	if dropped {
		s.changed()
	}
}

// MessagesCleared is told that messages of chat were cleared from the cache:
// a history loaded whose end went with them is read again, or let go, as after
// updates missed.
func (s *Store) MessagesCleared(chat int64) {
	c := s.history
	c.mu.Lock()
	cache, ctx, top, loaded := c.cache, c.ctx, c.top[chat], c.histories[chat] != nil
	c.mu.Unlock()
	if cache == nil || !loaded {
		return
	}
	if span, ok, _, err := cache.SpanOf(ctx, chat, 0); err == nil && (!ok || span.High < top) {
		s.resync(chat)
	}
}

func (s *Store) Reload(chat int64) {
	if isThread(chat) {
		s.retryThread(chat)
		return
	}
	c := s.history
	c.mu.Lock()
	h := c.histories[chat]
	if c.closing || h == nil || h.LoadingOlder || h.LoadingNewer {
		historylog.Printf("reload chat=%d refused: closing=%t; %s", chat, c.closing, historyState(h))
		c.mu.Unlock()
		return
	}
	anchor := 0
	if v, ok := c.views[chat]; ok && !v.AtEnd {
		anchor = int(v.AnchorMessageID)
	}
	historylog.Printf("reload chat=%d anchor=%d; %s", chat, anchor, historyState(h))
	h.LoadingOlder = true
	epoch := c.epochs[chat]
	c.mu.Unlock()
	c.wg.Go(func() { ; s.guardedFetch(epoch, chat, 0, anchor) })
}

// guardedFetch turns a panic while converting a server page into a page error,
// which the history shows with a retry, instead of ending the process.
func (s *Store) guardedFetch(epoch uint64, chat int64, dir, anchor int) {
	defer crash.Recover("history fetch", func(p *crash.Panic) {
		historylog.Printf("fetch chat=%d dir=%d anchor=%d PANIC: %v", chat, dir, anchor, p)
		s.finishPageAt(epoch, chat, dir, nil, false, p)
	})
	s.fetchAt(epoch, chat, dir, anchor)
}

// fetch reads a page of the chat's current history.
func (s *Store) fetch(chat int64, dir, anchor int) {
	s.history.mu.Lock()
	epoch := s.history.epochs[chat]
	s.history.mu.Unlock()
	s.fetchAt(epoch, chat, dir, anchor)
}

// fetchAt reads a page of the history of epoch: see finishPageAt.
func (s *Store) fetchAt(epoch uint64, chat int64, dir, anchor int) {
	started := diagnostics.Start()
	if !started.IsZero() {
		defer func() { s.profileHistory("history.fetch", chat, dir, anchor, 0, started, nil) }()
	}
	c := s.history
	c.mu.Lock()
	api, peer, start, liveEpoch, top := c.api, c.peers[chat], c.generation, c.liveEpoch, c.top[chat]
	chain, chained := c.chainOf(chat)
	limit, active := c.pageNormal, c.pageActive
	if h := c.histories[chat]; h != nil {
		h.Offline = api == nil
	}
	parent := c.ctx
	c.mu.Unlock()
	trace := traceFetch(epoch, chat, dir, anchor, api != nil, peer.Kind)
	defer trace.done()
	if e := parent.Err(); e != nil {
		trace.note("the store's context ended already: %v", e)
	}
	ctx, cancel := context.WithTimeout(parent, 30*time.Second)
	defer cancel()

	var cached []model.Message
	if dir != 0 {
		// The scroll goes on: the checks wait for it to rest, and its
		// pages are larger.
		if s.pageActivity() {
			limit = active
		}
		trace.note("page of %d", limit)
		var err error
		cacheStart := diagnostics.Start()
		trace.at("cache page")
		cached, err = c.cache.Page(ctx, chat, anchor, dir, limit)
		if err = s.spare("read a page", err); err != nil {
			cached = nil
		}
		trace.note("cache page: %d messages, err=%v", len(cached), err)
		s.profileHistory("cache.page-read", chat, dir, anchor, len(cached), cacheStart, err)
		if err != nil {
			s.finishPageAt(epoch, chat, dir, nil, false, err)
			return
		}
	}
	if api == nil || peer.Kind == "" {
		s.profileHistory("history.cache-only", chat, dir, anchor, len(cached), time.Time{}, nil)
		trace.note("CACHE ONLY (online=%t peer=%q): %d messages", api != nil, peer.Kind, len(cached))
		trace.at("note first (cache only)")
		if dir <= 0 {
			s.noteFirst(ctx, chat, cached)
		}
		if dir != 0 {
			s.finishPageAt(epoch, chat, dir, cached, len(cached) >= limit, nil, start)
		} else {
			s.finishPageAt(epoch, chat, dir, nil, true, nil, start)
		}
		return
	}
	if chained && s.verifiedPage(ctx, chat, cached, dir, anchor, limit, chain) {
		// The cache can vouch for the page: Telegram is not asked for it.
		trace.note("FROM THE CACHE, verified at chain %d: %d messages", chain, len(cached))
		trace.at("note first (verified)")
		if dir < 0 {
			s.noteFirst(ctx, chat, cached)
		}
		s.finishPageAt(epoch, chat, dir, cached, len(cached) >= limit, nil, start)
		return
	}
	if low, high, whole := s.wholePage(chat, cached, dir, anchor, limit); whole {
		// The cache has the page whole but cannot vouch for it: it is
		// shown at once, and checked when the scroll rests.
		trace.note("FROM THE CACHE, not verified: %d messages, %d..%d to check", len(cached), low, high)
		if dir < 0 {
			s.noteFirst(ctx, chat, cached)
		}
		s.queueCheck(rangeCheck{chat: chat, low: low, high: high, chain: chain, chained: chained})
		s.finishPageAt(epoch, chat, dir, cached, len(cached) >= limit, nil, start)
		return
	}
	req := historyRequest(peer.input(), dir, anchor, limit)
	trace.at("paced")
	waited, e := c.pace.wait(ctx)
	if waited > 0 {
		trace.note("paced %s", waited.Round(time.Millisecond))
	}
	var result tg.MessagesMessagesClass
	if e == nil {
		trace.at("messages.getHistory")
		result, e = api.MessagesGetHistory(ctx, req)
	}
	if e != nil {
		trace.note("messages.getHistory offset=%d add=%d failed: %v; %d from the cache instead", req.OffsetID, req.AddOffset, e, len(cached))
		if tgerr.Is(e, "CHANNEL_PRIVATE") {
			c.channelLost(chat)
		}
		if len(cached) > 0 {
			s.finishPageAt(epoch, chat, dir, cached, true, nil, start)
		} else if left := s.keptOfGone(ctx, epoch, chat, dir, e); len(left) > 0 {
			s.finishPageAt(epoch, chat, dir, left, false, nil, start)
		} else if peer.Migrated && tgerr.Is(e, goneChat...) {
			// The account joined the supergroup after the upgrade: the
			// basic group is not its, and nothing precedes the supergroup.
			s.finishPageAt(epoch, chat, dir, nil, false, nil)
		} else {
			s.finishPageAt(epoch, chat, dir, nil, false, e)
		}
		return
	}
	modified, ok := result.AsModified()
	if !ok {
		trace.note("messages.getHistory: NOT MODIFIED (%T)", result)
		s.finishPageAt(epoch, chat, dir, nil, false, nil)
		return
	}
	if historylog.On() {
		ids := make([]int, 0, len(modified.GetMessages()))
		for _, m := range modified.GetMessages() {
			ids = append(ids, m.GetID())
		}
		low, high, end, spanned := pageSpan(ids, dir, anchor, req.Limit)
		trace.note("messages.getHistory offset=%d add=%d limit=%d: %d messages (%T) span %d..%d end=%t ok=%t", req.OffsetID, req.AddOffset, req.Limit, len(ids), result, low, high, end, spanned)
	}
	s.rememberPeers(modified.GetUsers(), modified.GetChats())
	for _, raw := range modified.GetMessages() {
		if service, ok := raw.(*tg.MessageService); ok {
			s.rememberMigration(service)
		}
	}
	c.mu.Lock()
	c.notePts(chat, pagePts(result))
	c.mu.Unlock()
	trace.at("reconcile (waits for apply)")
	// unkept is set when the disk had no room for the page: it shows, and
	// the cache does not vouch for it.
	unkept := false
	mark := c.cache.MarkOf(chat)
	if e = s.reconcile(ctx, chat, modified.GetMessages(), start, dir, anchor, req.Limit); noRoom(e) {
		unkept = true
	} else if e != nil {
		s.finishPageAt(epoch, chat, dir, nil, false, e)
		return
	}
	s.endTop(chat, modified.GetMessages(), dir, anchor, req.Limit, top)
	trace.at("ingest (waits for apply)")
	msgs, e := s.ingest(ctx, modified.GetMessages(), false, start)
	if noRoom(e) {
		unkept, e = true, nil
	}
	if e == nil {
		trace.at("persist dialogs")
		e = ifRoom(s.persistDialogs(ctx))
	}
	if e == nil && unkept {
		trace.note("NOT KEPT: the disk is full")
		s.dropAround(epoch, chat, modified.GetMessages(), dir, anchor, req.Limit)
	} else if e == nil {
		trace.at("keep span")
		e = s.keepSpan(ctx, epoch, liveEpoch, chat, modified.GetMessages(), start, dir, anchor, req.Limit, chain, chained, mark)
	}
	if e == nil && dir <= 0 {
		trace.at("note first")
		s.noteFirst(ctx, chat, msgs)
	}
	if e == nil && dir == 0 && anchor != 0 {
		trace.at("learn top")
		s.learnTop(ctx, api, peer, chat, modified.GetMessages(), anchor, req.Limit)
	}
	if e != nil {
		trace.note("after the page: %v", e)
	}
	trace.at("finish")
	// Telegram's page lacks the messages kept deleted; the cache has them.
	for _, m := range cached {
		if m.Deleted {
			msgs = append(msgs, m)
		}
	}
	if e == nil {
		msgs, e = s.withDeleted(ctx, chat, msgs, modified.GetMessages(), dir, anchor, req.Limit)
	}
	s.finishPageAt(epoch, chat, dir, msgs, pageMore(modified.GetMessages(), dir, anchor, req.Limit), e, start)
}

// keptPage bounds the messages kept deleted that a page brings at once.
const keptPage = 1000

// withDeleted adds to msgs, a page of chat's history, the messages of the run it
// covers that Telegram deleted and the cache keeps. The cache's own page has
// those of its span; the others lay outside every one, their neighbours
// cleared, and take their places now that these are back.
func (s *Store) withDeleted(ctx context.Context, chat int64, msgs []model.Message, page []tg.MessageClass, dir, anchor, limit int) ([]model.Message, error) {
	ids := make([]int, 0, len(page))
	for _, m := range page {
		ids = append(ids, m.GetID())
	}
	low, high, end, ok := pageSpan(ids, dir, anchor, limit)
	switch {
	case !ok && end:
		// Telegram has nothing of the chat: all there is of it is here.
		low, high = 1, math.MaxInt
	case !ok:
		return msgs, nil
	}
	return s.addKept(ctx, chat, msgs, low, high)
}

// addKept adds to msgs the messages of chat in low..high kept deleted.
func (s *Store) addKept(ctx context.Context, chat int64, msgs []model.Message, low, high int) ([]model.Message, error) {
	kept, err := s.history.cache.KeptDeleted(ctx, chat, low, high, keptPage)
	if err != nil {
		return msgs, s.spare("read deleted messages kept", err)
	}
	have := make(map[model.MessageKey]bool, len(msgs))
	for _, m := range msgs {
		have[m.Key] = true
	}
	for _, m := range kept {
		if !have[m.Key] {
			msgs = append(msgs, m)
		}
	}
	return msgs, nil
}

// keptOfGone are the messages kept deleted of a chat that err says is gone,
// when they are all its history has: cleared, it cannot be read again, and
// they would be shown nowhere.
func (s *Store) keptOfGone(ctx context.Context, epoch uint64, chat int64, dir int, err error) []model.Message {
	c := s.history
	c.mu.Lock()
	h := c.histories[chat]
	empty := h != nil && len(h.Messages) == 0 && c.epochs[chat] == epoch
	c.mu.Unlock()
	if dir != 0 || !empty || !tgerr.Is(err, goneChat...) {
		return nil
	}
	kept, _ := s.addKept(ctx, chat, nil, 1, math.MaxInt)
	return kept
}

// goneChat are the errors of a chat Telegram gives the account no more.
var goneChat = []string{"CHANNEL_PRIVATE", "CHANNEL_INVALID", "CHAT_ID_INVALID", "PEER_ID_INVALID", "CHAT_FORBIDDEN"}

// pageMore tells whether the history goes on past a page of
// messages.getHistory, as fetchAt asks for it, the way the page was asked
// for: to older messages for dir <= 0, to newer ones for dir > 0. A page
// around a message near the end has fewer messages than asked for because
// the newer ones ran out: only the ones before the message tell whether
// older ones follow, as pageSpan reads them. Counted whole, such a page
// ended the history, which then never loaded what is older.
func pageMore(page []tg.MessageClass, dir, anchor, limit int) bool {
	ids := make([]int, 0, len(page))
	for _, m := range page {
		ids = append(ids, m.GetID())
	}
	low, _, end, _ := pageSpan(ids, dir, anchor, limit)
	if dir > 0 {
		return !end
	}
	// pageSpan runs a page that reaches the chat's start down to 1.
	return low != 1
}

// endTop lowers the chat's newest message to the newest of a page that
// reaches the chat's end, when the one known, top, is newer. That one is
// gone: deleted while the client was closed, it stays the newest the
// dialogs know of, which keep the newest they saw. A history waiting for it
// never ends, and read to its end it never read the chat: its unread count
// stayed until a message came after. A message that came while the page
// was asked for is newer still, and stays.
func (s *Store) endTop(chat int64, page []tg.MessageClass, dir, anchor, limit, top int) {
	ids := make([]int, 0, len(page))
	newest := 0
	for _, m := range page {
		ids = append(ids, m.GetID())
		newest = max(newest, m.GetID())
	}
	if dir > 0 {
		// The page is of what follows anchor, the newest message kept.
		newest = max(newest, anchor)
	}
	if _, _, end, ok := pageSpan(ids, dir, anchor, limit); !ok || !end || newest == 0 {
		return
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.top[chat] == top && newest < top {
		historylog.Printf("end top chat=%d: the newest %d -> %d", chat, top, newest)
		c.top[chat] = newest
	}
}

// learnTop learns the newest message of a chat opened at a message
// (anchor), which a chat the account is not in, as a channel opened from a
// link or a search, has no dialog to tell: whether newer messages follow
// the history is told by it, and without it a channel opened in its past
// had none, its newer messages never loaded. The page around anchor tells
// it when it reaches the end; one message more, the newest, otherwise.
func (s *Store) learnTop(ctx context.Context, api *tg.Client, peer peerRecord, chat int64, page []tg.MessageClass, anchor, limit int) {
	c := s.history
	c.mu.Lock()
	known := c.top[chat] != 0
	c.mu.Unlock()
	if known {
		return
	}
	ids := make([]int, 0, len(page))
	for _, m := range page {
		ids = append(ids, m.GetID())
	}
	top := 0
	if _, high, end, ok := pageSpan(ids, 0, anchor, limit); ok && end {
		top = high
	} else if newest, err := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer.input(), Limit: 1}); err == nil {
		if m, ok := newest.AsModified(); ok {
			for _, raw := range m.GetMessages() {
				top = max(top, raw.GetID())
			}
		}
	}
	if top == 0 {
		return
	}
	c.mu.Lock()
	historylog.Printf("learn top chat=%d: the newest %d -> %d", chat, c.top[chat], max(c.top[chat], top))
	c.top[chat] = max(c.top[chat], top)
	c.mu.Unlock()
}

// noteFirst keeps the chat's first message as firsts says, when the
// oldest of the history and of msgs is it: its span runs from the chat's
// start (see pageSpan), and the cache has nothing before it there. A page
// says only whether there is more before itself, and the cache may have
// given the rest, as for a chat cached whole.
func (s *Store) noteFirst(ctx context.Context, chat int64, msgs []model.Message) {
	c := s.history
	c.mu.Lock()
	oldest, cache := 0, c.cache
	if h := c.histories[chat]; h != nil && len(h.Messages) > 0 {
		oldest = int(h.Messages[0].Key.MessageID)
	}
	c.mu.Unlock()
	for _, m := range msgs {
		if id := int(m.Key.MessageID); oldest == 0 || id < oldest {
			oldest = id
		}
	}
	if oldest == 0 || cache == nil {
		return
	}
	span, ok, _, e := cache.SpanOf(ctx, chat, oldest)
	if e != nil || !ok || span.Low > 1 {
		return
	}
	if older, e := cache.Page(ctx, chat, oldest, -1, 1); e != nil || len(older) > 0 {
		return
	}
	c.mu.Lock()
	historylog.Printf("first chat=%d: %d (was %d), its span %d..%d", chat, oldest, c.firsts[chat], span.Low, span.High)
	c.firsts[chat] = oldest
	c.mu.Unlock()
}

// historyRequest asks for limit messages before anchor (dir < 0), after it
// (dir > 0), around it (0), or the newest (anchor 0): see pageSpan.
func historyRequest(peer tg.InputPeerClass, dir, anchor, limit int) *tg.MessagesGetHistoryRequest {
	req := &tg.MessagesGetHistoryRequest{Peer: peer, OffsetID: anchor, Limit: limit}
	if dir == 0 && anchor != 0 {
		req.AddOffset = -limit / 2
	}
	if dir > 0 {
		req.AddOffset = -limit
		req.OffsetID = anchor + 1
	}
	return req
}

// pageSpan is the run of IDs a page of messages.getHistory covers whole
// (see historycache.Span), as fetchAt asks for it: the limit messages
// before anchor for dir < 0, after it for dir > 0, and around it, or the
// newest, for 0. A page is one run of the chat's history, from its oldest
// message to its newest; it runs on to the chat's start when it has fewer
// messages before anchor than asked for, and reaches the end (end) when
// it has fewer after it. ok is false for a page that covers nothing.
func pageSpan(ids []int, dir, anchor, limit int) (low, high int, end, ok bool) {
	low, high = math.MaxInt, 0
	var before, at, after int // messages older than anchor, anchor, newer
	for _, id := range ids {
		low, high = min(low, id), max(high, id)
		switch {
		case anchor == 0 || id < anchor:
			before++
		case id == anchor:
			at++
		default:
			after++
		}
	}
	switch {
	case dir < 0:
		// The messages right before anchor, which touch it.
		high = anchor - 1
		if before < limit {
			low = 1
		}
	case dir > 0:
		// The messages right after anchor; with fewer than asked for,
		// Telegram moves the window down, and sends the newest.
		low = min(low, anchor+1)
		high = max(high, anchor)
		end = after < limit
	case anchor == 0:
		end = true
		if before < limit {
			low = 1
		}
	default:
		// limit/2 messages before anchor and as many from it on.
		end = at+after < limit/2
		if before < limit/2 {
			low = 1
		}
		high = max(high, anchor-1)
	}
	return low, high, end, low <= high
}

// keepSpan records the span a page read at epoch covers, and drops from a
// history started again (dir 0) what lies outside it: messages from an
// older part of the history, which the page does not reach.
func (s *Store) keepSpan(ctx context.Context, epoch, liveEpoch uint64, chat int64, raw []tg.MessageClass, start uint64, dir, anchor, limit int, chain int64, chained bool, mark historycache.Mark) error {
	ids := make([]int, 0, len(raw))
	for _, m := range raw {
		ids = append(ids, m.GetID())
	}
	low, high, end, ok := pageSpan(ids, dir, anchor, limit)
	c := s.history
	c.mu.Lock()
	if end {
		// Messages that came as updates while the page was asked for
		// follow it.
		for key, seq := range c.touched {
			if key.ChatID == chat && seq > start {
				high = max(high, int(key.MessageID))
				ok = ok || low <= high
			}
		}
	}
	cache := c.cache
	c.mu.Unlock()
	if !ok {
		if end {
			c.mu.Lock()
			c.startLive(chat, liveEpoch, mark)
			c.mu.Unlock()
		}
		return nil
	}
	span, e := cache.AddSpanSince(ctx, mark, low, high)
	e = s.unkept("keep a span", e)
	if noRoom(e) || errors.Is(e, historycache.ErrCut) {
		s.dropAround(epoch, chat, raw, dir, anchor, limit)
		return nil
	}
	if e != nil {
		return e
	}
	// Read whole from Telegram, the page is as Telegram has it.
	if chained {
		if e = ifRoom(s.verify(ctx, cache, mark, chat, low, high, chain)); e != nil {
			return e
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	historylog.Printf("span chat=%d dir=%d anchor=%d: %d..%d end=%t -> kept %d..%d", chat, dir, anchor, low, high, end, span.Low, span.High)
	if end {
		c.startLive(chat, liveEpoch, mark)
	}
	if dir == 0 && c.epochs[chat] == epoch {
		c.dropOutside(chat, span.Low, span.High)
	}
	return nil
}

// dropOutside takes the messages outside low..high out of chat's history,
// what lies between them and it not being known. The caller holds c.mu.
func (c *conversation) dropOutside(chat int64, low, high int) {
	h := c.histories[chat]
	if h == nil {
		return
	}
	out := h.Messages[:0]
	for _, m := range h.Messages {
		if id := int(m.Key.MessageID); id >= low && id <= high {
			out = append(out, m)
		}
	}
	if len(out) != len(h.Messages) {
		historylog.Printf("span chat=%d: %d messages outside %d..%d dropped from the history", chat, len(h.Messages)-len(out), low, high)
		h.Messages = out
		h.Revision++
	}
}

// dropAround is what keepSpan does to the history shown, for the first page
// of one, raw, that the disk had no room for: no span joins it to what the
// cache showed before it.
func (s *Store) dropAround(epoch uint64, chat int64, raw []tg.MessageClass, dir, anchor, limit int) {
	if dir != 0 {
		return
	}
	ids := make([]int, 0, len(raw))
	for _, m := range raw {
		ids = append(ids, m.GetID())
	}
	low, high, _, ok := pageSpan(ids, dir, anchor, limit)
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok && c.epochs[chat] == epoch {
		c.dropOutside(chat, low, high)
	}
}
func (s *Store) finishPage(chat int64, dir int, msgs []model.Message, more bool, err error, generation ...uint64) {
	s.history.mu.Lock()
	epoch := s.history.epochs[chat]
	s.history.mu.Unlock()
	s.finishPageAt(epoch, chat, dir, msgs, more, err, generation...)
}

// finishPageAt is finishPage for a page asked for in epoch: one of an
// earlier epoch is of another part of the history, and is dropped.
func (s *Store) finishPageAt(epoch uint64, chat int64, dir int, msgs []model.Message, more bool, err error, generation ...uint64) {
	started := diagnostics.Start()
	for i, m := range msgs {
		msgs[i] = s.applyLocalEmoji(context.Background(), m)
	}
	c := s.history
	c.mu.Lock()
	if c.epochs[chat] != epoch {
		historylog.Printf("finish chat=%d dir=%d epoch=%d DROPPED: the history is of epoch %d; %s", chat, dir, epoch, c.epochs[chat], historyState(c.histories[chat]))
		c.mu.Unlock()
		return
	}
	h := c.histories[chat]
	before := ""
	if historylog.On() {
		before = historyState(h)
	}
	if h != nil {
		h.LoadingOlder = false
		h.LoadingNewer = false
		h.Err = err
		if err == nil {
			merged := map[model.MessageID]model.Message{}
			for _, m := range h.Messages {
				merged[m.Key.MessageID] = m
			}
			for _, m := range msgs {
				gone := c.deletedByRange(m) || c.deleted[m.Key] || m.Key.ChatID > -1000000000000 && c.globalDeleted[int(m.Key.MessageID)]
				// A message kept deleted stays, as its tombstone keeps
				// Telegram's version of it out.
				if (!gone || m.Deleted) && (len(generation) == 0 || c.touched[m.Key] <= generation[0]) {
					merged[m.Key.MessageID] = m
				}
			}
			h.Revision++
			h.Messages = h.Messages[:0]
			for _, m := range merged {
				h.Messages = append(h.Messages, m)
			}
			sort.Slice(h.Messages, func(i, j int) bool { return h.Messages[i].Key.MessageID < h.Messages[j].Key.MessageID })
			if dir <= 0 {
				// Nothing is older than the chat's first message,
				// whatever the page says.
				first := c.firsts[chat]
				h.HasOlder = more && (first == 0 || len(h.Messages) == 0 || first != int(h.Messages[0].Key.MessageID))
				// With no cached message there is no cursor for another
				// offline page. The preceding group may still have one.
				if h.Offline && len(h.Messages) == 0 {
					h.HasOlder = false
				}
			}
			if dir >= 0 && len(h.Messages) > 0 {
				last := int(h.Messages[len(h.Messages)-1].Key.MessageID)
				h.HasNewer = last < c.top[chat]
				if c.top[chat] == 0 && dir > 0 {
					h.HasNewer = more
				}
			}
			c.trimWindow(chat, h, dir)
		}
	}
	if from, ok := c.unrevealed[chat]; ok && h != nil {
		delete(c.unrevealed, chat)
		if err != nil && len(h.Messages) == 0 {
			// The history started again elsewhere (Reveal) came with
			// nothing to show: the one it replaced is back, where it was,
			// with the error. Left empty, the chat showed no message and
			// asked for none until the client started again.
			c.epochs[chat]++
			back := from.history
			back.LoadingOlder, back.LoadingNewer, back.Err = false, false, err
			back.Revision = max(back.Revision, h.Revision) + 1
			c.histories[chat] = back
			delete(c.reveals, chat)
			if from.viewed {
				c.views[chat] = from.view
			} else {
				delete(c.views, chat)
			}
			historylog.Printf("finish chat=%d: the history started again failed, the one before is back (epoch %d)", chat, c.epochs[chat])
			h = back
		}
	}
	if historylog.On() {
		gen := "-"
		if len(generation) > 0 {
			gen = fmt.Sprint(generation[0])
		}
		historylog.Printf("finish chat=%d dir=%d epoch=%d: %d messages more=%t err=%v first=%d top=%d gen=%s\n\tbefore %s\n\tafter  %s", chat, dir, epoch, len(msgs), more, err, c.firsts[chat], c.top[chat], gen, before, historyState(h))
	}
	if r := diagnostics.Current(); r != nil {
		scope := r.Scope(c.account)
		total := 0
		for _, history := range c.histories {
			total += len(history.Messages)
		}
		r.Gauge(scope, "history.messages", total, 0)
		r.Gauge(scope, "history.chats", len(c.histories), 0)
		r.Gauge(scope, "peer-registry", len(c.peers), 0)
		r.Gauge(scope, "media.refs", len(c.refs), 0)
	}
	c.mu.Unlock()
	s.profileHistory("history.page-merge", chat, dir, 0, len(msgs), started, err)
	s.changed()
}

// ingest serializes persistence with incoming updates. A response started before
// an edit cannot overwrite that edit, even when the network response arrives last.
func (s *Store) ingest(ctx context.Context, raw []tg.MessageClass, live bool, start uint64) ([]model.Message, error) {
	// A spent attachment can arrive as an edit or in a history page.
	// Never overwrite the original with the empty constructor.
	for _, one := range raw {
		if m, ok := one.(*tg.Message); ok && expiredAttachment(m) {
			if err := s.expireCloudMedia(ctx, peerID(m.PeerID), m.ID); err != nil {
				return nil, err
			}
		}
	}
	c := s.history
	c.apply.Lock()
	defer c.apply.Unlock()
	msgs, err := s.convertMessages(ctx, raw, live, start)
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	cache := c.cache
	c.mu.Unlock()
	var unkept error
	if cache != nil {
		keepResolvedStories(ctx, cache, msgs)
		if e := s.unkept("keep messages", cache.SaveMessages(ctx, msgs)); noRoom(e) {
			if live {
				s.missedMessages(msgs)
			}
			unkept = e
		} else if e != nil {
			return nil, e
		}
	}
	sort.Slice(msgs, func(i, j int) bool { return msgs[i].Key.MessageID < msgs[j].Key.MessageID })
	s.goResolveChatStories(msgs)
	s.gifsMet(ctx, msgs)
	return msgs, unkept
}

// addMediaRefs keeps in refs where media, its sizes and its thumbnail
// download from, ref being where media itself does. It returns the
// thumbnail when its bytes came inline, to be kept as they are.
func addMediaRefs(refs map[string]fileLocation, media *model.MessageMedia, ref fileLocation) *model.MessageMedia {
	refs[media.ID] = ref
	for _, v := range media.Variants {
		vr := ref
		vr.Thumb = v.ID[strings.LastIndexByte(v.ID, '/')+1:]
		refs[v.ID] = vr
	}
	thumb := media.Thumbnail
	if thumb == nil {
		return nil
	}
	tr := ref
	tr.Thumb = thumb.ID[strings.LastIndexByte(thumb.ID, '/')+1:]
	if tr.Thumb == "inline" {
		return thumb
	}
	refs[thumb.ID] = tr
	return nil
}

// messageRefs is where the media of m download from: its own, a gift's, a
// link preview's and an article's. raw is what m was converted from, and ref
// what the conversion gave with it. inlines are the thumbnails whose bytes
// came with the message, to be kept as they are.
func messageRefs(raw tg.MessageClass, m model.Message, ref *fileLocation) (refs map[string]fileLocation, inlines []*model.MessageMedia) {
	refs = map[string]fileLocation{}
	switch raw := raw.(type) {
	case *tg.Message:
		if rich, ok := raw.GetRichMessage(); ok {
			inlines = richRefs(rich, refs)
		}
	case *tg.MessageService:
		if m.Gift == nil || m.Gift.Pattern == nil {
			break
		}
		// A unique gift's pattern, renewed by its message as its picture.
		if _, _, pattern := actionGift(raw.Action, nil); pattern != nil {
			if d, ok := pattern.(*tg.Document); ok {
				_, _, pref := documentMedia(d)
				if inline := addMediaRefs(refs, m.Gift.Pattern, *pref); inline != nil {
					inlines = append(inlines, inline)
				}
			}
		}
	}
	media := m.Media
	if media == nil && m.Gift != nil {
		media = m.Gift.Sticker
	}
	if media == nil && m.WebPage != nil {
		media = m.WebPage.Photo
		if m.WebPage.Video != nil {
			media = m.WebPage.Video
		}
	}
	if ref != nil && media != nil {
		if inline := addMediaRefs(refs, media, *ref); inline != nil {
			inlines = append(inlines, inline)
		}
	}
	return refs, inlines
}

// convert turns raw messages into the model's, and keeps where their media
// can be downloaded from. Messages deleted, or changed by an update newer
// than start, are left out. The caller holds c.apply.
func (s *Store) convert(ctx context.Context, raw []tg.MessageClass, live bool, start uint64) ([]model.Message, error) {
	msgs, err := s.convertMessages(ctx, raw, live, start)
	if err == nil && len(msgs) > 0 {
		if cache := s.Cache(); cache != nil {
			err = s.spare("keep the media of messages found", cache.NoteLookups(ctx, msgs))
		}
	}
	return msgs, err
}

// Ingest writes references together with the messages. Other callers only
// remember references to objects already held locally.
func (s *Store) convertMessages(ctx context.Context, raw []tg.MessageClass, live bool, start uint64) ([]model.Message, error) {
	c := s.history
	self := s.Me().ID
	c.mu.Lock()
	account, cache := c.account, c.cache
	names, usernames := c.peerNames()
	c.mu.Unlock()
	var msgs []model.Message
	for _, r := range raw {
		if _, ok := r.(*tg.MessageEmpty); ok {
			continue
		}
		m, ref := convertMessage(account, r, names)
		if m.MediaTTL > 0 && m.Media == nil {
			continue
		}
		if m.ViaBotID != 0 {
			if u := usernames[m.ViaBotID]; u != "" {
				m.ViaBot = u
			} else if name := names[m.ViaBotID]; name != "" {
				m.ViaBot = name
			}
		}
		s.applyWebMShape(ctx, m.Media)
		refs, inlines := messageRefs(r, m, ref)
		c.mu.Lock()
		if c.deletedByRange(m) || c.deleted[m.Key] || (m.Key.ChatID > -1000000000000 && c.globalDeleted[int(m.Key.MessageID)]) || (!live && c.touched[m.Key] > start) {
			c.mu.Unlock()
			continue
		}
		if cut := c.cleared[m.Key.ChatID]; !live && start < cut.at && int(m.Key.MessageID) <= cut.upTo {
			// Asked for before the history was cleared.
			c.mu.Unlock()
			continue
		}
		if live {
			c.touch(m.Key)
		}
		own := m.Outgoing || m.Post || m.Key.ChatID == self
		c.notePendingAlbumPart(m, ref, own)
		// A page ArchiveChat saves is kept in the cache's refs alone, which
		// find them when they are asked for: a chat of a million messages
		// would fill the memory.
		if ctx.Value(archivingKey{}) == nil {
			// So are those of a message that came to a chat not opened: in
			// busy groups they too would, in a few days.
			apart := live && cache != nil && c.histories[m.Key.ChatID] == nil && !s.diskFull.Load()
			for id, ref := range refs {
				if _, had := c.refs[id]; had || !apart {
					c.refs[id] = ref
				}
			}
		}
		c.mu.Unlock()
		// SQLite/encryption may wait on disk or a media writer. Never keep the UI's
		// state mutex held across I/O; apply still serializes edits and tombstones.
		if cache != nil {
			for id, ref := range refs {
				if e := s.spare("keep where media download from", cache.Put(ctx, "ref/"+id, ref)); e != nil {
					return nil, e
				}
			}
			for _, inline := range inlines {
				if e := s.spare("keep a preview", cache.SaveMediaKind(ctx, inline.ID, inline.Preview, m.CachedKind(inline.ID))); e != nil {
					return nil, e
				}
			}
		}
		m = s.applyLocalEmoji(ctx, m)
		s.keepOutgoingPreview(ctx, cache, m, own)
		m.ContentRevision = model.Revision(m)
		msgs = append(msgs, m)
	}
	return msgs, nil
}
func (s *Store) Handle(ctx context.Context, u tg.UpdatesClass) error {
	start := diagnostics.Start()
	if !start.IsZero() {
		defer func() { s.profileHistory("updates.apply", 0, 0, 0, 0, start, nil) }()
	}
	var all []tg.UpdateClass
	switch u := u.(type) {
	case *tg.Updates:
		s.rememberPeers(u.Users, u.Chats)
		s.applyCommunities(u.Users, u.Chats)
		all = u.Updates
	case *tg.UpdatesCombined:
		s.rememberPeers(u.Users, u.Chats)
		s.applyCommunities(u.Users, u.Chats)
		all = u.Updates
	case *tg.UpdateShort:
		all = []tg.UpdateClass{u.Update}
	default:
		return nil
	}
	s.sentScheduledEmoji(ctx, all)
	s.sentLater(ctx, all)
	refreshFilters := false
	for i := 0; i < len(all); i++ {
		u := all[i]
		var msg tg.MessageClass
		var ids []int
		var chat int64
		fresh := false
		switch u := u.(type) {
		case *tg.UpdateBotCommands:
			s.updateCommands(u)
		case *tg.UpdateNewEphemeralMessage:
			s.applyEphemeral(u.Message, false)
		case *tg.UpdateEditEphemeralMessage:
			s.applyEphemeral(u.Message, true)
		case *tg.UpdateDeleteEphemeralMessages:
			s.removeEphemeral(peerID(u.Peer), u.IDs)
			// The deletion update has no flag distinguishing templates.
			s.invalidateWelcome(peerID(u.Peer))
		case *tg.UpdateEncryption:
			// A provisioned account routes these to the inbox instead.
			s.Secrets.Observe(u.Chat, s.Me().ID)
			s.secretChanged()
		case *tg.UpdateNewScheduledMessage, *tg.UpdateDeleteScheduledMessages:
			if err := s.spare("update scheduled messages", s.applyScheduledUpdate(ctx, u)); err != nil {
				return err
			}
		case *tg.UpdateWalletState:
			s.applyWalletUpdate(u.State)
		case *tg.UpdateWalletGaslessInfo:
			s.applyWalletGaslessUpdate(u)
		case *tg.UpdateWalletTonConnectSession:
			// The server's own word of a dApp's session: its requests are
			// reread, whatever the session changed.
			s.applyWalletTonConnectSession()
		case *tg.UpdateWalletTonConnectPendingDisconnect:
			s.applyWalletTonConnectSession()
		case *tg.UpdateChannel:
			id := peerID(&tg.PeerChannel{ChannelID: u.ChannelID})
			s.bumpManagement(id)
			if s.managePeer(id).Kind == "community" {
				s.communities.mu.Lock()
				_, open := s.communities.read[id]
				s.communities.mu.Unlock()
				if open {
					s.refreshCommunity(id)
				}
				continue
			}
			// The channel changed, and the profile kept of it is
			// outdated: its links among what may have, which the
			// offline answer would tell wrong.
			if cache := s.historyCache(); cache != nil {
				_ = cache.DeleteKey(ctx, profileKey(id))
			}
			s.refreshShown(id)
		case *tg.UpdateChatParticipantAdd:
			s.membersChanged(peerID(&tg.PeerChat{ChatID: u.ChatID}))
		case *tg.UpdateChatParticipantDelete:
			s.membersChanged(peerID(&tg.PeerChat{ChatID: u.ChatID}))
		case *tg.UpdateChatParticipantRank:
			s.bumpManagement(peerID(&tg.PeerChat{ChatID: u.ChatID}))
		case *tg.UpdateChatParticipantAdmin:
			s.bumpManagement(peerID(&tg.PeerChat{ChatID: u.ChatID}))
		case *tg.UpdateChatParticipants:
			if u.Participants != nil {
				s.membersChanged(peerID(&tg.PeerChat{ChatID: u.Participants.GetChatID()}))
			}
		case *tg.UpdateChat:
			id := peerID(&tg.PeerChat{ChatID: u.ChatID})
			s.bumpManagement(id)
			s.refreshShown(id)
		case *tg.UpdateChatDefaultBannedRights:
			c := s.history
			c.mu.Lock()
			id := peerID(u.Peer)
			p := c.peers[id]
			if p.Kind == "community" {
				p.CommunityDefaults = &u.DefaultBannedRights
				c.setPeer(id, p)
				c.mu.Unlock()
				s.changed()
				continue
			}
			p.Rights.Default = bannedKinds(u.DefaultBannedRights)
			p.Rights.setChangeInfo(u.DefaultBannedRights.ChangeInfo)
			if p.Rights.Megagroup || p.Kind == "chat" {
				p.Rights.GroupDefaults = groupRestrictions(u.DefaultBannedRights).Flags
				p.Rights.GroupDefaultsUntil = u.DefaultBannedRights.UntilDate
			}
			c.setPeer(id, p)
			c.mu.Unlock()
			s.bumpManagement(id)
		case *tg.UpdateNotifySettings:
			if p, ok := u.Peer.(*tg.NotifyPeer); ok {
				s.setMuted(peerID(p.Peer), u.NotifySettings)
			}
		case *tg.UpdateReadHistoryInbox:
			s.setUnread(peerID(u.Peer), u.StillUnreadCount, u.MaxID)
		case *tg.UpdateReadChannelInbox:
			s.setUnread(peerID(&tg.PeerChannel{ChannelID: u.ChannelID}), u.StillUnreadCount, u.MaxID)
		case *tg.UpdateReadFeed:
			s.applyReadFeed(u)
		case *tg.UpdateForYouSettings:
			s.applyNewsSettings(&u.Settings)
		case *tg.UpdateReadHistoryOutbox:
			s.setReadOutbox(peerID(u.Peer), u.MaxID)
		case *tg.UpdateReadChannelOutbox:
			s.setReadOutbox(peerID(&tg.PeerChannel{ChannelID: u.ChannelID}), u.MaxID)
		case *tg.UpdateReadChannelDiscussionOutbox:
			s.setTopicReadOutbox(peerID(&tg.PeerChannel{ChannelID: u.ChannelID}), u.TopMsgID, u.ReadMaxID)
		case *tg.UpdateUserStatus:
			s.setPresence(u.UserID, u.Status)
		case *tg.UpdateUserName:
			s.setOwnUsernames(&tg.User{ID: u.UserID, Usernames: u.Usernames})
		case *tg.UpdatePrivacy:
			s.notePrivacyChanges(updatedPrivacyKey(u.Key))
		// The picker's catalogues are asked for again, with their hashes.
		case *tg.UpdateStickerSets:
			s.picker.expire(stickerTab(u.Emojis))
		case *tg.UpdateStickerSetsOrder:
			s.picker.expire(stickerTab(u.Emojis))
		case *tg.UpdateMoveStickerSetToTop:
			s.picker.expire(stickerTab(u.Emojis))
		case *tg.UpdateNewStickerSet:
			s.picker.expire(model.PickerStickers, model.PickerEmoji)
		case *tg.UpdateRecentStickers:
			s.picker.expire(model.PickerStickers)
		case *tg.UpdateSavedGifs:
			s.picker.expire(model.PickerGIF)
		case *tg.UpdateNewMessage:
			msg, fresh = u.Message, true
		case *tg.UpdateNewChannelMessage:
			msg, fresh = u.Message, true
		case *tg.UpdateEditMessage:
			msg = u.Message
			s.noteEdit(u.Message)
		case *tg.UpdateEditChannelMessage:
			if m, ok := u.Message.(*tg.Message); ok {
				s.adminChanged(peerID(m.PeerID))
			}
			msg = u.Message
			s.storageEdited(u.Message)
			s.noteEdit(u.Message)
		case *tg.UpdateDeleteMessages:
			ids = u.Messages
		case *tg.UpdateDeleteMessagesUpTo:
			if u.TopMsgID == 0 {
				s.dropHints(peerID(u.Peer), func(id model.MessageID) bool { return int(id) <= u.MaxID })
			}
			if err := s.deleteUpTo(ctx, peerID(u.Peer), u.TopMsgID, u.MaxID); err != nil {
				return err
			}
		case *tg.UpdateChannelAvailableMessages:
			// The account cleared a supergroup's history elsewhere.
			if e := s.clearJournalHistory(ctx, peerID(&tg.PeerChannel{ChannelID: u.ChannelID}), u.AvailableMinID, false); e != nil {
				return e
			}
		case *tg.UpdateDeleteChannelMessages:
			s.adminChanged(peerID(&tg.PeerChannel{ChannelID: u.ChannelID}))
			ids = u.Messages
			chat = peerID(&tg.PeerChannel{ChannelID: u.ChannelID})
		case *tg.UpdateTranscribedAudio:
			s.applyTranscription(u)
		case *tg.UpdateMessageReactions:
			s.applyReactions(peerID(u.Peer), u.MsgID, u.Reactions)
			s.noteReaction(peerID(u.Peer), u.MsgID, u.Reactions)
		case *tg.UpdateMessagePoll:
			s.applyPoll(u)
		case *tg.UpdateLangPack:
			langpack.Changed(u.Difference.LangCode)
		case *tg.UpdateLangPackTooLong:
			langpack.Changed(u.LangCode)
		case *tg.UpdatePeerBlocked:
			s.applyBlocked(u)
		case *tg.UpdateDialogPinned:
			s.applyPin(u)
		case *tg.UpdateDialogFilter, *tg.UpdateDialogFilterOrder, *tg.UpdateDialogFilters:
			refreshFilters = true
		case *tg.UpdateDialogUnreadMark:
			s.applyUnreadMark(u)
		case *tg.UpdateDraftMessage:
			s.applyDraft(u)
		case *tg.UpdateStory:
			s.applyStory(u)
		case *tg.UpdateReadStories:
			s.applyReadStories(u)
		case *tg.UpdateSentStoryReaction:
			s.applyStoryReaction(u)
		case *tg.UpdateFolderPeers:
			s.applyFolderPeers(u)
		case *tg.UpdatePinnedDialogs:
			s.applyPinOrder(ctx, u)
		case *tg.UpdatePinnedMessages:
			s.applyPinned(ctx, peerID(u.Peer), u.Messages, u.Pinned)
		case *tg.UpdatePinnedChannelMessages:
			s.applyPinned(ctx, peerID(&tg.PeerChannel{ChannelID: u.ChannelID}), u.Messages, u.Pinned)
		case *tg.UpdateReadMessagesContents:
			s.contentsRead(0, u.Messages, u.Date)
		case *tg.UpdateChannelReadMessagesContents:
			s.contentsRead(peerID(&tg.PeerChannel{ChannelID: u.ChannelID}), u.Messages, 0)
		case *tg.UpdateChannelMessageViews:
			s.changeMessage(peerID(&tg.PeerChannel{ChannelID: u.ChannelID}), u.ID, func(m *model.Message) { m.Views = max(m.Views, u.Views) })
		case *tg.UpdateUserTyping:
			peer := &tg.PeerUser{UserID: u.UserID}
			s.applyDraftAction(peer, u.TopMsgID, peer, u.Action)
			s.noteAction(peer, u.TopMsgID, peer, u.Action)
		case *tg.UpdateChatUserTyping:
			s.applyDraftAction(&tg.PeerChat{ChatID: u.ChatID}, 0, u.FromID, u.Action)
			s.noteAction(&tg.PeerChat{ChatID: u.ChatID}, 0, u.FromID, u.Action)
		case *tg.UpdateChannelUserTyping:
			s.applyDraftAction(&tg.PeerChannel{ChannelID: u.ChannelID}, u.TopMsgID, u.FromID, u.Action)
			s.noteAction(&tg.PeerChannel{ChannelID: u.ChannelID}, u.TopMsgID, u.FromID, u.Action)
		}
		if msg != nil {
			raw := []tg.MessageClass{msg}
			if fresh {
				raw, i = albumUpdates(raw, all, i)
			}
			if e := s.applyMessageUpdates(ctx, raw, fresh); e != nil {
				return e
			}
		}
		if len(ids) > 0 {
			s.dropHints(chat, func(id model.MessageID) bool { return slices.Contains(ids, int(id)) })
			tops, e := s.deleteFromUpdate(ctx, chat, ids)
			if e != nil {
				return e
			}
			s.marksGone(chat, ids)
			s.replaceDeletedPreviews(ctx, tops)
		}
	}
	s.settleLater()
	var filterErr error
	if refreshFilters {
		if api, self := s.api(), s.Me().ID; api != nil && self != 0 {
			filterErr = s.loadDialogFilters(ctx, api, self)
		}
	}
	s.changed()
	if slices.ContainsFunc(all, changesDialogs) {
		s.keepLater()
	}
	return filterErr
}

// albumUpdates gathers the consecutive members of an album in one envelope.
// A send response can put random ID mappings between their message updates.
func albumUpdates(raw []tg.MessageClass, all []tg.UpdateClass, at int) ([]tg.MessageClass, int) {
	first, ok := raw[0].(*tg.Message)
	if !ok || first.GroupedID == 0 {
		return raw, at
	}
	chat := peerID(first.PeerID)
	for i := at + 1; i < len(all); i++ {
		var part tg.MessageClass
		switch u := all[i].(type) {
		case *tg.UpdateMessageID:
			continue
		case *tg.UpdateNewMessage:
			part = u.Message
		case *tg.UpdateNewChannelMessage:
			part = u.Message
		}
		m, ok := part.(*tg.Message)
		if !ok || m.GroupedID != first.GroupedID || peerID(m.PeerID) != chat {
			break
		}
		raw = append(raw, m)
		at = i
	}
	return raw, at
}

func (s *Store) rememberMigration(service *tg.MessageService) {
	switch action := service.Action.(type) {
	case *tg.MessageActionChatMigrateTo:
		if p, ok := service.PeerID.(*tg.PeerChat); ok && action.ChannelID != 0 {
			id := peerID(p)
			s.moveGroup(groupMove{id, action.ChannelID, 0, s.managePeer(id).Name})
		}
	case *tg.MessageActionChannelMigrateFrom:
		if p, ok := service.PeerID.(*tg.PeerChannel); ok && action.ChatID != 0 {
			s.moveGroup(groupMove{peerID(&tg.PeerChat{ChatID: action.ChatID}), p.ChannelID, 0, action.Title})
		}
	}
}

func (s *Store) applyMessageUpdates(ctx context.Context, raw []tg.MessageClass, fresh bool) error {
	if service, ok := raw[0].(*tg.MessageService); ok {
		s.rememberMigration(service)
		switch service.Action.(type) {
		case *tg.MessageActionSetChatTheme, *tg.MessageActionSetChatWallPaper:
			s.invalidateChatTheme(peerID(service.PeerID))
		}
	}
	ms, err := s.ingest(ctx, raw, true, 0)
	if ifRoom(err) != nil {
		return err
	}
	if fresh && err == nil {
		if err := ifRoom(s.extendLive(ctx, ms)); err != nil {
			return err
		}
	}
	for _, m := range ms {
		s.watch.deliver(m)
		if fresh {
			s.adoptDraft(m)
			if !m.Outgoing {
				// Their message ends what they did to write it.
				sender := m.SenderID
				if sender == 0 {
					sender = m.Key.ChatID
				}
				s.endActivity(m.Key.ChatID, sender)
			}
		}
	}
	// A frame can read History between update callbacks. Publish the whole
	// album under one lock so it replaces its pending rows together.
	var one [1]messageMerge
	merged := one[:]
	if len(ms) > 1 {
		merged = make([]messageMerge, len(ms))
	}
	s.history.mergeHistoryUpdates(ms, merged)
	for i, m := range ms {
		chat := s.mergeDialogUpdate(m, merged[i], fresh)
		if !fresh {
			s.journal.revision.Add(1)
			continue
		}
		for _, r := range raw {
			if r.GetID() != int(m.Key.MessageID) {
				continue
			}
			s.noteMention(r, m, merged[i].isNew)
			if merged[i].isNew && rawMarked(r, model.UnreadMentions) {
				s.journal.mention(chat, m)
			}
			if merged[i].isNew {
				s.notice(m, chat, r)
			}
			break
		}
	}
	return nil
}

type messageMerge struct {
	first         bool
	peer          peerRecord
	isNew         bool
	refreshTopics bool
}

// mergeUpdate applies a new or edited message. It returns the chat it is
// in, and whether it is newer than every message the chat had; chat is
// zero for a channel the account is not in.
func (s *Store) mergeUpdate(m model.Message) (model.Chat, bool) {
	var merged [1]messageMerge
	s.history.mergeHistoryUpdates([]model.Message{m}, merged[:])
	return s.mergeDialogUpdate(m, merged[0], false), merged[0].isNew
}

func (c *conversation) mergeHistoryUpdates(ms []model.Message, merged []messageMerge) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for i, m := range ms {
		merged[i] = c.mergeHistoryUpdate(m)
	}
}

// mergeHistoryUpdate applies a message to its chat and threads under c.mu.
func (c *conversation) mergeHistoryUpdate(m model.Message) messageMerge {
	// An edit to the underlying message supersedes its private version.
	if len(c.ephemeral.byChat[m.Key.ChatID]) != 0 {
		c.dropEphemeral(m.Key.ChatID, func(e *ephemeralEntry) bool { return e.anchor != 0 && e.anchor == int(m.Key.MessageID) })
	}
	previousTop := c.top[m.Key.ChatID]
	isNew := int(m.Key.MessageID) > previousTop
	c.top[m.Key.ChatID] = max(c.top[m.Key.ChatID], int(m.Key.MessageID))
	if l := c.lookups[m.Key]; l != nil {
		// An edit of a message looked up, as the one a reply quotes.
		c.lookups[m.Key] = &lookup{msg: m, state: model.LookupFound}
	}
	if h := c.histories[m.Key.ChatID]; h != nil {
		h.Revision++
		found := false
		for i, old := range h.Messages {
			if old.Key == m.Key {
				h.Messages[i] = m
				found = true
				break
			}
		}
		// An edit of a message the history has not loaded is not added:
		// it is from another part of the history.
		newest := len(h.Messages) == 0 || m.Key.MessageID > h.Messages[len(h.Messages)-1].Key.MessageID
		// The update for an earlier tile can follow another tile of this
		// send. Insert it at the tail's proper ID instead of dropping it.
		added := !found && !h.HasNewer && (newest || c.pendingAlbumContains(m))
		if added {
			h.Messages = append(h.Messages, m)
			sort.Slice(h.Messages, func(i, j int) bool { return h.Messages[i].Key.MessageID < h.Messages[j].Key.MessageID })
		}
		historylog.Printf("update chat=%d message=%d edit=%t added=%t newest=%t; %s", m.Key.ChatID, m.Key.MessageID, found, added, newest, historyState(h))
	}
	if isNew && m.Outgoing && !m.Sending && !m.Date.IsZero() {
		c.slowModeSent(m.Key.ChatID, m.Date.Unix())
	}
	c.mergeThreads(m, isNew)
	return messageMerge{first: previousTop == 0 && isNew, peer: c.peers[m.Key.ChatID], isNew: isNew, refreshTopics: c.noteTopic(m, isNew)}
}

func (s *Store) mergeDialogUpdate(m model.Message, merged messageMerge, fresh bool) (chat model.Chat) {
	if merged.refreshTopics {
		s.readTopics(m.Key.ChatID, false)
	}
	p := merged.peer
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, old := s.migrations[m.Key.ChatID]; old {
		return model.Chat{}
	}
	chats := append([]model.Chat(nil), s.chats...)
	found := false
	for i := range chats {
		if chats[i].ID == m.Key.ChatID {
			chats[i] = p.withMetadata(chats[i])
			// A message the history showed and marked read in the meantime,
			// between the newest message and its count here, is read: it is
			// looked up under s.mu, which MarkRead takes after it marks.
			// So is one read on another device, where that was told first
			// (hintRead).
			if merged.isNew && !m.Outgoing && m.Key.MessageID > max(s.readUpTo(m.Key.ChatID), chats[i].ReadInbox) {
				chats[i].Unread++
			}
			hint, hinted := s.liftHint(&chats[i])
			if !m.Date.Before(chats[i].LastTime) {
				updatePreview(&chats[i], m)
			}
			if hinted && m.Key.MessageID < hint.id {
				s.layHint(&chats[i], hint)
			}
			chat = chats[i]
			found = true
			break
		}
	}
	// A channel the account is not in has no place among its chats; its
	// messages come from polling it while it is open.
	if !found && !p.Rights.Left {
		chat = p.withMetadata(model.Chat{ID: m.Key.ChatID})
		setPreview(&chat, m)
		if fresh && merged.first && s.autoArchiveIncoming(m, p) {
			s.localInbox.mark(chat.ID)
		}
		chats = append(chats, chat)
		if fresh {
			s.journal.chat(chat, model.JournalChatNew, false)
		}
	}
	model.SortChats(chats)
	s.chats = chats
	return s.localInbox.apply(chat)
}

// deleteMessages removes messages from histories and the cache. It returns
// the chats whose last message was among them, with that message's ID.
// A zero chat means IDs shared by private chats and basic groups.
func (s *Store) deleteMessages(ctx context.Context, chat int64, ids []int) (map[int64]int, error) {
	s.unpinDeleted(ctx, chat, ids)
	return s.dropMessages(ctx, chat, ids, true)
}

// dropMessages is deleteMessages, from the histories alone unless kept: a
// message the cache was to keep marked deleted, and had no room to mark, is
// not to be deleted from it.
func (s *Store) dropMessages(ctx context.Context, chat int64, ids []int, kept bool) (map[int64]int, error) {
	c := s.history
	c.apply.Lock()
	defer c.apply.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	cache := c.cache
	c.mu.Unlock()
	var deleteErr error
	if cache != nil && kept {
		deleteErr = s.unkept("delete messages", cache.Delete(ctx, chat, ids))
	}
	if noRoom(deleteErr) {
		s.missed(chat)
		deleteErr = nil
	}
	c.mu.Lock()
	if deleteErr != nil {
		return nil, deleteErr
	}
	removed := map[int]bool{}
	for _, id := range ids {
		removed[id] = true
		if chat == 0 {
			c.globalDeleted[id] = true
		}
		if chat != 0 {
			c.deleted[model.MessageKey{AccountID: c.account, ChatID: chat, MessageID: model.MessageID(id)}] = true
		}
	}
	for key, l := range c.lookups {
		if removed[int(key.MessageID)] && (key.ChatID == chat || chat == 0 && key.ChatID > -1000000000000) {
			l.state, l.msg = model.LookupGone, model.Message{}
		}
	}
	threads := c.threadsOf(chat)
	for id, h := range c.histories {
		if id != chat && (chat != 0 || id <= -1000000000000) && !slices.Contains(threads, id) {
			continue
		}
		out := h.Messages[:0]
		for _, m := range h.Messages {
			if removed[int(m.Key.MessageID)] {
				c.deleted[m.Key] = true
				// A thread counts one fewer; a deletion of a message it has
				// not loaded is not known to be in it.
				if h.Counted && id != chat {
					h.Count = max(0, h.Count-1)
				}
			} else {
				out = append(out, m)
			}
		}
		if len(out) != len(h.Messages) {
			historylog.Printf("delete chat=%d: %d messages out of the history %d", chat, len(h.Messages)-len(out), id)
		}
		h.Messages = out
		h.Revision++
	}
	tops := map[int64]int{}
	for id, top := range c.top {
		if (id == chat || chat == 0 && id > -1000000000000) && removed[top] {
			tops[id] = top
		}
	}
	return tops, nil
}

// replaceDeletedPreviews shows the newest remaining message of each chat
// whose last message was deleted. A loaded history that reaches the end is
// exact; otherwise the cache gives a provisional preview and Telegram is
// asked for the actual last message. Deleted text never stays in the list.
func (s *Store) replaceDeletedPreviews(ctx context.Context, tops map[int64]int) {
	c := s.history
	for chat, top := range tops {
		if chat > 0 && s.journal.on.Load() {
			s.mu.RLock()
			for _, ch := range s.chats {
				if ch.ID == chat && ch.Kind == model.KindUser {
					s.journal.check(ch)
					break
				}
			}
			s.mu.RUnlock()
		}
		c.mu.Lock()
		// A message kept deleted is not the chat's last one.
		var last []model.Message
		if h := c.histories[chat]; h != nil && !h.HasNewer {
			last = lastAlbum(h.Messages)
		}
		cache, api, peer, start := c.cache, c.api, c.peers[chat], c.generation
		c.mu.Unlock()
		exact := last != nil
		if last == nil && cache != nil {
			if ms, e := cache.Page(ctx, chat, top, -1, 20); e == nil {
				last = lastAlbum(ms)
			}
		}
		top = s.replacePreview(chat, top, last)
		if exact || api == nil || peer.Kind == "" {
			continue
		}
		c.mu.Lock()
		if c.closing {
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		c.wg.Go(func() {
			defer crash.Recover("dialog preview", nil)
			ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
			defer cancel()
			result, e := api.MessagesGetHistory(ctx, &tg.MessagesGetHistoryRequest{Peer: peer.input(), Limit: 1})
			if e != nil {
				return
			}
			modified, ok := result.AsModified()
			if !ok {
				return
			}
			s.rememberPeers(modified.GetUsers(), modified.GetChats())
			msgs, e := s.ingest(ctx, modified.GetMessages(), false, start)
			if ifRoom(e) != nil {
				return
			}
			s.replacePreview(chat, top, lastAlbum(msgs))
			s.changed()
			s.persistDialogs(ctx)
		})
	}
}

// replacePreview sets the chat's last message to the last of items, the
// messages of its album with it, or clears the preview when there are
// none. It does nothing when a message newer than top has arrived in the
// meantime, and returns the chat's top message ID.
func (s *Store) replacePreview(chat int64, top int, items []model.Message) int {
	c := s.history
	c.mu.Lock()
	if c.top[chat] != top {
		top = c.top[chat]
		c.mu.Unlock()
		return top
	}
	if len(items) > 0 {
		top = int(items[len(items)-1].Key.MessageID)
		c.top[chat] = top
	}
	c.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	chats := append([]model.Chat(nil), s.chats...)
	for i := range chats {
		if chats[i].ID != chat {
			continue
		}
		hint, hinted := s.liftHint(&chats[i])
		if len(items) > 0 {
			chats[i].Last, chats[i].LastTime = albumPreview(items, chats[i].Kind == model.KindGroup), items[len(items)-1].Date
		} else {
			// The time keeps the chat's place in the list.
			chats[i].Last = model.Preview{}
		}
		if hinted {
			s.layHint(&chats[i], hint)
		}
	}
	s.chats = chats
	return top
}

// cachedDialogs reads the chat list kept in the cache. One kept before
// previews were words of the interface's has its last messages as lines
// already worded: they are shown as text until the list is loaded again.
func cachedDialogs(ctx context.Context, cache *historycache.Cache) ([]model.Chat, error) {
	var kept []struct {
		model.Chat
		LastMessage, LastSender string
	}
	if _, err := cache.Get(ctx, "dialogs", &kept); err != nil {
		return nil, err
	}
	var chats []model.Chat
	for _, c := range kept {
		if c.Last.IsZero() && c.LastMessage != "" {
			c.Last = model.Preview{Text: c.LastMessage, Sender: c.LastSender}
		}
		chats = append(chats, c.Chat)
	}
	return chats, nil
}

// setPreview shows m as the chat's last message, the way dialogs loaded
// from Telegram show it.
func setPreview(chat *model.Chat, m model.Message) {
	chat.Last, chat.LastTime = messagePreview(m, chat.Kind == model.KindGroup), m.Date
}

// messagePreview is what a list shows of m, with who wrote it in a group.
func messagePreview(m model.Message, group bool) model.Preview {
	if m.Kind == model.MessageService {
		if m.Service == nil {
			return model.Preview{Media: "preview.service", ID: m.Key.MessageID, Sent: m.Outgoing}
		}
		return model.Preview{Service: &m, ID: m.Key.MessageID, Sent: m.Outgoing}
	}
	p := model.Preview{Media: m.PreviewMediaKey(), ID: m.Key.MessageID, Sent: m.Outgoing, Forwarded: !m.ForwardDate.IsZero()}
	if m.Kind == model.MessageSticker && m.Media != nil {
		// "😀 Sticker", as Telegram Desktop's list words it.
		p.Emoji = m.Media.Emoji
	}
	previewContent(&p, m)
	if group {
		p.Sender, p.Outgoing = m.SenderName, m.Outgoing
		if m.Outgoing {
			p.Sender = ""
		}
	}
	return p
}

// setReadOutbox notes that the other side of chat id read the account's
// messages up to upTo.
func (s *Store) setReadOutbox(id int64, upTo int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	chats := append([]model.Chat(nil), s.chats...)
	for i := range chats {
		if chats[i].ID == id && model.MessageID(upTo) > chats[i].ReadOutbox {
			chats[i].ReadOutbox = model.MessageID(upTo)
		}
	}
	s.chats = chats
}

// setUnread sets the chat's unread count to n, which Telegram counts after
// a read up to upTo. A read older than the one this client told, which
// comes after it, from another device or a difference, is passed over: its
// count is of messages read here since.
func (s *Store) setUnread(id int64, n, upTo int) {
	if model.MessageID(upTo) < s.readUpTo(id) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	chats := append([]model.Chat(nil), s.chats...)
	for i := range chats {
		if chats[i].ID == id {
			chats[i].Unread = max(n, 0)
			chats[i].ReadInbox = max(chats[i].ReadInbox, model.MessageID(upTo))
		}
	}
	s.chats = chats
}

// markInbox keeps the chat read up to upTo here, and lowers its unread
// count to left, or by read when what is left is not known (left < 0). It
// reports whether the count changed.
func (s *Store) markInbox(id int64, upTo model.MessageID, left, read int) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, ch := range s.chats {
		if ch.ID != id {
			continue
		}
		if left < 0 {
			left = ch.Unread - read
		}
		n := min(ch.Unread, max(left, 0))
		if n == ch.Unread && upTo <= ch.ReadInbox {
			return false
		}
		chats := append([]model.Chat(nil), s.chats...)
		chats[i].Unread = n
		chats[i].ReadInbox = max(ch.ReadInbox, upTo)
		s.chats = chats
		return n != ch.Unread
	}
	return false
}

// readUpTo is the message the chat was marked read up to here.
func (s *Store) readUpTo(chat int64) model.MessageID {
	s.ghost.mu.Lock()
	defer s.ghost.mu.Unlock()
	return s.ghost.read[chat]
}

func (s *Store) reconcile(ctx context.Context, chat int64, raw []tg.MessageClass, start uint64, dir, anchor, limit int) error {
	low, high := int(^uint(0)>>1), 0
	for _, m := range raw {
		id := m.GetID()
		low = min(low, id)
		high = max(high, id)
	}
	if len(raw) == 0 {
		if dir < 0 {
			low, high = 0, anchor-1
		} else if dir > 0 {
			low, high = anchor+1, int(^uint(0)>>1)
		} else if anchor == 0 {
			low, high = 0, int(^uint(0)>>1)
		} else {
			return nil
		}
	}
	if dir < 0 {
		high = anchor - 1
		if len(raw) < limit {
			low = 0
		}
	}
	if dir > 0 {
		low = anchor + 1
		if len(raw) < limit {
			high = int(^uint(0) >> 1)
		}
	}
	if dir == 0 && anchor == 0 {
		high = int(^uint(0) >> 1)
		if len(raw) < limit {
			low = 0
		}
	}
	return s.reconcileRange(ctx, chat, raw, start, low, high)
}

// reconcileRange takes out of the cache, and the history, the messages of
// chat in low..high that raw, Telegram's messages of that range, lacks:
// they were deleted. Messages changed by an update newer than start stay.
func (s *Store) reconcileRange(ctx context.Context, chat int64, raw []tg.MessageClass, start uint64, low, high int) error {
	c := s.history
	c.apply.Lock()
	defer c.apply.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	keep := make([]int, 0, len(raw))
	for _, m := range raw {
		keep = append(keep, m.GetID())
	}
	for key, seq := range c.touched {
		if key.ChatID == chat && seq > start {
			keep = append(keep, int(key.MessageID))
		}
	}
	cache := c.cache
	c.mu.Unlock()
	ids, kept, e := cache.Reconcile(ctx, chat, low, high, keep)
	e = s.unkept("reconcile a page", e)
	c.mu.Lock()
	if historylog.On() && (len(ids) > 0 || len(kept) > 0 || e != nil) {
		historylog.Printf("reconcile chat=%d range %d..%d page %d: %d gone, %d kept deleted, err=%v", chat, low, high, len(raw), len(ids), len(kept), e)
	}
	if e != nil {
		return e
	}
	s.showKept(kept)
	removed := map[int]bool{}
	for _, id := range ids {
		removed[id] = true
		c.deleted[model.MessageKey{AccountID: c.account, ChatID: chat, MessageID: model.MessageID(id)}] = true
	}
	if h := c.histories[chat]; h != nil {
		out := h.Messages[:0]
		for _, m := range h.Messages {
			if !removed[int(m.Key.MessageID)] {
				out = append(out, m)
			}
		}
		h.Messages = out
		h.Revision++
	}
	return nil
}

// Disconnect leaves the local cache available while the window remains open.
func (s *Store) Disconnect() {
	c := s.history
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = s.keepNow(ctx, false)
	c.mu.Lock()
	pool := c.pool
	c.pool = nil
	c.api = nil
	s.money.disconnect()
	c.liveEpoch++
	clear(c.live)
	c.mu.Unlock()
	historylog.Printf("disconnect: offline, histories read from the cache only")
	s.stopAuto()
	if pool != nil {
		pool.Close()
	}
	s.changed()
}

// HistorySince avoids copying the entire loaded history on animation frames.
// Status flags are always returned; message snapshots change only on mutation.
func (s *Store) HistorySince(chat int64, revision uint64) (model.History, bool) {
	if model.IsSecretDialog(chat) {
		return model.History{}, false
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	h := c.histories[chat]
	if h == nil {
		return model.History{LoadingOlder: true}, false
	}
	out := *h
	changed := revision == 0 || revision != c.withheld.Revision(h.Revision)
	if changed {
		out.Messages = append(c.shownMessages(chat, h), c.draftMessages(chat)...)
	} else {
		out.Messages = nil
	}
	c.withhold(chat, &out, changed)
	return out, changed
}

func (s *Store) profileHistory(name string, chat int64, dir, anchor, count int, start time.Time, err error) {
	if r := diagnostics.Current(); r != nil {
		duration := time.Duration(0)
		if !start.IsZero() {
			duration = time.Since(start)
		}
		r.Event(r.Scope(s.history.account), name, fmt.Sprintf("chat:%d dir:%d anchor:%d %s", chat, dir, anchor, diagnostics.ErrorClass(err)), duration, count)
	}
}
