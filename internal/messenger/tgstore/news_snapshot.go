// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"log"

	"komarugram/internal/messenger/model"
)

// The feed's own index, kept beside the account's history cache as
// Telegram for Android keeps its feed in SQLite: the posts of each tab in
// their order, the Added cursor and the read frontier. It is what the
// feed opens with after a restart; the posts refresh only by the user's
// own action, so no revalidation races the anchor.

// newsSnapshotKept caps a saved list, as Telegram for Android caps its
// saved feed: the newest posts, the cursor checkpointed at the retained
// tail so a page behind it continues exactly, and what fell off the
// window comes back once.
const newsSnapshotKept = 300

// newsSnapshotKey is each tab's place in the account's cache.
func newsSnapshotKey(tab model.NewsTab) string {
	if tab == model.NewsAdded {
		return "news/feed/added"
	}
	return "news/feed/for_you"
}

// newsStored is a saved list with the Added feed's read frontier told
// apart from the UI's word of the list.
type newsStored struct {
	model.NewsSnapshot
	Read model.NewsPosition `json:",omitempty"`
}

// NewsSnapshot returns the tab's saved list. The Added feed's read
// frontier comes back with it, before any page tells it again.
func (s *Store) NewsSnapshot(tab model.NewsTab) model.NewsSnapshot {
	var saved newsStored
	if cache := s.historyCache(); cache != nil {
		_, _ = cache.Get(context.Background(), newsSnapshotKey(tab), &saved)
	}
	if tab == model.NewsAdded {
		s.noteNewsRead(saved.Read)
	}
	return saved.NewsSnapshot
}

// SaveNewsSnapshot keeps the tab's list beside the account's history
// cache. The Added feed's confirmed read frontier travels with its list;
// a list past the cap keeps its newest posts with the cursor moved to the
// retained tail.
func (s *Store) SaveNewsSnapshot(tab model.NewsTab, snapshot model.NewsSnapshot) {
	if len(snapshot.Messages) > newsSnapshotKept {
		snapshot.Messages = snapshot.Messages[:newsSnapshotKept]
		oldest := snapshot.Messages[len(snapshot.Messages)-1]
		snapshot.Next = model.NewsPosition{Date: int(oldest.Date.Unix()), ChatID: oldest.Key.ChatID, ID: oldest.Key.MessageID}
		snapshot.More = true
	}
	saved := newsStored{NewsSnapshot: snapshot}
	if tab == model.NewsAdded {
		r := &s.newsRead
		r.mu.Lock()
		saved.Read = r.confirmed
		r.mu.Unlock()
	}
	cache := s.historyCache()
	if cache == nil {
		return
	}
	if err := cache.Put(context.Background(), newsSnapshotKey(tab), saved); err != nil {
		log.Printf("tgstore: news snapshot: %v", err)
	}
}
