// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"sort"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"
)

type messageDeletion struct {
	modal             modal
	busy              bool
	chat              int64
	ids               []model.MessageID
	results           chan error
	rights            model.MessageRights
	cancel, self, all surface
	loader            loadingIndicator
	// carry is the caption another part of the album takes over, once what has
	// it is deleted for all.
	carry *carriedCaption
	// moderation is what an admin may do about the senders besides.
	moderation *messageModeration
}

func (p *chatPage) openDelete(gtx layout.Context, rights model.MessageRights) {
	p.openDeleteParts(gtx, p.selectedParts(), rights)
}

// openDeleteParts asks to delete parts, messages of the open chat, which
// rights allows.
func (p *chatPage) openDeleteParts(gtx layout.Context, parts []model.Message, rights model.MessageRights) {
	d := &p.deletion
	if d.busy {
		return
	}
	d.rights = rights
	seen := map[model.MessageID]bool{}
	for _, m := range parts {
		seen[m.Key.MessageID] = true
	}
	ids := make([]model.MessageID, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	if len(ids) == 0 {
		return
	}
	d.ids, d.carry = ids, nil
	d.chat = p.chat
	d.moderation.close()
	d.moderation = p.moderate(parts, rights)
	d.modal.Open()
	gtx.Execute(op.InvalidateCmd{})
}
func (p *chatPage) updateDelete(chat int64, l localization.Catalog) {
	d := &p.deletion
	if d.modal.Shown() && d.chat != chat {
		d.modal.Hide()
	}
	if d.results == nil {
		return
	}
	select {
	case err := <-d.results:
		d.busy = false
		d.results = nil
		if err != nil {
			failed := "delete.failed"
			if d.moderation != nil {
				failed = "moderate.failed"
			}
			d.modal.Toast(l.T(failed) + ": " + mediaErrorText(err))
		}
		if err == nil {
			d.modal.Close()
			if d.chat == chat {
				p.dropMessages(d.ids)
			}
			if d.moderation != nil && p.restricted != nil {
				p.restricted(d.moderation.chat, d.moderation.given, nil)
			}
		}
	default:
	}
}

// dropMessages takes messages deleted from the selection and from what else
// lists them, and returns what brings them back there.
func (p *chatPage) dropMessages(ids []model.MessageID) (restore func()) {
	for _, id := range ids {
		if p.selection.parts[id] == nil {
			p.selection.setRow(id, false)
		}
		for row, parts := range p.selection.parts {
			delete(parts, id)
			if len(parts) == 0 {
				p.selection.setRow(row, false)
			}
		}
	}
	if p.deleted != nil {
		return p.deleted(ids)
	}
	return func() {}
}

// deleteLater deletes the messages of the dialog for the account alone once it
// can no longer be undone, as Telegram Desktop's DeleteMessagesWithUndo; it
// reports false where that is not put off: what goes for the others too goes
// at once, so that nobody reads it meanwhile.
func (p *chatPage) deleteLater(revoke bool, l localization.Catalog, remove func(context.Context) error) bool {
	d := &p.deletion
	keeper, ok := p.source.(model.Withholder)
	if !ok || p.undo == nil || revoke || d.rights.Everyone || d.moderation != nil || p.queue != nil || p.templates != nil {
		return false
	}
	for _, id := range d.ids {
		if id <= 0 {
			// Only this client has it.
			return false
		}
	}
	release := keeper.WithholdMessages(d.chat, d.ids)
	restore := p.dropMessages(d.ids)
	d.modal.Close()
	p.undo.offer(undoAction{
		text: l.Count("undo.messages_deleted", len(d.ids), nil),
		commit: func(ctx context.Context) error {
			defer release()
			return remove(ctx)
		},
		committed: func(err error) {
			if err != nil {
				restore()
				p.undo.tell(l.T("delete.failed") + ": " + mediaErrorText(err))
			}
		},
		undo: func() {
			release()
			restore()
		},
	}, l)
	return true
}
func (p *chatPage) deleteSelected(revoke bool, l localization.Catalog) {
	d := &p.deletion
	if d.busy {
		return
	}
	if p.secret != nil {
		if revoke {
			p.secret.deleteMessages(d)
		}
		return
	}
	source, ok := p.source.(model.MessageDeleter)
	if !ok {
		return
	}
	chat := d.chat
	ids := append([]model.MessageID(nil), d.ids...)
	carry := d.carry
	editor, ok := p.source.(model.MessageEditor)
	if !ok || !revoke && p.kind != model.KindSaved || carry != nil && !model.Editable(carry.to, p.kind, time.Now(), editor.EditTimeLimit()) {
		// Deleted for the account alone, the others still have it whole.
		carry = nil
	}
	ctx := context.Background()
	if p.composer != nil {
		ctx = p.composer.ctx
	}
	remove := func(ctx context.Context) error {
		return carry.carry(ctx, func(ctx context.Context, m model.Message, text string, entities []model.Entity) error {
			return editor.EditMessage(ctx, m.Key, text, entities)
		}, func() error { return source.DeleteMessages(ctx, chat, ids, revoke) })
	}
	if p.deleteLater(revoke, l, remove) {
		return
	}
	d.busy = true
	d.results = make(chan error, 1)
	results := d.results
	timeout := time.Minute
	if m := d.moderation; m != nil {
		steps := m.steps(remove)
		remove, timeout = func(ctx context.Context) error { return m.run(ctx, steps) }, moderationTimeout
	}
	go func() {
		defer crash.Recover("delete messages", func(e *crash.Panic) { results <- e; p.invalidate() })
		ctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		results <- remove(ctx)
		p.invalidate()
	}()
}
func (p *chatPage) deleteDialog(gtx layout.Context, l localization.Catalog) {
	d := &p.deletion
	if !d.modal.Shown() {
		d.moderation.close()
		d.moderation = nil
		return
	}
	if d.moderation != nil {
		p.moderationDialog(gtx, l)
		return
	}
	// Channels and supergroups delete for everyone only; elsewhere for
	// everyone when every message allows it, and for oneself always.
	self := !d.rights.Everyone
	all := d.rights.Everyone || d.rights.Revoke
	if !d.busy && !d.modal.closing {
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		if self && d.self.Clicked(gtx) {
			p.deleteSelected(false, l)
		}
		if all && d.all.Clicked(gtx) {
			p.deleteSelected(true, l)
		}
	}
	sc := scheme(gtx)
	d.modal.confirms(&d.self.click, &d.all.click)
	d.modal.Layout(gtx, d.busy, func(gtx layout.Context) layout.Dimensions {
		if p.secret != nil {
			gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gtx.Dp(24))
		}
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			title, hint, lines := l.Count("delete.sure", len(d.ids), nil), "", 3
			switch {
			case p.secret != nil && len(d.ids) > 1:
				hint, lines = l.T("secret_chat.delete_selected_hint"), 0
			case p.secret != nil:
				title, hint, lines = l.T("secret_chat.delete"), l.T("secret_chat.delete_hint"), 0
			case d.rights.Everyone:
				hint = l.T("delete.channel")
			case !all:
				hint = l.Count("delete.self_hint", len(d.ids), nil)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if hint == "" {
						return layout.Dimensions{}
					}
					return layout.Inset{Top: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, hint, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, lines)
					})
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.busy {
						return p.deletion.loader.centered(gtx, l, 24)
					}
					var buttons []layout.FlexChild
					add := func(s *surface, text string) {
						buttons = append(buttons, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, s, text) }))
					}
					add(&d.cancel, l.T("history.cancel"))
					if self {
						add(&d.self, l.T("delete.self"))
					}
					if all && p.secret != nil {
						buttons = append(buttons, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if !p.secret.online && !p.secret.provisioned || p.secret.results != nil {
								gtx = gtx.Disabled()
							}
							return textButtonColor(gtx, &d.all, l.T("delete.confirm"), sc.Error.Color)
						}))
					} else if all {
						text := l.T("delete.all")
						if d.rights.Everyone {
							text = l.T("delete.confirm")
						}
						add(&d.all, text)
					}
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx, buttons...)
				}),
			)
		}, defaultCardPadding)
	})
}
