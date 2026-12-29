// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

type newsInterestChoice struct {
	model.NewsInterest
	selected bool
	chip     surface
}

type newsInterestResult struct {
	model.NewsInterests
	err error
}

type newsInterestDialog struct {
	drawn          emojiDrawn
	modal          modal
	list           layout.List
	choices        []newsInterestChoice
	selected       []int
	close, retry   surface
	sent           []int
	result         chan newsInterestResult
	cancelRequest  context.CancelFunc
	saving, loaded bool
	err            error
}

func (d *newsInterestDialog) stop() {
	if d.cancelRequest != nil {
		d.cancelRequest()
	}
	d.result, d.cancelRequest = nil, nil
}

func (d *newsInterestDialog) open(a *App) {
	if d.result != nil && d.saving {
		d.modal.Open()
		return
	}
	d.stop()
	*d = newsInterestDialog{list: layout.List{Axis: layout.Vertical}}
	d.modal.Open()
	d.request(a, false)
}

func (d *newsInterestDialog) request(a *App, save bool) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	results := make(chan newsInterestResult, 1)
	d.result, d.cancelRequest, d.saving, d.err = results, cancel, save, nil
	selected := slices.Clone(d.selected)
	if save {
		d.sent = selected
	}
	source := a.store.(model.NewsSource)
	go func() {
		defer cancel()
		finish := func(r newsInterestResult) { results <- r; a.window.Invalidate() }
		defer crash.Recover("news interests", func(p *crash.Panic) { finish(newsInterestResult{err: p}) })
		if save {
			finish(newsInterestResult{err: source.SetNewsInterests(ctx, selected)})
			return
		}
		interests, err := source.NewsInterests(ctx)
		finish(newsInterestResult{NewsInterests: interests, err: err})
	}()
}

// poll runs even after the dialog closes so rapid toggles reach the server
// in order and the recommendation list refreshes once the last save settles.
func (d *newsInterestDialog) poll(a *App) {
	select {
	case r := <-d.result:
		d.result, d.cancelRequest, d.err = nil, nil, r.err
		if d.saving {
			if r.err != nil {
				a.toast.Show(a.catalog().T("news.interests_save_error"))
				if d.modal.Shown() {
					d.loaded = false
					d.choices = nil
					d.request(a, false)
				}
			} else if !slices.Equal(d.sent, d.selected) {
				d.request(a, true)
			} else {
				a.news.lists[model.NewsForYou].reset()
				a.window.Invalidate()
			}
			return
		}
		if r.err == nil {
			d.loaded = true
			d.selected = slices.Clone(r.Selected)
			d.choices = nil
			for _, c := range r.Categories {
				d.choices = append(d.choices, newsInterestChoice{NewsInterest: c, selected: slices.Contains(r.Selected, c.ID)})
			}
		}
	default:
	}
}

func (d *newsInterestDialog) layout(gtx layout.Context, a *App) {
	if !d.modal.Shown() {
		return
	}
	if !d.modal.closing {
		switch {
		case d.close.Clicked(gtx):
			d.modal.Close()
		case d.err != nil && !d.loaded && d.retry.Clicked(gtx):
			d.request(a, false)
		}
		for i := range d.choices {
			c := &d.choices[i]
			if c.chip.Clicked(gtx) {
				c.selected = !c.selected
				if c.selected {
					d.selected = append(d.selected, c.ID)
				} else if idx := slices.Index(d.selected, c.ID); idx >= 0 {
					d.selected = slices.Delete(d.selected, idx, idx+1)
				}
				if d.result == nil {
					d.request(a, true)
				}
			}
		}
	}
	d.modal.confirms(&d.close.click)
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(460), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			l := a.catalog()

			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("news.interests"), token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 0)
				}),
				vspace(14),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					gtx.Constraints.Max.Y = min(gtx.Constraints.Max.Y, gtx.Dp(320))
					if len(d.choices) == 0 {
						return layout.Dimensions{}
					}
					return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions { return d.chips(gtx, a) })
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.status(gtx, l) }),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{}.Layout(gtx, layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.close, l.T("audio.close")) }),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								if d.err != nil {
									return textButton(gtx, &d.retry, l.T("history.retry"))
								}
								return layout.Dimensions{}
							}))
					})
				}))
		}, defaultCardPadding)
	})
	if !shown && !d.saving {
		d.stop()
	}
}

func (d *newsInterestDialog) status(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	var key string
	switch {
	case d.err != nil && d.saving:
		key = "news.interests_save_error"
	case d.err != nil:
		key = "news.interests_load_error"
	case d.result != nil && !d.saving:
		key = "history.loading"
	case d.loaded && len(d.choices) == 0:
		key = "news.interests_empty"
	default:
		return layout.Dimensions{}
	}
	return label(gtx, l.T(key), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
}

func (d *newsInterestDialog) chips(gtx layout.Context, a *App) layout.Dimensions {
	d.drawn.use(wdk.GetMaterialTheme(gtx))
	width := gtx.Constraints.Max.X
	gtx.Constraints.Min = image.Point{}
	x, y, rowHeight := 0, 0, 0
	gap := gtx.Dp(8)
	for i := range d.choices {
		c := &d.choices[i]
		var leading layout.Widget
		plain := c.Emoji != "" && d.drawn.draws(c.Emoji)
		if c.EmojiDocumentID != 0 || plain {
			leading = func(gtx layout.Context) layout.Dimensions {
				if c.EmojiDocumentID != 0 {
					if dims := a.layoutCustomEmoji(gtx, c.EmojiDocumentID, 18); dims.Size.X > 0 {
						return dims
					}
				}
				if !plain {
					return layout.Dimensions{}
				}
				return label(gtx, c.Emoji, token.TypestyleLabelLarge, scheme(gtx).Surface.OnColor, 1)
			}
		}
		record := op.Record(gtx.Ops)
		dims := choiceChip(gtx, &c.chip, c.Title, c.selected, leading)
		call := record.Stop()
		if x > 0 && x+dims.Size.X > width {
			x = 0
			y += rowHeight + gap
			rowHeight = 0
		}
		at := op.Offset(image.Pt(x, y)).Push(gtx.Ops)
		call.Add(gtx.Ops)
		at.Pop()
		x += dims.Size.X + gap
		rowHeight = max(rowHeight, dims.Size.Y)
	}
	return layout.Dimensions{Size: image.Pt(width, y+rowHeight)}
}
