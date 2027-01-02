// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"strings"
	"time"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/unit"

	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// usernameLinking chooses what a collectible username leads to, over its card,
// as Telegram Desktop's "Link Username to": the account's profile, a public
// channel or group of its, or a bot, then a question of what the name leaves.
// It makes no payments: of the bots, it offers only those Telegram takes
// without one, and the wallet, which takes a transfer to the name's contract,
// not at all.
type usernameLinking struct {
	modal modal
	picks chatPickerList
	// targets are the chats to choose from, the account first; nil while
	// they are asked for.
	targets []model.UsernameTarget
	// paid is set when there are bots the name may not lead to yet.
	paid    bool
	failure error
	loads   <-chan privacyResult[[]model.UsernameTarget]
	// to is the chat to agree to, nil while it is chosen.
	to   *model.Chat
	done <-chan privacyResult[struct{}]

	close, retry, accept, cancel surface
	loader                       loadingIndicator
}

// linkTimeout bounds how long linking a name waits for Telegram: it goes on
// without the dialog.
const linkTimeout = 30 * time.Second

func (k *usernameLinking) open(d *collectibleDialog) {
	*k = usernameLinking{}
	k.picks.reset()
	k.modal.back = func() bool {
		if k.to == nil {
			return false
		}
		k.to = nil
		return true
	}
	k.modal.Open()
	k.load(d)
}

func (k *usernameLinking) load(d *collectibleDialog) {
	k.failure = nil
	// Without its cancel: the time limit ends one left behind.
	k.loads, _ = privacyRequest(d.host.invalidate, d.host.linker.UsernameTargets)
}

// linkedName is how the chat a name leads to is told of.
func linkedName(c model.Chat, h collectibleHost, l localization.Catalog) string {
	if h.store != nil && c.ID == h.store.Me().ID {
		return l.T("info.name_profile")
	}
	return l.ChatTitle(c)
}

// take takes what came for the dialog.
func (k *usernameLinking) take(d *collectibleDialog, l localization.Catalog) {
	select {
	case r := <-k.loads:
		k.loads, k.failure = nil, r.err
		if r.err != nil {
			break
		}
		k.targets, k.paid = []model.UsernameTarget{}, false
		if d.host.store != nil {
			me := d.host.store.Me()
			k.targets = append(k.targets, model.UsernameTarget{Chat: ownChat(me), Username: me.Username})
		}
		for _, section := range []model.ChatKind{model.KindChannel, model.KindGroup, model.KindBot} {
			for _, t := range r.value {
				if t.Chat.Kind != section {
					continue
				}
				if section == model.KindBot && !d.info.BotsAllowed {
					k.paid = true
					continue
				}
				k.targets = append(k.targets, t)
			}
		}
	default:
	}
	select {
	case r := <-k.done:
		k.done = nil
		if r.err != nil {
			k.to = nil
			k.modal.Toast(linkErrorText(r.err, l))
			break
		}
		to := *k.to
		d.info.LinkedTo = &to
		k.modal.Close()
		d.modal.Toast(l.Format("info.name_linked_done", map[string]string{"username": "@" + d.name, "name": linkedName(to, d.host, l)}))
		if d.host.changed != nil {
			d.host.changed()
		}
	default:
	}
}

func (k *usernameLinking) update(gtx layout.Context, d *collectibleDialog, l localization.Catalog) {
	k.take(d, l)
	busy := k.done != nil
	k.modal.Update(gtx, busy)
	if busy || k.modal.closing {
		return
	}
	if k.close.Clicked(gtx) {
		k.modal.Close()
		return
	}
	if k.retry.Clicked(gtx) && k.failure != nil {
		k.load(d)
	}
	if k.to == nil {
		for _, t := range k.targets {
			r := k.picks.rows[t.Chat.ID]
			if r != nil && r.Clicked(gtx) && !k.current(d, t.Chat) {
				to := t.Chat
				k.to = &to
			}
		}
		return
	}
	if k.cancel.Clicked(gtx) {
		k.to = nil
		return
	}
	if k.accept.Clicked(gtx) {
		linker, name, to := d.host.linker, d.name, k.to.ID
		ctx, cancel := context.WithTimeout(context.Background(), linkTimeout)
		k.done = runPrivacyRequest(ctx, cancel, d.host.invalidate, func(ctx context.Context) (struct{}, error) {
			return struct{}{}, linker.LinkUsername(ctx, name, to)
		})
	}
}

// current tells whether the name leads to c already.
func (k *usernameLinking) current(d *collectibleDialog, c model.Chat) bool {
	return d.info.LinkedTo != nil && d.info.LinkedTo.ID == c.ID
}

func (k *usernameLinking) layout(gtx layout.Context, d *collectibleDialog, l localization.Catalog) {
	if !k.modal.Shown() {
		return
	}
	busy := k.done != nil
	k.modal.confirms(&k.accept.click)
	k.modal.Layout(gtx, busy, func(gtx layout.Context) layout.Dimensions {
		if busy {
			gtx = gtx.Disabled()
		}
		gtx.Constraints = layout.Constraints{Max: image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(400)), min(gtx.Constraints.Max.Y, gtx.Dp(560)))}
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return k.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			if k.to != nil {
				return layout.Inset{Left: 24, Right: 24, Top: 24, Bottom: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return k.layoutQuestion(gtx, d, l, busy)
				})
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return giftSendHead(gtx, l.T("info.name_link_to"), &k.close, l)
				}),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return layout.Inset{Left: 14, Right: 14, Bottom: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return k.layoutTargets(gtx, d, l)
					})
				}),
			)
		}, 0)
	})
}

// layoutTargets draws the chats to choose from under the names of their kinds.
func (k *usernameLinking) layoutTargets(gtx layout.Context, d *collectibleDialog, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	if k.failure != nil {
		return walletRetry(gtx, &k.retry, mediaErrorText(k.failure), l.T("connection.retry"))
	}
	if k.targets == nil {
		return layout.Inset{Top: 16, Bottom: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return k.loader.sized(gtx, l, 32) })
		})
	}
	heads := map[model.ChatKind]string{model.KindChannel: "folders.channels", model.KindGroup: "folders.groups", model.KindBot: "folders.bots"}
	note := func(gtx layout.Context, text string, style token.Typestyle, color token.MatColor) layout.Dimensions {
		return layout.Inset{Left: 10, Right: 10, Top: 12, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, style, color, 0)
		})
	}
	return k.picks.list.Layout(gtx, len(k.targets)+1, func(gtx layout.Context, i int) layout.Dimensions {
		if i == len(k.targets) {
			if !k.paid {
				return layout.Dimensions{}
			}
			return note(gtx, l.T("info.name_bots_paid"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor)
		}
		t := k.targets[i]
		title := linkedName(t.Chat, d.host, l)
		var about []string
		current := k.current(d, t.Chat)
		if current {
			about = append(about, l.T("info.name_current"))
		}
		if t.Username != "" {
			about = append(about, "@"+t.Username)
		}
		row := func(gtx layout.Context) layout.Dimensions {
			return k.picks.row(gtx, t.Chat, title, strings.Join(about, " · "), d.host.avatar, current, false)
		}
		head := heads[t.Chat.Kind]
		if head == "" || i > 0 && k.targets[i-1].Chat.Kind == t.Chat.Kind {
			return row(gtx)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return note(gtx, l.T(head), token.TypestyleLabelLarge, sc.Primary.Color)
			}),
			layout.Rigid(row),
		)
	})
}

// layoutQuestion asks whether the name is to lead to the chat chosen, and
// tells what it leaves.
func (k *usernameLinking) layoutQuestion(gtx layout.Context, d *collectibleDialog, l localization.Catalog, busy bool) layout.Dimensions {
	sc := scheme(gtx)
	key := "info.name_relink_none"
	values := map[string]string{"username": "@" + d.name, "name": linkedName(*k.to, d.host, l)}
	from := d.info.LinkedTo
	if from != nil {
		values["from"] = linkedName(*from, d.host, l)
	}
	switch {
	case from != nil && d.info.LinkedToWallet:
		key = "info.name_relink_both"
	case from != nil:
		key = "info.name_relink_peer"
	case d.info.LinkedToWallet:
		key = "info.name_relink_wallet"
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return k.layoutPictures(gtx, d) }),
		vspace(16),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("info.name_relink"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.Format(key, values), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
		}),
		vspace(16),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return buttonRow(gtx, func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &k.cancel, l.T("account.cancel"))
			}, func(gtx layout.Context) layout.Dimensions {
				if busy {
					return k.loader.sized(gtx, l, 32)
				}
				return textButton(gtx, &k.accept, l.T("info.name_relink_proceed"))
			})
		}),
	)
}

// layoutPictures draws the name, in its colors, on its way to the chat.
func (k *usernameLinking) layoutPictures(gtx layout.Context, d *collectibleDialog) layout.Dimensions {
	const side = unit.Dp(56)
	px := gtx.Dp(side)
	gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
	return layout.Flex{Spacing: layout.SpaceSides, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			size := image.Pt(px, px)
			colors := newCollectibleBackground(d.info.Backdrop).colors
			fillRounded(gtx, token.NewMatColorFromHexRGB(colors.EdgeColor), size, px/2)
			gtx.Constraints = layout.Exact(size)
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, "@", token.TypestyleHeadlineMedium, white, 1)
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			icon := gtx.Dp(24)
			return layout.Inset{Left: 14, Right: 14}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions {
					return iconAhead(gtx, scheme(gtx).SurfaceVariant.OnColor)
				})
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return d.host.avatar(gtx, k.to.ID, k.to.Kind, k.to.Title, side)
		}),
	)
}

// linkErrorText words why a name was not linked.
func linkErrorText(err error, l localization.Catalog) string {
	switch {
	case errors.Is(err, model.ErrUsernameNotOwned):
		return l.T("info.name_not_owned")
	case errors.Is(err, model.ErrUsernameNoWallet):
		return l.T("wallet.unavailable")
	case errors.Is(err, model.ErrUsernameFee):
		return l.T("info.name_fee")
	}
	if _, flood := tgerr.AsFloodWait(err); flood || errors.Is(err, model.ErrUsernamesTooMany) {
		return linksErrorText(err, l)
	}
	return mediaErrorText(err)
}

// openLinked opens the info of the chat a collectible username leads to, in
// place of the info from that had the name's card, with a step back to it; of
// the wallet's card, which has none, when from is nil.
func (a *App) openLinked(from *chatInfo, to model.Chat) {
	defer a.window.Invalidate()
	if a.info == nil {
		return
	}
	if me := a.store.Me(); to.ID == me.ID {
		a.info.Close()
		if a.wallet != nil {
			a.wallet.dismissOverlays()
		}
		if a.section.kind != sectionProfile {
			a.section = section{kind: sectionProfile}
			a.profile.open(me)
		}
		return
	}
	open := func() {
		if to.ID == a.selected {
			a.info.Open(to)
			return
		}
		a.info.OpenOver(to, func() { a.openFromHere(chatPick{ID: to.ID, Chat: &to}) })
	}
	if from != nil {
		from.closeCollectible()
	}
	if a.wallet != nil {
		a.wallet.dismissName()
	}
	if from == a.info {
		a.info.openStep(from.step(), open)
		return
	}
	open()
}
