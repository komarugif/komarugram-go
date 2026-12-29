// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"slices"
	"time"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (v *scheduledView) actions(m model.Message) []menuAction {
	p := v.page
	if m.Scheduled != nil && m.Scheduled.ID < 0 {
		if _, ok := p.overChat.source.(model.OutboxStore); !ok {
			return nil
		}
		var actions []menuAction
		if m.SendError != "" && !p.overChat.frozen.Frozen() {
			actions = append(actions, actionRetryOutgoing, actionReschedule)
		}
		if menuText(m) != "" {
			actions = append(actions, actionCopyText)
		}
		return append(actions, actionCancelOutgoing)
	}
	selected := p.selection.selected[m.Key.MessageID]
	var actions []menuAction
	writable := !p.overChat.frozen.Frozen() && v.action.done == nil
	if writable {
		actions = append(actions, actionSendNow)
		if !selected && len(m.Attachments) == 0 {
			actions = append(actions, actionReschedule)
			if model.EditableScheduled(m, p.kind) {
				actions = append(actions, actionEdit)
			}
		}
	}
	if !selected && !m.NoForwards {
		if p.menuSelectedText(m) != "" {
			actions = append(actions, actionCopySelected)
		} else if menuText(m) != "" {
			actions = append(actions, actionCopyText)
		}
	}
	if writable {
		actions = append(actions, actionDelete)
	}
	if selected {
		return append(actions, actionClearSelection)
	}
	return append(actions, actionSelect)
}

type scheduledAction struct {
	kind            menuAction
	ids             []model.ScheduledID
	modal           modal
	cancel, confirm surface
	schedule        scheduleDialog
	field           *textField
	original        model.Message
	text            string
	entities        []model.Entity
	done            <-chan error
}

func (v *scheduledView) ask(gtx layout.Context, action menuAction, parts []model.Message) {
	p := v.page.overChat
	if len(parts) == 0 || p.frozen.Frozen() || v.action.done != nil {
		return
	}
	d := &v.action
	*d = scheduledAction{kind: action}
	for _, part := range parts {
		if part.Scheduled == nil || part.Scheduled.ID <= 0 && action != actionReschedule || part.Key.ChatID != v.chat {
			return
		}
		d.ids = append(d.ids, part.Scheduled.ID)
	}
	switch action {
	case actionReschedule:
		if len(parts) != 1 {
			return
		}
		source, ok := p.source.(model.PremiumSource)
		when := parts[0].Scheduled.Schedule
		d.schedule.open(gtx.Now, p.kind == model.KindSaved, ok && source.Premium().Active)
		d.schedule.notify = nil
		if when.At.After(gtx.Now) {
			d.schedule.day = when.At.Local()
			d.schedule.clock.Set(d.schedule.day)
		}
		d.schedule.originalRepeat = when.Repeat
		for i, period := range repeatPeriods {
			if when.Repeat == time.Duration(period.days)*24*time.Hour {
				d.schedule.repeat, d.schedule.originalRepeat = i, 0
			}
		}
	case actionEdit:
		if len(parts) != 1 || !model.EditableScheduled(parts[0], p.kind) {
			return
		}
		d.original = parts[0]
		d.text, d.entities = d.original.Text, d.original.Entities
		d.field = newTextField(0, "")
		d.field.editor.SingleLine, d.field.editor.Submit = false, false
		fillField(&d.field.editor, d.text)
		d.modal.field = &d.field.editor
		d.modal.Open()
	case actionSendNow, actionDelete:
		d.modal.Open()
	default:
		return
	}
}

func (v *scheduledView) submit(edit model.ScheduledEdit) {
	p := v.page.overChat
	store, ok := p.source.(model.ScheduledMessagesStore)
	if !ok || p.frozen.Frozen() || v.action.done != nil {
		return
	}
	done := make(chan error, 1)
	v.action.done = done
	chat, ids, kind := v.chat, v.action.ids, v.action.kind
	if kind == actionDelete {
		v.erase(true, ids...)
	}
	ctx, cancel := context.WithTimeout(p.composer.ctx, 30*time.Second)
	go func() {
		defer cancel()
		defer p.invalidate()
		defer crash.Recover("update scheduled messages", func(e *crash.Panic) { done <- e })
		switch kind {
		case actionSendNow:
			done <- store.SendScheduledMessages(ctx, chat, ids)
		case actionDelete:
			done <- store.DeleteScheduledMessages(ctx, chat, ids)
		case actionEdit, actionReschedule:
			done <- store.EditScheduledMessage(ctx, chat, ids[0], edit)
		}
	}()
}

func (v *scheduledView) dialogs(gtx layout.Context, l localization.Catalog) {
	d := &v.action
	select {
	case err := <-d.done:
		d.done = nil
		if err != nil {
			if d.kind == actionDelete {
				v.erase(false, d.ids...)
			}
			text := editErrorText(err, l)
			if text == "" {
				text = l.T("schedule.failed")
			}
			if d.modal.Shown() {
				d.modal.Toast(text)
			} else {
				v.page.toast.Show(text)
			}
		} else {
			v.page.clearSelection()
			d.modal.Close()
		}
	default:
	}
	if d.schedule.modal.Shown() {
		if when, ok := d.schedule.update(gtx, l); ok {
			v.submit(model.ScheduledEdit{Schedule: when})
		}
		d.schedule.layout(gtx, l)
		return
	}
	if !d.modal.Shown() {
		return
	}
	if !d.modal.closing && d.done == nil {
		if d.field != nil {
			d.field.Submitted(gtx)
			if text := d.field.Text(); text != d.text {
				caret, _ := d.field.editor.Selection()
				d.entities = shiftEntities(d.text, text, d.entities, caret)
				d.text = text
			}
		}
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		} else if d.confirm.Clicked(gtx) {
			switch {
			case d.field == nil:
				v.submit(model.ScheduledEdit{})
			case d.text == d.original.Text:
				d.modal.Close()
			default:
				if err := model.CheckEdit(d.original, d.text); err != nil {
					d.modal.Toast(editErrorText(err, l))
				} else {
					text := d.text
					v.submit(model.ScheduledEdit{Text: &text, Entities: slices.Clone(d.entities)})
				}
			}
		}
	}
	d.modal.Layout(gtx, d.done != nil, func(gtx layout.Context) layout.Dimensions {
		if d.done != nil {
			gtx = gtx.Disabled()
		}
		gtx.Constraints.Max.X = min(gtx.Dp(380), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			title, action := l.Count("schedule.send_question", len(d.ids), nil), "schedule.send_now"
			if d.kind == actionDelete {
				title, action = l.Count("delete.sure", len(d.ids), nil), "menu.delete"
			}
			if d.field != nil {
				title, action = l.T("menu.edit"), "composer.save"
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.field != nil {
						return d.field.Layout(gtx, title, false)
					}
					return label(gtx, title, token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 0)
				}), vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return folderDialogActions(gtx, &d.cancel, l.T("history.cancel"), &d.confirm, l.T(action))
				}))
		}, defaultCardPadding)
	})
}
