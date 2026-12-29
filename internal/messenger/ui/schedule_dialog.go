// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/scroll"
	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// Telegram Desktop's ChooseDateTime uses fixed periods even for months.
var repeatPeriods = [...]struct {
	days  int
	label string
}{
	{0, "schedule.repeat_never"}, {1, "schedule.repeat_daily"},
	{7, "schedule.repeat_weekly"}, {14, "schedule.repeat_biweekly"},
	{30, "schedule.repeat_monthly"}, {91, ""},
	{182, ""}, {365, "schedule.repeat_yearly"},
}

func repeatLabel(l localization.Catalog, i int) string {
	period := repeatPeriods[i]
	switch period.days {
	case 91:
		return l.Count("schedule.repeat_months", 3, nil)
	case 182:
		return l.Count("schedule.repeat_months", 6, nil)
	}
	return l.T(period.label)
}

type scheduleDialog struct {
	modal                               modal
	calendar                            calendar
	clock                               timePicker
	day                                 time.Time
	list                                scroll.List
	reminder, premium, silent, choosing bool
	repeat                              int
	originalRepeat                      time.Duration // preserve an interval outside the preset list
	notify                              *checkbox.Checkboxes[string]
	cancel, confirm, repeats            surface
	options                             [len(repeatPeriods)]surface
}

func (d *scheduleDialog) open(now time.Time, reminder, premium bool) {
	*d = scheduleDialog{reminder: reminder, premium: premium, day: now.Add(10 * time.Minute)}
	d.clock.Set(d.day)
	if !reminder {
		d.notify = checkbox.NewCheckboxes([]string{"silent"}, nil, func(values []string) { d.silent = len(values) > 0 })
	}
	d.list.Axis = layout.Vertical
	d.modal.back = func() bool {
		if !d.choosing {
			return false
		}
		d.choose(false)
		return true
	}
	d.modal.Open()
}

// silence sets whether the message goes without a sound, where it is asked.
func (d *scheduleDialog) silence(on bool) {
	if d.notify != nil && on {
		d.silent = true
		d.notify.SetValues([]string{"silent"})
	}
}

func (d *scheduleDialog) choose(on bool) {
	d.choosing = on
	d.list.Position = layout.Position{}
}

func scheduleLimits(now time.Time) (time.Time, time.Time) {
	return now.Add(model.MinScheduleDelay), now.AddDate(1, 0, 0).Add(-time.Second)
}

func (d *scheduleDialog) update(gtx layout.Context, l localization.Catalog) (model.Schedule, bool) {
	d.modal.Update(gtx, false)
	if d.modal.closing {
		return model.Schedule{}, false
	}
	if d.cancel.Clicked(gtx) {
		if d.choosing {
			d.choose(false)
		} else {
			d.modal.Close()
		}
		return model.Schedule{}, false
	}
	if d.choosing {
		for i := range d.options {
			if d.options[i].Clicked(gtx) {
				d.repeat, d.originalRepeat = i, 0
				d.choose(false)
				break
			}
		}
		return model.Schedule{}, false
	}
	first, last := scheduleLimits(gtx.Now)
	d.day = d.calendar.Update(gtx, d.day, first, last)
	enter := d.clock.Update(gtx)
	if d.notify != nil {
		d.notify.Update(gtx)
	}
	if d.premium && d.repeats.Clicked(gtx) {
		d.choose(true)
		return model.Schedule{}, false
	}
	if d.confirm.Clicked(gtx) || enter {
		at, ok := d.clock.On(d.day)
		when := model.Schedule{At: at, Repeat: time.Duration(repeatPeriods[d.repeat].days) * 24 * time.Hour}
		if d.originalRepeat != 0 {
			when.Repeat = d.originalRepeat
		}
		if !ok || at.Before(first) || at.After(last) || when.Validate(1) != nil {
			d.modal.Toast(l.T("schedule.invalid"))
			return model.Schedule{}, false
		}
		d.modal.Close()
		return when, true
	}
	return model.Schedule{}, false
}

func (d *scheduleDialog) layout(gtx layout.Context, l localization.Catalog) {
	d.modal.confirms(&d.confirm.click)
	d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(376), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			title, action := "schedule.title", "schedule.confirm"
			if d.reminder {
				title, action = "schedule.remind_title", "schedule.remind"
			}
			if d.notify == nil && !d.reminder {
				title, action = "schedule.reschedule", "composer.save"
			}
			if d.choosing {
				title = "schedule.repeat"
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T(title), token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 1)
				}), vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					if d.choosing {
						return d.list.Layout(gtx, len(repeatPeriods), func(gtx layout.Context, i int) layout.Dimensions {
							gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(48)))
							return menuCheckRow(gtx, &d.options[i], iconRepeat, repeatLabel(l, i), nil, true, d.originalRepeat == 0 && i == d.repeat, true)
						})
					}
					return d.list.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return d.fields(gtx, l)
					})
				}), vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.cancel, l.T("history.cancel")) }),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							if d.choosing {
								return layout.Dimensions{}
							}
							return filledButton(gtx, &d.confirm, l.T(action)+" · "+dayOfMonth(l, d.day, gtx.Now, false))
						}))
				}))
		}, 16)
	})
}

func (d *scheduleDialog) fields(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	first, last := scheduleLimits(gtx.Now)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.calendar.Layout(gtx, l, d.day, first, last) }),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.clock.Layout(gtx, l) }),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if !d.premium {
				return layout.Dimensions{}
			}
			text := l.T("schedule.repeat")
			if d.originalRepeat == 0 {
				text += " · " + repeatLabel(l, d.repeat)
			}
			return actionRow(gtx, &d.repeats, iconRepeat, text)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if d.notify == nil {
				return layout.Dimensions{}
			}
			return d.notify.Layout(gtx, map[string]string{"silent": l.T("schedule.silent")})
		}))
}
