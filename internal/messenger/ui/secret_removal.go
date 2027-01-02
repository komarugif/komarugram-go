// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"time"

	"gio-mw/token"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/secretview"
)

// The menu of the list of chats works on a secret chat without opening it:
// what the page over the window asks of an open one, a dialog asks here.

// secretRowActions are the items of the menu of a secret chat in the list.
func (m *chatRowMenu) secretRowActions(id int64) []chatRowAction {
	d := m.secrets.dialog(id)
	if d == nil {
		return nil
	}
	var out []chatRowAction
	if d.state.State == secretchat.Established {
		if d.Pinned {
			out = append(out, chatRowUnpin)
		} else {
			out = append(out, chatRowPin)
		}
	}
	if d.state.Ready {
		out = append(out, chatRowClear)
	}
	if d.state.State != secretchat.Closing {
		out = append(out, chatRowDelete)
	}
	return arrangeMenu(m.menus, menuChatRow, out, chatRowActionID)
}

// find is the chat of id among those the list shows, a secret one too.
func (m *chatRowMenu) find(chats []model.Chat, id int64) (model.Chat, bool) {
	if !model.IsSecretDialog(id) {
		return chatByID(chats, id)
	}
	if d := m.secrets.dialog(id); d != nil {
		return d.Chat, true
	}
	return model.Chat{}, false
}

// dialog is the row of chat id, nil for none.
func (p *secretPage) dialog(id int64) *secretDialog {
	if p == nil || id == 0 {
		return nil
	}
	for _, d := range p.dialogs {
		if d.ID == id {
			return d
		}
	}
	return nil
}

// secretRemoval asks before the history of a secret chat is cleared or the
// chat deleted, and does what the menu of the list asks of one.
type secretRemoval struct {
	page       *secretPage
	invalidate func()
	avatar     avatarLayout
	toast      *toast

	modal           modal
	chat            model.Chat
	state           secretchat.Chat
	clear, busy     bool
	results         chan secretRemoved
	cancel, confirm surface
	loader          loadingIndicator
}

type secretRemoved struct {
	notice string // a key, of what was done
	err    error
}

func (d *secretRemoval) open(id int64, clear bool) {
	row := d.page.dialog(id)
	if row == nil || d.busy {
		return
	}
	d.chat, d.state, d.clear = row.Chat, row.state, clear
	d.modal.Open()
}

// pin pins or unpins chat id at once.
func (d *secretRemoval) pin(id int64, pin bool) {
	row := d.page.dialog(id)
	if row == nil || d.busy {
		return
	}
	action := secretchat.Unpin
	if pin {
		action = secretchat.Pin
	}
	store, peer := d.page.store, row.SecretPeer
	d.run("", func(ctx context.Context) error {
		_, err := store.SecretAction(ctx, action, id, peer)
		return err
	})
}

func (d *secretRemoval) remove() {
	store, id, peer, closed := d.page.store, d.chat.ID, d.chat.SecretPeer, d.state.State == secretchat.Closed
	if d.clear {
		d.run("removal.cleared", func(ctx context.Context) error {
			_, err := store.SecretMessages(ctx, id, secretchat.Operation{Kind: secretchat.ClearHistory})
			return err
		})
		return
	}
	d.run("removal.deleted", func(ctx context.Context) error {
		if !closed {
			// For both sides first. What is left is a row that says so.
			if _, err := store.SecretAction(ctx, secretchat.Discard, id, peer); err != nil {
				return err
			}
		}
		_, err := store.SecretAction(ctx, secretchat.Discard, id, peer)
		return err
	})
}

func (d *secretRemoval) run(notice string, do func(context.Context) error) {
	d.busy = true
	results, invalidate := make(chan secretRemoved, 1), d.invalidate
	d.results = results
	go func() {
		if invalidate != nil {
			defer invalidate()
		}
		defer crash.Recover("remove a secret chat", func(e *crash.Panic) { results <- secretRemoved{err: e} })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		results <- secretRemoved{notice: notice, err: do(ctx)}
	}()
}

// offline is whether what is asked waits for a connection: the other side is
// told that a chat closes, while the rest is done on this device first.
func (d *secretRemoval) offline() bool {
	return !d.clear && !d.page.online && d.state.State != secretchat.Closed
}

func (d *secretRemoval) update(gtx layout.Context, l localization.Catalog) {
	select {
	case r := <-d.results:
		d.busy, d.results = false, nil
		d.page.dirty = true
		switch {
		case r.err == nil:
			d.modal.Close()
			if r.notice != "" {
				d.toast.Show(l.T(r.notice))
			}
		case d.modal.Shown():
			d.modal.Toast(mediaErrorText(r.err))
		default:
			d.toast.Show(mediaErrorText(r.err))
		}
	default:
	}
	if !d.modal.Shown() {
		return
	}
	if !d.busy && !d.modal.closing {
		row := d.page.dialog(d.chat.ID)
		if row == nil {
			// Closed and gone meanwhile, or the storage is locked.
			d.modal.Hide()
			return
		}
		d.state = row.state
	}
	d.modal.Update(gtx, d.busy)
	if d.busy || d.modal.closing {
		return
	}
	switch {
	case d.cancel.Clicked(gtx):
		d.modal.Close()
	case d.confirm.Clicked(gtx) && !d.offline():
		d.remove()
	}
}

// secretDeleteKey names the deletion of a chat in state: an invitation is
// declined.
func secretDeleteKey(state secretchat.State) string {
	if state == secretchat.Invited {
		return "secret_chat.decline"
	}
	return "secret_chat.remove"
}

func (d *secretRemoval) texts() (title, question string) {
	switch {
	case d.clear:
		return "secret_chat.flush", "secret_chat.flush_hint"
	case d.state.State == secretchat.Invited:
		return secretDeleteKey(d.state.State), "secret_chat.decline_hint"
	case d.state.State == secretchat.Closed:
		return secretDeleteKey(d.state.State), "secret_chat.remove_hint"
	}
	return secretDeleteKey(d.state.State), "secret_chat.discard_hint"
}

func (d *secretRemoval) layout(gtx layout.Context, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	title, question := d.texts()
	d.modal.confirms(&d.confirm.click)
	d.modal.Layout(gtx, d.busy, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							draw := d.avatar
							if draw == nil {
								draw = avatar
							}
							gtx.Constraints.Min = image.Point{}
							// The picture is of who it is with: the chat has none.
							id, kind := recipientAvatar(d.chat)
							return draw(gtx, id, kind, secretview.Title(l, d.chat), 40)
						}),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return label(gtx, l.T(title), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
								}),
								layout.Rigid(func(gtx layout.Context) layout.Dimensions {
									return label(gtx, l.T("secret_chat.title")+" · "+secretview.Title(l, d.chat), token.TypestyleBodySmall, secretAccent(gtx), 1)
								}))
						}),
					)
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T(question), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
			}
			if d.offline() {
				children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("secret_chat.offline"), token.TypestyleBodyMedium, sc.Error.Color, 0)
				}))
			}
			children = append(children, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if d.busy {
					return d.loader.centered(gtx, l, 24)
				}
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.cancel, l.T("history.cancel")) }),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						content := sc.Error.Color
						if d.offline() {
							gtx, content = gtx.Disabled(), sc.Surface.OnColor.SetOpacity(.38)
						}
						text := l.T("delete.confirm")
						if !d.clear && d.state.State == secretchat.Invited {
							text = l.T("secret_chat.decline")
						}
						return textButtonColor(gtx, &d.confirm, text, content)
					}),
				)
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
}
