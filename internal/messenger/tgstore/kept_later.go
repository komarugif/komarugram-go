// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"database/sql"
	"maps"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gotd/td/telegram/updates"
	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

// Updates come many a second to an account of busy groups, and the dialogs
// and the peers they change are kept whole. Kept after each update, even one
// that said that somebody types, the names of a few thousand people took 45 ms
// and 35 MB of garbage each time, for as long as the client ran, its window
// closed. They are kept every keepEvery instead, only what changed of the
// peers, and none for updates that change neither.
//
// The messages themselves are kept at once (ingest). The state of the updates
// is kept with the dialogs, after them, never before: a client that ended
// meanwhile is told of the updates again from the state kept, and applies them
// to the dialogs kept with it.

const (
	// keepEvery is how long what updates changed waits to be kept.
	keepEvery = 10 * time.Second
	// newPeersMost is how many peers changed are kept apart from the others
	// before all are kept anew.
	newPeersMost = 256
)

// keptLater is what waits to be kept.
type keptLater struct {
	// one keeps the states in the order they were taken.
	one     sync.Mutex
	waiting atomic.Bool
	// every is how long it waits, 0 for keepEvery: see KeepOften.
	every atomic.Int64
	// states are of the connection of now, nil before the first.
	states atomic.Pointer[updateStates]
}

// updateStates is the updates manager's storage, which keeps the states with
// the dialogs (keepNow), and names the manager no channel when it starts. The
// manager asks for the difference of each channel it is named at once, and of
// each every 15 minutes after: one request for every channel the account ever
// had an update of, which an account with many met with FLOOD_WAIT, its dialogs
// among them, on every start. Telegram Desktop asks for a channel's difference
// on a gap in its pts, on updateChannelTooLong, and for the channel open; the
// manager starts a channel when an update of it comes, from the pts kept for
// it, which the dialogs keep current (keepChannelPts).
type updateStates struct {
	*historycache.Cache
	s  *Store
	mu sync.Mutex
	// accounts are the states read or set, by the account, and changed those
	// not kept; channels, the pts not kept.
	accounts map[int64]updates.State
	changed  map[int64]bool
	channels map[historycache.ChannelOf]int
}

var _ updates.StateStorage = (*updateStates)(nil)

func (s *Store) newUpdateStates() *updateStates {
	u := &updateStates{Cache: s.Cache(), s: s, accounts: map[int64]updates.State{}, changed: map[int64]bool{}, channels: map[historycache.ChannelOf]int{}}
	s.history.later.states.Store(u)
	return u
}

// ForEachChannels names no channel: see updateStates.
func (*updateStates) ForEachChannels(context.Context, int64, func(context.Context, int64, int) error) error {
	return nil
}

func (u *updateStates) GetState(ctx context.Context, id int64) (updates.State, bool, error) {
	u.mu.Lock()
	defer u.mu.Unlock()
	return u.state(ctx, id)
}

func (u *updateStates) state(ctx context.Context, id int64) (updates.State, bool, error) {
	if state, ok := u.accounts[id]; ok {
		return state, true, nil
	}
	state, found, err := u.Cache.GetState(ctx, id)
	if found && err == nil {
		u.accounts[id] = state
	}
	return state, found, err
}

func (u *updateStates) GetChannelPts(ctx context.Context, user, channel int64) (int, bool, error) {
	u.mu.Lock()
	pts, ok := u.channels[historycache.ChannelOf{User: user, Channel: channel}]
	u.mu.Unlock()
	if ok {
		return pts, true, nil
	}
	return u.Cache.GetChannelPts(ctx, user, channel)
}

// change makes a change of the state of id, to be kept with the dialogs. The
// state stays as it was once an update was not kept (missed).
func (u *updateStates) change(ctx context.Context, id int64, f func(*updates.State)) error {
	if u.s.history.held.Load() {
		return nil
	}
	defer u.s.keepLater()
	u.mu.Lock()
	defer u.mu.Unlock()
	state, found, err := u.state(ctx, id)
	if err != nil {
		return err
	}
	if !found {
		return sql.ErrNoRows
	}
	f(&state)
	u.accounts[id], u.changed[id] = state, true
	return nil
}

func (u *updateStates) SetState(_ context.Context, id int64, state updates.State) error {
	if u.s.history.held.Load() {
		return nil
	}
	defer u.s.keepLater()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.accounts[id], u.changed[id] = state, true
	return nil
}

func (u *updateStates) SetPts(ctx context.Context, id int64, v int) error {
	return u.change(ctx, id, func(s *updates.State) { s.Pts = v })
}

func (u *updateStates) SetQts(ctx context.Context, id int64, v int) error {
	return u.change(ctx, id, func(s *updates.State) { s.Qts = v })
}

func (u *updateStates) SetDate(ctx context.Context, id int64, v int) error {
	return u.change(ctx, id, func(s *updates.State) { s.Date = v })
}

func (u *updateStates) SetSeq(ctx context.Context, id int64, v int) error {
	return u.change(ctx, id, func(s *updates.State) { s.Seq = v })
}

func (u *updateStates) SetDateSeq(ctx context.Context, id int64, date, seq int) error {
	return u.change(ctx, id, func(s *updates.State) { s.Date, s.Seq = date, seq })
}

func (u *updateStates) SetChannelPts(_ context.Context, user, channel int64, v int) error {
	if u.s.history.held.Load() {
		return nil
	}
	defer u.s.keepLater()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.channels[historycache.ChannelOf{User: user, Channel: channel}] = v
	return nil
}

// take takes the states not kept yet, and giveBack gives back those that
// could not be.
func (u *updateStates) take() (accounts map[int64]updates.State, channels map[historycache.ChannelOf]int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	accounts, channels = map[int64]updates.State{}, u.channels
	for id := range u.changed {
		accounts[id] = u.accounts[id]
	}
	u.changed, u.channels = map[int64]bool{}, map[historycache.ChannelOf]int{}
	return accounts, channels
}

func (u *updateStates) giveBack(accounts map[int64]updates.State, channels map[historycache.ChannelOf]int) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for id := range accounts {
		u.changed[id] = true
	}
	for ch, pts := range channels {
		if _, newer := u.channels[ch]; !newer {
			u.channels[ch] = pts
		}
	}
}

// keepLater has what changed kept within keepEvery.
func (s *Store) keepLater() {
	c := s.history
	if s.Following() || !c.later.waiting.CompareAndSwap(false, true) {
		return
	}
	every := time.Duration(c.later.every.Load())
	if every == 0 {
		every = keepEvery
	}
	time.AfterFunc(every, func() {
		c.mu.Lock()
		defer c.mu.Unlock()
		// What comes from here on waits for the next.
		c.later.waiting.Store(false)
		if c.closing || c.cache == nil {
			return // Close keeps it.
		}
		ctx := c.ctx
		c.wg.Go(func() {
			defer crash.Recover("keep the dialogs", nil)
			_ = s.keepNow(ctx, false)
		})
	})
}

// keepNow keeps the dialogs, all the peers anew with whole, and then the
// states of the updates applied to them. The states are taken first: the
// dialogs kept are of those updates at the least, and may be of later ones,
// which come again and change nothing. States that were not kept, as on a
// full disk, wait for the next time.
func (s *Store) keepNow(ctx context.Context, whole bool) error {
	l := &s.history.later
	l.one.Lock()
	defer l.one.Unlock()
	states := l.states.Load()
	var accounts map[int64]updates.State
	var channels map[historycache.ChannelOf]int
	if states != nil {
		accounts, channels = states.take()
	}
	err := s.keepDialogs(ctx, whole)
	if err == nil && len(accounts)+len(channels) > 0 {
		err = s.unkept("keep the state of the updates", states.Cache.SetStates(ctx, accounts, channels))
	}
	if err != nil && states != nil {
		states.giveBack(accounts, channels)
		s.keepLater()
	}
	return err
}

// persistDialogs keeps the dialogs and the peers now.
func (s *Store) persistDialogs(ctx context.Context) error { return s.keepDialogs(ctx, false) }

func (s *Store) keepDialogs(ctx context.Context, whole bool) error {
	c := s.history
	c.persist.Lock()
	defer c.persist.Unlock()
	c.mu.Lock()
	cache := c.cache
	if cache == nil {
		c.mu.Unlock()
		return nil
	}
	values, notKept := c.peersToKeep(whole)
	values["tops"] = maps.Clone(c.top)
	c.mu.Unlock()
	s.mu.RLock()
	if len(s.migrations) != 0 {
		values["group-migrations"] = maps.Clone(s.migrations)
	}
	if localInbox := maps.Clone(s.localInbox.flags); localInbox != nil {
		values[localInboxKey] = localInbox
	}
	values[keptAtKey] = time.Now().UnixNano()
	values["dialogs"], values["dialog-entries"], values["dialog-lists-complete"] = s.chats, keepEntries(s.entries), s.dialogsComplete.Load()
	s.mu.RUnlock()
	err := s.unkept("keep the dialogs", cache.PutAll(ctx, values))
	if err != nil {
		c.mu.Lock()
		notKept()
		c.mu.Unlock()
	}
	return err
}

// setPeer sets the peer id, and notes that it is to be kept when it is not
// what it was. The caller holds c.mu.
func (c *conversation) setPeer(id int64, p peerRecord) {
	old, known := c.peers[id]
	c.peers[id] = p
	if known && reflect.DeepEqual(old, p) {
		return
	}
	if p.Forbidden && !old.Forbidden {
		c.forbidden++
	}
	if old.Name != p.Name || old.Username != p.Username {
		c.names = nil
	}
	if c.newPeers == nil {
		c.newPeers = map[int64]bool{}
	}
	c.newPeers[id] = true
	c.peersKept = false
}

// peerNames are what the peers are called, and their usernames, by their
// chats: made once for the messages that come until a name changes. They are
// read only. The caller holds c.mu.
func (c *conversation) peerNames() (names, usernames map[int64]string) {
	if c.names == nil || len(c.names) != len(c.peers) {
		c.names, c.usernames = make(map[int64]string, len(c.peers)), map[int64]string{}
		for id, p := range c.peers {
			c.names[id] = p.Name
			if p.Username != "" {
				c.usernames[id] = p.Username
			}
		}
	}
	return c.names, c.usernames
}

// peersToKeep are the values that keep the peers: those changed since all
// were kept, or all of them, when they are many or whole asks for it; none
// when what is kept is what they are. notKept is called, with c.mu held, when
// they could not be. The caller holds c.mu.
func (c *conversation) peersToKeep(whole bool) (values map[string]any, notKept func()) {
	values = map[string]any{}
	whole = whole && len(c.newPeers) > 0 || len(c.newPeers) > newPeersMost
	if c.peersKept && !whole {
		return values, func() {}
	}
	changed := c.newPeers
	if whole {
		values[historycache.PeersKey] = maps.Clone(c.peers)
		values[historycache.NewPeersKey] = map[int64]peerRecord{}
		c.newPeers = nil
	} else {
		peers := make(map[int64]peerRecord, len(changed))
		for id := range changed {
			peers[id] = c.peers[id]
		}
		values[historycache.NewPeersKey] = peers
	}
	c.peersKept = true
	return values, func() {
		c.peersKept = false
		if c.newPeers == nil {
			c.newPeers = map[int64]bool{}
		}
		for id := range changed {
			c.newPeers[id] = true
		}
	}
}

// keptPeers are the peers cache keeps, and which of them were kept apart
// from the others.
func keptPeers(ctx context.Context, cache *historycache.Cache) (peers map[int64]peerRecord, apart map[int64]bool, err error) {
	if _, err = cache.Get(ctx, historycache.PeersKey, &peers); err != nil {
		return nil, nil, err
	}
	var changed map[int64]peerRecord
	if _, err = cache.Get(ctx, historycache.NewPeersKey, &changed); err != nil {
		return nil, nil, err
	}
	if peers == nil {
		peers = map[int64]peerRecord{}
	}
	apart = make(map[int64]bool, len(changed))
	for id, p := range changed {
		peers[id], apart[id] = p, true
	}
	return peers, apart, nil
}

// touchedFor is how long at the least it is known that an update changed a
// message: longer than a page asked for before it may be on its way, which has
// the message as it was, or lacks it. It is not a count of them: a client back
// from a sleep is told of thousands in a second.
const touchedFor = 10 * time.Minute

// touch notes that an update changed the message key, and forgets those
// changed more than touchedFor ago, now and then. The caller holds c.mu.
func (c *conversation) touch(key model.MessageKey) {
	now := time.Now()
	if now.Sub(c.touchedChecked) > touchedFor {
		// Those up to touchedBefore were there at the last check already.
		maps.DeleteFunc(c.touched, func(_ model.MessageKey, at uint64) bool { return at <= c.touchedBefore })
		c.touchedBefore, c.touchedChecked = c.generation, now
	}
	c.generation++
	c.touched[key] = c.generation
}

// changesDialogs reports whether u may change the dialogs or the peers kept:
// not that somebody types or is online, or that a post was seen, which are
// most of what busy groups send.
func changesDialogs(u tg.UpdateClass) bool {
	switch u.(type) {
	case *tg.UpdateUserTyping, *tg.UpdateChatUserTyping, *tg.UpdateChannelUserTyping, *tg.UpdateUserStatus, *tg.UpdateChannelMessageViews:
		return false
	}
	return true
}
