// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"time"
	"unicode/utf16"

	"gio-mw/token"
	"gio-mw/wdk/keynav"
	"gioui.org/layout"
	"gioui.org/op"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type linkPreviewSource interface {
	PreviewLink(context.Context, string) (*model.WebPreview, error)
}

func (c *messageComposer) previewSource() linkPreviewSource {
	var source any = c.source
	if s, ok := source.(*secretConversation); ok {
		source = s.store
	}
	store, _ := source.(linkPreviewSource)
	return store
}

func previewURL(text string, entities []model.Entity) string {
	for _, e := range entities {
		if e.Kind == model.EntityURL && e.URL != "" {
			if target, ok := safeURL(e.URL); ok && len(target) <= 2048 {
				return target
			}
		}
	}
	for _, e := range model.PlainEntities(text) {
		if e.Kind != "url" {
			continue
		}
		u := utf16.Encode([]rune(text))
		if target, ok := safeURL(string(utf16.Decode(u[e.Offset : e.Offset+e.Length]))); ok && len(target) <= 2048 {
			return target
		}
	}
	return ""
}

type previewConsent struct {
	modal                      modal
	chat                       int64
	target                     string
	message                    *model.OutgoingMessage
	page                       *model.WebPreview
	done                       chan *model.WebPreview
	cancel                     context.CancelFunc
	fetch, send, without, back surface
	list                       layout.List
}

func (d *previewConsent) reset() {
	if d.cancel != nil {
		d.cancel()
	}
	*d = previewConsent{}
}
func (d *previewConsent) open(chat int64, target string, msg *model.OutgoingMessage) {
	d.reset()
	d.chat, d.target, d.message = chat, target, msg
	d.list.Axis = layout.Vertical
	d.modal.Open()
}

func (d *previewConsent) request(c *messageComposer) {
	source := c.previewSource()
	if source == nil || d.done != nil || d.target == "" {
		return
	}
	ctx, cancel := context.WithTimeout(c.ctx, 20*time.Second)
	done := make(chan *model.WebPreview, 1)
	d.done, d.cancel = done, cancel
	target, invalidate := d.target, c.invalidate
	go func() {
		defer cancel()
		defer invalidate()
		defer crash.Recover("link preview", func(*crash.Panic) { done <- nil })
		page, err := source.PreviewLink(ctx, target)
		if err != nil || page == nil || page.URL != target {
			done <- nil
			return
		}
		done <- page
	}()
}

func (d *previewConsent) layout(gtx layout.Context, c *messageComposer, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	if d.chat != c.chat || d.message != nil && (c.draft(c.chat).editor.Text() != d.message.Text || previewURL(d.message.Text, c.draft(c.chat).entities) != d.target) {
		d.reset()
		return
	}
	select {
	case d.page = <-d.done:
		d.done = nil
		if d.page == nil {
			d.modal.Toast(l.T("preview.failed"))
		}
	default:
	}
	if !d.modal.closing {
		switch {
		case d.back.Clicked(gtx):
			d.modal.Close()
		case d.fetch.Clicked(gtx) && d.page == nil:
			d.request(c)
		case d.message != nil:
			plain := d.without.Clicked(gtx)
			if plain || d.page != nil && d.send.Clicked(gtx) {
				msg := *d.message
				if !plain {
					msg.WebPage = d.page
				}
				d.modal.Close()
				c.submit(c.chat, msg)
			}
		}
	}
	// Without the page nothing is asked of its site.
	d.modal.confirms(&d.send.click, &d.without.click, &d.fetch.click)
	if !d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(460), max(0, gtx.Constraints.Max.X-gtx.Dp(24)))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			rows := []layout.Widget{
				func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("preview.title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				},
				func(gtx layout.Context) layout.Dimensions {
					return label(gtx, d.target, token.TypestyleBodyMedium, sc.Primary.Color, 0)
				},
			}
			paragraph := func(text string) {
				if text != "" {
					rows = append(rows, func(gtx layout.Context) layout.Dimensions {
						return label(gtx, text, token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
					})
				}
			}
			button := func(b *surface, key string) {
				rows = append(rows, func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, b, l.T(key)) })
				})
			}
			if d.page != nil {
				paragraph(d.page.Site)
				paragraph(d.page.Title)
				paragraph(d.page.Description)
				if d.message != nil {
					button(&d.send, "preview.send")
				}
			} else {
				paragraph(l.T("preview.hint"))
				if d.done == nil {
					button(&d.fetch, "preview.fetch")
				} else {
					paragraph(l.T("secret_chat.working"))
				}
			}
			if d.message != nil {
				button(&d.without, "preview.without")
			}
			button(&d.back, "history.cancel")
			gtx.Constraints.Min.Y = 0
			return keynav.PlainList(gtx, &d.list, len(rows), func(gtx layout.Context, i int) layout.Dimensions {
				return layout.Inset{Top: 6, Bottom: 2}.Layout(gtx, rows[i])
			})
		}, defaultCardPadding)
	}) {
		d.reset()
		gtx.Execute(op.InvalidateCmd{})
	}
}
