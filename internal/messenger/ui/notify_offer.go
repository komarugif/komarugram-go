// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"time"

	"gio-mw/token"
	"gio-mw/widget/button"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/notify"
)

// notifyOfferDelay is how long after the account's window first draws the
// offer comes, the chat list there by then.
const notifyOfferDelay = 5 * time.Second

// notifyOffer offers, in a browser and on Android, to have it ask for its
// permission to show notifications: a browser asks only after a click, and a
// page that asks as it opens is refused for good; Android asks twice at most. It comes once: answered either way, it does
// not come back, and the button stays in the notification settings.
type notifyOffer struct {
	modal        modal
	allow, later *button.Button
	// at is when it comes; asking is set until it is answered.
	at     time.Time
	asking bool
	// done is set once the user has answered the system.
	done bool
}

func newNotifyOffer() *notifyOffer {
	return &notifyOffer{allow: button.Filled(), later: button.Text()}
}

// Update opens the offer when it is time and no other dialog is there
// (busy), and answers it.
func (o *notifyOffer) Update(gtx layout.Context, s *notifySettings, busy bool) {
	if o.done || s.get == nil {
		return
	}
	n := s.get()
	if !n.Offered && n.Desktop && s.allowed() != notify.Askable {
		o.done = true
	}
	if n.Offered || !n.Desktop || o.done {
		// Answered in another window, or turned off or allowed in the settings.
		o.asking = false
		o.modal.Close()
		return
	}
	if !o.asking {
		if o.at.IsZero() {
			o.at = gtx.Now.Add(notifyOfferDelay)
		}
		if gtx.Now.Before(o.at) {
			gtx.Execute(op.InvalidateCmd{At: o.at})
			return
		}
		if busy {
			return
		}
		o.asking = true
		o.modal.Open()
	}
	if o.allow.Clicked(gtx) {
		o.answer(s, n, true)
	} else if o.later.Clicked(gtx) {
		o.answer(s, n, false)
	}
}

func (o *notifyOffer) answer(s *notifySettings, n preferences.Notify, allow bool) {
	o.asking = false
	o.modal.Close()
	n.Offered = true
	s.set(n)
	if allow {
		s.ask()
	}
}

func (o *notifyOffer) Layout(gtx layout.Context, s *notifySettings, l localization.Catalog) {
	if !o.modal.Shown() {
		return
	}
	sc := scheme(gtx)
	shown := o.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return o.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("notify.offer_title"), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, notifyText(l, "notify.offer_body"), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
				vspace(16),
				storageButtons(
					func(gtx layout.Context) layout.Dimensions { return o.later.Layout(gtx, l.T("notify.offer_later")) },
					func(gtx layout.Context) layout.Dimensions { return o.allow.Layout(gtx, l.T("notify.allow")) },
				),
			)
		}, defaultCardPadding)
	})
	if !shown && o.asking {
		// Escape or a click beside the dialog answers "not now".
		o.answer(s, s.get(), false)
	}
}
