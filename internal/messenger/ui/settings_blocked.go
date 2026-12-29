// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strconv"

	"gio-mw/token"
	"gio-mw/widget/scroll"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// blockedSettings is the row of the privacy settings that counts the blocked,
// and its dialog: Telegram Desktop's section of blocked users, with the list,
// a click on a row opening the chat, an Unblock button on each, and the choice
// of another user to block.
type blockedSettings struct {
	store      model.Blocker
	invalidate func()
	// set blocks or unblocks a user; busy tells whose request is on its way.
	set      func(chat model.Chat, blocked bool)
	busy     func(peer int64) bool
	openChat func(chat model.Chat)

	row        surface
	modal      modal
	list       scroll.List
	rows       map[int64]*blockedRow
	add, close surface
	retry      surface
	picker     *blockPicker
}

type blockedRow struct{ open, unblock surface }

// blockPicker chooses a user to block, of the chats and the contacts.
type blockPicker struct {
	chatPickerList
	modal    modal
	contacts []model.Chat
	load     <-chan privacyResult[[]model.Chat]
	stop     context.CancelFunc
	cancel   surface
}

// refresh loads the list again, as the settings open.
func (b *blockedSettings) refresh() { b.store.ReloadBlocked() }

func (b *blockedSettings) leave() {
	b.closePicker()
	b.modal.Hide()
}

func (b *blockedSettings) closePicker() {
	if b.picker != nil {
		b.picker.stop()
		b.picker = nil
	}
}

func (b *blockedSettings) open() {
	b.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	b.rows = map[int64]*blockedRow{}
	b.modal.Open()
}

// summary counts the blocked for the settings' row.
func (b *blockedSettings) summary(l localization.Catalog) string {
	list := b.store.BlockedPeers()
	switch {
	case !list.Loaded:
		return ""
	case len(list.Peers) == 0:
		return l.T("blocked.none")
	}
	return strconv.Itoa(len(list.Peers))
}

func (b *blockedSettings) openPicker(v *privacySettings) {
	p := &blockPicker{}
	p.reset()
	p.usernames = v.usernames
	p.load, p.stop = privacyRequest(b.invalidate, v.source.PrivacyContacts)
	p.modal.field = &p.search
	p.modal.Open()
	b.picker = p
}

// overlay draws the dialog, and the choice of a user over it.
func (b *blockedSettings) overlay(gtx layout.Context, v *privacySettings, l localization.Catalog) {
	if !b.modal.Shown() {
		return
	}
	list := b.store.BlockedPeers()
	if b.picker == nil && !b.modal.closing {
		b.update(gtx, v, list)
	}
	choosing := b.picker != nil
	b.modal.confirms(&b.close.click)
	b.modal.Layout(gtx, choosing, func(gtx layout.Context) layout.Dimensions {
		if choosing {
			gtx = gtx.Disabled()
		}
		gtx.Constraints = layout.Exact(image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(460)), max(0, min(gtx.Constraints.Max.Y-gtx.Dp(32), gtx.Dp(590)))))
		return b.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				privacyHeading(l.T("blocked.title")), vspace(8),
				privacyNote(l.T("blocked.about")), vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return textIconButton(gtx, &b.add, l.T("blocked.add"), scheme(gtx).Primary.Color, iconBlock)
				}),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return b.layoutList(gtx, v, list, l) }),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &b.close, l.T("editor.done"))
					})
				}),
			)
		}, defaultCardPadding)
	})
	if b.picker != nil && !b.layoutPicker(gtx, v, l) {
		b.closePicker()
		b.modal.focus = true
	}
}

func (b *blockedSettings) update(gtx layout.Context, v *privacySettings, list model.BlockedList) {
	switch {
	case b.close.Clicked(gtx):
		b.modal.Close()
	case b.add.Clicked(gtx):
		b.openPicker(v)
	case list.Failed && b.retry.Clicked(gtx):
		b.store.ReloadBlocked()
	}
	for _, p := range list.Peers {
		r := b.rows[p.Chat.ID]
		if r == nil {
			continue
		}
		if r.unblock.Clicked(gtx) {
			b.set(p.Chat, false)
		} else if r.open.Clicked(gtx) && b.openChat != nil {
			b.modal.Close()
			b.openChat(p.Chat)
		}
	}
}

func (b *blockedSettings) layoutList(gtx layout.Context, v *privacySettings, list model.BlockedList, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	switch {
	case list.Failed:
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return textButton(gtx, &b.retry, l.T("connection.retry"))
		})
	case !list.Loaded:
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("composer.loading"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
		})
	case len(list.Peers) == 0:
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, l.T("blocked.empty"), token.TypestyleTitleMedium, sc.Surface.OnColor, 0)
				}),
				vspace(4),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, l.T("blocked.empty_about"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}),
			)
		})
	}
	b.list.Layout(gtx, len(list.Peers), func(gtx layout.Context, i int) layout.Dimensions {
		return b.layoutRow(gtx, v, list.Peers[i], l)
	})
	return layout.Dimensions{Size: size}
}

// detail tells a blocked peer apart, as Telegram Desktop's list does: by the
// phone, the username, or what it is.
func (b *blockedSettings) detail(p model.BlockedPeer, l localization.Catalog) string {
	switch {
	case p.Chat.Kind == model.KindGroup || p.Chat.Kind == model.KindChannel:
		return l.T("blocked.group")
	case p.Phone != "":
		return p.Phone
	case p.Username != "":
		return "@" + p.Username
	case p.Chat.Kind == model.KindBot:
		return chatStatus(p.Chat, l)
	}
	return l.T("blocked.unknown_phone")
}

func (b *blockedSettings) layoutRow(gtx layout.Context, v *privacySettings, p model.BlockedPeer, l localization.Catalog) layout.Dimensions {
	r := b.rows[p.Chat.ID]
	if r == nil {
		r = new(blockedRow)
		b.rows[p.Chat.ID] = r
	}
	return personRow(gtx, l, p.Chat, b.detail(p, l), v.avatar, &r.open, func(button layout.Context) layout.Dimensions {
		if b.busy(p.Chat.ID) {
			button = button.Disabled()
		}
		return textButton(button, &r.unblock, l.T("blocked.unblock"))
	})
}

// personRow keeps the profile target separate from the actions beside it.
func personRow(gtx layout.Context, l localization.Catalog, chat model.Chat, detail string, drawAvatar avatarLayout, open *surface, buttons layout.Widget) layout.Dimensions {
	sc := scheme(gtx)
	title := l.ChatTitle(chat)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(pickerRowHeight))
	// The button is beside the row, not in it, which would take its clicks.
	macro := op.Record(gtx.Ops)
	button := gtx
	button.Constraints = layout.Constraints{Max: size}
	unblock := buttons(button)
	call := macro.Stop()
	row := image.Pt(max(size.X-unblock.Size.X-gtx.Dp(4), 0), size.Y)
	style := surfaceStyle{radius: gtx.Dp(10), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
	open.Layout(gtx, row, style, func(gtx layout.Context) layout.Dimensions {
		px, inset := gtx.Dp(40), gtx.Dp(6)
		offset(gtx, image.Pt(inset, (row.Y-px)/2), func(gtx layout.Context) layout.Dimensions {
			draw := drawAvatar
			if draw == nil {
				draw = avatar
			}
			return draw(gtx, chat.ID, chat.Kind, title, 40)
		})
		x := inset + px + gtx.Dp(12)
		text := gtx
		text.Constraints = layout.Constraints{Max: image.Pt(max(row.X-x-inset, 0), row.Y)}
		words := op.Record(gtx.Ops)
		dims := layout.Flex{Axis: layout.Vertical}.Layout(text,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, title, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if detail == "" {
					return layout.Dimensions{}
				}
				return label(gtx, detail, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
			}),
		)
		draw := words.Stop()
		offset(gtx, image.Pt(x, (row.Y-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			draw.Add(gtx.Ops)
			return dims
		})
		return layout.Dimensions{Size: row}
	})
	offset(gtx, image.Pt(size.X-unblock.Size.X, (size.Y-unblock.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return unblock
	})
	return layout.Dimensions{Size: size}
}

// targets are the users that can be blocked and are not: of the list of chats,
// then the contacts without a chat.
func (b *blockedSettings) targets(v *privacySettings) []model.Chat {
	var out []model.Chat
	known := map[int64]bool{}
	for _, chats := range [][]model.Chat{v.dialogs(), b.picker.contacts} {
		for _, c := range chats {
			if known[c.ID] || c.Kind != model.KindUser && c.Kind != model.KindBot {
				continue
			}
			known[c.ID] = true
			if r := b.store.BlockRights(c.ID); r.Can && !r.Blocked {
				out = append(out, c)
			}
		}
	}
	return out
}

func (b *blockedSettings) layoutPicker(gtx layout.Context, v *privacySettings, l localization.Catalog) bool {
	p := b.picker
	select {
	case result := <-p.load:
		p.load = nil
		if result.err != nil {
			p.modal.Toast(l.T("privacy.rules.contacts_failed"))
		} else {
			p.contacts = result.value
		}
	default:
	}
	targets := p.targets(gtx, b.targets(v), nil, l)
	if !p.modal.closing {
		if c, ok := p.clicked(gtx, targets); ok {
			b.set(c, true)
			p.modal.Close()
		} else if p.cancel.Clicked(gtx) {
			p.modal.Close()
		}
	}
	return p.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(430)), max(0, min(gtx.Constraints.Max.Y-gtx.Dp(32), gtx.Dp(560)))))
		return p.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				privacyHeading(l.T("blocked.add_title")), vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.searchField(gtx, l) }), vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return p.layoutRows(gtx, l, targets, v.avatar)
				}), vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &p.cancel, l.T("account.cancel"))
					})
				}),
			)
		}, defaultCardPadding)
	})
}
