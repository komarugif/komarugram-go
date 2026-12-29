// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// serviceText words a service message of the open chat, a call included.
func (p *chatPage) serviceText(m model.Message, l localization.Catalog) string {
	ctx := localization.ServiceContext{Chat: p.title, Channel: p.kind == model.KindChannel}
	if m.Service != nil && m.Service.Kind == model.ServicePin && m.ReplyToMessageID != 0 {
		switch pinned, state, _ := p.referenced(m.Key.ChatID, m.ReplyToMessageID); state {
		case model.LookupFound:
			ctx.Pinned = &pinned
		case model.LookupGone:
			ctx.PinnedGone = true
		}
	}
	text := l.Service(m, ctx)
	if p.secret != nil && m.Service != nil && m.Service.Kind == model.ServiceTTL && !m.Date.IsZero() {
		text += " · " + m.Date.Local().Format("02.01.2006 15:04")
	}
	return text
}

// servicePill draws a service message as Telegram does: its words on a
// plate across the middle of the history. A pin's plate shows the message
// pinned.
func (p *chatPage) servicePill(gtx layout.Context, r *messageRow, m model.Message, l localization.Catalog, animate bool) layout.Dimensions {
	if m.Service != nil && m.Service.Kind == model.ServiceGramTransfer {
		return p.layoutGramTransferMessage(gtx, m, l)
	}
	if m.Gift != nil {
		return p.layoutGiftMessage(gtx, r, m, l, animate)
	}
	var target *surface
	pin := m.Service != nil && m.Service.Kind == model.ServicePin && m.ReplyToMessageID != 0
	// A mention in a story opens it, as Telegram Desktop's View Story.
	story := m.Service != nil && m.Service.Kind == model.ServiceStoryMention && m.StoryShown()
	if pin || story || journalPillTarget(m) != 0 {
		target = &r.reply
	}
	return servicePlate(gtx, p.serviceText(m, l), target)
}

func (p *chatPage) layoutGramTransferMessage(gtx layout.Context, m model.Message, l localization.Catalog) layout.Dimensions {
	details := m.Service.GramTransfer
	return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return servicePlate(gtx, p.serviceText(m, l), nil)
		}),
		vspace(6),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			width := min(gtx.Constraints.Max.X, gtx.Dp(246))
			gtx.Constraints.Max.X = width
			gtx.Constraints.Min.X = width
			macro := op.Record(gtx.Ops)
			content := layout.UniformInset(14).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						size := gtx.Dp(24)
						return exact(gtx, image.Pt(size, size), func(gtx layout.Context) layout.Dimensions {
							return iconWallet(gtx, walletCardWhite)
						})
					}),
					vspace(6),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return centeredLabel(gtx, walletAmount(uint64(max(0, m.Service.Count)), !m.Outgoing)+" GRAM", token.TypestyleTitleLarge, walletCardWhite, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						name := p.title
						if !m.Outgoing && m.SenderName != "" {
							name = m.SenderName
						}
						return centeredLabel(gtx, name, token.TypestyleLabelMedium, walletCardWhite, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if details == nil || details.Address == "" {
							return layout.Dimensions{}
						}
						return layout.Inset{Top: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							if p.walletPrivate == nil || !p.walletPrivate() {
								return layoutWalletAddress(gtx, details.Address, false, walletCardWhite)
							}
							// Reserve the same row height without replaying the
							// text or its accessibility label in visual privacy mode.
							measure := op.Record(gtx.Ops)
							dims := layoutWalletAddress(gtx, details.Address, false, walletCardWhite)
							_ = measure.Stop()
							fillRounded(gtx, walletCardWhite.SetOpacity(.18), dims.Size, gtx.Dp(4))
							return dims
						})
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if details == nil || (details.Comment == "" && !details.CommentEncrypted) {
							return layout.Dimensions{}
						}
						comment := details.Comment
						if details.CommentEncrypted {
							comment = l.T("wallet.comment_encrypted")
						}
						return layout.Inset{Top: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return centeredLabel(gtx, comment, token.TypestyleBodySmall, walletCardWhite, 3)
						})
					}),
				)
			})
			call := macro.Stop()
			pose := newWalletCardPose(gtx, content.Size, f32.Point{})
			defer pose.outline(gtx, content.Size, gtx.Dp(14)).Pop()
			p.gramTransferCard.draw(gtx, content.Size, pose)
			call.Add(gtx.Ops)
			return content
		}),
	)
}

func servicePlate(gtx layout.Context, txt string, target *surface) layout.Dimensions {
	if txt == "" {
		return layout.Dimensions{}
	}
	sc := scheme(gtx)
	gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(serviceMaxWidth))
	gtx.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	dims := layout.Inset{Top: 5, Bottom: 5, Left: 12, Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return centeredLabel(gtx, txt, token.TypestyleLabelLarge, sc.SecondaryContainer.OnColor, 0)
	})
	call := macro.Stop()
	radius := min(dims.Size.Y/2, gtx.Dp(14))
	plate := func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, sc.SecondaryContainer.Color, dims.Size, radius)
		call.Add(gtx.Ops)
		return dims
	}
	if target == nil {
		return plate(gtx)
	}
	style := surfaceStyle{radius: radius, content: sc.SecondaryContainer.OnColor, button: txt}
	return target.Layout(gtx, dims.Size, style, func(gtx layout.Context) layout.Dimensions {
		return plate(gtx)
	})
}
