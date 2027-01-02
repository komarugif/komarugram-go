// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

func (s *Store) NewsAvailable() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	switch s.newsAccess {
	case "enabled":
		return true
	case "", "premium":
		return s.me.Premium
	default:
		return false
	}
}

// News keeps the recommendation order returned by Telegram. A page may
// contain unrelated channels, so it cannot establish a history span.
func (s *Store) News(ctx context.Context, tab model.NewsTab, offset model.NewsPosition) (model.NewsBatch, error) {
	return s.news(ctx, tab, offset, "")
}

// NewsAccessRevision implements model.NewsAccess.
func (s *Store) NewsAccessRevision() uint64 {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.forbidden
}

// NewsForbidden implements model.NewsAccess.
func (s *Store) NewsForbidden(chat int64) bool {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.peers[chat].Forbidden
}

// channelLost notes that Telegram refused the channel to the account.
func (c *conversation) channelLost(chat int64) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if p, ok := c.peers[chat]; ok && p.Kind == "channel" {
		p.Forbidden = true
		c.setPeer(chat, p)
	}
}

func (s *Store) SearchNews(ctx context.Context, query string) (model.NewsBatch, error) {
	return s.news(ctx, model.NewsForYou, model.NewsPosition{}, query)
}

func (s *Store) news(ctx context.Context, tab model.NewsTab, offset model.NewsPosition, query string) (model.NewsBatch, error) {
	var batch model.NewsBatch
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return batch, err
	}
	defer done()
	c := s.history
	c.mu.Lock()
	start, cache := c.generation, c.cache
	c.mu.Unlock()
	var raw []tg.MessageClass
	var peers *list
	// The recommendation a For You page names, and its items' ranks: the
	// attribution feed events carry. Empty on Added and search.
	var recommendation int64
	var ranks map[newsRank]int
	const limit = 30
	if tab == model.NewsAdded {
		req := &tg.FeedGetFeedRequest{Limit: limit}
		if offset.ID != 0 {
			req.SetOffsetPosition(tg.FeedPosition{Date: offset.Date, Peer: chatPeer(offset.ChatID), ID: int(offset.ID)})
		}
		response, err := api.FeedGetFeed(ctx, req)
		if err != nil {
			return batch, err
		}
		// Every answer carries the feed's settings, kept or changed.
		if settings, ok := feedMessagesSettings(response); ok {
			s.applyNewsSettings(settings)
		}
		page, ok := response.(*tg.FeedFeedMessages)
		if !ok {
			return batch, nil
		}
		raw = page.Messages
		peers = s.peerList(page.Users, page.Chats)
		for _, message := range raw {
			if m, ok := message.(*tg.Message); ok {
				pos := model.NewsPosition{Date: m.Date, ChatID: peerID(m.PeerID), ID: model.MessageID(m.ID)}
				if pos.Older(batch.Next) {
					batch.Next = pos
				}
			}
		}
		if pos, ok := page.GetMinPosition(); ok {
			minimum := model.NewsPosition{Date: pos.Date, ChatID: peerID(pos.Peer), ID: model.MessageID(pos.ID)}
			if minimum.Older(batch.Next) {
				batch.Next = minimum
			}
		}
		// The page tells where the feed is read, this session's read or
		// another's: the frontier only moves forward.
		if pos, ok := page.GetReadMaxPosition(); ok {
			s.noteNewsRead(model.NewsPosition{Date: pos.Date, ChatID: peerID(pos.Peer), ID: model.MessageID(pos.ID)})
		}
		batch.More = len(raw) > 0 && batch.Next.Older(offset)
	} else {
		req := &tg.FeedGetForYouRequest{Limit: limit}
		if query != "" {
			req.SetQuery(query)
		}
		page, err := api.FeedGetForYou(ctx, req)
		if err != nil {
			return batch, err
		}
		peers = s.peerList(page.Users, page.Chats)
		// The answer's recommendation id names the batch, and the rank
		// counts its recommendations, the interests marker apart. An
		// album's members share their group's rank.
		recommendation, _ = page.GetRecommendationID()
		ranks = make(map[newsRank]int)
		rank := 0
		for _, item := range page.Items {
			switch item := item.(type) {
			case *tg.FeedItemMessage:
				rank++
				if m, ok := item.Message.(*tg.Message); ok {
					ranks[newsRank{peerID(m.PeerID), model.MessageID(m.ID)}] = rank
				}
				raw = append(raw, item.Message)
			case *tg.FeedItemMessageGroup:
				rank++
				for _, message := range item.Messages {
					if m, ok := message.(*tg.Message); ok {
						ranks[newsRank{peerID(m.PeerID), model.MessageID(m.ID)}] = rank
					}
				}
				raw = append(raw, item.Messages...)
			}
		}
		batch.More = query == "" && len(raw) > 0
	}
	c.apply.Lock()
	batch.Messages, err = s.convert(ctx, raw, false, start)
	// The outbox resolves detached posts through the same lookup keys as
	// search results. Recording them here preserves album captions and media
	// in a pending forward without marking any channel history as loaded.
	if err == nil && cache != nil {
		for _, m := range batch.Messages {
			if err = ifRoom(cache.Put(ctx, fmt.Sprintf("lookup/%d/%d", m.Key.ChatID, m.Key.MessageID), m)); err != nil {
				break
			}
		}
	}
	c.apply.Unlock()
	if err != nil {
		return model.NewsBatch{}, err
	}
	if recommendation != 0 {
		for i := range batch.Messages {
			batch.Messages[i].RecommendationID = recommendation
			batch.Messages[i].RecommendationRank = ranks[newsRank{batch.Messages[i].Key.ChatID, batch.Messages[i].Key.MessageID}]
		}
	}
	batch.Channels = make(map[int64]model.Chat)
	for _, m := range batch.Messages {
		id := m.Key.ChatID
		if _, ok := batch.Channels[id]; !ok {
			batch.Channels[id] = s.chatFor(id, peers)
		}
	}
	return batch, nil
}

// newsReadDebounce is how long the reads of the feed wait before one
// feed.readFeed tells them all, as Telegram for Android's do.
const readNewsDebounce = 500 * time.Millisecond

// newsReadState is the Added feed's read frontier and unread counts,
// guarded by its own mutex. confirmed is what Telegram has told or
// accepted, pending the newest post the user has seen that it has not.
// The state lives in memory: the first Added page restores the frontier
// with its read_max_position.
type newsReadState struct {
	mu        sync.Mutex
	delay     time.Duration // readNewsDebounce; the tests shorten it
	confirmed model.NewsPosition
	pending   model.NewsPosition
	flush     *time.Timer
	unread    int
	muted     int
}

// ReadNewsFeed marks the Added feed read up to pos, the user having seen
// it. The position only moves forward, and one debounced feed.readFeed
// tells the newest of everything seen while it waited.
func (s *Store) ReadNewsFeed(pos model.NewsPosition) {
	r := &s.newsRead
	r.mu.Lock()
	defer r.mu.Unlock()
	if !pos.Newer(r.pending) && !pos.Newer(r.confirmed) {
		return
	}
	if pos.Newer(r.pending) {
		r.pending = pos
	}
	if r.flush == nil {
		r.flush = time.AfterFunc(r.delay, s.sendNewsRead)
	}
}

// sendNewsRead tells Telegram the feed is read up to pending, and arms
// itself again for what came in while the request was away. What failed
// waits for the feed to be seen again.
func (s *Store) sendNewsRead() {
	r := &s.newsRead
	r.mu.Lock()
	pos, send := r.pending, false
	if pos.Newer(r.confirmed) {
		send = true
	}
	r.flush = nil
	r.mu.Unlock()
	if !send {
		return
	}
	defer crash.Recover("news read", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return
	}
	defer done()
	updates, err := api.FeedReadFeed(ctx, &tg.FeedReadFeedRequest{
		FilterID:    0,
		MaxPosition: tg.FeedPosition{Date: pos.Date, Peer: chatPeer(pos.ChatID), ID: int(pos.ID)},
	})
	r.mu.Lock()
	if err == nil {
		if pos.Newer(r.confirmed) {
			r.confirmed = pos
		}
		// The response's updateReadFeed carries the real counts; zero is
		// what the badge shows until then.
		r.unread, r.muted = 0, 0
	}
	if r.pending.Newer(pos) && r.flush == nil {
		r.flush = time.AfterFunc(r.delay, s.sendNewsRead)
	}
	r.mu.Unlock()
	if err != nil {
		return
	}
	_ = s.Handle(ctx, updates)
	s.changed()
}

// NewsUnread is how many posts the Added feed holds unread, its muted ones
// apart, by Telegram's last word.
func (s *Store) NewsUnread() int {
	r := &s.newsRead
	r.mu.Lock()
	defer r.mu.Unlock()
	return max(r.unread-r.muted, 0)
}

// noteNewsRead takes a read position Telegram has told without being
// asked: a page's read_max_position, read on another device. The frontier
// only moves forward.
func (s *Store) noteNewsRead(pos model.NewsPosition) {
	r := &s.newsRead
	r.mu.Lock()
	defer r.mu.Unlock()
	if pos.Newer(r.confirmed) {
		r.confirmed = pos
	}
}

// applyReadFeed keeps Telegram's word of the feed's read state: the
// frontier moves forward only, and the counts replace what was known.
func (s *Store) applyReadFeed(u *tg.UpdateReadFeed) {
	r := &s.newsRead
	pos := model.NewsPosition{
		Date:   u.MaxPosition.Date,
		ChatID: peerID(u.MaxPosition.Peer),
		ID:     model.MessageID(u.MaxPosition.ID),
	}
	r.mu.Lock()
	moved := pos.Newer(r.confirmed)
	if moved {
		r.confirmed = pos
	}
	if total, ok := u.GetUnreadCount(); ok {
		r.unread, r.muted = total, 0
		if muted, ok := u.GetUnreadMutedCount(); ok {
			r.muted = muted
		}
		moved = true
	}
	r.mu.Unlock()
	if moved {
		s.changed()
	}
}

// RateNewsPost tells Telegram the user found a recommended post
// interesting or not: feed.likePost or feed.dislikePost, the tuning of
// For You. The call answers Bool: no counter comes back, and the album's
// caller names its lowest message id, the stable id of the post.
func (s *Store) RateNewsPost(ctx context.Context, m model.Message, interesting bool) error {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	c := s.history
	c.mu.Lock()
	peer, ok := c.peers[m.Key.ChatID]
	c.mu.Unlock()
	if !ok {
		return errors.New("missing news channel")
	}
	var liked bool
	if interesting {
		liked, err = api.FeedLikePost(ctx, &tg.FeedLikePostRequest{Peer: peer.input(), MsgID: int(m.Key.MessageID)})
	} else {
		liked, err = api.FeedDislikePost(ctx, &tg.FeedDislikePostRequest{Peer: peer.input(), MsgID: int(m.Key.MessageID)})
	}
	if err == nil && !liked {
		return errors.New("Telegram declined the post rating")
	}
	return err
}

// newsHeld queues Not interested answers Telegram has not heard yet, as
// Telegram Desktop's events outbox holds a dislike while the post's
// collapsed card can still undo it: the card owns the id.
type newsHeld struct {
	mu   sync.Mutex
	next uint64
	held map[uint64]model.Message
}

// HoldNewsDislike queues a Not interested answer without telling it.
func (s *Store) HoldNewsDislike(m model.Message) uint64 {
	h := &s.newsHeld
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.held == nil {
		h.held = make(map[uint64]model.Message)
	}
	h.next++
	h.held[h.next] = m
	return h.next
}

// ReleaseNewsDislike tells the held Not interested answer, off the frame:
// feed.dislikePost for the post, and feed.setChannelHidden, which keeps
// its channel out of For You on the server, as Telegram for Android's
// layer 237 does (Telegram Desktop's 236 reported a hide_channel event
// instead). Each is told whatever the other answers; a send that fails is
// logged, HIDDEN_CHANNELS_LIMIT included: the post left the list either
// way.
func (s *Store) ReleaseNewsDislike(id uint64) {
	h := &s.newsHeld
	h.mu.Lock()
	m, ok := h.held[id]
	delete(h.held, id)
	h.mu.Unlock()
	if !ok {
		return
	}
	s.goSend("news dislike", func(ctx context.Context, api *tg.Client) error {
		c := s.history
		c.mu.Lock()
		peer, ok := c.peers[m.Key.ChatID]
		c.mu.Unlock()
		if !ok {
			return nil
		}
		disliked, err := api.FeedDislikePost(ctx, &tg.FeedDislikePostRequest{Peer: peer.input(), MsgID: int(m.Key.MessageID)})
		if err == nil && !disliked {
			err = errors.New("Telegram declined the post rating")
		}
		if err != nil {
			log.Printf("tgstore: news dislike: %v", err)
		}
		if peer.Kind != "channel" {
			return err
		}
		hideErr := s.setChannelHidden(ctx, api, peer, true)
		if hideErr != nil {
			log.Printf("tgstore: news hide channel: %v", hideErr)
		}
		return errors.Join(err, hideErr)
	})
}

// DropNewsDislike cancels a held Not interested answer: no request is
// made, as Telegram Desktop's Undo drops it.
func (s *Store) DropNewsDislike(id uint64) {
	h := &s.newsHeld
	h.mu.Lock()
	delete(h.held, id)
	h.mu.Unlock()
}

func (s *Store) NewsInterests(ctx context.Context) (model.NewsInterests, error) {
	var interests model.NewsInterests
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return interests, err
	}
	defer done()
	result, err := api.FeedGetInterestCategories(ctx, 0)
	if err != nil {
		return interests, err
	}
	list, ok := result.(*tg.FeedInterestCategories)
	if !ok {
		return interests, errors.New("missing news interest categories")
	}
	interests.Selected = list.Selected
	for _, c := range list.Categories {
		interests.Categories = append(interests.Categories, model.NewsInterest{ID: c.ID, Title: c.Title, Emoji: c.Emoji, EmojiDocumentID: c.EmojiDocumentID})
	}
	return interests, nil
}

func (s *Store) SetNewsInterests(ctx context.Context, selected []int) error {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	ok, err := api.FeedSetInterestCategories(ctx, selected)
	if err == nil && !ok {
		return errors.New("Telegram declined the news interests")
	}
	return err
}

func (s *Store) ToggleNewsReaction(ctx context.Context, m model.Message, r model.Reaction) ([]model.Reaction, error) {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	s.reactions.toggling.Lock()
	defer s.reactions.toggling.Unlock()
	c := s.history
	c.mu.Lock()
	peer, ok := c.peers[m.Key.ChatID]
	c.mu.Unlock()
	if !ok {
		return nil, errors.New("missing news channel")
	}
	next := model.ToggleReaction(m.Reactions, r, s.reactionLimit())
	if err := s.sendReaction(ctx, api, peer, int(m.Key.MessageID), model.ChosenReactions(next)); err != nil {
		return nil, err
	}
	s.readOnInteract(m.Key.ChatID)
	return next, nil
}

// newsRank names a message for the rank map, without the account.
type newsRank struct {
	chat int64
	id   model.MessageID
}
