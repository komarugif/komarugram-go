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
	v.page.startButton = true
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
	v.clearPage()
	v.reset(p)
	p.invalidate()
}

// clearPage empties the journal, for events of another source.
func (v *journalView) clearPage() {
	v.page.abandon()
	v.page.media.Release()
	v.page.overlayTold = ""
	v.source.clear()
}

// reset reads the journal anew, for other filters or settings. The events
// shown stay until the first answer replaces them.
func (v *journalView) reset(p *chatPage) {
	v.source.replace()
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
	if v.source.replaced() {
		// Other events are another history: it opens at its end, and none
		// of them flies in.
		v.page.abandon()
	}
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
			v.clearPage()
			reset = true
		}
	} else if v.remote {
		v.remote = false
		v.clearPage()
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
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				record := op.Record(gtx.Ops)
				dims := f.header(gtx, l, tabs, active)
				header := record.Stop()
				fillWindowSurface(gtx, scheme(gtx).Surface.Color, dims.Size)
				header.Add(gtx.Ops)
				return dims
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				draw := func(gtx layout.Context) layout.Dimensions { return v.page.Layout(gtx, c, l, p.animated) }
				if tabs == nil {
					return draw(gtx)
				}
				size := gtx.Constraints.Max
				// The history fades in as it slides, over nothing else.
				fillRect(gtx, scheme(gtx).SurfaceContainerLow, size)
				tabs.Slide(gtx, image.Rectangle{Max: size}, draw)
				return layout.Dimensions{Size: size}
			}))
	}, v.page, nil)
	v.layingOut = false
	if v.jump != 0 {
		target := v.jump
		v.jump = 0
		p.showJournal(target)
	}
	return true
}

// journalHistory reads the events in the background. A request the user
// waits for shows as a load (History.LoadingOlder); one that only looks for
// newer events does not, and changes nothing until its answer comes.
type journalHistory struct {
	overlayHistory
	// busy is set while a request is on its way, and answered once one
	// ended, well or not.
	busy, answered bool
	// replacing is set while the events shown are of other filters than
	// those asked for. arrived are the answers for the new ones, for the
	// window to take (replaced).
	replacing             bool
	arrived               []func()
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
	leads                 map[int64]bool // see lead
	low, high             model.MessageID
}

const journalBase model.MessageID = -1 << 28
const journalStride = 32

func (h *journalHistory) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop()
	h.replacing, h.answered = false, false
	h.forget()
}

// stop drops the request on its way, and what came and was not taken yet.
// The caller holds h.mu, as for forget and deliver.
func (h *journalHistory) stop() {
	if h.cancel != nil {
		h.cancel()
	}
	h.asked++
	h.busy, h.h.LoadingOlder, h.arrived = false, false, nil
}

// forget lets go of the events.
func (h *journalHistory) forget() {
	h.h = model.History{Revision: h.h.Revision + 1, LoadingOlder: h.h.LoadingOlder}
	h.events = nil
	h.disk, h.offline, h.notice = false, false, false
	h.oldest, h.newest = 0, 0
	h.ids, h.leads = make(map[int64]model.MessageID), make(map[int64]bool)
	h.low, h.high = journalBase, journalBase
}

// replace keeps the events shown until those of the next request come.
func (h *journalHistory) replace() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stop()
	h.replacing = true
	h.h.HasOlder = false
	h.h.Revision++
}

// replaced puts the events that came after replace in place of those shown,
// and tells whether it did. It is the window that calls it, before it lays
// the history out, so that no frame shows some of both.
func (h *journalHistory) replaced() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.arrived) == 0 {
		return false
	}
	arrived := h.arrived
	h.arrived, h.replacing = nil, false
	h.forget()
	for _, take := range arrived {
		take()
	}
	return true
}

// deliver has take put the answer of request asked into the history, unless
// it is not waited for any more.
func (h *journalHistory) deliver(asked int, take func()) {
	switch {
	case h.asked != asked:
	case h.replacing:
		h.arrived = append(h.arrived, take)
	default:
		take()
	}
}

func (h *journalHistory) LoadOlder(int64) { h.load(true) }

func (h *journalHistory) load(older bool) bool {
	h.mu.Lock()
	if h.admin != nil && h.visible != nil && !h.visible() {
		h.mu.Unlock()
		return false
	}
	if h.busy {
		if older && !h.h.LoadingOlder {
			// Older events are waited for now. The page asks for them again
			// once the newer ones came.
			h.h.LoadingOlder = true
			h.h.Revision++
			defer h.changed()
		}
		h.mu.Unlock()
		return false
	}
	initial := len(h.events) == 0 || h.replacing
	q := h.q
	if older && !initial {
		q.Before = h.events[len(h.events)-1].Cursor()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	h.cancel, h.busy = cancel, true
	if older || h.replacing || !h.answered {
		h.h.LoadingOlder, h.h.Err = true, nil
		h.h.Revision++
		// The ring of a long load starts with a frame.
		defer h.changed()
	}
	h.asked++
	if h.admin != nil {
		request := adminRequest{store: h.admin, query: model.AdminQuery{ChatID: q.ChatID, Kinds: h.adminKinds}, older: older, initial: initial, asked: h.asked}
		if initial {
			// From the newest event, whatever is shown meanwhile.
		} else if older {
			request.query.MaxID = h.oldest
			request.query.Disk = h.disk
		} else if h.offline {
			// Recover from a partial disk page by starting at the head.
			// A MinID poll alone would never fill gaps behind that page.
			request.initial = true
		} else {
			request.query.MinID = h.newest
		}
		h.mu.Unlock()
		go h.loadAdmin(ctx, cancel, request)
		return true
	}
	asked := h.asked
	h.mu.Unlock()
	done := func(events []model.JournalEvent, err error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		h.deliver(asked, func() {
			h.busy, h.answered = false, true
			h.h.LoadingOlder, h.h.Err = false, err
			if err == nil {
				h.merge(events, older)
			}
			h.h.Revision++
		})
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
	for _, e := range slices.Backward(h.events) {
		if _, ok := h.ids[e.ID]; !ok {
			h.ids[e.ID] = h.high
			h.high += journalStride
		}
	}
	var ms []model.Message
	for _, e := range slices.Backward(joinVisits(h.events)) {
		if e.Name == "" {
			e.Name, e.ChatKind = h.title, h.kind
		}
		if e.Kind != model.JournalOnline {
			ms = appendJournal(ms, e, h.ids[e.ID])
			continue
		}
		// Who was online is said once, over a plate for each session. The
		// first session stays the same row when others join it, and what is
		// put over it, of a lower key, does not fly in.
		if len(e.Visits) == 0 {
			ms = appendJournal(ms, e, h.ids[e.ID]+1)
			continue
		}
		name := e
		name.Part = model.VisitName
		ms = appendJournal(ms, name, h.ids[h.lead(e)])
		for _, v := range slices.Backward(e.Visits) {
			v.Name, v.ChatKind, v.Part = e.Name, e.ChatKind, model.VisitTime
			ms = appendJournal(ms, v, h.ids[v.ID]+1)
		}
	}
	h.h.Messages = ms
}

// lead is the session of e whose key the row over all of them has: the one
// it had already, whether newer or older ones join, or the oldest.
func (h *journalHistory) lead(e model.JournalEvent) int64 {
	i := slices.IndexFunc(e.Visits, func(v model.JournalEvent) bool { return h.leads[v.ID] })
	if i < 0 {
		i = len(e.Visits) - 1
	}
	h.leads[e.Visits[i].ID] = true
	return e.Visits[i].ID
}

func appendJournal(out []model.Message, e model.JournalEvent, first model.MessageID) []model.Message {
	service := model.Message{Key: model.MessageKey{ChatID: e.ChatID, MessageID: first}, Date: e.At, Kind: model.MessageService, Service: &model.ServiceAction{Kind: model.ServiceJournal}, Journal: &e}
	service.ContentRevision = model.Revision(service) ^ uint64(e.ID) ^ uint64(e.Until.Unix()) ^ uint64(e.Part)<<56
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
