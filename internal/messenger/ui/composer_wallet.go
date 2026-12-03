// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"time"

	"gio-mw/token"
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
	chat                                       int64
	title                                      string
	stage                                      chatWalletStage
	target                                     model.WalletChatTarget
	quote                                      model.WalletChatQuote
	amount, password                           *textField
	err                                        string
	job                                        <-chan chatWalletReply
	cancel                                     context.CancelFunc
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
	*d = chatWalletDialog{}
}

func (d *chatWalletDialog) open(c *messageComposer, source model.WalletChatSender, chat int64, title string) {
	d.close()
	d.chat, d.title = chat, title
	d.amount = newTextField(0, "")
	d.amount.editor.MaxLen = 32
	d.modal.Open()
	d.load(c, source)
}

func (d *chatWalletDialog) load(c *messageComposer, source model.WalletChatSender) {
	chat := d.chat
	d.start(c, chatWalletLoading, nil, func(ctx context.Context) chatWalletReply {
		target, err := source.WalletChatRecipient(ctx, chat)
		return chatWalletReply{target: target, err: err}
	})
}

func (d *chatWalletDialog) start(c *messageComposer, stage chatWalletStage, secret []byte, run func(context.Context) chatWalletReply) {
	ctx, cancel := context.WithTimeout(c.ctx, time.Minute)
	ch := make(chan chatWalletReply, 1)
	d.job, d.cancel, d.stage, d.err = ch, cancel, stage, ""
	d.modal.field, d.modal.focus = nil, true
	invalidate := c.invalidate
	go func() {
		defer crash.Recover("chat wallet", func(p *crash.Panic) {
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

func (d *chatWalletDialog) send(c *messageComposer, source model.WalletChatSender, secret []byte) {
	quote := d.quote
	d.start(c, chatWalletSending, secret, func(ctx context.Context) chatWalletReply {
		outcome, err := source.WalletSendChatTransfer(ctx, quote, secret)
		return chatWalletReply{outcome: outcome, err: err}
	})
}

func (d *chatWalletDialog) update(gtx layout.Context, c *messageComposer, p *chatPage, l localization.Catalog, source model.WalletChatSender) {
	d.modal.Update(gtx, d.stage == chatWalletSending)
	if source == nil && d.stage != chatWalletSending {
		d.close()
		return
	}
	if d.stage != chatWalletSending && (d.modal.closing || d.closeButton.Clicked(gtx)) {
		d.close()
		return
	}
	select {
	case result := <-d.job:
		d.job, d.cancel = nil, nil
		if d.stage == chatWalletSending && result.err == nil {
			key := "wallet.chat_submitted"
			if result.outcome == model.WalletTransferUnknown {
				key = "wallet.chat_unknown"
			}
			p.toast.Show(l.T(key))
			d.close()
			return
		}
		d.apply(result)
		return
	default:
	}
	if d.job != nil {
		return
	}
	if d.back.Clicked(gtx) {
		if d.password != nil {
			d.password.Clear()
			d.password = nil
		}
		d.stage, d.err = chatWalletAmount, ""
		d.modal.field, d.modal.focus = &d.amount.editor, true
		return
	}
	clicked := d.submit.Clicked(gtx)
	switch d.stage {
	case chatWalletLoading:
		if clicked {
			d.load(c, source)
		}
	case chatWalletAmount:
		entered := d.amount.Submitted(gtx)
		if clicked || entered {
			amount := walletSendNanograms(d.amount.Text())
			switch {
			case amount == 0:
				d.err = "wallet.send_invalid_amount"
			case amount < d.target.Minimum:
				d.err = "wallet.chat_minimum"
			case amount >= d.target.Balance:
				d.err = "wallet.send_testnet_estimate_insufficient"
			default:
				chat := d.chat
				d.approve = surface{}
				d.start(c, chatWalletEstimating, nil, func(ctx context.Context) chatWalletReply {
					quote, err := source.WalletQuoteChatTransfer(ctx, chat, amount)
					return chatWalletReply{quote: quote, err: err}
				})
			}
		}
	case chatWalletReview:
		if d.approve.Clicked(gtx) {
			d.send(c, source, nil)
		}
	case chatWalletPassword:
		entered := d.password.Submitted(gtx)
		if (d.unlock.Clicked(gtx) || entered) && d.password.editor.Len() > 0 {
			var password bytes.Buffer
			password.Grow(d.password.editor.Len())
			_, _ = d.password.editor.WriteTo(&password)
			d.password.Clear()
			d.password = nil
			d.send(c, source, password.Bytes())
		}
	}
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
	case errors.Is(result.err, model.ErrWalletChatRecipient):
		d.err = "wallet.chat_recipient_unavailable"
	case errors.Is(result.err, model.ErrWalletChatBackup):
		d.err = "wallet.chat_backup"
	case errors.Is(result.err, model.ErrWalletChatPending):
		d.err = "wallet.chat_pending"
	case errors.Is(result.err, model.ErrWalletChatQuote):
		d.err = "wallet.chat_quote_expired"
	case errors.Is(result.err, model.ErrWalletInsufficientFunds):
		d.err = "wallet.send_testnet_estimate_insufficient"
	case d.stage == chatWalletEstimating:
		d.err = "wallet.send_testnet_estimate_failed"
	}
	if d.stage != chatWalletLoading {
		d.stage = chatWalletAmount
		d.modal.field, d.modal.focus = &d.amount.editor, true
	}
}

func (d *chatWalletDialog) layout(gtx layout.Context, l localization.Catalog) {
	d.modal.Layout(gtx, d.stage == chatWalletSending, func(gtx layout.Context) layout.Dimensions {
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
			add(d.title, token.TypestyleTitleMedium)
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
				rows = append(rows, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return d.amount.Layout(gtx, l.T("wallet.send_amount_input"), d.err != "")
				}))
				action = "wallet.send_review"
			case chatWalletEstimating:
				add(l.T("wallet.send_testnet_estimating"), token.TypestyleBodyMedium)
			case chatWalletReview:
				rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layoutWalletAddress(gtx, d.target.Recipient, false, sc.Surface.OnColor)
				}), vspace(8))
				add(chatWalletGrams(d.quote.Amount), token.TypestyleHeadlineSmall)
				add(l.Format("wallet.send_testnet_estimated_fee", map[string]string{"value": chatWalletGrams(d.quote.Fee)}), token.TypestyleBodyMedium)
				add(l.Format("wallet.send_testnet_estimated_total", map[string]string{"value": chatWalletGrams(d.quote.Total)}), token.TypestyleTitleSmall)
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
}

func chatWalletGrams(nano uint64) string {
	whole, fraction := walletGrams(nano)
	return whole + fraction + " GRAM"
}
