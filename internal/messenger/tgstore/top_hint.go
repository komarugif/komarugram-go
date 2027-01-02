// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// updateChannelTooLong names a channel that went on further than updates tell.
// What was missed comes with the channel's difference, which the updates
// manager asks for, of two channels at a time: after a night away, a long list
// took its order a chat after another. Since layer 238 the update may tell the
// channel's last message, and since 239 what of it was read. The list shows
// these at once, as Telegram Desktop's HistoryTopMessageHint does.
//
// It is shown, and no more: such a message is not kept in the history, which
// has no gaps, and not known as the chat's newest (conversation.top), so that
// the messages of the difference are new when they come, are counted and told
// of. The chat keeps what it had under the hint, which they go on from, until
// one reaches the message hinted at.

const (
	// topFetchWait is how long a hint that came without its message waits
	// for the difference before the message is asked for.
	topFetchWait = 300 * time.Millisecond
	// topFetchMost is how many dialogs one request asks for.
	topFetchMost = 100
)

// topHint is the message hinted at as the last of a chat, with what the chat
// shows without it.
type topHint struct {
	id   model.MessageID
	date time.Time
	// last is the message's preview, once known: until then the chat has its
	// place in the list by date, and shows the message it had.
	last  model.Preview
	shown bool

	was     model.Preview
	wasTime time.Time
}

// liftHint takes the hint off ch, which then is as its messages left it, and
// reports whether there was one. The caller holds s.mu.
func (s *Store) liftHint(ch *model.Chat) (topHint, bool) {
	h, ok := s.topHints[ch.ID]
	if !ok {
		return topHint{}, false
	}
	delete(s.topHints, ch.ID)
	if !ch.LastTime.Equal(h.date) || h.shown && ch.Last.ID != h.id {
		// The dialogs were read again, and told of the chat themselves.
		return topHint{}, false
	}
	ch.Last, ch.LastTime = h.was, h.wasTime
	return h, true
}

// layHint puts h on ch, unless the chat's own messages are as far already. The
// caller holds s.mu.
func (s *Store) layHint(ch *model.Chat, h topHint) {
	if ch.Last.ID >= h.id || ch.LastTime.After(h.date) {
		return
	}
	h.was, h.wasTime = ch.Last, ch.LastTime
	if h.shown {
		ch.Last = h.last
	}
	ch.LastTime = h.date
	if s.topHints == nil {
		s.topHints = map[int64]topHint{}
	}
	s.topHints[ch.ID] = h
}

// dropHints takes the hint off chat where its message is gone.
func (s *Store) dropHints(chat int64, gone func(model.MessageID) bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if h, ok := s.topHints[chat]; !ok || !gone(h.id) {
		return
	}
	chats := slices.Clone(s.chats)
	for i := range chats {
		if chats[i].ID == chat {
			s.liftHint(&chats[i])
		}
	}
	model.SortChats(chats)
	s.chats = chats
}

// seeTooLong shows what the updates of channels gone on tell of them. It is
// called before the updates manager has them.
func (s *Store) seeTooLong(ctx context.Context, all []tg.UpdateClass, users []tg.UserClass, chats []tg.ChatClass) {
	var fetch []int64
	seen := false
	for _, u := range all {
		long, ok := u.(*tg.UpdateChannelTooLong)
		if !ok {
			continue
		}
		seen = true
		chat := peerID(&tg.PeerChannel{ChannelID: long.ChannelID})
		if in, ok := long.GetReadInboxMaxID(); ok {
			s.hintRead(chat, in)
		}
		if out, ok := long.GetReadOutboxMaxID(); ok {
			s.setReadOutbox(chat, out)
		}
		message, _ := long.GetLastMessage()
		id, date := long.LastMsgID, long.LastMsgDate
		if id == 0 {
			id, date = messageTime(message)
		}
		if message != nil && message.GetID() != id {
			message = nil
		}
		if s.hintTop(ctx, chat, id, date, message, users, chats) && message == nil {
			fetch = append(fetch, chat)
		}
	}
	if !seen {
		return
	}
	s.fetchTops(fetch, false)
	s.changed()
	s.keepLater()
}

// messageTime is the id and the date of m, zero for none.
func messageTime(m tg.MessageClass) (id, date int) {
	switch m := m.(type) {
	case *tg.Message:
		return m.ID, m.Date
	case *tg.MessageService:
		return m.ID, m.Date
	}
	return 0, 0
}

// hintRead notes that chat was read up to upTo on another device. Its unread
// messages are counted there, and what is left is not told: nothing is where
// the read reaches all this client knows of, as the messages still to come
// count themselves (mergeDialogUpdate).
func (s *Store) hintRead(chat int64, upTo int) {
	read := model.MessageID(upTo)
	if read <= s.readUpTo(chat) {
		return
	}
	c := s.history
	c.mu.Lock()
	top := model.MessageID(c.top[chat])
	c.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	chats := slices.Clone(s.chats)
	for i := range chats {
		ch := &chats[i]
		if ch.ID != chat || read <= ch.ReadInbox {
			continue
		}
		ch.ReadInbox = read
		last := ch.Last.ID
		if h, ok := s.topHints[chat]; ok {
			last = h.was.ID
		}
		if read >= max(top, last) {
			ch.Unread = 0
		}
	}
	s.chats = chats
}

// hintTop shows message id, sent at date, as the last of chat; message is nil
// where only these are known. It reports whether it does.
func (s *Store) hintTop(ctx context.Context, chat int64, id, date int, message tg.MessageClass, users []tg.UserClass, entities []tg.ChatClass) bool {
	if id <= 0 || date <= 0 {
		return false
	}
	c := s.history
	c.mu.Lock()
	known := id <= c.top[chat] || c.peers[chat].Rights.Left ||
		c.deleted[model.MessageKey{AccountID: c.account, ChatID: chat, MessageID: model.MessageID(id)}]
	c.mu.Unlock()
	if known {
		return false
	}
	hint := topHint{id: model.MessageID(id), date: time.Unix(int64(date), 0)}
	if message != nil {
		hint.last, hint.shown = s.hintPreview(ctx, chat, message, users, entities)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	chats := slices.Clone(s.chats)
	i := slices.IndexFunc(chats, func(ch model.Chat) bool { return ch.ID == chat })
	if i < 0 {
		return false
	}
	ch := &chats[i]
	if old, ok := s.liftHint(ch); ok && (old.id > hint.id || old.id == hint.id && old.shown) {
		s.layHint(ch, old)
		return false
	}
	if ch.Kind == model.KindChannel {
		hint.last.Sender, hint.last.Outgoing = "", false
	}
	s.layHint(ch, hint)
	_, laid := s.topHints[chat]
	model.SortChats(chats)
	s.chats = chats
	return laid
}

// hintPreview is what the list shows of message, the last of chat.
func (s *Store) hintPreview(ctx context.Context, chat int64, message tg.MessageClass, users []tg.UserClass, entities []tg.ChatClass) (model.Preview, bool) {
	peer, ok := messagePeer(message)
	if !ok || peerID(peer) != chat {
		return model.Preview{}, false
	}
	l := newList(s.Me().ID)
	l.add(&tg.MessagesDialogs{Dialogs: []tg.DialogClass{&tg.Dialog{Peer: peer, TopMessage: message.GetID()}},
		Messages: []tg.MessageClass{message}, Users: users, Chats: entities})
	p := l.chats[0].Last
	if m, ok := message.(*tg.Message); ok && p.Sender == "" && !m.Out {
		// The update may leave out a sender the client has met.
		if from, ok := m.FromID.(*tg.PeerUser); ok {
			c := s.history
			c.mu.Lock()
			met := c.peers[peerID(from)]
			c.mu.Unlock()
			p.Sender = met.First
			if p.Sender == "" {
				p.Sender = met.Name
			}
		}
	}
	// Without its thumbnail it is a preview all the same.
	_ = s.keepPreviewRefs(ctx, l.refs)
	return p, true
}

// topFetch is the chats whose dialogs are to be asked for, whole where set:
// see fetchTops. It is guarded by conversation.mu.
type topFetch struct {
	want    map[int64]bool
	running bool
}

// fetchTops asks Telegram for the dialogs of chats, many in a request: for the
// last message alone where a hint came without it and the difference is still
// to come, or whole, where there is no difference, as it was too long.
func (s *Store) fetchTops(chats []int64, whole bool) {
	if len(chats) == 0 {
		return
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.api == nil || c.closing {
		return
	}
	f := &c.topFetch
	if f.want == nil {
		f.want = map[int64]bool{}
	}
	for _, id := range chats {
		f.want[id] = f.want[id] || whole
	}
	if f.running {
		return
	}
	f.running = true
	api, ctx := c.api, c.ctx
	c.wg.Go(func() {
		defer crash.Recover("last messages", func(*crash.Panic) {
			c.mu.Lock()
			f.running = false
			c.mu.Unlock()
		})
		for {
			var stopped bool
			select {
			case <-ctx.Done():
				stopped = true
			case <-time.After(topFetchWait):
			}
			unknown := s.unknownTops()
			c.mu.Lock()
			batch := map[int64]bool{}
			tops := map[int64]int{}
			var peers []tg.InputDialogPeerClass
			for id, whole := range f.want {
				if len(batch) == topFetchMost {
					break
				}
				delete(f.want, id)
				p := c.peers[id]
				if p.ID == 0 || !whole && !unknown[id] {
					continue
				}
				batch[id], tops[id] = whole, c.top[id]
				peers = append(peers, &tg.InputDialogPeer{Peer: p.input()})
			}
			if stopped || c.closing || len(peers) == 0 && len(f.want) == 0 {
				clear(f.want)
				f.running = false
				c.mu.Unlock()
				return
			}
			c.mu.Unlock()
			if len(peers) > 0 {
				s.readTops(ctx, api, peers, batch, tops)
			}
		}
	})
}

// unknownTops are the chats with a hint whose message is not known.
func (s *Store) unknownTops() map[int64]bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := map[int64]bool{}
	for id, h := range s.topHints {
		if !h.shown {
			out[id] = true
		}
	}
	return out
}

// readTops asks for the dialogs of peers, those of batch, and takes them in.
// tops are the chats' newest messages as it is asked.
func (s *Store) readTops(ctx context.Context, api *tg.Client, peers []tg.InputDialogPeerClass, batch map[int64]bool, tops map[int64]int) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := api.MessagesGetPeerDialogs(ctx, peers)
	if err != nil {
		// The chats keep their places, and the messages they had.
		return
	}
	s.rememberPeers(res.Users, res.Chats)
	l := newList(s.Me().ID)
	l.add(&tg.MessagesDialogs{Dialogs: res.Dialogs, Messages: res.Messages, Chats: res.Chats, Users: res.Users})
	_ = s.keepPreviewRefs(ctx, l.refs)
	var again []int64
	for _, raw := range res.Dialogs {
		d, ok := raw.(*tg.Dialog)
		if !ok {
			continue
		}
		chat := peerID(d.Peer)
		whole, asked := batch[chat]
		if !asked {
			continue
		}
		if whole {
			told := l.chats[slices.IndexFunc(l.chats, func(ch model.Chat) bool { return ch.ID == chat })]
			if !s.takeDialog(told, d.TopMessage, tops[chat]) {
				again = append(again, chat)
			}
			continue
		}
		// The message hinted at may be gone, and another the last.
		s.dropHints(chat, func(id model.MessageID) bool { return int(id) > d.TopMessage })
		if m := l.messages[[2]int64{chat, int64(d.TopMessage)}]; m != nil {
			id, date := messageTime(m)
			s.hintTop(ctx, chat, id, date, m, res.Users, res.Chats)
		}
	}
	s.changed()
	s.keepLater()
	s.fetchTops(again, true)
}

// takeDialog has the list show a chat as its dialog tells it, after updates
// of it were missed that no difference brings: its last message, what was
// read and how many are unread. It does nothing, and returns false, where a
// message came since the dialog was asked for, when the chat's newest was
// asked.
func (s *Store) takeDialog(told model.Chat, top, asked int) bool {
	c := s.history
	c.mu.Lock()
	if c.top[told.ID] != asked {
		c.mu.Unlock()
		return false
	}
	// Its messages are counted in the dialog: an update of one is not of a
	// new message.
	c.top[told.ID] = max(asked, top)
	c.mu.Unlock()
	s.mu.Lock()
	defer s.mu.Unlock()
	chats := slices.Clone(s.chats)
	i := slices.IndexFunc(chats, func(ch model.Chat) bool { return ch.ID == told.ID })
	if i < 0 {
		return true
	}
	ch := &chats[i]
	s.liftHint(ch)
	told = keepAlbums(s.keepReads([]model.Chat{told}), []model.Chat{*ch})[0]
	ch.Unread = told.Unread
	ch.ReadInbox, ch.ReadOutbox = max(ch.ReadInbox, told.ReadInbox), max(ch.ReadOutbox, told.ReadOutbox)
	if !told.LastTime.IsZero() {
		ch.Last, ch.LastTime = told.Last, told.LastTime
	}
	model.SortChats(chats)
	s.chats = chats
	return true
}
