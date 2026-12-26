// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"time"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type journalView struct {
	overlayView
	source   *journalHistory
	filters  journalFilters
	revision uint64
	edits    bool
}

func (p *chatPage) canJournal() bool {
	if p.journalPrefs == nil || p.threadRoot != 0 || p.kind == model.KindSaved || p.overChat != nil {
		return false
	}
	v := p.journalPrefs()
	_, ok := p.source.(model.JournalStore)
	return ok && (v.Journal.On || v.Keep.Edits)
}
func (p *chatPage) openJournal() {
	if !p.canJournal() {
		return
	}
	p.closeEdits()
	v := &p.journal
	if v.page == nil {
		v.source = &journalHistory{store: p.source.(model.JournalStore), changed: p.invalidate}
	}
	v.start(p, v.source, "journal.empty", "journal.failed")
	v.page.showJournal = p.showJournal
	switch p.kind {
	case model.KindUser:
		v.filters = filtersFor("online", "edits", "chat")
	case model.KindGroup:
		v.filters = filtersFor("mentions", "edits", "chat")
	default:
		v.filters = filtersFor("edits", "chat")
	}
	v.reset(p)
	p.invalidate()
}

func (v *journalView) reset(p *chatPage) {
	v.page.abandon()
	v.page.media.Release()
	v.source.clear()
	v.edits = p.journalPrefs().Keep.Edits
	v.revision = v.source.store.JournalRevision(p.chat)
	v.source.q = model.JournalQuery{ChatID: p.chat, Kinds: v.filters.kinds(), Edits: v.edits}
	v.source.load(false)
}

func (p *chatPage) layoutJournal(gtx layout.Context, c model.Chat, l localization.Catalog) bool {
	v := &p.journal
	if !v.open() {
		return false
	}
	if p.chat != c.ID || clickedAway(gtx, v.back) {
		v.close()
		return false
	}
	v.layingOut = true
	if v.filters.update(gtx) || v.edits != p.journalPrefs().Keep.Edits {
		v.reset(p)
	}
	if rev := v.source.store.JournalRevision(c.ID); rev != v.revision && v.source.load(false) {
		v.revision = rev
	}
	head := chatHead{back: v.back, title: l.T("journal.menu"), subtitle: l.ChatTitle(c)}
	layoutChatPageHead(gtx, c, l, nil, nil, &head, nil, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.filters.header(gtx, l, nil, 0) }),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return v.page.Layout(gtx, c, l, p.animated) }))
	}, v.page)
	v.layingOut = false
	return true
}

type journalHistory struct {
	overlayHistory
	store     model.JournalStore
	changed   func()
	q         model.JournalQuery
	events    []model.JournalEvent // newest first
	ids       map[int64]model.MessageID
	low, high model.MessageID
}

const journalBase model.MessageID = -1 << 28

func (h *journalHistory) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
	}
	h.asked++
	h.h = model.History{Revision: h.h.Revision + 1}
	h.events = nil
	h.ids = make(map[int64]model.MessageID)
	h.low, h.high = journalBase, journalBase
}

func (h *journalHistory) LoadOlder(int64) { h.load(true) }
func (h *journalHistory) load(older bool) bool {
	h.mu.Lock()
	if h.h.LoadingOlder {
		h.mu.Unlock()
		return false
	}
	q := h.q
	if older && len(h.events) > 0 {
		q.Before = h.events[len(h.events)-1].Cursor()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	h.cancel, h.h.LoadingOlder, h.h.Err = cancel, true, nil
	h.asked++
	h.h.Revision++
	asked := h.asked
	h.mu.Unlock()
	done := func(events []model.JournalEvent, err error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if h.asked != asked {
			return
		}
		h.h.LoadingOlder, h.h.Err = false, err
		if err == nil {
			h.merge(events, older)
		}
		h.h.Revision++
	}
	go func() {
		defer cancel()
		defer h.changed()
		defer crash.Recover("chat journal", func(p *crash.Panic) { done(nil, p) })
		done(h.store.Journal(ctx, q))
	}()
	return true
}

// merge preserves the keys of every displayed event. Older pages grow
// downwards in id space, leaving both the viewport and flights alone.
func (h *journalHistory) merge(page []model.JournalEvent, older bool) {
	more := len(page) == model.JournalPageSize
	if older {
		h.events = append(h.events, page...)
	} else {
		if more {
			last := page[len(page)-1].Cursor()
			if i := slices.IndexFunc(h.events, last.Includes); i >= 0 {
				page = append(page, h.events[i:]...)
				more = h.h.HasOlder
			}
		}
		h.events = page
	}
	h.h.HasOlder = more
	// One service message and up to two ten-part Telegram albums.
	const stride = 32
	for i := range h.events {
		e := h.events[i]
		if _, ok := h.ids[e.ID]; ok {
			continue
		}
		if older {
			h.low -= stride
			h.ids[e.ID] = h.low
		}
	}
	var ms []model.Message
	for i := len(h.events) - 1; i >= 0; i-- {
		e := h.events[i]
		first, ok := h.ids[e.ID]
		if !ok {
			first = h.high
			h.high += stride
			h.ids[e.ID] = first
		}
		ms = appendJournal(ms, e, first)
	}
	h.h.Messages = ms
}

func appendJournal(out []model.Message, e model.JournalEvent, first model.MessageID) []model.Message {
	service := model.Message{Key: model.MessageKey{ChatID: e.ChatID, MessageID: first}, Date: e.At, Kind: model.MessageService, Service: &model.ServiceAction{Kind: model.ServiceJournal}, Journal: &e}
	service.ContentRevision = model.Revision(service) ^ uint64(e.ID) ^ uint64(e.Until.Unix())
	out = append(out, service)
	id := first
	for _, original := range []*model.Message{e.Before, e.Message} {
		if original == nil {
			continue
		}
		parts := messageParts(*original)
		group := int64(0)
		if len(parts) > 1 {
			group = int64(id)
		}
		for _, part := range parts {
			id++
			part.VersionOf, part.Key.MessageID = part.Key.MessageID, id
			part.Attachments, part.GroupedID, part.Journal = nil, group, &e
			part.Date = e.At
			part.Reactions, part.ReactionsListed = nil, false
			part.Comments, part.CommentsOpen, part.Commenters = 0, false, nil
			part.Views, part.Forwards = 0, 0
			part.MediaUnread, part.Keyboard, part.KeyboardHide = false, nil, false
			part.ContentRevision = model.Revision(part)
			out = append(out, part)
		}
	}
	return out
}

func journalTarget(m model.Message) model.MessageID {
	e := m.Journal
	if e == nil || e.Message == nil || e.Message.Deleted {
		return 0
	}
	return e.Message.Original().Key.MessageID
}
