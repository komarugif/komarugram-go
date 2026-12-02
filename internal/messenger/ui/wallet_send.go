// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"strconv"
	"strings"

	"gio-mw/token"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type walletDemoSendDialog struct {
	modal                modal
	recipients           []model.WalletAddress
	choices              []surface
	recipient            model.WalletAddress
	amount               *textField
	nanograms            uint64
	review               bool
	errorKey             string
	next, confirm, close surface
	back                 surface
}

func walletCanSendDemo(account model.WalletAccount, private bool, sender model.WalletDemoSender) bool {
	return sender != nil && account.Account == model.WalletReady && walletCanReceive(account, private)
}

func (d *walletDemoSendDialog) open(recipients []model.WalletAddress) {
	d.recipients = recipients
	d.choices = make([]surface, len(recipients))
	d.amount = newTextField(0, "")
	d.amount.editor.MaxLen = 32
	d.modal.Open()
}

func (d *walletDemoSendDialog) dismiss() bool {
	if !d.modal.Shown() {
		return false
	}
	*d = walletDemoSendDialog{}
	return true
}

// update reports whether a transfer was recorded in the demo.
func (d *walletDemoSendDialog) update(gtx layout.Context, account model.WalletAccount, sender model.WalletDemoSender, l localization.Catalog) bool {
	d.modal.Update(gtx, false)
	if d.modal.closing || d.close.Clicked(gtx) {
		d.modal.Close()
		return false
	}
	if d.review {
		if d.back.Clicked(gtx) {
			d.review = false
			return false
		}
		if d.confirm.Clicked(gtx) {
			if sender.WalletSendDemo(d.recipient, d.nanograms) {
				d.dismiss()
				return true
			}
			d.review = false
			d.errorKey = "wallet.send_demo_failed"
		}
		return false
	}
	for i := range d.choices {
		if d.choices[i].Clicked(gtx) {
			d.recipient = d.recipients[i]
			d.errorKey = ""
		}
	}
	submitted := d.amount.Submitted(gtx)
	if !d.next.Clicked(gtx) && !submitted {
		return false
	}
	amount := walletSendNanograms(d.amount.Text())
	switch {
	case d.recipient.Address == "":
		d.errorKey = "wallet.send_choose_recipient"
	case amount == 0:
		d.errorKey = "wallet.send_invalid_amount"
	case amount > walletNano(account.Balance):
		d.errorKey = "wallet.send_insufficient"
	default:
		d.nanograms, d.review, d.errorKey = amount, true, ""
	}
	return false
}

func walletSendNanograms(value string) uint64 {
	whole, fraction, _ := strings.Cut(strings.ReplaceAll(strings.TrimSpace(value), ",", "."), ".")
	if len(fraction) > 9 || strings.IndexFunc(whole+fraction, func(r rune) bool { return r < '0' || r > '9' }) >= 0 {
		return 0
	}
	nanograms, err := strconv.ParseUint(whole+fraction+strings.Repeat("0", 9-len(fraction)), 10, 64)
	if err != nil {
		return 0
	}
	return nanograms
}

func (d *walletDemoSendDialog) layout(gtx layout.Context, l localization.Catalog, peer func(int64) (model.Chat, bool)) {
	if !d.modal.Shown() {
		return
	}
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("wallet.send_demo"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return navigationButton(gtx, &d.close, iconClear, l.T("viewer.close"))
						}),
					)
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if d.review {
						return d.layoutReview(gtx, l, peer)
					}
					return d.layoutForm(gtx, l, peer)
				}),
			)
		}, defaultCardPadding)
	})
	if !shown {
		*d = walletDemoSendDialog{}
	}
}

func (d *walletDemoSendDialog) layoutForm(gtx layout.Context, l localization.Catalog, peer func(int64) (model.Chat, bool)) layout.Dimensions {
	sc := scheme(gtx)
	rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return label(gtx, l.T("wallet.send_recipient"), token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
	})}
	for i, recipient := range d.recipients {
		title := walletSendRecipientName(recipient, peer)
		rows = append(rows, vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			colors := token.MatColorSet{Color: sc.SurfaceContainerHigh, OnColor: sc.Surface.OnColor}
			if recipient == d.recipient {
				colors = sc.PrimaryContainer
			}
			return captionButton(gtx, &d.choices[i], title, 0, colors, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, title, token.TypestyleLabelLarge, colors.OnColor, 1)
			})
		}))
	}
	rows = append(rows,
		vspace(16),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			invalid := d.errorKey == "wallet.send_invalid_amount" || d.errorKey == "wallet.send_insufficient"
			return d.amount.Layout(gtx, l.T("wallet.send_amount_input"), invalid)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.errorKey == "" {
				return layout.Dimensions{}
			}
			return layout.Inset{Top: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T(d.errorKey), token.TypestyleBodySmall, sc.Error.Color, 0)
			})
		}),
		vspace(16),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return filledButton(gtx, &d.next, l.T("wallet.send_review"))
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func (d *walletDemoSendDialog) layoutReview(gtx layout.Context, l localization.Catalog, peer func(int64) (model.Chat, bool)) layout.Dimensions {
	sc := scheme(gtx)
	whole, fraction := walletGrams(d.nanograms)
	name := walletSendRecipientName(d.recipient, peer)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, name, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layoutWalletAddress(gtx, d.recipient.Address, false, sc.Surface.OnColor)
		}),
		vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, whole+fraction+" GRAM", token.TypestyleHeadlineSmall, sc.Surface.OnColor, 1)
		}),
		vspace(16),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return filledButton(gtx, &d.confirm, l.T("wallet.send_demo_confirm"))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.back, l.T("settings.back"))
			})
		}),
	)
}

func walletSendRecipientName(recipient model.WalletAddress, peer func(int64) (model.Chat, bool)) string {
	if peer != nil {
		if chat, ok := peer(recipient.UserID); ok && chat.Title != "" {
			return chat.Title
		}
	}
	return recipient.Address
}
