// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

// Keep the choice on the file itself through edits, conversion and reordering.
// The first option delegates to the chat at send time, even if its timer changes.
var attachmentSeconds = []int{0, 1, 3, 5, 10, 15, 30, 60}
var cloudAttachmentSeconds = append([]int{0, model.ViewOnce}, attachmentSeconds[1:]...)

type attachmentTimer struct {
	modal   modal
	file    *boxFile
	list    layout.List
	choices []int
	rows    []surface
	cancel  surface
}

func newAttachmentTimer(f *boxFile, secret bool) *attachmentTimer {
	choices := cloudAttachmentSeconds
	if secret {
		choices = attachmentSeconds
	}
	d := &attachmentTimer{file: f, choices: choices, rows: make([]surface, len(choices))}
	d.list.Axis = layout.Vertical
	d.modal.Open()
	return d
}

func (b *filesBox) hasTimer() bool {
	for _, file := range b.files {
		if file.ttl != 0 {
			return true
		}
	}
	return false
}

func (p *chatPage) canTimeAttachment(f *boxFile) bool {
	if !f.ready || p.templates != nil || p.queue != nil || p.composer != nil && p.composer.files.edit != nil {
		return false
	}
	if p.secret != nil {
		return true
	}
	return p.kind == model.KindUser && p.threadRoot == 0 &&
		(f.Kind == sendfiles.KindPhoto || f.Kind == sendfiles.KindVideo && sendfiles.SentAsVideo(f.MIME))
}

func attachmentDuration(l localization.Catalog, seconds int) string {
	switch seconds {
	case model.ViewOnce:
		return l.T("files.timer_once")
	case 0:
		return l.T("secret_chat.off")
	case 1:
		return l.T("secret_chat.t1")
	case 60:
		return secretDuration(l, seconds)
	default:
		return l.Count("duration.seconds", seconds, nil)
	}
}

func (f *boxFile) timerButton(gtx layout.Context, tips *tooltips, d int, l localization.Catalog) layout.Dimensions {
	if f.ttl == 0 {
		return boxIconButton(gtx, tips, &f.clock, d, l.T("secret_chat.file_timer"), iconHistory)
	}
	sc := scheme(gtx)
	size := image.Pt(d, d)
	style := surfaceStyle{
		radius: d / 2, content: sc.Primary.OnColor, background: sc.Primary.Color, tips: tips,
		button: l.Format("secret_chat.timer_value", map[string]string{"time": attachmentDuration(l, f.ttl)}),
	}
	value := strconv.Itoa(f.ttl)
	if f.ttl == model.ViewOnce {
		value = "1×"
	}
	return f.clock.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, value, token.TypestyleLabelMedium, style.content, 1)
		})
	})
}

func (b *filesBox) layoutTimer(gtx layout.Context, secret *secretPage, l localization.Catalog) {
	d := b.timer
	if !d.modal.closing {
		if d.cancel.Clicked(gtx) {
			d.modal.Close()
		}
		for i := range d.rows {
			if d.rows[i].Clicked(gtx) {
				d.file.ttl = d.choices[i]
				d.modal.Close()
				break
			}
		}
	}
	if !d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = max(0, min(gtx.Dp(360), gtx.Constraints.Max.X-gtx.Dp(24)))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("secret_chat.file_timer"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					hint := "files.timer_open"
					if secret != nil {
						hint = "secret_chat.file_timer_read"
						if b.isMediaTile(d.file) && d.file.long <= 59*time.Second {
							hint = "secret_chat.file_timer_open"
						}
					}
					return label(gtx, l.T(hint), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return keynav.PlainList(gtx, &d.list, len(d.rows), func(gtx layout.Context, i int) layout.Dimensions {
						seconds := d.choices[i]
						title := attachmentDuration(l, seconds)
						if seconds == 0 && secret != nil {
							title = l.Format("secret_chat.file_timer_default", map[string]string{"time": secretDuration(l, secret.state.TTL)})
						}
						var icon wdk.IconWidget = iconHistory
						if seconds == d.file.ttl {
							icon = iconCheck
						}
						gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(44)))
						return menuRowChosen(gtx, &d.rows[i], icon, title, false, seconds == d.file.ttl)
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &d.cancel, l.T("history.cancel"))
					})
				}),
			)
		}, defaultCardPadding)
	}) {
		// A touch release can leave the gesture marked outside while a
		// mouse is still over the button. Start fresh after the picker.
		d.file.clock = surface{}
		b.timer = nil
		b.modal.focus = true
	}
}
