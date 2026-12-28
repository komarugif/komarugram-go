// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/gesture"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
)

// calendar keeps the month in view. The caller owns the selected day
// and the inclusive limits, all in the same time zone.
type calendar struct {
	month      time.Time
	prev, next surface
	days       [31]surface
}

// Compare civil days, even across a daylight saving transition.
func calendarDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 12, 0, 0, 0, t.Location())
}

func monthStart(t time.Time) time.Time {
	return time.Date(t.Year(), t.Month(), 1, 12, 0, 0, 0, t.Location())
}

func (c *calendar) Update(gtx layout.Context, selected, first, last time.Time) time.Time {
	if c.month.IsZero() {
		c.month = monthStart(selected)
	}
	first, last = calendarDay(first), calendarDay(last)
	if c.prev.Clicked(gtx) {
		c.month = c.month.AddDate(0, -1, 0)
	}
	if c.next.Clicked(gtx) {
		c.month = c.month.AddDate(0, 1, 0)
	}
	if c.month.Before(monthStart(first)) {
		c.month = monthStart(first)
	}
	if c.month.After(last) {
		c.month = monthStart(last)
	}
	for i := range c.days {
		if c.days[i].Clicked(gtx) {
			day := c.month.AddDate(0, 0, i)
			if day.Month() == c.month.Month() && !day.Before(first) && !day.After(last) {
				return day
			}
		}
	}
	return selected
}

func (c *calendar) Layout(gtx layout.Context, l localization.Catalog, selected, first, last time.Time) layout.Dimensions {
	sc := scheme(gtx)
	first, last, selected = calendarDay(first), calendarDay(last), calendarDay(selected)
	today := calendarDay(gtx.Now.In(selected.Location()))
	w := gtx.Constraints.Max.X
	cell := min(gtx.Dp(44), w/7)
	header, week := min(gtx.Dp(44), w/3), gtx.Dp(28)
	arrow := func(x int, s *surface, icon wdk.IconWidget, name string, enabled bool) {
		inRect(gtx, image.Rect(x, 0, x+header, header), func(gtx layout.Context) layout.Dimensions {
			col := sc.Primary.Color
			if !enabled {
				gtx = gtx.Disabled()
				col = sc.Surface.OnColor.SetOpacity(.38)
			}
			return s.Layout(gtx, gtx.Constraints.Max, surfaceStyle{radius: header / 2, content: col, background: col.SetOpacity(0), button: name}, func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return icon(gtx, col) })
			})
		})
	}
	arrow(0, &c.prev, iconChevronLeft, l.T("calendar.previous"), c.month.After(first))
	arrow(w-header, &c.next, iconChevron, l.T("calendar.next"), !c.month.AddDate(0, 1, 0).After(last))
	year := strconv.Itoa(c.month.Year())
	title := l.Format("calendar.month_year", map[string]string{"month": l.T(fmt.Sprintf("calendar.month.%d", c.month.Month())), "year": year})
	inRect(gtx, image.Rect(header, 0, w-header, header), func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
		})
	})
	for i := range 7 {
		inRect(gtx, image.Rect(i*w/7, header, (i+1)*w/7, header+week), func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("weekday."+strconv.Itoa((i+1)%7)), token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
			})
		})
	}
	start := (int(c.month.Weekday()) + 6) % 7
	count := c.month.AddDate(0, 1, -1).Day()
	month := l.T(fmt.Sprintf("date.month_of.%d", c.month.Month()))
	for i := range count {
		date := c.month.AddDate(0, 0, i)
		col, row := (start+i)%7, (start+i)/7
		y := header + week + row*cell
		inRect(gtx, image.Rect(col*w/7, y, (col+1)*w/7, y+cell), func(gtx layout.Context) layout.Dimensions {
			size := gtx.Constraints.Max
			d := max(0, cell-gtx.Dp(4))
			circle := image.Rectangle{Max: image.Pt(d, d)}.Add(size.Sub(image.Pt(d, d)).Div(2))
			fg, bg := sc.Surface.OnColor, sc.Surface.OnColor.SetOpacity(0)
			picked := date.Equal(selected)
			switch {
			case date.Before(first) || date.After(last):
				gtx = gtx.Disabled()
				fg = fg.SetOpacity(.38)
			case picked:
				fg, bg = sc.Primary.OnColor, sc.Primary.Color
			case date.Equal(today):
				fg, bg = sc.Primary.Color, sc.Primary.Color.SetOpacity(.12)
			}
			day := strconv.Itoa(i + 1)
			name := l.Format("date.month_day_year", map[string]string{"day": day, "month": month, "year": year})
			return c.days[i].Layout(gtx, size, surfaceStyle{area: circle, radius: d / 2, background: bg, content: fg, button: name, checkable: true, selected: picked}, func(gtx layout.Context) layout.Dimensions {
				return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return label(gtx, day, token.TypestyleBodyMedium, fg, 1) })
			})
		})
	}
	return layout.Dimensions{Size: image.Pt(w, header+week+cell*((start+count+6)/7))}
}

// timePicker edits a local wall clock time, independently of date limits.
type timePicker struct {
	hours, minutes, focused *textField
	click                   gesture.Click
}

func (p *timePicker) Set(t time.Time) {
	field := func(text string) *textField {
		f := newNumberField("0123456789", key.HintNumeric)
		f.editor.MaxLen = 2
		fillField(&f.editor, text)
		return f
	}
	p.focused = nil
	p.hours, p.minutes = field(t.Format("15")), field(t.Format("04"))
}

func (p *timePicker) Update(gtx layout.Context) bool {
	for {
		if _, ok := p.click.Update(gtx.Source); !ok {
			break
		}
	}
	if p.hours.Submitted(gtx) {
		p.minutes.Focus(gtx)
	}
	submit := p.minutes.Submitted(gtx)
	// The editor moves its caret again on mouse release. Wait for it
	// before selecting both digits on the first click into a field.
	if !p.click.Pressed() {
		var focus *textField
		for _, f := range []*textField{p.hours, p.minutes} {
			if gtx.Focused(&f.editor) {
				focus = f
			}
		}
		if focus != p.focused && focus != nil {
			focus.editor.SetCaret(0, focus.editor.Len())
		}
		p.focused = focus
	}
	return submit
}

// On rejects a nonexistent local time instead of letting time.Date
// silently move the selection by an hour at a daylight saving gap.
func (p *timePicker) On(day time.Time) (time.Time, bool) {
	h, he := strconv.Atoi(p.hours.Text())
	m, me := strconv.Atoi(p.minutes.Text())
	if he != nil || me != nil || h < 0 || m < 0 || h > 23 || m > 59 {
		return time.Time{}, false
	}
	t := time.Date(day.Year(), day.Month(), day.Day(), h, m, 0, 0, day.Location())
	return t, t.Hour() == h && t.Minute() == m && t.Day() == day.Day()
}

func (p *timePicker) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	field := func(f *textField, name string, limit int) layout.FlexChild {
		return layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			n, err := strconv.Atoi(f.Text())
			return f.Layout(gtx, l.T(name), err != nil || n > limit)
		})
	}
	dims := layout.Flex{}.Layout(gtx, field(p.hours, "calendar.hours", 23), layout.Rigid(layout.Spacer{Width: 12}.Layout), field(p.minutes, "calendar.minutes", 59))
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	p.click.Add(gtx.Ops)
	return dims
}
