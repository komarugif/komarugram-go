// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
)

// Only opened attachments need a deadline. Store those separately from
// message payloads so a new history page cannot restart a countdown.
const mediaTimersKey = "history/open-media"

type mediaTimer struct {
	Key    model.MessageKey
	Until  time.Time // zero while View Once is on screen
	Object string
}

type mediaTimers struct {
	mu         sync.Mutex
	items      []mediaTimer
	wake, stop chan struct{}
	cache      *historycache.Cache
}

func (q *mediaTimers) index(key model.MessageKey) int {
	return slices.IndexFunc(q.items, func(t mediaTimer) bool { return t.Key == key })
}

func (q *mediaTimers) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (s *Store) restoreMediaTimers(ctx context.Context) error {
	c, q := s.history, &s.mediaTimers
	c.mu.Lock()
	defer c.mu.Unlock()
	if q.stop != nil || c.closing {
		return nil
	}
	var items []mediaTimer
	if _, err := c.cache.Get(ctx, mediaTimersKey, &items); err != nil {
		return err
	}
	// A viewer never survives the process. Reconnecting an existing
	// account, on the other hand, must leave its current view alone.
	for i := range items {
		if items[i].Until.IsZero() {
			items[i].Until = time.Now()
		}
	}
	q.mu.Lock()
	q.items, q.cache = items, c.cache
	q.wake, q.stop = make(chan struct{}, 1), make(chan struct{})
	q.mu.Unlock()
	c.wg.Go(s.runMediaTimers)
	return nil
}

func (s *Store) MediaDeadline(key model.MessageKey) (time.Time, bool) {
	q := &s.mediaTimers
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := q.index(key); i >= 0 {
		return q.items[i].Until, true
	}
	return time.Time{}, false
}

func (s *Store) OpenTimedMedia(m model.Message) (time.Time, bool) {
	if !m.TimedMedia() {
		return time.Time{}, false
	}
	until, first, ok := s.startMediaTimer(m, time.Now())
	if first {
		// Photos need a receipt even when the server omitted media_unread.
		m.MediaUnread = true
		if cache := s.Cache(); cache == nil || !cache.KeepsDeleted() || !s.keepTimedPictures(m) {
			s.ReadContents(m)
		}
	}
	return until, ok
}

// timedPicturesTime is how long the receipt of an opened attachment waits for
// its pictures.
const timedPicturesTime = 15 * time.Second

// keepTimedPictures reads the pictures that go with m, opened just now and to
// be kept once its time is out: a video's poster and a photo's smaller sizes.
// Until then the history shows none of them, only the blurred preview, and
// after the receipt Telegram may give them no more. The receipt goes once
// they have come. It reports false if the account is closing.
func (s *Store) keepTimedPictures(m model.Message) bool {
	c, q := s.history, &s.mediaTimers
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closing {
		return false
	}
	q.mu.Lock()
	stop := q.stop
	q.mu.Unlock()
	pictures := slices.Clone(m.Media.Variants)
	if t := m.Media.Thumbnail; t != nil {
		pictures = append(append(pictures, t.Variants...), *t)
	}
	c.wg.Go(func() {
		defer s.ReadContents(m)
		defer crash.Recover("pictures of a timed attachment", nil)
		ctx, cancel := context.WithTimeout(context.Background(), timedPicturesTime)
		defer cancel()
		go func() {
			select {
			case <-stop:
				cancel()
			case <-ctx.Done():
			}
		}()
		var group sync.WaitGroup
		for _, picture := range pictures {
			group.Go(func() {
				defer crash.Recover("picture of a timed attachment", nil)
				target := m.WithMedia(&picture)
				target.Kind = model.MessagePhoto
				_, _ = s.Media(ctx, target)
			})
		}
		group.Wait()
	})
	return true
}

func (s *Store) startMediaTimer(m model.Message, now time.Time) (time.Time, bool, bool) {
	q := &s.mediaTimers
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.cache == nil {
		return time.Time{}, false, false
	}
	if i := q.index(m.Key); i >= 0 {
		until := q.items[i].Until
		return until, false, m.MediaTTL != model.ViewOnce && now.Before(until)
	}
	ctx := context.Background()
	current, ok, err := q.cache.Message(ctx, m.Key.ChatID, int(m.Key.MessageID))
	if err != nil || !ok || !current.TimedMedia() || current.Media.ID != m.Media.ID || current.MediaTTL != m.MediaTTL {
		return time.Time{}, false, false
	}
	t := mediaTimer{Key: m.Key, Object: model.MediaObject(m.Media.ID)}
	if m.MediaTTL != model.ViewOnce {
		t.Until = now.Add(time.Duration(m.MediaTTL) * time.Second)
	}
	next := append(q.items, t)
	if err := q.cache.Put(ctx, mediaTimersKey, next); err != nil {
		return time.Time{}, false, false
	}
	q.items = next
	q.signal()
	return t.Until, true, true
}

func (s *Store) CloseTimedMedia(key model.MessageKey) {
	q := &s.mediaTimers
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := q.index(key); i >= 0 && q.items[i].Until.IsZero() {
		q.items[i].Until = time.Now()
		q.signal()
	}
}

func (s *Store) runMediaTimers() {
	defer crash.Recover("attachment timers", nil)
	q := &s.mediaTimers
	timer := time.NewTimer(time.Hour)
	defer timer.Stop()
	for {
		var next mediaTimer
		var due []mediaTimer
		now := time.Now()
		q.mu.Lock()
		for _, t := range q.items {
			if !t.Until.IsZero() && !t.Until.After(now) {
				due = append(due, t)
				continue
			}
			if !t.Until.IsZero() && (next.Until.IsZero() || t.Until.Before(next.Until)) {
				next = t
			}
		}
		q.mu.Unlock()
		for _, t := range due {
			if err := s.finishMediaTimer(t); err != nil {
				// A video may still have its last reader. Keep processing
				// other deadlines while waiting for it.
				retry := now.Add(time.Second)
				if err == historycache.ErrBusy {
					retry = now.Add(150 * time.Millisecond)
				}
				if next.Until.IsZero() || retry.Before(next.Until) {
					next.Until = retry
				}
			}
		}
		var tick <-chan time.Time
		if !next.Until.IsZero() {
			timer.Reset(time.Until(next.Until))
			tick = timer.C
		}
		select {
		case <-q.stop:
			return
		case <-q.wake:
			continue
		case <-tick:
		}
	}
}

func (s *Store) finishMediaTimer(t mediaTimer) error {
	ctx := context.Background()
	q := &s.mediaTimers
	if err := s.expireCloudMedia(ctx, t.Key.ChatID, int(t.Key.MessageID)); err != nil {
		return err
	}
	if err := q.cache.ForgetExpiredMedia(ctx, t.Object); err != nil {
		return err
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	if i := q.index(t.Key); i >= 0 {
		next := slices.Delete(slices.Clone(q.items), i, i+1)
		if err := q.cache.Put(ctx, mediaTimersKey, next); err != nil {
			return err
		}
		q.items = next
	}
	return nil
}

// Expiry is local. Never send a delete request to the other participant.
func (s *Store) expireCloudMedia(ctx context.Context, chat int64, id int) error {
	cache := s.Cache()
	if cache == nil {
		return nil
	}
	m, ok, err := cache.Message(ctx, chat, id)
	if err != nil || !ok || m.Deleted || m.Media == nil || !m.TimedMedia() && !m.MediaSpoiler {
		return err
	}
	tops, err := s.deleteFromUpdate(ctx, chat, []int{id})
	if err != nil {
		return err
	}
	s.replaceDeletedPreviews(ctx, tops)
	s.changed()
	if _, scheduled := s.MediaDeadline(m.Key); !scheduled && !cache.KeepsDeleted() {
		return cache.ForgetExpiredMedia(ctx, model.MediaObject(m.Media.ID))
	}
	return nil
}

func expiredAttachment(m *tg.Message) bool {
	if _, ok := m.PeerID.(*tg.PeerUser); !ok || m.Out {
		return false
	}
	switch a := m.Media.(type) {
	case *tg.MessageMediaPhoto:
		_, full := a.Photo.(*tg.Photo)
		return !full && a.TTLSeconds > 0
	case *tg.MessageMediaDocument:
		_, full := a.Document.(*tg.Document)
		return !full && a.TTLSeconds > 0
	}
	return false
}

var _ model.MediaTimers = (*Store)(nil)
