// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"

	"gio-mw/token"
	"gio-mw/widget/slider"
	"gio-mw/widget/toggle"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/settingrules"
)

type journalSettings struct {
	get   func() preferences.Journal
	set   func(preferences.Journal)
	opts  *toggle.Toggle[string]
	days  *slider.Slider
	stops []int
}

func (j *journalSettings) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	v := j.get()
	if j.opts == nil {
		j.opts = toggle.NewToggle([]string{"on", "sidebar"}, nil, func(values []string) {
			p := j.get()
			p.On, p.Sidebar = slices.Contains(values, "on"), slices.Contains(values, "sidebar")
			j.set(p)
		})
	}
	var want []string
	if v.On {
		want = append(want, "on")
	}
	if v.Sidebar {
		want = append(want, "sidebar")
	}
	if !slices.Equal(want, j.opts.GetValues()) {
		j.opts.SetValues(want)
	}
	if !slices.Contains(j.stops, v.Days) {
		j.stops = slices.Clone(settingrules.JournalDays)
		if !slices.Contains(j.stops, v.Days) {
			j.stops = append(j.stops, v.Days)
			slices.Sort(j.stops)
		}
		j.days = slider.StandardSlider(j.stops, v.Days, func(n int) { p := j.get(); p.Days = n; j.set(p) })
	}
	if j.days.GetValue() != v.Days {
		j.days.SetValue(v.Days)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("journal.title"), token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
		}),
		vspace(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("journal.body"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return j.opts.Layout(gtx, map[string]string{"on": l.T("journal.record"), "sidebar": l.T("journal.sidebar")})
		}),
		vspace(8),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.Format("journal.keep", map[string]string{"days": l.Count("duration.days", v.Days, nil)}), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
		}),
		layout.Rigid(j.days.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("journal.hint"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		}),
	)
}
