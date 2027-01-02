// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"
	"time"

	"gioui.org/layout"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/schedule"
)

func scheduledHarness(t *testing.T, h *composerHarness, view string) *scheduledView {
	t.Helper()
	h.p.composer.pickerOpen = false
	h.withHeader, h.still = true, true
	h.p.newEditsPage = func(source model.ConversationStore) *chatPage {
		e := newChatPage(source, func() {})
		e.images = h.p.images
		return e
	}
	h.chat, h.kind, h.chatTitle = 2, model.KindUser, "Анна Смирнова"
	if view == "queue-reminders" {
		h.chat, h.kind, h.light = 1, model.KindSaved, true
	}
	s := h.p.source.(*mockstore.Store)
	day := h.now.AddDate(0, 0, 1)
	at := time.Date(day.Year(), day.Month(), day.Day(), 10, 30, 0, 0, day.Location())
	outgoing := []model.OutgoingMessage{
		{RandomID: 1, Text: "Захвати, пожалуйста, фотоаппарат", Schedule: model.Schedule{At: at.AddDate(0, 0, 1)}},
		{RandomID: 2, Text: "Встречаемся у фонтана в 12:00", Entities: []model.Entity{{Kind: model.EntityBold, Offset: 24, Length: 5}}, Schedule: model.Schedule{At: at}},
		{RandomID: 3, Text: "Я уже на месте, жду у входа", Schedule: model.Schedule{At: at.Add(90 * time.Minute)}},
		{RandomID: 4, Text: "Напиши, когда освободишься", Schedule: model.Schedule{WhenOnline: true}},
	}
	if h.kind == model.KindSaved {
		outgoing = outgoing[:3]
		outgoing[0].Text = "Забрать фотографии из печати"
		outgoing[1].Schedule.Repeat = 7 * 24 * time.Hour
		outgoing[2].Text = "Записаться к стоматологу"
	}
	for _, out := range outgoing {
		if err := s.Send(t.Context(), h.chat, out); err != nil {
			t.Fatal(err)
		}
	}
	v := &h.p.scheduled
	waitFor(t, "scheduled count", func() { h.frame() }, func() bool { return len(v.items) == len(outgoing) })
	h.frame()
	if view == "queue-album" {
		if err := s.Send(t.Context(), h.chat, model.OutgoingMessage{RandomID: 5, Text: "Утро у озера", Schedule: model.Schedule{At: at.AddDate(0, 0, 2)},
			Files: &model.OutgoingFiles{Paths: boxPaths(t, "photo", "photo", "photo"), Group: true}}); err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the album", func() { h.frame() }, func() bool { return len(v.items) == len(outgoing)+3 })
		outgoing = append(outgoing, model.OutgoingMessage{})
	}
	if view == "queue-button" {
		return v
	}
	clickLabel(t, &h.router, localization.For("ru").T(schedule.Title(h.kind)), 0)
	h.frame()
	h.frame()
	if !v.open() || h.p.top() != v.page || len(v.page.messages) != len(outgoing) {
		t.Fatal("calendar did not open queue")
	}
	p := v.page
	switch view {
	case "queue-failed":
		h.p.source = &failedScheduleSource{fakeSender: &fakeSender{Store: s}}
		items := slices.Clone(v.items)
		items[0].ID = -1073741826
		items[0].Message.Sending = true
		items[0].Message.SendError = "SCHEDULE_TOO_MUCH"
		v.items = items
		v.publish(h.p.threadRoot)
		h.frame()
		fallthrough
	case "queue-menu":
		m := &p.messageMenu
		m.open, m.id, m.at = true, p.messages[0].Key.MessageID, image.Pt(h.size.X-80, h.size.Y-290)
	case "queue-reschedule":
		v.ask(layout.Context{Now: h.now}, actionReschedule, p.messages[:1])
	case "queue-edit":
		p.composer.startEdit(layout.Context{Now: h.now}, h.chat, p.messages[0], h.kind)
		h.frame()
	case "queue-album":
		p.composer.startEdit(layout.Context{Now: h.now}, h.chat, captionPart(t, p), h.kind)
		h.frame()
	case "queue-new":
		d := p.composer.draft(h.chat)
		fillField(&d.editor, "Не забудь зонт")
		p.composer.textChanged(d)
		p.composer.submitText()
	case "queue-send":
		for _, m := range p.messages[:2] {
			p.selection.setRow(m.Key.MessageID, true)
		}
		v.ask(layout.Context{Now: h.now}, actionSendNow, p.selectedParts())
	}
	return v
}

// captionPart is the part of the queue's album its edit edits.
func captionPart(t *testing.T, p *chatPage) model.Message {
	t.Helper()
	for _, m := range p.messages {
		if len(m.Attachments) > 0 {
			if part, ok := p.editablePart(m); ok {
				return part
			}
		}
	}
	t.Fatal("no album to edit")
	return model.Message{}
}

func TestScheduledPage(t *testing.T) {
	h := newComposerHarness(t)
	v := scheduledHarness(t, h, "queue")
	p := v.page
	m := p.messages[0]
	if v.items[0].ID != 2 || m.Key.MessageID >= 0 || model.MessageSendState(m, p.kind, 0) != model.SendNone || !p.messages[3].Scheduled.Schedule.WhenOnline {
		t.Fatal("bad order or identity")
	}
	if a := p.menuActions(m); !slices.Equal(a, []menuAction{actionSendNow, actionReschedule, actionEdit, actionAttachFile, actionCopyText, actionDelete, actionSelect}) {
		t.Fatalf("actions %v", a)
	}
	p.menuDo(layout.Context{Now: h.now}, actionEdit, m, localization.For("ru"))
	h.frame()
	d := &v.action
	c := h.p.composer
	draft := c.draft(h.chat)
	if p.composer != c || draft.editing == nil || draft.editor.Text() != m.Text {
		t.Fatal("the composer does not edit the message")
	}
	fillField(&draft.editor, m.Text+"!")
	c.textChanged(draft)
	c.submitText()
	waitFor(t, "text edit", func() { h.frame() }, func() bool { return draft.editing == nil && p.messages[0].Text == m.Text+"!" })
	if draft.editor.Text() != "" {
		t.Fatal("the edit stayed in the field")
	}
	if !slices.Equal(p.messages[0].Entities, m.Entities) || !p.messages[0].Date.Equal(m.Date) {
		t.Fatal("edit changed formatting or date")
	}
	v.ask(layout.Context{Now: h.now}, actionReschedule, p.messages[:1])
	h.frame()
	if d.schedule.notify != nil || !d.schedule.day.Equal(m.Date) {
		t.Fatal("incorrect reschedule defaults")
	}
	d.schedule.day = d.schedule.day.AddDate(0, 0, 3)
	d.schedule.confirm.click.Click()
	waitFor(t, "reordered queue", func() { h.frame() }, func() bool { return d.done == nil && v.items[2].ID == 2 })
	if p.messages[2].Text != m.Text+"!" {
		t.Fatal("rescheduled the wrong message")
	}
	h.chat = 5
	h.frame()
	if v.open() || h.p.top() != h.p || len(v.items) != 0 {
		t.Fatal("queue followed the chat")
	}
}

func TestScheduledConfirm(t *testing.T) {
	h := newComposerHarness(t)
	v := scheduledHarness(t, h, "queue")
	p := v.page
	s := h.p.source.(*mockstore.Store)
	initial := len(s.History(h.chat).Messages)
	for _, m := range p.messages[:2] {
		p.selection.setRow(m.Key.MessageID, true)
	}
	h.frame()
	p.actions.sendNow.click.Click()
	h.frame()
	if !slices.Equal(v.action.ids, []model.ScheduledID{2, 3}) || !v.action.modal.Shown() {
		t.Fatal("no send confirmation")
	}
	v.action.cancel.click.Click()
	h.frame()
	if len(s.History(h.chat).Messages) != initial || len(v.items) != 4 {
		t.Fatal("sent despite cancellation")
	}
	p.actions.remove.click.Click()
	h.frame()
	if v.action.kind != actionDelete {
		t.Fatal("no delete confirmation")
	}
	// An update on a second device moves the first message while the
	// question is open. The confirmation still refers to IDs 2 and 3.
	if err := s.EditScheduledMessage(t.Context(), h.chat, 2, model.ScheduledEdit{Schedule: model.Schedule{At: h.now.AddDate(0, 0, 4)}}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "external reschedule", func() { h.frame() }, func() bool { return v.items[0].ID == 3 })
	v.action.confirm.click.Click()
	waitFor(t, "delete", func() { h.frame() }, func() bool { return v.action.done == nil && len(v.items) == 2 })
	if v.items[0].ID != 1 || v.items[1].ID != 4 || len(s.History(h.chat).Messages) != initial {
		t.Fatal("deleted wrong messages")
	}
	v.ask(layout.Context{Now: h.now}, actionSendNow, p.messages)
	h.frame()
	v.action.confirm.click.Click()
	waitFor(t, "send now", func() { h.frame() }, func() bool { return v.action.done == nil && len(v.items) == 0 })
	if len(s.History(h.chat).Messages) != initial+2 || len(p.messages) != 0 || p.overlayTold != "schedule.empty" {
		t.Fatal("wrong history after send")
	}
	h.p.closeEdits()
	h.frame()
	if v.offered(h.chat, h.p.composer.draft(h.chat)) {
		t.Fatal("empty queue button")
	}
}

func TestScheduledReminder(t *testing.T) {
	h := newComposerHarness(t)
	v := scheduledHarness(t, h, "queue-reminders")
	p := v.page
	m := p.messages[0]
	v.ask(layout.Context{Now: h.now}, actionReschedule, []model.Message{m})
	h.frame()
	d := &v.action.schedule
	if !d.reminder || d.repeat != 2 || d.notify != nil {
		t.Fatal("missing reminder defaults")
	}
	d.day = d.day.AddDate(0, 0, 1)
	d.confirm.click.Click()
	waitFor(t, "reschedule reminder", func() { h.frame() }, func() bool {
		return v.action.done == nil && v.items[0].ID == 3
	})
	for _, item := range v.items {
		if item.ID == m.Scheduled.ID && (item.Schedule.Repeat != 7*24*time.Hour || !item.Schedule.At.Equal(m.Date.AddDate(0, 0, 1))) {
			t.Fatal("lost the reminder's repeat period or time")
		}
	}
}

func TestScheduledMissing(t *testing.T) {
	h := newComposerHarness(t)
	v := scheduledHarness(t, h, "queue")
	p := v.page
	store := h.p.source.(*mockstore.Store)
	initial := len(store.History(h.chat).Messages)
	v.ask(layout.Context{Now: h.now}, actionSendNow, p.messages[:2])
	h.frame()
	if err := store.DeleteScheduledMessages(t.Context(), h.chat, []model.ScheduledID{2}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "removed message", func() { h.frame() }, func() bool { return len(v.items) == 3 })
	v.action.confirm.click.Click()
	h.frame()
	waitFor(t, "rejected send", func() { h.frame() }, func() bool { return v.action.done == nil })
	if !v.action.modal.Shown() || len(store.History(h.chat).Messages) != initial || len(v.items) != 3 {
		t.Fatal("sent a partial or stale selection")
	}
}

type failedScheduleSource struct {
	*fakeSender
	retried, cancelled chan model.MessageKey
}

func (s *failedScheduleSource) RetryOutgoing(key model.MessageKey)  { s.retried <- key }
func (s *failedScheduleSource) CancelOutgoing(key model.MessageKey) { s.cancelled <- key }

func TestScheduledFailedRequestActions(t *testing.T) {
	source := &failedScheduleSource{fakeSender: &fakeSender{Store: mockstore.New(time.Now(), 0)}, retried: make(chan model.MessageKey, 1), cancelled: make(chan model.MessageKey, 1)}
	parent := &chatPage{source: source}
	v := &parent.scheduled
	v.chat = 5
	v.page = &chatPage{overChat: parent, queue: v}
	key := model.MessageKey{AccountID: "a", ChatID: 5, MessageID: -1073741826}
	m := model.Message{Key: key, Sending: true, SendError: "SCHEDULE_TOO_MUCH"}
	m.Scheduled = &model.ScheduledMessage{ID: model.ScheduledID(key.MessageID)}
	m.Key.MessageID = -1
	if actions := v.page.menuActions(m); !slices.Equal(actions, []menuAction{actionRetryOutgoing, actionReschedule, actionCancelOutgoing}) {
		t.Fatal(actions)
	}
	waiting := m
	waiting.SendError, waiting.Text = "", "later"
	if actions := v.page.menuActions(waiting); !slices.Equal(actions, []menuAction{actionCopyText, actionCancelOutgoing}) {
		t.Fatal(actions)
	}
	v.ask(layout.Context{Now: time.Now()}, actionReschedule, []model.Message{m})
	if !v.action.schedule.modal.Shown() || !slices.Equal(v.action.ids, []model.ScheduledID{model.ScheduledID(key.MessageID)}) {
		t.Fatal("cannot reschedule a failed request")
	}
	for a, ch := range map[menuAction]chan model.MessageKey{actionRetryOutgoing: source.retried, actionCancelOutgoing: source.cancelled} {
		v.page.menuDo(layout.Context{}, a, m, localization.For("ru"))
		select {
		case got := <-ch:
			if got != key {
				t.Fatalf("outbox key %v, want %v", got, key)
			}
		case <-time.After(3 * time.Second):
			t.Fatal("no outbox action")
		}
	}
}
