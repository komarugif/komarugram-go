// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"time"

	"gio-mw/token"

	"gioui.org/io/key"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

const attachGram = 3

var attachActionID = [...]string{"photo", "file", "tasks", "wallet"}

type chatWalletStage uint8

const (
	chatWalletLoading chatWalletStage = iota
	chatWalletAmount
	chatWalletEstimating
	chatWalletReview
	chatWalletSending
	chatWalletPassword
)

type chatWalletReply struct {
	target  model.WalletChatTarget
	quote   model.WalletChatQuote
	outcome model.WalletTransferPhase
	err     error
}

type chatWalletDialog struct {
	modal
	title                                      string
	stage                                      chatWalletStage
	target                                     model.WalletChatTarget
	quote                                      model.WalletChatQuote
	address, amount, password                  *textField
	err                                        string
	job                                        <-chan chatWalletReply
	ctx                                        context.Context
	cancel                                     context.CancelFunc
	invalidate                                 func()
	recipient                                  func(context.Context) (model.WalletChatTarget, error)
	estimate                                   func(context.Context, string, uint64) (model.WalletChatQuote, error)
	submitTransfer                             func(context.Context, model.WalletChatQuote, []byte) (model.WalletTransferPhase, error)
	submit, approve, unlock, back, closeButton surface
}

func (c *messageComposer) walletSender(chat int64) model.WalletChatSender {
	if !c.walletInUserChat {
		return nil
	}
	source, ok := c.source.(model.WalletChatSender)
	rights := c.permissions(chat)
	if !ok || !rights.Allows(model.SendText) || !rights.Any(model.SendAttachments) || !source.WalletChatAvailable(chat) {
		return nil
	}
	return source
}

func (d *chatWalletDialog) close() {
	if d.cancel != nil {
		d.cancel()
	}
	if d.password != nil {
		d.password.Clear()
	}
	d.modal.Close()
}

func (d *chatWalletDialog) open(c *messageComposer, source model.WalletChatSender, chat int64, title string) {
	d.openChat(c.ctx, c.invalidate, source, chat, title)
}

// openChat opens the transfer to the wallet of the chat's user: the way
// the composer's "Send Grams" does, and the profile's card view too.
func (d *chatWalletDialog) openChat(ctx context.Context, invalidate func(), source model.WalletChatSender, chat int64, title string) {
	d.openTransfer(ctx, invalidate, title)
	d.recipient = func(ctx context.Context) (model.WalletChatTarget, error) {
		return source.WalletChatRecipient(ctx, chat)
	}
	d.estimate = func(ctx context.Context, _ string, amount uint64) (model.WalletChatQuote, error) {
		return source.WalletQuoteChatTransfer(ctx, chat, amount)
	}
	d.submitTransfer = source.WalletSendChatTransfer
	d.load()
}

func (d *chatWalletDialog) openAddress(source model.WalletAddressSender, invalidate func(), account model.WalletAccount) {
	d.openTransfer(context.Background(), invalidate, "")
	d.address = newTextField(0, "")
	d.address.editor.MaxLen = 128
	d.stage, d.modal.field = chatWalletAmount, &d.address.editor
	d.target.Sender = model.WalletMainnetAddress(account.Address)
	d.estimate = source.WalletQuoteAddressTransfer
	d.submitTransfer = source.WalletSendAddressTransfer
}

func (d *chatWalletDialog) openTransfer(ctx context.Context, invalidate func(), title string) {
	d.close()
	d.ctx, d.invalidate, d.title = ctx, invalidate, title
	d.amount = newNumberField("", key.HintNumeric)
	d.amount.editor.MaxLen = 32
	d.modal.Open()
}

func (d *chatWalletDialog) load() {
	recipient := d.recipient
	d.start(chatWalletLoading, nil, func(ctx context.Context) chatWalletReply {
		target, err := recipient(ctx)
		return chatWalletReply{target: target, err: err}
	})
}

func (d *chatWalletDialog) start(stage chatWalletStage, secret []byte, run func(context.Context) chatWalletReply) {
	ctx, cancel := context.WithTimeout(d.ctx, time.Minute)
	ch := make(chan chatWalletReply, 1)
	d.job, d.cancel, d.stage, d.err = ch, cancel, stage, ""
	d.modal.field, d.modal.focus = nil, true
	invalidate := d.invalidate
	go func() {
		defer crash.Recover("wallet transfer", func(p *crash.Panic) {
			ch <- chatWalletReply{err: p}
			if invalidate != nil {
				invalidate()
			}
		})
		defer clear(secret)
		defer cancel()
		if invalidate != nil {
			defer invalidate()
		}
		ch <- run(ctx)
	}()
}

func (d *chatWalletDialog) send(secret []byte) {
	quote, submit := d.quote, d.submitTransfer
	d.start(chatWalletSending, secret, func(ctx context.Context) chatWalletReply {
		outcome, err := submit(ctx, quote, secret)
		return chatWalletReply{outcome: outcome, err: err}
	})
}

// update returns the toast key after submission.
func (d *chatWalletDialog) update(gtx layout.Context, available bool) string {
	d.modal.Update(gtx, d.stage == chatWalletSending)
	if !available && d.stage != chatWalletSending {
		d.close()
		return ""
	}
	if d.stage != chatWalletSending && (d.modal.closing || d.closeButton.Clicked(gtx)) {
		d.close()
		return ""
	}
	select {
	case result := <-d.job:
		d.job, d.cancel = nil, nil
		if d.stage == chatWalletSending && result.err == nil {
			key := "wallet.chat_submitted"
			if result.outcome == model.WalletTransferUnknown {
				key = "wallet.chat_unknown"
				if d.address != nil {
					key = "wallet.send_address_unknown"
				}
			} else if result.outcome == model.WalletTransferSponsored {
				key = "wallet.gasless_submitted"
			} else if d.quote.Gasless {
				key = "wallet.gasless_paid_fallback"
			}
			d.close()
			return key
		}
		d.apply(result)
		return ""
	default:
	}
	if d.job != nil {
		return ""
	}
	if d.back.Clicked(gtx) {
		if d.password != nil {
			d.password.Clear()
			d.password = nil
		}
		d.stage, d.err = chatWalletAmount, ""
		d.modal.field, d.modal.focus = &d.amount.editor, true
		return ""
	}
	clicked := d.submit.Clicked(gtx)
	switch d.stage {
	case chatWalletLoading:
		if clicked {
			d.load()
		}
	case chatWalletAmount:
		entered := d.amount.Submitted(gtx)
		address := ""
		if d.address != nil {
			entered = d.address.Submitted(gtx) || entered
			address = d.address.Text()
		}
		if clicked || entered {
			amount := walletSendNanograms(d.amount.Text())
			switch {
			case amount == 0:
				d.err = "wallet.send_invalid_amount"
			case amount < d.target.Minimum:
				d.err = "wallet.chat_minimum"
			case d.address == nil && amount > d.target.Balance:
				d.err = "wallet.send_testnet_estimate_insufficient"
			default:
				estimate := d.estimate
				d.approve = surface{}
				d.start(chatWalletEstimating, nil, func(ctx context.Context) chatWalletReply {
					quote, err := estimate(ctx, address, amount)
					return chatWalletReply{quote: quote, err: err}
				})
			}
		}
	case chatWalletReview:
		if d.approve.Clicked(gtx) {
			d.send(nil)
		}
	case chatWalletPassword:
		entered := d.password.Submitted(gtx)
		if (d.unlock.Clicked(gtx) || entered) && d.password.editor.Len() > 0 {
			var password bytes.Buffer
			password.Grow(d.password.editor.Len())
			_, _ = d.password.editor.WriteTo(&password)
			d.password.Clear()
			d.password = nil
			d.send(password.Bytes())
		}
	}
	return ""
}

func (d *chatWalletDialog) apply(result chatWalletReply) {
	if result.err == nil {
		switch d.stage {
		case chatWalletLoading:
			d.target, d.stage = result.target, chatWalletAmount
			d.modal.field, d.modal.focus = &d.amount.editor, true
		case chatWalletEstimating:
			d.target, d.quote, d.stage = result.quote.Target, result.quote, chatWalletReview
		}
		return
	}
	if errors.Is(result.err, model.ErrWalletPhrasePassword) || errors.Is(result.err, model.ErrWalletPhrasePasswordInvalid) {
		d.stage = chatWalletPassword
		d.unlock = surface{}
		d.password = newTextField('•', "")
		d.modal.field, d.modal.focus = &d.password.editor, true
		if errors.Is(result.err, model.ErrWalletPhrasePasswordInvalid) {
			d.err = "wallet.chat_password_invalid"
		}
		return
	}
	d.err = "wallet.chat_failed"
	switch {
	case errors.Is(result.err, model.ErrWalletChatUnavailable):
		d.err = "wallet.chat_unavailable"
		if d.address != nil {
			d.err = "wallet.unavailable"
		}
	case errors.Is(result.err, model.ErrWalletChatRecipient):
		d.err = "wallet.chat_recipient_unavailable"
	case errors.Is(result.err, model.ErrWalletAddressRecipient):
		d.err = "wallet.send_invalid_address"
	case errors.Is(result.err, model.ErrWalletChatBackup):
		d.err = "wallet.chat_backup"
	case errors.Is(result.err, model.ErrWalletChatPending):
		d.err = "wallet.chat_pending"
	case errors.Is(result.err, model.ErrWalletNotKept):
		d.err = "wallet.chat_not_kept"
	case errors.Is(result.err, model.ErrWalletChatQuote):
		d.err = "wallet.chat_quote_expired"
	case errors.Is(result.err, model.ErrWalletGaslessChanged):
		d.err = "wallet.gasless_changed"
	case errors.Is(result.err, model.ErrWalletInsufficientFunds):
		d.err = "wallet.send_testnet_estimate_insufficient"
	case errors.Is(result.err, model.ErrWalletMinimumTransfer):
		d.target.Minimum = result.quote.Target.Minimum
		d.err = "wallet.chat_minimum"
	case d.stage == chatWalletEstimating:
		d.err = "wallet.send_testnet_estimate_failed"
	}
	if d.stage != chatWalletLoading {
		d.stage = chatWalletAmount
		d.modal.field, d.modal.focus = &d.amount.editor, true
		if d.address != nil && d.err == "wallet.send_invalid_address" {
			d.modal.field = &d.address.editor
		}
	}
}

func (d *chatWalletDialog) layout(gtx layout.Context, l localization.Catalog) {
	d.modal.confirmsPayment(&d.submit.click, &d.approve.click, &d.unlock.click)
	shown := d.modal.Layout(gtx, d.stage == chatWalletSending, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			rows := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("wallet.send"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if d.stage == chatWalletSending {
								return layout.Dimensions{}
							}
							return navigationButton(gtx, &d.closeButton, iconClear, l.T("viewer.close"))
						}),
					)
				}),
				vspace(10),
			}
			add := func(value string, style token.Typestyle) {
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, value, style, sc.Surface.OnColor, 2)
				}))
			}
			if d.title != "" {
				add(d.title, token.TypestyleTitleMedium)
			}
			var action string
			button := &d.submit
			switch d.stage {
			case chatWalletLoading:
				if d.job != nil {
					add(l.T("wallet.chat_loading"), token.TypestyleBodyMedium)
				} else {
					action = "connection.retry"
				}
			case chatWalletAmount:
				if d.address != nil {
					rows = append(rows, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return d.address.Layout(gtx, l.T("wallet.send_address"), d.err == "wallet.send_invalid_address")
					}))
				}
				rows = append(rows, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return d.amount.Layout(gtx, l.T("wallet.send_amount_input"), d.err != "" && d.err != "wallet.send_invalid_address")
				}))
				action = "wallet.send_review"
			case chatWalletEstimating:
				add(l.T("wallet.send_testnet_estimating"), token.TypestyleBodyMedium)
			case chatWalletReview:
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutWalletAddress(gtx, d.target.Recipient, false, sc.Surface.OnColor)
				}), vspace(8))
				add(chatWalletGrams(d.quote.Amount), token.TypestyleHeadlineSmall)
				if d.quote.Gasless {
					add(l.T("wallet.gasless_fee"), token.TypestyleBodyMedium)
				} else {
					add(l.Format("wallet.send_testnet_estimated_fee", map[string]string{"value": chatWalletGrams(d.quote.Fee)}), token.TypestyleBodyMedium)
				}
				add(l.Format("wallet.send_testnet_estimated_total", map[string]string{"value": chatWalletGrams(d.quote.Total)}), token.TypestyleTitleSmall)
				if d.quote.Gasless {
					fallback := l.T("wallet.gasless_fallback")
					if d.quote.FallbackFee != 0 {
						fallback = l.Format("wallet.gasless_fallback_fee", map[string]string{"value": chatWalletGrams(d.quote.FallbackFee)})
					}
					rows = append(rows, vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, fallback, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
					}))
				}
				action = "wallet.chat_confirm"
				button = &d.approve
			case chatWalletSending:
				add(l.T("wallet.send_testnet_sending"), token.TypestyleBodyMedium)
			case chatWalletPassword:
				add(l.T("wallet.chat_password_note"), token.TypestyleBodyMedium)
				rows = append(rows, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return d.password.Layout(gtx, l.T("wallet.chat_password"), d.err != "")
				}))
				action = "wallet.chat_confirm"
				button = &d.unlock
			}
			if d.err != "" {
				message := l.T(d.err)
				if d.err == "wallet.chat_minimum" {
					message = l.Format(d.err, map[string]string{"amount": chatWalletGrams(d.target.Minimum)})
				}
				rows = append(rows, vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, message, token.TypestyleBodySmall, sc.Error.Color, 0)
				}))
			}
			if action != "" {
				if d.address != nil && action == "wallet.chat_confirm" {
					action = "wallet.send_address_confirm"
				}
				rows = append(rows, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return filledButton(gtx, button, l.T(action))
				}))
			}
			if d.stage == chatWalletReview || d.stage == chatWalletPassword {
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &d.back, l.T("settings.back"))
					})
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
		}, defaultCardPadding)
	})
	if !shown {
		*d = chatWalletDialog{}
	}
}

func chatWalletGrams(nano uint64) string {
	whole, fraction := walletGrams(nano)
	return whole + fraction + " GRAM"
}
