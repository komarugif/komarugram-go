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
			v.items = nil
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
	v.publish(p.threadRoot)
	p.invalidate()
}

func (v *scheduledView) close() {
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

type scheduledHistory struct{ overlayHistory }

func (h *scheduledHistory) LoadOlder(int64) {}
func (h *scheduledHistory) clear() {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.h = model.History{Revision: h.h.Revision + 1}
}

// The list needs increasing IDs in date order. These negative positions
// exist only in the overlay. Each display copy points back to its immutable
// queue entry, so commands never have to derive an ID from a position.
func (v *scheduledView) publish(root model.MessageID) {
	h := &v.history
	h.mu.Lock()
	defer h.mu.Unlock()
	revision := h.h.Revision + 1
	messages := make([]model.Message, len(v.items))
	for i := range v.items {
		item := &v.items[i]
		m := item.Message
		m.Key.ChatID, m.Key.MessageID = v.chat, model.MessageID(i-len(messages))
		m.Date, m.Scheduled = item.Schedule.At, item
		m.ContentRevision = revision
		messages[i] = m
	}
	h.h = model.History{Revision: revision, ThreadRoot: root, Messages: messages}
}
