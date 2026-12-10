// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"time"

	"komarugram/internal/messenger/model"
)

func (p *newsPage) openMedia(v *mediaViewer, m model.Message, at time.Duration) {
	var messages []model.Message
	for _, post := range p.currentList().posts {
		messages = append(messages, post.messages...)
	}
	list := p.currentList()
	v.openList(m.Key.ChatID, m, mediaList{news: &newsGallery{list: list, tab: p.tab, revision: list.revision}, gallery: galleryNews, items: messages, ended: [2]bool{true, !list.more}})
	if m.Kind == model.MessageVideo {
		v.autoplay, v.autoplayAt = m.Key.MessageID, at
	}
}

// A detached window takes an independent cursor. In the main window the
// viewer and list consume the same pages and never request an offset twice.
type newsGallery struct {
	list     *newsList
	tab      model.NewsTab
	revision int
	detached bool
}

func (g *newsGallery) clone() *newsGallery {
	list := &newsList{}
	batch := model.NewsBatch{Channels: make(map[int64]model.Chat), More: g.list.more, Next: g.list.offset}
	for _, post := range g.list.posts {
		batch.Channels[post.channel.ID] = post.channel
		batch.Messages = append(batch.Messages, post.messages...)
	}
	list.appendBatch(batch, g.tab)
	list.loaded = true
	return &newsGallery{list: list, tab: g.tab, revision: list.revision, detached: true}
}

func (g *newsGallery) scrollTo(key model.MessageKey) {
	if g.detached {
		return
	}
	for i, post := range g.list.posts {
		if post.channel.ID == key.ChatID && slices.ContainsFunc(post.messages, func(m model.Message) bool { return m.Key == key }) {
			g.list.list.ScrollTo(i)
			return
		}
	}
}

func (g *newsGallery) update(v *mediaViewer) {
	list := g.list
	list.poll(g.tab)
	if g.revision != list.revision {
		current := v.items[v.feedIndex].Key
		var items []model.Message
		for _, post := range list.posts {
			items = mergeMedia(galleryNews, items, post.messages)
		}
		if i := slices.IndexFunc(items, func(m model.Message) bool { return m.Key == current }); i >= 0 {
			v.items, v.feedIndex = items, i
			v.previousFeedIndex = -1
			v.ended[1] = !list.more
		}
		g.revision = list.revision
	}
	if list.more && list.err == nil && list.result == nil && len(v.items)-v.feedIndex <= 4 {
		if src, ok := v.source.(model.NewsSource); ok {
			list.load(src, g.tab, "", v.invalidate)
		}
	}
}
