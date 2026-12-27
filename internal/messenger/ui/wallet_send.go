// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"strconv"
	"strings"

	"gio-mw/token"

	"gioui.org/io/key"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type walletSendDialog struct {
	modal                modal
	recipients           []model.WalletAddress
	choices              []surface
	recipient            model.WalletAddress
	amount, address      *textField
	nanograms            uint64
	estimate             model.WalletFeeEstimate
	estimateReply        <-chan model.WalletFeeEstimate
	review               bool
	errorKey             string
	next, confirm, close surface
	back, retryEstimate  surface
}

func walletCanSendDemo(account model.WalletAccount, private bool, sender model.WalletDemoSender) bool {
	return sender != nil && account.Account == model.WalletReady && walletCanReceive(account, private)
}

func walletCanSendMainnet(account model.WalletAccount, private bool, sender model.WalletAddressSender) bool {
	return sender != nil && account.Account == model.WalletReady && walletCanReceive(account, private) &&
		account.Status != model.WalletFrozen && walletNano(account.Balance) > 0 &&
		model.WalletMainnetAddress(account.Address) != "" && sender.WalletAddressAvailable()
}

func walletCanSendTestnet(account model.WalletAccount, private bool, sender model.WalletTestnetSender) bool {
	if sender == nil || account.Account != model.WalletReady || !walletCanReceive(account, private) ||
		(account.Status != model.WalletActive && account.Status != model.WalletUninit) || walletNano(account.Balance) <= 1 {
		return false
	}
	state := sender.WalletTransfer()
	return !state.Busy && !state.NeedsCheck()
}

func (d *walletSendDialog) open(recipients []model.WalletAddress) {
	d.recipients = recipients
	d.choices = make([]surface, len(recipients))
	d.amount = newNumberField("", key.HintNumeric)
	d.amount.editor.MaxLen = 32
	d.modal.Open()
}

func (d *walletSendDialog) openTestnet() {
	d.address = newTextField(0, "")
	d.address.editor.MaxLen = 128
	d.modal.field = &d.address.editor
	d.open(nil)
}

func (d *walletSendDialog) dismiss() bool {
	if !d.modal.Shown() {
		return false
	}
	*d = walletSendDialog{}
	return true
}

// update reports that confirmation started a testnet send or recorded a demo transfer.
func (d *walletSendDialog) update(gtx layout.Context, account model.WalletAccount, demo model.WalletDemoSender, testnet model.WalletTestnetSender) bool {
	d.modal.Update(gtx, false)
	if d.modal.closing || d.close.Clicked(gtx) {
		d.modal.Close()
		return false
	}
	if d.review {
		if d.back.Clicked(gtx) {
			d.review = false
			d.estimateReply = nil
			if d.address != nil {
				d.modal.field, d.modal.focus = &d.address.editor, true
			}
			return false
		}
		select {
		case d.estimate = <-d.estimateReply:
			d.estimateReply = nil
		default:
		}
		if d.retryEstimate.Clicked(gtx) && d.estimate.Err != nil {
			d.requestEstimate(testnet)
		}
		if d.confirm.Clicked(gtx) && (d.address == nil || d.estimate.Total != 0 && d.estimate.Err == nil) {
			accepted := false
			if d.address != nil {
				accepted = testnet.WalletSendTestnet(d.recipient.Address, d.nanograms)
				d.errorKey = "wallet.send_testnet_unavailable"
			} else {
				accepted = demo.WalletSendDemo(d.recipient, d.nanograms)
				d.errorKey = "wallet.send_demo_failed"
			}
			if accepted {
				d.dismiss()
				return true
			}
			d.review = false
			if d.address != nil {
				d.modal.field, d.modal.focus = &d.address.editor, true
			}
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
	if d.address != nil {
		submitted = d.address.Submitted(gtx) || submitted
	}
	if !d.next.Clicked(gtx) && !submitted {
		return false
	}
	amount := walletSendNanograms(d.amount.Text())
	if d.address != nil {
		d.recipient.Address = model.WalletTestnetAddress(d.address.Text())
		_, destination := model.WalletAddressForms(d.recipient.Address)
		_, source := model.WalletAddressForms(account.Address)
		if destination == "" || destination == source {
			d.errorKey = "wallet.send_testnet_invalid_address"
			return false
		}
	}
	switch {
	case d.recipient.Address == "":
		d.errorKey = "wallet.send_choose_recipient"
	case amount == 0:
		d.errorKey = "wallet.send_invalid_amount"
	case amount > walletNano(account.Balance):
		d.errorKey = "wallet.send_insufficient"
	case d.address != nil && amount == walletNano(account.Balance):
		d.errorKey = "wallet.send_testnet_reserve"
	default:
		d.nanograms, d.review, d.errorKey = amount, true, ""
		if d.address != nil {
			d.modal.field, d.modal.focus = nil, true
			d.requestEstimate(testnet)
		}
	}
	return false
}

func (d *walletSendDialog) requestEstimate(testnet model.WalletTestnetSender) {
	d.estimate = model.WalletFeeEstimate{}
	d.estimateReply = testnet.WalletEstimateTestnet(d.recipient.Address, d.nanograms)
	if d.estimateReply == nil {
		d.estimate.Err = errors.New("wallet: fee estimate unavailable")
	}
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

func (d *walletSendDialog) layout(gtx layout.Context, l localization.Catalog, peer func(int64) (model.Chat, bool)) {
	if !d.modal.Shown() {
		return
	}
	d.modal.confirmsPayment(&d.confirm.click, &d.next.click, &d.retryEstimate.click)
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			title := "wallet.send_demo"
			if d.address != nil {
				title = "wallet.send_testnet"
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T(title), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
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
		*d = walletSendDialog{}
	}
}

func (d *walletSendDialog) layoutForm(gtx layout.Context, l localization.Catalog, peer func(int64) (model.Chat, bool)) layout.Dimensions {
	sc := scheme(gtx)
	rows := []layout.FlexChild{}
	if d.address != nil {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return d.address.Layout(gtx, l.T("wallet.send_testnet_address"), d.errorKey == "wallet.send_testnet_invalid_address")
		}))
	} else {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("wallet.send_recipient"), token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
		}))
	}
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
			invalid := d.errorKey == "wallet.send_invalid_amount" || d.errorKey == "wallet.send_insufficient" ||
				d.errorKey == "wallet.send_testnet_reserve"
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

func (d *walletSendDialog) layoutReview(gtx layout.Context, l localization.Catalog, peer func(int64) (model.Chat, bool)) layout.Dimensions {
	sc := scheme(gtx)
	whole, fraction := walletGrams(d.nanograms)
	name := walletSendRecipientName(d.recipient, peer)
	confirm := "wallet.send_demo_confirm"
	if d.address != nil {
		name = l.T("wallet.send_recipient")
		confirm = "wallet.send_testnet_confirm"
	}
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
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.address == nil {
				return layout.Dimensions{}
			}
			return d.layoutEstimate(gtx, l)
		}),
		vspace(16),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.address != nil && (d.estimate.Total == 0 || d.estimate.Err != nil) {
				if d.estimate.Err != nil && !errors.Is(d.estimate.Err, model.ErrWalletInsufficientFunds) {
					return filledButton(gtx, &d.retryEstimate, l.T("connection.retry"))
				}
				return layout.Dimensions{}
			}
			return filledButton(gtx, &d.confirm, l.T(confirm))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, &d.back, l.T("settings.back"))
			})
		}),
	)
}

func (d *walletSendDialog) layoutEstimate(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		switch {
		case errors.Is(d.estimate.Err, model.ErrWalletInsufficientFunds):
			return label(gtx, l.T("wallet.send_testnet_estimate_insufficient"), token.TypestyleBodyMedium, sc.Error.Color, 0)
		case d.estimate.Err != nil:
			return label(gtx, l.T("wallet.send_testnet_estimate_failed"), token.TypestyleBodyMedium, sc.Error.Color, 0)
		case d.estimate.Total == 0:
			return label(gtx, l.T("wallet.send_testnet_estimating"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				whole, fraction := walletGrams(d.estimate.Fee)
				text := l.Format("wallet.send_testnet_estimated_fee", map[string]string{"value": whole + fraction + " GRAM"})
				return label(gtx, text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
			}),
			vspace(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				whole, fraction := walletGrams(d.estimate.Total)
				text := l.Format("wallet.send_testnet_estimated_total", map[string]string{"value": whole + fraction + " GRAM"})
				return label(gtx, text, token.TypestyleTitleSmall, sc.Surface.OnColor, 0)
			}),
		)
	})
}

func walletSendRecipientName(recipient model.WalletAddress, peer func(int64) (model.Chat, bool)) string {
	if peer != nil {
		if chat, ok := peer(recipient.UserID); ok && chat.Title != "" {
			return chat.Title
		}
	}
	return recipient.Address
}
