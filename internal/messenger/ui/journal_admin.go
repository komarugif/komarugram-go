// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"cmp"
	"context"
	"slices"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

func journalPillTarget(m model.Message) model.MessageID {
	if e := m.Journal; e != nil && (e.Kind == model.JournalEdit || e.Kind == model.JournalMention || e.Admin != nil && e.Admin.Kind == model.AdminEdit) {
		return journalTarget(m)
	}
	return 0
}

func (f *journalFilters) adminKinds() []model.AdminKind {
	var kinds []model.AdminKind
	for i, on := range f.selected {
		if on {
			kinds = append(kinds, model.AdminKind(i+1))
		}
	}
	return kinds
}

type adminRequest struct {
	store          model.AdminLogStore
	query          model.AdminQuery
	older, initial bool
	asked          int
}

func (h *journalHistory) takeOffline() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	show := h.notice
	h.notice = false
	return show
}

// loadAdmin publishes the cache before asking Telegram. The first empty
// server page switches backwards paging to the saved events. Polls still
// ask Telegram for new actions.
func (h *journalHistory) loadAdmin(ctx context.Context, cancel context.CancelFunc, r adminRequest) {
	defer cancel()
	defer h.changed()
	defer crash.Recover("admin log", func(p *crash.Panic) { h.acceptAdmin(r, nil, false, false, p) })
	q := r.query
	if r.initial && !q.Disk {
		disk := q
		disk.Disk = true
		if cached, err := r.store.AdminLog(ctx, disk); err == nil && len(cached) > 0 {
			h.acceptAdmin(r, cached, true, false, nil)
			h.changed()
		}
	}
	page, err := r.store.AdminLog(ctx, q)
	offline := err != nil && !q.Disk
	if !q.Disk && (offline || len(page) == 0 && (r.older || r.initial)) {
		if ctx.Err() != nil {
			h.acceptAdmin(r, nil, false, offline, ctx.Err())
			return
		}
		q.Disk = true
		cached, diskErr := r.store.AdminLog(ctx, q)
		if diskErr == nil && (len(cached) > 0 || err == nil) {
			page, err = cached, nil
		}
	}
	r.query = q
	h.acceptAdmin(r, page, false, offline, err)
}

func (h *journalHistory) acceptAdmin(r adminRequest, page []model.AdminEvent, preview, offline bool, err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.deliver(r.asked, func() { h.takeAdmin(r, page, preview, offline, err) })
}

func (h *journalHistory) takeAdmin(r adminRequest, page []model.AdminEvent, preview, offline bool, err error) {
	if !preview && (offline || !r.query.Disk || r.initial) {
		h.notice = offline && !h.offline && (len(page) > 0 || len(h.events) > 0)
		h.offline = offline
	}
	if !preview {
		// After what is saved here Telegram's answer is still to come.
		h.busy, h.answered, h.h.LoadingOlder = false, true, false
	}
	h.h.Err = err
	h.h.Revision++
	if err != nil && len(h.events) > 0 {
		h.h.Err = nil
		if r.older {
			// The chat asks for older rows on every frame near its top.
			// Retry on the next poll instead of spinning without a network.
			h.h.HasOlder = false
		}
	}
	if err != nil {
		return
	}
	if len(page) == 0 && !r.older && !r.initial {
		return
	}
	if !preview && (r.older || r.initial) {
		if r.initial {
			h.oldest = 0
		}
		h.disk = r.query.Disk
		h.h.HasOlder = !h.disk && len(page) > 0 || len(page) == model.JournalPageSize
	}
	seen := make(map[int64]bool, len(h.events))
	var all []model.JournalEvent
	for _, a := range page {
		if !seen[a.ID] {
			all = append(all, a.Event())
			seen[a.ID] = true
		}
		h.newest = max(h.newest, a.ID)
		if !preview && (r.older || r.initial) && (h.oldest == 0 || a.ID < h.oldest) {
			h.oldest = a.ID
		}
	}
	for _, e := range h.events {
		if !seen[e.ID] {
			all = append(all, e)
		}
	}
	slices.SortFunc(all, func(a, b model.JournalEvent) int { return cmp.Compare(b.ID, a.ID) })
	more := h.h.HasOlder
	// The cache can start further back than the first server page.
	// Give rows filling such a gap keys below the previous tail so
	// they do not fly in as new actions.
	if len(h.events) > 0 {
		last := h.events[0].ID
		for _, e := range all {
			if _, ok := h.ids[e.ID]; !ok && e.ID < last {
				h.low -= journalStride
				h.ids[e.ID] = h.low
			}
		}
	}
	h.events = nil
	h.merge(all, false)
	h.h.HasOlder = more
}
