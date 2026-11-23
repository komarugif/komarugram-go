// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func (v *folderSettings) shareFolderLink(gtx layout.Context, l localization.Catalog) {
	d := &v.links
	f := &d.recipients
	if err, done := f.result(l); done && err == nil {
		d.modal.Toast(l.T("folder_links.sent"))
	}
	rights, _ := v.store.(model.RightsSource)
	chats := f.recipients(gtx, v.dialogs(), rights, l)
	target, confirmed := f.layout(gtx, l, chats, v.avatar)
	if !confirmed || f.modal.closing {
		return
	}
	sender, ok := v.store.(model.ComposerStore)
	if !ok {
		f.modal.Toast(l.T("history.forward_failed"))
		return
	}
	id := d.shareIDs[target.ID]
	if id == 0 {
		id = randomMessageID()
		d.shareIDs[target.ID] = id
	}
	msg := model.OutgoingMessage{RandomID: id, Text: f.shareURL}
	f.send(context.Background(), target, func(ctx context.Context, to int64) error { return sender.Send(ctx, to, msg) }, d.invalidate)
}

const folderShareStickerSize = 192 // dp

var folderShareSticker = model.Message{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "document/5330033046873716673", StickerSet: &model.StickerSetRef{Type: "short_name", ShortName: "UtyaDuckFull"}, MIMEType: "application/x-tgsticker", Width: 512, Height: 512}}

func folderShareArt(gtx layout.Context, page *chatPage) layout.Dimensions {
	px := min(gtx.Dp(folderShareStickerSize), gtx.Constraints.Max.Y, gtx.Constraints.Max.X)
	size := image.Pt(px, px)
	if page != nil && px > 0 {

		status := page.media.StatusFit(folderShareSticker, wdk.AnimationEnabled(gtx, wdk.AnimationSticker), size, false)
		if status.Frame != nil {
			return drawImage(gtx, page.images, status.Frame, size)
		}
	}
	gtx.Constraints = layout.Exact(size)
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		d := px / 2
		gtx.Constraints = layout.Exact(image.Pt(d, d))
		return iconLink(gtx, scheme(gtx).Primary.Color)
	})
}

func (d *folderLinkDialog) shareCard(gtx layout.Context, l localization.Catalog, f model.Folder) layout.Dimensions {
	sc := scheme(gtx)
	page, _ := gtx.Values[folderMediaKey].(*chatPage)
	heroHeight := min(gtx.Dp(folderShareStickerSize), max(0, gtx.Constraints.Max.Y-gtx.Dp(255)))
	button := func(s *surface, caption string, icon wdk.IconWidget) layout.FlexChild {
		return layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return captionButton(gtx, s, caption, 0, sc.Primary, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					side := gtx.Dp(17)
					gtx.Constraints = layout.Exact(image.Pt(side, side))
					return icon(gtx, sc.Primary.OnColor)
				}), layout.Rigid(layout.Spacer{Width: 6}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, caption, token.TypestyleLabelLarge, sc.Primary.OnColor, 1)
				}))
			})
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Left: 6, Right: 16, Top: 4, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return navigationButton(gtx, &d.back, iconBack, l.T("history.forward_back"))
				}), layout.Rigid(layout.Spacer{Width: backButtonGap}.Layout), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("folder_links.share_title"), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
				}))
			})
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Stack{}.Layout(gtx, layout.Expanded(func(gtx layout.Context) layout.Dimensions {
				fillRect(gtx, sc.SurfaceContainerHigh, gtx.Constraints.Min)
				return layout.Dimensions{Size: gtx.Constraints.Min}
			}),
				layout.Stacked(func(gtx layout.Context) layout.Dimensions {
					return layout.Inset{Top: 12, Bottom: 16, Left: 24, Right: 24}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Max.Y = min(heroHeight, gtx.Constraints.Max.Y)
							return folderShareArt(gtx, page)
						}), vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							return folderCaption(gtx, page, f, l.T("folder_links.share_about"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 3, text.Middle)
						}))
					})
				}))
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("folder_links.invite_url"), token.TypestyleLabelLarge, sc.Primary.Color, 1)
					}), vspace(8),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(48))
						fillRounded(gtx, sc.SurfaceContainerHigh, size, gtx.Dp(10))
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								s := image.Pt(gtx.Constraints.Max.X, size.Y)
								return d.url.Layout(gtx, s, surfaceStyle{content: sc.Surface.OnColor, button: l.T("info.collectible_copy"), radius: gtx.Dp(10)}, func(gtx layout.Context) layout.Dimensions {
									padding := gtx.Dp(12)
									gtx.Constraints = layout.Constraints{Max: image.Pt(max(0, s.X-padding), s.Y)}
									line := op.Record(gtx.Ops)
									dims := label(gtx, strings.TrimPrefix(d.current.URL, "https://"), token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
									call := line.Stop()
									defer op.Offset(image.Pt(padding, (s.Y-dims.Size.Y)/2)).Push(gtx.Ops).Pop()
									call.Add(gtx.Ops)
									return layout.Dimensions{Size: s}
								})
							}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return navigationButton(gtx, &d.editLink, iconEdit, l.T("folder_links.edit"))
							}))
					}), vspace(12),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{}.Layout(gtx, button(&d.copy, l.T("info.qr_copy"), iconCopy), layout.Rigid(layout.Spacer{Width: 8}.Layout), button(&d.shareLink, l.T("rich.share"), iconForward))
					}))
			})
		}))
}
