// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"log"
	"time"

	"gio-mw/token"
	"gio-mw/widget/scroll"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/translation"
)

// translateDialog shows a message, or text selected in one, and its
// translation to the language of the interface, as Telegram Desktop's
// translate box does; one made on the device comes word by word.
type translateDialog struct {
	modal  modal
	text   string
	result string
	failed bool
	loaded bool
	// device: the translation is made here; why is what the user is told of
	// one that cannot be.
	device  bool
	why     string
	results chan translateResult
	cancel  context.CancelFunc
	close   surface
	retry   surface
	// start asks for the translation again, after a failure.
	start  func()
	list   scroll.List
	loader loadingIndicator
}

type translateResult struct {
	text string
	// partly: more of it is to come.
	partly bool
	err    error
}

// translates tells whether the page's messages may be translated: by Telegram,
// which is given none of a secret chat, or on the device.
func (p *chatPage) translates() bool {
	if p.translate.device() {
		return true
	}
	_, ok := p.source.(model.Translator)
	return ok && p.secret == nil
}

// open translates message m, or text selected in it when selected is set.
func (d *translateDialog) open(p *chatPage, m model.Message, selected string, to string) {
	d.stop()
	if !p.translates() {
		return
	}
	rich := menuRich(m)
	if selected != "" {
		rich = model.RichText{Text: selected}
	}
	d.text, d.device = rich.Text, p.translate.device()
	d.modal.Open()
	var work func(ctx context.Context, told func(string)) (string, error)
	if d.device {
		text := translation.Text{Into: to, Text: rich.Text, Entities: rich.Entities, Private: p.secret != nil}
		work = func(ctx context.Context, told func(string)) (string, error) {
			out, err := p.translate.translate(ctx, text, func(t model.TranslatedText) { told(t.Text) })
			return out.Text, err
		}
	} else {
		chat, id := m.Key.ChatID, m.Key.MessageID
		if selected != "" || m.VersionOf != 0 {
			// By its id Telegram translates the message as it is now.
			id = 0
		}
		translator := p.source.(model.Translator)
		work = func(ctx context.Context, _ func(string)) (string, error) {
			ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
			defer cancel()
			return translator.Translate(ctx, chat, id, rich.Text, to)
		}
	}
	d.start = func() {
		d.loaded, d.failed, d.result = false, false, ""
		ctx, cancel := context.WithCancel(context.Background())
		d.cancel = cancel
		// The last of what was told is enough: what came before it goes.
		results := make(chan translateResult, 1)
		d.results = results
		tell := func(r translateResult) {
			select {
			case <-results:
			default:
			}
			results <- r
			p.invalidate()
		}
		go func() {
			defer cancel()
			defer crash.Recover("translate", func(e *crash.Panic) { tell(translateResult{err: e}) })
			out, err := work(ctx, func(text string) { tell(translateResult{text: text, partly: true}) })
			tell(translateResult{text: out, err: err})
		}()
	}
	d.start()
}

func (d *translateDialog) stop() {
	if d.cancel != nil {
		d.cancel()
	}
	*d = translateDialog{}
}

// take takes what the translation came to so far.
func (d *translateDialog) take(p *chatPage, l localization.Catalog) {
	select {
	case r := <-d.results:
		if d.result = r.text; r.partly {
			return
		}
		d.loaded, d.failed = true, r.err != nil
		if r.err == nil {
			return
		}
		var lacks translateLacks
		if errors.As(r.err, &lacks) {
			// The dialog comes back once the languages are there.
			again := *d
			d.loaded, d.failed = false, false
			d.modal.Hide()
			p.translate.get.open(lacks.codes, func() {
				d.stop()
				d.text, d.device, d.start = again.text, again.device, again.start
				d.modal.Open()
				d.start()
			})
			return
		}
		if d.why = translateError(l, r.err); d.why == l.T("translate.failed") {
			log.Printf("translate: %v", r.err)
			d.modal.Toast(d.why)
			d.why = ""
		}
	default:
	}
}

func (d *translateDialog) layout(gtx layout.Context, p *chatPage, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	if d.take(p, l); !d.modal.Shown() {
		return
	}
	if d.failed && d.retry.Clicked(gtx) {
		d.start()
	}
	if !d.modal.closing && d.close.Clicked(gtx) {
		d.modal.Close()
	}
	d.modal.confirms(&d.close.click)
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		width := min(gtx.Constraints.Max.X, gtx.Dp(460))
		height := min(gtx.Constraints.Max.Y, gtx.Dp(520))
		gtx.Constraints = layout.Exact(image.Pt(width, height))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("translate.title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, d.text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 4)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("translate.to"), token.TypestyleTitleSmall, sc.Primary.Color, 1)
				}),
				vspace(4),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					switch {
					case !d.loaded && d.result == "":
						return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return d.loader.sized(gtx, l, 28) })
					case d.why != "":
						return label(gtx, d.why, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
					case d.failed:
						return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.retry, l.T("history.retry")) })
					}
					d.list.Axis = layout.Vertical
					return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return label(gtx, d.result, token.TypestyleBodyLarge, sc.Surface.OnColor, 0)
					})
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min.X = gtx.Constraints.Max.X
							if !d.device || d.failed || d.result == "" {
								return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, 0)}
							}
							return label(gtx, l.T("translation.on_device"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &d.close, l.T("stickers.close"))
						}))
				}),
			)
		}, defaultCardPadding)
	})
	if !shown {
		d.stop()
	}
}
