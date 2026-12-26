// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type journalView struct {
	overlayView
	source            *journalHistory
	filters           journalFilters
	revision          uint64
	edits             bool
	jump              model.MessageID
	tabs              tabRow
	telegram          journalFilters
	admin             model.AdminLogStore
	remote, recording bool
	next              time.Time
}

func (p *chatPage) canJournal() bool {
	if p.journalPrefs == nil || p.threadRoot != 0 || p.kind == model.KindSaved || p.overChat != nil {
		return false
	}
	v := p.journalPrefs()
	_, ok := p.source.(model.JournalStore)
	admin, _ := p.source.(model.AdminLogStore)
	return ok && (v.Journal.On || v.Keep.Edits || admin != nil && admin.AdminLogAvailable(p.chat))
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
	v.jump = 0
	v.start(p, v.source, "journal.empty", "journal.failed")
	v.page.showJournal = func(id model.MessageID) { v.jump = id }
	switch p.kind {
	case model.KindUser:
		v.filters = filtersFor("online", "edits", "chat")
	case model.KindGroup:
		v.filters = filtersFor("mentions", "edits", "chat")
	default:
		v.filters = filtersFor("edits", "chat")
	}
	v.admin, _ = p.source.(model.AdminLogStore)
	v.remote = v.admin != nil && v.admin.AdminLogAvailable(p.chat)
	v.tabs = tabRow{}
	v.telegram = filtersFor("delete", "edit", "pin", "join", "leave", "ban", "promote", "settings", "invite", "call")
	v.reset(p)
	p.invalidate()
}

func (v *journalView) reset(p *chatPage) {
	v.page.abandon()
	v.page.media.Release()
	v.source.clear()
	v.edits = p.journalPrefs().Keep.Edits
	v.revision = v.source.store.JournalRevision(p.chat)
	v.source.title = p.title
	v.source.kind = p.kind
	v.source.q = model.JournalQuery{ChatID: p.chat, Kinds: v.filters.kinds(), Edits: v.edits}
	v.recording = p.journalPrefs().Journal.On
	v.source.admin = nil
	if v.remote {
		v.source.admin = v.admin
		v.source.visible = p.journalVisible
		v.source.adminKinds = v.telegram.adminKinds()
		v.revision = v.admin.AdminRevision(p.chat)
		v.next = time.Time{}
		if p.journalVisible != nil && !p.journalVisible() {
			v.next = time.Unix(1, 0)
			return
		}
	}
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
	var tabs *tabRow
	active := 1
	reset := false
	if v.admin != nil && v.admin.AdminLogAvailable(p.chat) {
		tabs = &v.tabs
		if v.remote {
			active = 0
		}
		if n, ok := tabs.Clicked(gtx, active, 2); ok {
			active = n
			v.remote = n == 0
			reset = true
		}
	} else if v.remote {
		v.remote = false
		reset = true
	}
	f := &v.filters
	if v.remote {
		if c.Forum && len(v.telegram.keys) == 10 {
			v.telegram = filtersFor("delete", "edit", "pin", "join", "leave", "ban", "promote", "settings", "invite", "call", "topic")
		}
		f = &v.telegram
	}
	opts := p.journalPrefs()
	if f.update(gtx) || reset || v.edits != opts.Keep.Edits || v.recording != opts.Journal.On {
		v.reset(p)
	}
	if v.remote {
		if p.journalVisible == nil || p.journalVisible() {
			rev := v.admin.AdminRevision(c.ID)
			if v.next.IsZero() {
				v.next = gtx.Now.Add(15 * time.Second)
			}
			if (rev != v.revision || !gtx.Now.Before(v.next)) && v.source.load(false) {
				v.revision = rev
				v.next = gtx.Now.Add(15 * time.Second)
			}
			// An outstanding request invalidates the window when it returns.
			if v.next.After(gtx.Now) {
				gtx.Execute(op.InvalidateCmd{At: v.next})
			}
		}
		if v.source.takeOffline() {
			v.page.toast.Show(l.T("journal.offline"))
		}
	} else if rev := v.source.store.JournalRevision(c.ID); rev != v.revision && v.source.load(false) {
		v.revision = rev
	}
	head := chatHead{back: v.back, title: l.T("journal.menu"), subtitle: l.ChatTitle(c)}
	layoutChatPageHead(gtx, c, l, nil, nil, &head, nil, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions { return f.header(gtx, l, tabs, active) }),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				draw := func(gtx layout.Context) layout.Dimensions { return v.page.Layout(gtx, c, l, p.animated) }
				if tabs == nil {
					return draw(gtx)
				}
				size := gtx.Constraints.Max
				tabs.Slide(gtx, image.Rectangle{Max: size}, draw)
				return layout.Dimensions{Size: size}
			}))
	}, v.page)
	v.layingOut = false
	if v.jump != 0 {
		target := v.jump
		v.jump = 0
		p.showJournal(target)
	}
	return true
}

type journalHistory struct {
	overlayHistory
	store                 model.JournalStore
	admin                 model.AdminLogStore
	adminKinds            []model.AdminKind
	offline, notice, disk bool
	oldest, newest        int64
	visible               func() bool
	changed               func()
	title                 string
	kind                  model.ChatKind
	q                     model.JournalQuery
	events                []model.JournalEvent // newest first
	ids                   map[int64]model.MessageID
	low, high             model.MessageID
}

const journalBase model.MessageID = -1 << 28
const journalStride = 32

func (h *journalHistory) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.cancel != nil {
		h.cancel()
	}
	h.asked++
	h.h = model.History{Revision: h.h.Revision + 1}
	h.events = nil
	h.disk, h.offline, h.notice = false, false, false
	h.oldest, h.newest = 0, 0
	h.ids = make(map[int64]model.MessageID)
	h.low, h.high = journalBase, journalBase
}

func (h *journalHistory) LoadOlder(int64) { h.load(true) }
func (h *journalHistory) load(older bool) bool {
	h.mu.Lock()
	if h.h.LoadingOlder || h.admin != nil && h.visible != nil && !h.visible() {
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
	if h.admin != nil {
		request := adminRequest{store: h.admin, query: model.AdminQuery{ChatID: q.ChatID, Kinds: h.adminKinds}, older: older, initial: len(h.events) == 0, asked: h.asked}
		if older {
			request.query.MaxID = h.oldest
			request.query.Disk = h.disk
		} else if h.offline {
			// Recover from a partial disk page by starting at the head.
			// A MinID poll alone would never fill gaps behind that page.
			request.initial = true
		} else {
			request.query.MinID = h.newest
		}
		h.h.Revision++
		h.mu.Unlock()
		go h.loadAdmin(ctx, cancel, request)
		return true
	}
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
	for i := range h.events {
		e := h.events[i]
		if _, ok := h.ids[e.ID]; ok {
			continue
		}
		if older {
			h.low -= journalStride
			h.ids[e.ID] = h.low
		}
	}
	var ms []model.Message
	for i := len(h.events) - 1; i >= 0; i-- {
		e := h.events[i]
		if e.Name == "" {
			e.Name, e.ChatKind = h.title, h.kind
		}
		first, ok := h.ids[e.ID]
		if !ok {
			first = h.high
			h.high += journalStride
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
	before, after := e.Before, e.Message
	if a := e.Admin; a != nil {
		before, after = a.Before, a.After
	}
	for _, original := range []*model.Message{before, after} {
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
	if e != nil && e.Admin != nil && e.Admin.After != nil {
		return e.Admin.After.Original().Key.MessageID
	}
	if e == nil || e.Message == nil || e.Message.Deleted {
		return 0
	}
	return e.Message.Original().Key.MessageID
}
