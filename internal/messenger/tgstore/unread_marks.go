// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// The unread mentions and reactions of the chats, as Telegram Desktop keeps
// them (HistoryUnreadThings, Api::UnreadThings): the dialogs and the topics
// tell how many there are, the oldest of them are asked for in the chat that
// is open, and updates change both. What an update leaves unknown, as that a
// message not loaded was read, is asked of Telegram again.

const (
	// marksPreload is how many of the oldest marked messages are kept ahead,
	// as Telegram Desktop's kPreloadIfLess; marksPage is how many are asked
	// for at once.
	marksPreload = 5
	marksPage    = 100
	// marksRefresh is how long the counts wait to be asked for again, for
	// the updates that come together to ask once.
	marksRefresh = 500 * time.Millisecond
)

// markKey names the messages of a chat, or of a forum's topic, with one kind
// of mark.
type markKey struct {
	chat  int64
	topic int
	kind  model.UnreadMark
}

// markList is the oldest messages of a markKey, in their order. The slice is
// replaced, never changed: readers keep it.
type markList struct {
	ids     []model.MessageID
	loading bool
	retry   time.Time
}

type unreadMarks struct {
	mu    sync.Mutex
	lists map[markKey]*markList
	// refreshing are the chats whose counts are on their way; true, when
	// they changed meanwhile and are to be asked for once more.
	refreshing map[int64]bool
}

// list is the list of key, made when there is none. The caller holds mu.
func (u *unreadMarks) list(key markKey) *markList {
	l := u.lists[key]
	if l == nil {
		if u.lists == nil {
			u.lists = map[markKey]*markList{}
		}
		l = &markList{}
		u.lists[key] = l
	}
	return l
}

// drop takes ids out of the lists of kind in chat, its topics' too, and
// returns how many left each.
func (u *unreadMarks) drop(chat int64, kind model.UnreadMark, ids []model.MessageID) map[markKey]int {
	u.mu.Lock()
	defer u.mu.Unlock()
	gone := map[markKey]int{}
	for key, l := range u.lists {
		if key.chat != chat || key.kind != kind {
			continue
		}
		left := slices.DeleteFunc(slices.Clone(l.ids), func(id model.MessageID) bool { return slices.Contains(ids, id) })
		if n := len(l.ids) - len(left); n > 0 {
			l.ids = left
			gone[key] = n
		}
	}
	return gone
}

// known is how many messages the list of key has, and whether id is one.
func (u *unreadMarks) known(key markKey, id model.MessageID) (n int, has bool) {
	u.mu.Lock()
	defer u.mu.Unlock()
	l := u.lists[key]
	if l == nil {
		return 0, false
	}
	return len(l.ids), slices.Contains(l.ids, id)
}

// add puts id, a new message or one just marked, in the list of key.
func (u *unreadMarks) add(key markKey, id model.MessageID) {
	u.mu.Lock()
	defer u.mu.Unlock()
	l := u.list(key)
	at, has := slices.BinarySearch(l.ids, id)
	if !has {
		l.ids = slices.Insert(slices.Clone(l.ids), at, id)
	}
}

// forget drops what is known of chat's marked messages.
func (u *unreadMarks) forget(chat int64) {
	u.mu.Lock()
	defer u.mu.Unlock()
	for key, l := range u.lists {
		if key.chat == chat {
			l.ids = nil
		}
	}
}

// tracksMarks reports whether peer has marks of kind, as Telegram Desktop's
// trackMentions and trackReactions: channels have none, and private chats and
// a channel's direct messages have no mentions.
func tracksMarks(peer peerRecord, kind model.UnreadMark) bool {
	switch peer.Kind {
	case "chat":
		return true
	case "channel":
		return !peer.Rights.Broadcast && (kind == model.UnreadReactions || !peer.Rights.Monoforum)
	case "user":
		return kind == model.UnreadReactions
	}
	return false
}

// markKeyOf is the key of kind in chat, which may be a topic's thread; ok is
// false where there are no marks: in a channel, and in the comments to a post.
func (s *Store) markKeyOf(chat int64, kind model.UnreadMark) (key markKey, peer peerRecord, ok bool) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	key = markKey{chat: chat, kind: kind}
	if isThread(chat) {
		if !c.isTopic(chat) {
			return key, peer, false
		}
		key.chat, key.topic = c.threads[chat].group, c.threads[chat].top
	}
	peer = c.peers[key.chat]
	return key, peer, tracksMarks(peer, kind)
}

// markCount is how many messages key has marked, as Telegram counted them and
// updates changed that.
func (s *Store) markCount(key markKey) int {
	if key.topic != 0 {
		c := s.history
		c.mu.Lock()
		defer c.mu.Unlock()
		if f := c.forums[key.chat]; f != nil {
			for _, t := range f.topics {
				if t.ID == key.topic {
					return t.Marks(key.kind)
				}
			}
		}
		return 0
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.chats {
		if s.chats[i].ID == key.chat {
			return s.chats[i].Marks(key.kind)
		}
	}
	return 0
}

// changeMarkCount changes the count of key.
func (s *Store) changeMarkCount(key markKey, change func(int) int) {
	if key.topic != 0 {
		c := s.history
		c.mu.Lock()
		if f := c.forums[key.chat]; f != nil {
			for i := range f.topics {
				if t := &f.topics[i]; t.ID == key.topic {
					t.SetMarks(key.kind, change(t.Marks(key.kind)))
				}
			}
		}
		c.mu.Unlock()
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.chats {
		if s.chats[i].ID != key.chat {
			continue
		}
		was := s.chats[i].Marks(key.kind)
		if n := max(change(was), 0); n != was {
			chats := slices.Clone(s.chats)
			chats[i].SetMarks(key.kind, n)
			s.chats = chats
		}
		return
	}
}

// Marked implements model.UnreadMarker.
func (s *Store) Marked(chat int64, kind model.UnreadMark) (int, []model.MessageID) {
	key, peer, ok := s.markKeyOf(chat, kind)
	if !ok {
		return 0, nil
	}
	count := s.markCount(key)
	u := &s.marks
	u.mu.Lock()
	defer u.mu.Unlock()
	l := u.list(key)
	if len(l.ids) > count {
		// Read elsewhere, or counted again: which are left is asked anew.
		l.ids = nil
	}
	if len(l.ids) < min(count, marksPreload) && !l.loading && !time.Now().Before(l.retry) {
		l.loading = s.goSend("unread marks", func(ctx context.Context, api *tg.Client) error {
			s.loadMarks(ctx, api, key, peer)
			return nil
		})
		if !l.loading {
			l.retry = time.Now().Add(time.Second)
		}
	}
	return count, l.ids
}

// loadMarks asks for the oldest marked messages of key.
func (s *Store) loadMarks(ctx context.Context, api *tg.Client, key markKey, peer peerRecord) {
	u := &s.marks
	loaded := false
	defer func() {
		u.mu.Lock()
		l := u.list(key)
		l.loading = false
		if !loaded {
			l.retry = time.Now().Add(lookupRetry)
		}
		u.mu.Unlock()
		s.changed()
	}()
	res, err := requestMarks(ctx, api, key, peer)
	if err != nil {
		return
	}
	modified, ok := res.AsModified()
	if !ok {
		return
	}
	s.rememberPeers(modified.GetUsers(), modified.GetChats())
	var ids []model.MessageID
	for _, m := range modified.GetMessages() {
		if rawMarked(m, key.kind) {
			if key.kind == model.UnreadMentions && s.journal.on.Load() {
				if raw, ok := m.(*tg.Message); ok {
					copy := *raw
					if msg, err := s.collectionMessage(ctx, peer, &copy); err == nil {
						s.journal.mention(peer.withMetadata(model.Chat{ID: key.chat}), msg)
					}
				}
			}
			ids = append(ids, model.MessageID(m.GetID()))
		}
	}
	slices.Sort(ids)
	count := len(ids)
	// A page that is full may not be all of them. One that is not is, and
	// its messages are what there is, whatever the dialog counted.
	if len(modified.GetMessages()) >= marksPage {
		switch res := res.(type) {
		case *tg.MessagesMessagesSlice:
			count = max(count, res.Count)
		case *tg.MessagesChannelMessages:
			count = max(count, res.Count)
		}
	}
	u.mu.Lock()
	u.list(key).ids = ids
	u.mu.Unlock()
	loaded = true
	s.changeMarkCount(key, func(int) int { return count })
}

func requestMarks(ctx context.Context, api *tg.Client, key markKey, peer peerRecord) (tg.MessagesMessagesClass, error) {
	// From the first message on, the oldest: as Telegram Desktop asks.
	if key.kind == model.UnreadReactions {
		req := &tg.MessagesGetUnreadReactionsRequest{Peer: peer.input(), OffsetID: 1, AddOffset: -marksPage, Limit: marksPage}
		if key.topic != 0 {
			req.SetTopMsgID(key.topic)
		}
		return api.MessagesGetUnreadReactions(ctx, req)
	}
	req := &tg.MessagesGetUnreadMentionsRequest{Peer: peer.input(), OffsetID: 1, AddOffset: -marksPage, Limit: marksPage}
	if key.topic != 0 {
		req.SetTopMsgID(key.topic)
	}
	return api.MessagesGetUnreadMentions(ctx, req)
}

// rawMarked reports whether m has an unread mark of kind.
func rawMarked(m tg.MessageClass, kind model.UnreadMark) bool {
	switch m := m.(type) {
	case *tg.Message:
		if kind == model.UnreadReactions {
			reactions, ok := m.GetReactions()
			return ok && unseenReaction(reactions)
		}
		return !m.Out && m.Mentioned && m.MediaUnread
	case *tg.MessageService:
		if kind == model.UnreadReactions {
			reactions, ok := m.GetReactions()
			return ok && unseenReaction(reactions)
		}
		return !m.Out && m.Mentioned && m.MediaUnread
	}
	return false
}

// unseenReaction reports whether a message has a reaction the account has not
// seen, as Telegram Desktop's Reactions::HasUnread.
func unseenReaction(r tg.MessageReactions) bool {
	return slices.ContainsFunc(r.RecentReactions, func(one tg.MessagePeerReaction) bool { return one.Unread })
}

// SeeMarked implements model.UnreadMarker with messages.readMessageContents,
// as Telegram Desktop reads the mentions and reactions it draws.
func (s *Store) SeeMarked(chat int64, kind model.UnreadMark, ids []model.MessageID) {
	if len(ids) == 0 || !s.ghostSettings().SendRead || !s.connected() {
		return
	}
	key, peer, ok := s.markKeyOf(chat, kind)
	if !ok {
		return
	}
	gone := s.marks.drop(key.chat, kind, ids)
	if gone[key] == 0 {
		return
	}
	s.countGone(key, gone)
	var read []int
	for _, id := range ids {
		read = append(read, int(id))
	}
	s.goSend("read marks", func(ctx context.Context, api *tg.Client) error {
		err := readContents(ctx, api, peer, read)
		if err != nil {
			s.refreshMarks(key.chat)
		}
		return err
	})
	s.keepLater()
	s.changed()
}

// countGone takes the messages that left the lists of the chat of key off its
// counts. A topic's messages are the forum's too, whose list may lack them.
func (s *Store) countGone(key markKey, gone map[markKey]int) {
	topics := 0
	for k, n := range gone {
		if k.topic != 0 {
			topics += n
			s.changeMarkCount(k, func(was int) int { return was - n })
		}
	}
	root := markKey{chat: key.chat, kind: key.kind}
	n := max(gone[root], topics)
	s.changeMarkCount(root, func(was int) int { return was - n })
}

// readContents tells Telegram the contents of messages ids were seen.
func readContents(ctx context.Context, api *tg.Client, peer peerRecord, ids []int) error {
	if peer.Kind == "channel" {
		_, err := api.ChannelsReadMessageContents(ctx, &tg.ChannelsReadMessageContentsRequest{Channel: &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash}, ID: ids})
		return err
	}
	_, err := api.MessagesReadMessageContents(ctx, ids)
	return err
}

// ReadMarked implements model.UnreadMarker.
func (s *Store) ReadMarked(ctx context.Context, chat int64, kind model.UnreadMark) error {
	key, _, ok := s.markKeyOf(chat, kind)
	if !ok {
		return nil
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, key.chat)
	if err != nil {
		return err
	}
	defer done()
	if kind == model.UnreadReactions {
		err = readReactions(ctx, api, peer, key.topic)
	} else {
		err = readFolderMentions(ctx, api, peer, key.topic)
	}
	if err != nil {
		return err
	}
	s.clearMarks(key)
	s.keepLater()
	s.changed()
	return nil
}

func readReactions(ctx context.Context, api *tg.Client, peer peerRecord, topic int) error {
	req := &tg.MessagesReadReactionsRequest{Peer: peer.input()}
	if topic != 0 {
		req.SetTopMsgID(topic)
	}
	for {
		response, err := api.MessagesReadReactions(ctx, req)
		if err != nil {
			return err
		}
		if response.Offset == 0 {
			return nil
		}
	}
}

// clearMarks leaves key with nothing marked: a chat with its topics, or a
// topic, whose messages its forum counts no more.
func (s *Store) clearMarks(key markKey) {
	left := s.markCount(key)
	u := &s.marks
	u.mu.Lock()
	for k, l := range u.lists {
		if k.chat == key.chat && k.kind == key.kind && (key.topic == 0 || k.topic == key.topic || k.topic == 0) {
			l.ids = nil
		}
	}
	u.mu.Unlock()
	if key.topic != 0 {
		s.changeMarkCount(key, func(int) int { return 0 })
		s.changeMarkCount(markKey{chat: key.chat, kind: key.kind}, func(was int) int { return was - left })
		return
	}
	s.changeMarkCount(key, func(int) int { return 0 })
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.forums[key.chat]; f != nil {
		for i := range f.topics {
			f.topics[i].SetMarks(key.kind, 0)
		}
	}
}

// noteMention counts raw, the message m that just came, when it names the
// account. One that is not new, a page of the history having brought it before
// its update, may be counted already: Telegram is asked.
func (s *Store) noteMention(raw tg.MessageClass, m model.Message, isNew bool) {
	if !rawMarked(raw, model.UnreadMentions) {
		return
	}
	key, peer, ok := s.markKeyOf(m.Key.ChatID, model.UnreadMentions)
	if !ok {
		return
	}
	if !isNew {
		if _, has := s.marks.known(key, m.Key.MessageID); !has {
			s.refreshMarks(m.Key.ChatID)
		}
		return
	}
	keys := []markKey{key}
	if peer.Metadata.Forum {
		topic := key
		topic.topic = m.TopicID()
		keys = append(keys, topic)
	}
	for _, key := range keys {
		// A list that lacks some of the older ones would have a gap.
		if n, _ := s.marks.known(key, m.Key.MessageID); n == s.markCount(key) {
			s.marks.add(key, m.Key.MessageID)
		}
		s.changeMarkCount(key, func(was int) int { return was + 1 })
	}
}

// noteEdit follows the reactions of raw, a message edited: Telegram tells of a
// reaction by an edit of its message too, and not by UpdateMessageReactions
// alone (Telegram Desktop's updateEditedMessage and CheckUnknownForUnread).
func (s *Store) noteEdit(raw tg.MessageClass) {
	var peer tg.PeerClass
	var reactions tg.MessageReactions
	var own bool
	switch m := raw.(type) {
	case *tg.Message:
		peer, own = m.PeerID, m.Out
		reactions, _ = m.GetReactions()
	case *tg.MessageService:
		peer, own = m.PeerID, m.Out
		reactions, _ = m.GetReactions()
	default:
		return
	}
	// The reactions unseen are those to the account's messages: an edit of
	// another's tells nothing of them.
	if own || unseenReaction(reactions) {
		s.noteReaction(peerID(peer), raw.GetID(), reactions)
	}
}

// noteReaction follows the reactions of message id of chat.
func (s *Store) noteReaction(chat int64, id int, reactions tg.MessageReactions) {
	key, peer, ok := s.markKeyOf(chat, model.UnreadReactions)
	if !ok {
		return
	}
	message, unseen := model.MessageID(id), unseenReaction(reactions)
	count := s.markCount(key)
	n, has := s.marks.known(key, message)
	switch {
	case unseen == has:
		if !has && count > n && !reactions.Min {
			// It may be one of those not loaded, its reaction taken back.
			s.refreshMarks(chat)
		}
	case has:
		// A min update does not tell what the account has seen.
		if !reactions.Min {
			s.countGone(key, s.marks.drop(chat, key.kind, []model.MessageID{message}))
		}
	case peer.Metadata.Forum || n != count:
		// The topic of the message, or whether it was counted already, is
		// not known.
		s.refreshMarks(chat)
	default:
		s.marks.add(key, message)
		s.changeMarkCount(key, func(was int) int { return was + 1 })
	}
}

// marksGone follows messages that were read or deleted: ids of chat, or of
// any chat but channels for 0, whose ids Telegram counts together.
func (s *Store) marksGone(chat int64, ids []int) {
	type marked struct {
		chat   int64
		counts [model.UnreadMarks]int
	}
	var chats []marked
	s.mu.RLock()
	for _, c := range s.chats {
		if (c.UnreadMentions > 0 || c.UnreadReactions > 0) && (c.ID == chat || chat == 0 && c.ID > -1000000000000) {
			chats = append(chats, marked{c.ID, [model.UnreadMarks]int{c.UnreadMentions, c.UnreadReactions}})
		}
	}
	s.mu.RUnlock()
	if len(chats) == 0 {
		return
	}
	gone := make([]model.MessageID, len(ids))
	for i, id := range ids {
		gone[i] = model.MessageID(id)
	}
	for _, c := range chats {
		for kind, count := range c.counts {
			if count == 0 {
				continue
			}
			key := markKey{chat: c.chat, kind: model.UnreadMark(kind)}
			n, _ := s.marks.known(key, 0)
			s.countGone(key, s.marks.drop(c.chat, key.kind, gone))
			if n < count {
				// One of those not loaded may be among them.
				s.refreshMarks(c.chat)
			}
		}
	}
}

// refreshMarks asks Telegram how many mentions and reactions chat has unread.
func (s *Store) refreshMarks(chat int64) {
	u := &s.marks
	u.mu.Lock()
	defer u.mu.Unlock()
	if _, on := u.refreshing[chat]; on {
		u.refreshing[chat] = true
		return
	}
	if u.refreshing == nil {
		u.refreshing = map[int64]bool{}
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	api, ctx, peer := c.api, c.ctx, c.peers[chat]
	if api == nil || c.closing || peer.ID == 0 {
		return
	}
	u.refreshing[chat] = false
	c.wg.Go(func() {
		forget := func() {
			u.mu.Lock()
			delete(u.refreshing, chat)
			u.mu.Unlock()
		}
		defer crash.Recover("unread counts", func(*crash.Panic) { forget() })
		for again := true; again; {
			select {
			case <-ctx.Done():
				forget()
				return
			case <-time.After(marksRefresh):
			}
			u.mu.Lock()
			u.refreshing[chat] = false
			u.mu.Unlock()
			s.readMarkCounts(ctx, api, peer, chat)
			u.mu.Lock()
			if again = u.refreshing[chat]; !again {
				// Under the lock that saw none asked for: the next one
				// starts anew.
				delete(u.refreshing, chat)
			}
			u.mu.Unlock()
		}
	})
}

func (s *Store) readMarkCounts(ctx context.Context, api *tg.Client, peer peerRecord, chat int64) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := api.MessagesGetPeerDialogs(ctx, []tg.InputDialogPeerClass{peer.dialogPeer()})
	if err != nil {
		return
	}
	for _, raw := range res.Dialogs {
		d, ok := raw.(*tg.Dialog)
		if !ok || peerID(d.Peer) != chat {
			continue
		}
		s.changeMarkCount(markKey{chat: chat, kind: model.UnreadMentions}, func(int) int { return d.UnreadMentionsCount })
		s.changeMarkCount(markKey{chat: chat, kind: model.UnreadReactions}, func(int) int { return d.UnreadReactionsCount })
	}
	if peer.Metadata.Forum {
		c := s.history
		c.mu.Lock()
		f := c.forums[chat]
		known := f != nil && !f.loaded.IsZero()
		c.mu.Unlock()
		if known {
			s.readTopics(chat, false)
		}
	}
	s.keepLater()
	s.changed()
}

// Connected implements model.Connected.
func (s *Store) Connected() bool { return s.connected() }

var (
	_ model.UnreadMarker = (*Store)(nil)
	_ model.Connected    = (*Store)(nil)
)
