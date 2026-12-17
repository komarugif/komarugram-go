// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"sort"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

// audioPages belongs to the playback session, independent of the window
// of chat history on screen. The player's mutex guards it across tracks.
type audioPages struct {
	source     model.AudioGallery
	inline     *inlineAudioSource
	chat       int64
	kind       model.SharedKind
	descending bool // shared media lists newest first
	items      []model.Message
	revision   uint64
	ctx        context.Context
	cancel     context.CancelFunc
	ready      chan struct{} // a failed decoder waiting for a neighbour
	edges      [2]audioEdge  // older, newer
}

type audioEdge struct {
	anchor         model.MessageID
	loading, ended bool
}

func newAudioPages(p *chatPage, list int64, m model.Message, origin musicListOrigin, queue []model.Message) *audioPages {
	if inlineAudioMessage(m) {
		// Only the composer can fetch more results. Keep the loaded
		// slice for playback even after the query has changed.
		b := &p.composer.inline
		src := &inlineAudioSource{chat: b.chat, name: b.name, query: b.query, bot: b.bot, pages: b.pages}
		if p.inlineOrigin != nil {
			src.origin = p.inlineOrigin()
		}
		return &audioPages{items: b.audioList(m.Kind), inline: src}
	}
	source, ok := p.source.(model.AudioGallery)
	if !ok || list != m.Key.ChatID || list == 0 || m.Key.MessageID <= 0 || m.Playlist || m.Local() {
		return nil
	}
	kind := model.SharedVoice
	if m.Kind == model.MessageMusic {
		kind = model.SharedMusic
	}
	// A profile playlist, thread or caller-defined list has its own order.
	if p.audioList != nil && (origin.chat != list || origin.section != kind) {
		return nil
	}
	a := &audioPages{source: source, chat: list, kind: kind, descending: p.audioList != nil}
	if !a.descending {
		h := p.source.History(list)
		if h.ThreadRoot != 0 {
			return nil
		}
		queue, a.revision = h.Messages, h.Revision
	}
	if queued(queue, m.Key) {
		a.merge(queue, false)
	}
	if len(a.items) == 0 {
		a.items = []model.Message{m}
	}
	lo, hi := a.items[0].Key.MessageID, a.items[len(a.items)-1].Key.MessageID
	a.edges[0].anchor, a.edges[1].anchor = min(lo, hi), max(lo, hi)
	a.ctx, a.cancel = context.WithCancel(context.Background())
	return a
}

// A history refresh replaces only its visible interval. A jump to a
// disjoint window must not create a shortcut across the intervening tracks.
func (a *audioPages) merge(messages []model.Message, history bool) {
	lo, hi := model.MessageID(0), model.MessageID(0)
	if history {
		for _, m := range messages {
			if id := m.Key.MessageID; id > 0 {
				if lo == 0 || id < lo {
					lo = id
				}
				hi = max(hi, id)
			}
		}
		if hi < a.edges[0].anchor || lo > a.edges[1].anchor {
			return
		}
	}
	byKey := make(map[model.MessageKey]model.Message, len(a.items))
	for _, m := range a.items {
		if !history || m.Key.MessageID < lo || m.Key.MessageID > hi {
			byKey[m.Key] = m
		}
	}
	for _, m := range messages {
		if m.Key.ChatID != a.chat || m.Key.MessageID <= 0 || m.Deleted || m.StoryOf != nil || !internalAudio(m) {
			continue
		}
		if (a.kind == model.SharedMusic) == (m.Kind == model.MessageMusic) {
			byKey[m.Key] = m
		}
	}
	items := make([]model.Message, 0, len(byKey))
	for _, m := range byKey {
		items = append(items, m)
	}
	sort.Slice(items, func(i, j int) bool {
		if a.descending {
			return items[i].Key.MessageID > items[j].Key.MessageID
		}
		return items[i].Key.MessageID < items[j].Key.MessageID
	})
	a.items = items
}

func (v *audioPlayer) refreshAudioPagesLocked(owner bool) {
	a := v.pages
	if a.source == nil {
		return // Inline results are appended by syncInline.
	}
	if a.descending {
		if !owner || v.page.audioListOrigin == nil {
			return
		}
		origin := v.page.audioListOrigin()
		if origin.chat != a.chat || origin.section != a.kind {
			return
		}
		fresh := v.page.audioList()
		if sameSongSource(fresh, v.queue) {
			return
		}
		v.queue = slices.Clone(fresh)
		a.merge(v.queue, true)
	} else {
		src, ok := v.page.source.(musicHistorySource)
		if !ok {
			return
		}
		h, changed := src.HistorySince(a.chat, a.revision)
		if !changed {
			return
		}
		a.revision = h.Revision
		a.merge(h.Messages, true)
	}
	if v.music != nil {
		v.music.sync(a.items, v.key)
	}
	v.prefetchAudioLocked()
}

func (v *audioPlayer) prefetchAudioLocked() {
	a := v.pages
	if a == nil || a.source == nil {
		return
	}
	i := songIndex(a.items, v.key)
	if i < 0 {
		return
	}
	if a.descending {
		i = len(a.items) - 1 - i
	}
	// A shuffled queue can run out in the middle of a loaded page.
	shuffleLow := v.music != nil && v.music.shuffle && len(v.music.remaining) < 5
	for side, remaining := range [2]int{i, len(a.items) - 1 - i} {
		edge := &a.edges[side]
		if remaining >= 5 && !shuffleLow || edge.ended || edge.loading {
			continue
		}
		edge.loading = true
		anchor, dir := edge.anchor, side*2-1
		go func() {
			defer crash.Recover("audio queue", func(e *crash.Panic) {
				v.finishAudioPage(a, side, model.SharedPage{}, e)
			})
			page, err := a.source.ChatAudio(a.ctx, a.chat, a.kind, anchor, dir, 60)
			v.finishAudioPage(a, side, page, err)
		}()
	}
}

func (v *audioPlayer) finishAudioPage(a *audioPages, side int, page model.SharedPage, err error) {
	var owner *chatPage
	func() {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.pages != a {
			return
		}
		owner = v.page
		if a.ready != nil {
			close(a.ready)
			a.ready = nil
		}
		edge := &a.edges[side]
		edge.loading = false
		edge.ended = err != nil || !page.More || page.Next <= 0 ||
			side == 0 && page.Next >= edge.anchor || side == 1 && page.Next <= edge.anchor
		if err == nil {
			a.merge(page.Messages, false)
			if page.Next > 0 {
				edge.anchor = page.Next
			}
			if v.music != nil {
				v.music.sync(a.items, v.key)
			}
			v.prefetchAudioLocked()
		}
		v.notifyMusicWindowLocked()
	}()
	if owner != nil {
		v.redraw(owner)
	}
}

// The end watcher will check again on its next tick. Do not stop or
// wrap the queue just because the next page has not arrived yet.
func (v *audioPlayer) waitingForAudioLocked(delta int) bool {
	a := v.pages
	if a == nil {
		return false
	}
	if q := v.music; q != nil {
		if q.shuffle {
			return delta > 0 && len(q.forward) == 0 && len(q.remaining) == 0 && (a.edges[0].loading || a.edges[1].loading)
		}
		if i := q.linearIndex(v.key, delta); i >= 0 && i < len(q.tracks) {
			return false
		}
		if q.reversed {
			delta = -delta
		}
	}
	if a.descending {
		delta = -delta
	}
	return a.edges[(delta+1)/2].loading
}

// voiceStepLocked releases mu, like musicStepLocked.
func (v *audioPlayer) voiceStepLocked(delta int, natural bool) {
	v.refreshAudioPagesLocked(false)
	p := v.page
	if next, ok := neighborAudio(v.pages.items, v.msg, delta); ok {
		v.startLocked(p, v.list, next, nil, -1, audioStep{v.key, delta})
	} else {
		if natural && !v.waitingForAudioLocked(delta) {
			v.stopLocked()
			v.notifyMusicWindowLocked()
		}
		v.mu.Unlock()
	}
	v.redraw(p)
}
