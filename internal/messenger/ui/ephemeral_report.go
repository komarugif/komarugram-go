// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"strings"
	"time"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type ephemeralReportDialog struct {
	modal        modal
	key          model.MessageKey
	scroll       scrollPage
	cancel, send surface
	choices      []surface
	comment      *textField
	step         model.EphemeralReport
	result       chan ephemeralReportResult
}

type ephemeralReportResult struct {
	step model.EphemeralReport
	err  error
}

func (d *ephemeralReportDialog) open(key model.MessageKey) {
	d.key = key
	d.step = model.EphemeralReport{}
	d.comment, d.choices, d.result = nil, nil, nil
	d.scroll = scrollPage{}
	d.modal.Open()
}

func (d *ephemeralReportDialog) ask(p *chatPage, option []byte, comment string) {
	store, ok := p.source.(model.EphemeralReporter)
	if !ok || d.result != nil {
		return
	}
	result := make(chan ephemeralReportResult, 1)
	d.result = result
	key := d.key
	go func() {
		defer crash.Recover("report private message", func(e *crash.Panic) { result <- ephemeralReportResult{err: e}; p.invalidate() })
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		step, err := store.ReportEphemeral(ctx, key, option, comment)
		result <- ephemeralReportResult{step, err}
		p.invalidate()
	}()
}

func (d *ephemeralReportDialog) layout(gtx layout.Context, p *chatPage, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	select {
	case res := <-d.result:
		d.result = nil
		switch {
		case res.err != nil:
			d.modal.Toast(composerErrorText(res.err, l))
		case res.step.Reported:
			d.modal.Close()
			p.toast.Show(l.T("ephemeral.reported"))
		default:
			d.step = res.step
			d.choices = make([]surface, len(d.step.Options))
			d.scroll = scrollPage{}
			if len(d.choices) == 0 {
				d.comment = manageField("", 1024)
			}
		}
	default:
	}
	ready := d.comment == nil || d.step.Optional || strings.TrimSpace(d.comment.Text()) != ""
	if d.result == nil && !d.modal.closing {
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		for i := range d.choices {
			if d.choices[i].Clicked(gtx) {
				d.ask(p, d.step.Options[i].Code, "")
			}
		}
		if ready && d.send.Clicked(gtx) {
			var text string
			if d.comment != nil {
				text = d.comment.Text()
			}
			d.ask(p, d.step.Comment, text)
		}
	}
	d.modal.Layout(gtx, d.result != nil, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(380))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			if d.result != nil {
				gtx = gtx.Disabled()
			}
			title := d.step.Title
			if title == "" {
				title = l.T("ephemeral.reportTitle")
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 0)
				}),
				vspace(12),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					if d.comment != nil {
						return d.comment.Layout(gtx, l.T("ephemeral.comment"), false)
					}
					if len(d.choices) == 0 {
						return label(gtx, l.T("ephemeral.reportHint"), token.TypestyleBodyMedium, scheme(gtx).Surface.OnColor, 0)
					}
					return d.scroll.layout(gtx, func(gtx layout.Context) layout.Dimensions {
						var rows []layout.Widget
						for i, o := range d.step.Options {
							rows = append(rows, func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.choices[i], o.Text) })
						}
						return manageColumn(gtx, rows...)
					})
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.cancel, l.T("page.cancel")) }),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if len(d.choices) > 0 {
									return layout.Dimensions{}
								}
								if !ready {
									gtx = gtx.Disabled()
								}
								title := l.T("ephemeral.report")
								if d.comment != nil {
									title = l.T("composer.send")
								}
								return textButtonColor(gtx, &d.send, title, scheme(gtx).Error.Color)
							}))
					})
				}))
		}, defaultCardPadding)
	})
}
