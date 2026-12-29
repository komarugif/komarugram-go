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

// scheduledView keeps the current chat's queue for the composer button.
// Only the open section has a history, with its own selection and media.
type scheduledView struct {
	overlayView
	toggle   surface
	history  scheduledHistory
	chat     int64
	revision uint64
	items    []model.ScheduledMessage
	read     <-chan scheduledResult
	action   scheduledAction
	// rows are the display IDs of the messages (publish), and erased those
	// the user deletes, which leave the page with the effect of a deletion;
	// what is sent only goes.
	rows   map[model.ScheduledID]model.MessageID
	erased map[model.ScheduledID]bool
}

// erase notes that the user deletes ids, or that it failed.
func (v *scheduledView) erase(erased bool, ids ...model.ScheduledID) {
	if v.erased == nil {
		v.erased = map[model.ScheduledID]bool{}
	}
	for _, id := range ids {
		if erased {
			v.erased[id] = true
		} else {
			delete(v.erased, id)
		}
	}
}

type scheduledResult struct {
	items []model.ScheduledMessage
	err   error
}

func scheduledTitle(kind model.ChatKind) string {
	if kind == model.KindSaved {
		return "schedule.reminders"
	}
	return "schedule.messages"
}

func messageDay(l localization.Catalog, m model.Message, date string, now time.Time) string {
	if m.Scheduled == nil {
		return date
	}
	if m.Scheduled.Schedule.WhenOnline {
		return l.T("schedule.queued_online")
	}
	return l.Format("schedule.queued", map[string]string{"date": dayOfMonth(l, m.Date.Local(), now, true)})
}

func (v *scheduledView) offered(chat int64, d *messageDraft) bool {
	return v.chat == chat && len(v.items) > 0 && d.editing == nil && d.editor.Len() == 0
}

// sync reads only the local cache. The store watches the chat on Telegram.
// Each read owns its reply channel, so a late reply after a change of chat
// or a newer update cannot overwrite the current snapshot.
func (v *scheduledView) sync(p *chatPage, chat int64, l localization.Catalog) {
	store, ok := p.source.(model.ScheduledMessagesStore)
	if !ok || p.newEditsPage == nil {
		return
	}
	revision := store.ScheduledRevision()
	if chat != v.chat || revision != v.revision {
		if chat != v.chat {
			v.items, v.rows, v.erased = nil, nil, nil
		}
		v.chat, v.revision = chat, revision
		result := make(chan scheduledResult, 1)
		v.read = result
		ctx, cancel := context.WithTimeout(p.composer.ctx, 30*time.Second)
		go func() {
			defer cancel()
			defer p.invalidate()
			defer crash.Recover("read scheduled messages", func(e *crash.Panic) { result <- scheduledResult{err: e} })
			items, err := store.ScheduledMessages(ctx, chat)
			result <- scheduledResult{items, err}
		}()
	}
	select {
	case result := <-v.read:
		v.read = nil
		if result.err != nil {
			if v.open() {
				v.page.toast.Show(l.T(v.page.overlayFailed))
			}
			return
		}
		if slices.EqualFunc(v.items, result.items, func(a, b model.ScheduledMessage) bool {
			return a.ID == b.ID && a.Schedule == b.Schedule && a.Message.ContentRevision == b.Message.ContentRevision
		}) {
			return
		}
		if v.open() && !slices.EqualFunc(v.items, result.items, func(a, b model.ScheduledMessage) bool { return a.ID == b.ID }) {
			v.page.closeMenu()
			v.page.clearSelection()
			v.page.activeText = nil
		}
		v.items = result.items
		if v.open() {
			v.publish(p.threadRoot)
		}
	default:
	}
}

func (p *chatPage) openScheduled() {
	v := &p.scheduled
	if p.newEditsPage == nil || p.chat != v.chat || len(v.items) == 0 {
		return
	}
	p.closeEdits()
	v.start(p, &v.history, "schedule.empty", "schedule.failed")
	v.page.queue = v
	// The chat's own composer, with its draft: here it schedules what it
	// sends (messageComposer.queue), and edits what is scheduled.
	p.composer.queue, v.page.composer = v, p.composer
	v.publish(p.threadRoot)
	p.invalidate()
}

func (v *scheduledView) close() {
	if v.open() && v.page.composer != nil {
		c := v.page.composer
		// What was edited or recorded here has no place in the chat.
		if d := c.drafts[v.chat]; d != nil && d.editing != nil {
			c.endEdit(v.chat)
		}
		c.cancelRecording()
		c.files.close()
		c.sendMenu, c.form = sendMenu{}, 0
		c.queue, v.page.composer = nil, nil
	}
	v.overlayView.close()
	v.action = scheduledAction{}
}

func (p *chatPage) layoutScheduled(gtx layout.Context, c model.Chat, l localization.Catalog) bool {
	v := &p.scheduled
	if !v.open() {
		return false
	}
	if p.chat != c.ID || clickedAway(gtx, v.back) {
		v.close()
		return false
	}
	v.layingOut = true
	v.sync(p, c.ID, l)
	head := chatHead{back: v.back, title: l.T(scheduledTitle(c.Kind)), subtitle: l.ChatTitle(c)}
	layoutChatPageHead(gtx, c, l, nil, nil, &head, nil, func(gtx layout.Context) layout.Dimensions {
		return v.page.Layout(gtx, c, l, p.animated)
	}, v.page, nil)
	v.layingOut = false
	return true
}

type scheduledHistory struct {
	overlayHistory
	// gone are the rows erased since the messages before.
	gone map[model.MessageID]bool
}

// MessageErased implements model.ErasedMessages, for the page's own IDs.
func (h *scheduledHistory) MessageErased(key model.MessageKey) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.gone[key.MessageID]
}

func (h *scheduledHistory) LoadOlder(int64) {}
func (h *scheduledHistory) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.h = model.History{Revision: h.h.Revision + 1}
}

// Display IDs start from scheduledRowBase, scheduledRowStep apart, for what
// comes between two messages to find room. They are above those of the
// photos of profiles and of versions, which the viewer goes by.
const (
	scheduledRowBase = -1 << 28
	scheduledRowStep = 1 << 16
)

// rowIDs are the display IDs of the items: a message keeps its own while the
// others come and go around it. Out of order, as after a message was given
// another date, or out of room, all get new ones, and kept is false.
func (v *scheduledView) rowIDs() (ids []model.MessageID, kept bool) {
	ids = make([]model.MessageID, len(v.items))
	before, from := model.MessageID(scheduledRowBase), 0
	fits := func(to int, step model.MessageID) bool {
		for i := from; i < to; i++ {
			before += step
			ids[i] = before
		}
		return step > 0 && before < 0
	}
	kept = true
	for i, item := range v.items {
		id, ok := v.rows[item.ID]
		if !ok {
			continue
		}
		if id <= before || !fits(i, (id-before)/model.MessageID(i-from+1)) {
			kept = false
			break
		}
		ids[i], before, from = id, id, i+1
	}
	if kept && fits(len(ids), scheduledRowStep) {
		return ids, true
	}
	before, from = scheduledRowBase, 0
	fits(len(ids), scheduledRowStep)
	return ids, false
}

// The list needs increasing IDs in date order. These negative IDs
// exist only in the overlay. Each display copy points back to its immutable
// queue entry, so commands never have to derive an ID from a row's.
func (v *scheduledView) publish(root model.MessageID) {
	h := &v.history
	h.mu.Lock()
	defer h.mu.Unlock()
	revision := h.h.Revision + 1
	messages := make([]model.Message, len(v.items))
	ids, kept := v.rowIDs()
	rows := make(map[model.ScheduledID]model.MessageID, len(ids))
	for i, item := range v.items {
		rows[item.ID] = ids[i]
	}
	h.gone = map[model.MessageID]bool{}
	for id, row := range v.rows {
		if _, ok := rows[id]; !ok && v.erased[id] {
			h.gone[row] = kept
			delete(v.erased, id)
		}
	}
	v.rows = rows
	for i := range v.items {
		item := &v.items[i]
		m := item.Message
		m.Key.ChatID, m.Key.MessageID = v.chat, ids[i]
		m.Date, m.Scheduled = item.Schedule.At, item
		// The row shows the date and the repeat too.
		for _, shown := range []int64{int64(item.ID), item.Schedule.At.Unix(), int64(item.Schedule.Repeat)} {
			m.ContentRevision = (m.ContentRevision ^ uint64(shown)) * 1099511628211
		}
		m.ContentRevision |= 1
		messages[i] = m
	}
	h.h = model.History{Revision: revision, ThreadRoot: root, Messages: messages}
}
