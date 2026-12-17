// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"cmp"
	"context"
	"errors"
	"math"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

var _ model.RecentInlineSource = (*Store)(nil)

const (
	inlineRatingKey   = "top-inline-bots"
	inlineRatingLimit = 20
)

type ratedBot struct {
	Bot    model.InlineBot
	Hash   int64
	Rating float64
}

// The ratings Telegram returns share a time origin. Keep it across restarts
// so a local send has the same weight until the next refresh.
type inlineRating struct {
	Bots     []ratedBot
	AsOf     time.Time
	Disabled bool
}

type recentInline struct {
	mu, saving sync.Mutex
	data       inlineRating
	next       time.Time
	loading    bool
	revision   uint64
}

func (s *Store) RecentInlineBots() []model.InlineBot {
	r := &s.inline.recent
	r.mu.Lock()
	bots := make([]model.InlineBot, len(r.data.Bots))
	for i, b := range r.data.Bots {
		bots[i] = b.Bot
	}
	refresh := !r.loading && !time.Now().Before(r.next)
	if refresh {
		r.loading = true
	}
	version := r.revision
	r.mu.Unlock()
	if refresh {
		c := s.history
		c.mu.Lock()
		if c.api != nil && !c.closing {
			api, ctx := c.api, c.ctx
			c.wg.Go(func() {
				defer crash.Recover("recent inline bots", nil)
				s.refreshInlineBots(ctx, api, version)
			})
		} else {
			r.mu.Lock()
			r.loading = false
			r.mu.Unlock()
		}
		c.mu.Unlock()
	}
	return bots
}

func (s *Store) refreshInlineBots(ctx context.Context, api *tg.Client, version uint64) {
	r := &s.inline.recent
	next := time.Now().Add(time.Minute)
	defer func() {
		r.mu.Lock()
		r.loading = false
		r.next = next
		r.mu.Unlock()
		s.changed()
	}()
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := api.ContactsGetTopPeers(ctx, &tg.ContactsGetTopPeersRequest{BotsInline: true, Limit: inlineRatingLimit})
	if err != nil {
		return
	}
	data := inlineRating{AsOf: time.Now()}
	switch top := res.(type) {
	case *tg.ContactsTopPeersDisabled:
		data.Disabled = true
	case *tg.ContactsTopPeersNotModified:
		next = data.AsOf.Add(time.Hour)
		return
	case *tg.ContactsTopPeers:
		s.rememberPeers(top.Users, top.Chats)
		for _, category := range top.Categories {
			if _, ok := category.Category.(*tg.TopPeerCategoryBotsInline); !ok {
				continue
			}
			for _, peer := range category.Peers {
				if user, ok := peer.Peer.(*tg.PeerUser); ok {
					if bot, ok := s.ratedInlineBot(user.UserID); ok {
						bot.Rating = peer.Rating
						data.Bots = append(data.Bots, bot)
					}
				}
			}
		}
	default:
		return
	}
	// A send or a successful reset during the request is newer than the
	// snapshot. Leave it intact and ask again later.
	r.mu.Lock()
	if r.revision != version && !data.Disabled {
		r.mu.Unlock()
		return
	}
	r.data = data
	r.mu.Unlock()
	next = data.AsOf.Add(time.Hour)
	s.saveInlineRating()
}

func (s *Store) ratedInlineBot(id int64) (ratedBot, bool) {
	c := s.history
	c.mu.Lock()
	p := c.peers[id]
	c.mu.Unlock()
	if !p.Rights.Bot || p.Rights.Muted || p.Username == "" || p.InlinePlaceholder == "" {
		return ratedBot{}, false
	}
	return ratedBot{Bot: model.InlineBot{ID: id, Name: p.Name, Username: p.Username, Placeholder: p.InlinePlaceholder}, Hash: p.Hash}, true
}

func (s *Store) bumpInlineBot(id int64, now time.Time) {
	bot, ok := s.ratedInlineBot(id)
	if !ok {
		return
	}
	st := &s.inline
	st.mu.Lock()
	decay := 0
	if st.config != nil {
		decay = st.config.ratingDecay
	}
	st.mu.Unlock()
	r := &st.recent
	r.mu.Lock()
	if r.data.Disabled {
		r.mu.Unlock()
		return
	}
	if r.data.AsOf.IsZero() {
		r.data.AsOf = now
	}
	// Telegram's top-peer rating adds exp(elapsed / rating_e_decay).
	// Cap the exponent for a very old cache after a long offline period.
	bot.Rating = 1
	if decay > 0 {
		bot.Rating = math.Exp(min(700, max(0, now.Sub(r.data.AsOf).Seconds()/float64(decay))))
	}
	bots := r.data.Bots
	if i := slices.IndexFunc(bots, func(b ratedBot) bool { return b.Bot.ID == id }); i >= 0 {
		bot.Rating += bots[i].Rating
		bots = slices.Delete(bots, i, i+1)
	}
	bots = slices.Insert(bots, 0, bot)
	slices.SortStableFunc(bots, func(a, b ratedBot) int { return cmp.Compare(b.Rating, a.Rating) })
	r.data.Bots = bots[:min(len(bots), inlineRatingLimit)]
	r.revision++
	r.mu.Unlock()
	s.saveInlineRating()
	s.changed()
}

func (s *Store) RemoveRecentInlineBot(ctx context.Context, id int64) error {
	r := &s.inline.recent
	r.mu.Lock()
	i := slices.IndexFunc(r.data.Bots, func(b ratedBot) bool { return b.Bot.ID == id })
	if i < 0 {
		r.mu.Unlock()
		return nil
	}
	hash := r.data.Bots[i].Hash
	r.mu.Unlock()
	c := s.history
	c.mu.Lock()
	api := c.api
	if p := c.peers[id]; p.Hash != 0 {
		hash = p.Hash
	}
	c.mu.Unlock()
	if api == nil {
		return errNotConnected
	}
	ok, err := api.ContactsResetTopPeerRating(ctx, &tg.ContactsResetTopPeerRatingRequest{Category: &tg.TopPeerCategoryBotsInline{}, Peer: &tg.InputPeerUser{UserID: id, AccessHash: hash}})
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("Telegram declined the inline bot rating reset")
	}
	r.mu.Lock()
	r.data.Bots = slices.DeleteFunc(r.data.Bots, func(b ratedBot) bool { return b.Bot.ID == id })
	r.revision++
	r.mu.Unlock()
	s.saveInlineRating()
	s.changed()
	return nil
}

// All callers are off the UI thread. Serialize writes of the latest
// snapshot without holding the rating lock during disk I/O.
func (s *Store) saveInlineRating() {
	cache := s.Cache()
	if cache == nil {
		return
	}
	r := &s.inline.recent
	r.saving.Lock()
	defer r.saving.Unlock()
	r.mu.Lock()
	data := r.data
	data.Bots = slices.Clone(data.Bots)
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = cache.Put(ctx, inlineRatingKey, data)
}
