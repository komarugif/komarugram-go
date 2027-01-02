// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"

	"komarugram/internal/messenger/model"
)

// newsPosts are a list's posts of a message each, in channel 1.
func newsPosts(v *newsList, ids ...model.MessageID) {
	b := model.NewsBatch{Channels: map[int64]model.Chat{1: {ID: 1, Kind: model.KindChannel}}}
	for _, id := range ids {
		b.Messages = append(b.Messages, model.Message{Key: model.MessageKey{ChatID: 1, MessageID: id}, Text: "post"})
	}
	v.appendBatch(b, model.NewsForYou)
}

func newsIDs(v *newsList) (ids []model.MessageID) {
	for _, post := range v.posts {
		ids = append(ids, post.messages[0].Key.MessageID)
	}
	return ids
}

// The posts on screen keep their place as others go, and one taken out does
// not come back with a page that repeats it.
func TestNewsListKeepsItsPlace(t *testing.T) {
	var v newsList
	newsPosts(&v, 1, 2, 3, 4, 5, 6)
	v.list.Position.First, v.list.Position.Offset = 2, 30
	v.remove(v.posts[0])
	if v.list.Position.First != 1 || v.list.Position.Offset != 30 {
		t.Fatalf("a post above gone: %+v", v.list.Position)
	}
	v.remove(v.posts[4])
	if v.list.Position.First != 1 || !slices.Equal(newsIDs(&v), []model.MessageID{2, 3, 4, 5}) {
		t.Fatalf("a post below gone: %v at %+v", newsIDs(&v), v.list.Position)
	}

	newsPosts(&v, 3, 5, 6, 7)
	if !slices.Equal(newsIDs(&v), []model.MessageID{2, 3, 4, 5, 7}) {
		t.Fatalf("went on with %v", newsIDs(&v))
	}
}

// A post of no interest scrolled away leaves the one on screen in place.
func TestNewsNotInterestedKeepsThePlace(t *testing.T) {
	h := newNewsSettingsApp(t)
	h.size = image.Pt(700, 220)
	a := h.app
	p := &a.news
	v := &p.lists[model.NewsForYou]
	disliked, next := v.posts[0], v.posts[1]
	p.collapseNews(a, disliked)
	h.frame()
	v.list.Position.First, v.list.Position.Offset = 1, 30
	h.frame()
	h.frame()
	if slices.Contains(v.posts, disliked) || v.posts[0] != next || v.list.Position.First != 0 || v.list.Position.Offset != 30 {
		t.Fatalf("%d posts left, the list is at %+v", len(v.posts), v.list.Position)
	}
}

// lostNewsStore is the demo's with a channel the account lost.
type lostNewsStore struct {
	model.Store
	lost     int64
	revision uint64
}

func (s *lostNewsStore) NewsAccessRevision() uint64    { return s.revision }
func (s *lostNewsStore) NewsForbidden(chat int64) bool { return chat == s.lost }

func TestNewsForbiddenChannelLeaves(t *testing.T) {
	store := &lostNewsStore{}
	a := &App{store: store}
	p := &a.news
	v := &p.lists[model.NewsForYou]
	newsPosts(v, 1, 2)
	p.dropForbidden(a)
	if len(v.posts) != 2 {
		t.Fatal("posts of an open channel left")
	}
	store.lost, store.revision = 1, 1
	p.sidePost, p.panelOpen = v.posts[1], true
	p.dropForbidden(a)
	if len(v.posts) != 0 || p.panelOpen {
		t.Fatalf("%d posts of the channel lost stay, its discussion open %v", len(v.posts), p.panelOpen)
	}
}
