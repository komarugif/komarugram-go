// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"time"

	"gio-mw/token"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// newsHiddenLoad is the whole list of channels, every page of it.
type newsHiddenLoad struct {
	channels []model.Chat
	count    int
	err      error
}

// newsHiddenUnhide is Telegram's answer to bringing a channel back to
// For You.
type newsHiddenUnhide struct {
	channel model.Chat
	err     error
}

// newsHiddenDialog lists the channels Not interested hid from For You
// in the chat picker the forwards and the folders use, every one
// checked, and Done brings back the ones unchecked. The list loads whole
// as it opens, Telegram's pages one after another, so the picker's
// search finds in all of it.
type newsHiddenDialog struct {
	chatPickerList
	modal                modal
	channels             []model.Chat
	count                int
	loaded, failed       bool
	load                 chan newsHiddenLoad
	stop                 context.CancelFunc
	unhid                chan newsHiddenUnhide
	retry, cancel, apply surface
	// changed tells the settings the count moved, to show it again.
	changed bool
}

func (d *newsHiddenDialog) open(a *App) {
	if d.stop != nil {
		d.stop()
	}
	unhid := d.unhid
	*d = newsHiddenDialog{unhid: unhid}
	if d.unhid == nil {
		d.unhid = make(chan newsHiddenUnhide, 16)
	}
	d.reset()
	d.selection = make(map[int64]bool)
	d.modal.field = &d.search
	d.modal.Open()
	d.fetch(a)
}

// fetch loads every page of the hidden channels off the frame.
func (d *newsHiddenDialog) fetch(a *App) {
	source, ok := a.store.(model.NewsSettingsSource)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	results := make(chan newsHiddenLoad, 1)
	d.load, d.stop, d.failed = results, cancel, false
	go func() {
		defer cancel()
		finish := func(r newsHiddenLoad) { results <- r; a.window.Invalidate() }
		defer crash.Recover("news hidden channels", func(p *crash.Panic) { finish(newsHiddenLoad{err: p}) })
		var all newsHiddenLoad
		offset := ""
		for {
			page, err := source.HiddenNewsChannels(ctx, "", offset, 0)
			if err != nil {
				finish(newsHiddenLoad{err: err})
				return
			}
			all.count = page.Count
			all.channels = append(all.channels, page.Channels...)
			if page.Next == "" || page.Next == offset || len(page.Channels) == 0 {
				break
			}
			offset = page.Next
		}
		finish(all)
	}()
}

// poll takes the answers: the list, and a release Telegram refused. It
// runs while the dialog is closed too, so a refusal still counts.
func (d *newsHiddenDialog) poll(a *App) {
	select {
	case r := <-d.load:
		d.load, d.stop = nil, nil
		if r.err != nil {
			d.failed = true
			d.modal.Toast(a.catalog().T("news.hidden_load_error"))
			break
		}
		d.loaded, d.channels, d.count = true, r.channels, r.count
		for _, c := range r.channels {
			d.selection[c.ID] = true
		}
		d.changed = true
	default:
	}
	for {
		select {
		case u := <-d.unhid:
			if u.err != nil {
				// Telegram kept it hidden.
				d.count++
				d.changed = true
				a.toast.Show(a.catalog().T("news.hidden_unhide_error"))
			}
			continue
		default:
		}
		break
	}
}

// unhideUnchecked brings back the channels unchecked: out of the count
// at once, back in it if Telegram refuses.
func (d *newsHiddenDialog) unhideUnchecked(a *App) {
	source, ok := a.store.(model.NewsSettingsSource)
	if !ok {
		return
	}
	var back []model.Chat
	for _, c := range d.channels {
		if !d.selection[c.ID] {
			back = append(back, c)
		}
	}
	if len(back) == 0 {
		return
	}
	d.count = max(d.count-len(back), 0)
	d.changed = true
	l := a.catalog()
	if len(back) == 1 {
		a.toast.Show(l.Format("news.hidden_unhidden", map[string]string{"title": l.ChatTitle(back[0])}))
	} else {
		a.toast.Show(l.Count("news.hidden_unhidden_count", len(back), map[string]string{"count": settingrules.GroupDigits(len(back))}))
	}
	unhid := d.unhid
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		for _, c := range back {
			func() {
				finish := func(err error) { unhid <- newsHiddenUnhide{channel: c, err: err}; a.window.Invalidate() }
				defer crash.Recover("news unhide channel", func(p *crash.Panic) { finish(p) })
				finish(source.SetNewsChannelHidden(ctx, c.ID, false))
			}()
		}
	}()
}

func (d *newsHiddenDialog) layout(gtx layout.Context, a *App) {
	if !d.modal.Shown() {
		return
	}
	l := a.catalog()
	targets := d.targets(gtx, d.channels, nil, l)
	if !d.modal.closing {
		if c, ok := d.clicked(gtx, targets); ok {
			d.selection[c.ID] = !d.selection[c.ID]
		}
		switch {
		case d.failed && d.retry.Clicked(gtx):
			d.fetch(a)
		case d.apply.Clicked(gtx):
			d.unhideUnchecked(a)
			d.modal.Close()
		case d.cancel.Clicked(gtx):
			d.modal.Close()
		}
	}
	if d.confirmed() {
		d.modal.enter()
	}
	d.modal.confirms(&d.apply.click)
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(430)), max(0, min(gtx.Constraints.Max.Y-gtx.Dp(32), gtx.Dp(560)))))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("news.hidden"), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(privacyDescription(l.T("news.hidden_info"))),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.searchField(gtx, l) }),
				vspace(8),
			}
			if d.failed {
				children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return textButton(gtx, &d.retry, l.T("connection.retry"))
				}))
			}
			children = append(children, layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				switch {
				case len(d.channels) == 0 && d.load != nil:
					return privacyDescription(l.T("composer.loading"))(gtx)
				case d.loaded && len(d.channels) == 0:
					return privacyDescription(l.T("news.hidden_empty"))(gtx)
				}
				return d.layoutRows(gtx, l, targets, a.layoutAvatar)
			}), vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return folderDialogActions(gtx, &d.cancel, l.T("account.cancel"), &d.apply, l.T("editor.done"))
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
	if !shown && d.stop != nil {
		d.stop()
		d.load, d.stop = nil, nil
	}
}
