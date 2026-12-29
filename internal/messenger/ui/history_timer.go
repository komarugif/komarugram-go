// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"

	"gio-mw/token"
	"gio-mw/wdk/keynav"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
)

type historyTimerStore interface {
	CanSetHistoryTimer(int64) bool
	SetHistoryTimer(context.Context, int64, int) error
}

// Cloud auto-delete starts on sending and has day-scale periods. The
// private timer picker and its read/open semantics are separate.
var historyPeriods = [...]int{0, 1, 7, 31}

type historyTimerDialog struct {
	modal  modal
	chat   int64
	rows   [len(historyPeriods)]surface
	cancel surface
	list   layout.List
	done   chan error
}

func (d *historyTimerDialog) open(id int64) {
	d.chat = id
	d.list.Axis = layout.Vertical
	d.modal.Open()
}

func (d *historyTimerDialog) layout(gtx layout.Context, p *chatPage, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	if d.chat != p.chat {
		*d = historyTimerDialog{}
		return
	}
	select {
	case err := <-d.done:
		d.done = nil
		if err != nil {
			d.modal.Toast(l.T("chat_menu.auto_delete_failed"))
		} else {
			d.modal.Close()
			p.toast.Show(l.T("chat_menu.auto_delete_done"))
			gtx.Execute(op.InvalidateCmd{})
		}
	default:
	}
	if d.done == nil && !d.modal.closing {
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		for index := range d.rows {
			if !d.rows[index].Clicked(gtx) {
				continue
			}
			source, ok := p.source.(historyTimerStore)
			if !ok {
				d.modal.Close()
				break
			}
			done := make(chan error, 1)
			d.done = done
			id, seconds, changed := d.chat, historyPeriods[index]*86400, p.invalidate
			go func() {
				defer crash.Recover("auto-delete timer", func(e *crash.Panic) { done <- e; changed() })
				done <- source.SetHistoryTimer(context.Background(), id, seconds)
				changed()
			}()
			break
		}
	}
	d.modal.Layout(gtx, d.done != nil, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = max(0, min(gtx.Dp(380), gtx.Constraints.Max.X-gtx.Dp(24)))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			if d.done != nil {
				gtx = gtx.Disabled()
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("chat_menu.auto_delete"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("chat_menu.auto_delete_hint"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return keynav.PlainList(gtx, &d.list, len(d.rows), func(gtx layout.Context, i int) layout.Dimensions {
						days := historyPeriods[i]
						title := l.T("secret_chat.off")
						if days != 0 {
							title = l.Count("duration.days", days, nil)
						}
						gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(44)))
						return menuRowChosen(gtx, &d.rows[i], iconHistory, title, false, false)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if d.done != nil {
							return label(gtx, l.T("secret_chat.working"), token.TypestyleBodyMedium, sc.Primary.Color, 1)
						}
						return textButton(gtx, &d.cancel, l.T("history.cancel"))
					})
				}))
		}, defaultCardPadding)
	})
}
