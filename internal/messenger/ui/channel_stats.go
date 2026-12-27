// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"math"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/widget/scroll"
	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// channelStats owns one dialog over the window. Each opening gets its
// own inbox, so a late reply can never populate another chat's page.
type channelStats struct {
	store        model.StatsStore
	host         *statsHost
	previous     *statsPage
	backButton   surface
	slide        pageSlide
	menu         statsMenu
	nextPost     model.StatsPostID
	invalidate   func()
	modal        modal
	close, retry surface
	chat         model.Chat
	page         *statsPage
	layingOut    bool
}

type statsPage struct {
	export      statsExport
	postID      model.StatsPostID
	post        model.PostStats
	rows        statsRows
	charts      []*chart
	graphs      []*model.StatsSeries
	graphResult chan statsGraphResult
	ctx         context.Context
	reloaded    bool
	list        scroll.List
	loader      loadingIndicator
	stop        context.CancelFunc
	results     <-chan statsResult
	data        model.ChatStats
	err         error
}
type statsResult struct {
	data model.ChatStats
	post model.PostStats
	err  error
}

func (d *channelStats) shown() bool { return d != nil && d.modal.Shown() }

func (d *channelStats) open(chat model.Chat) {
	d.begin(chat, model.StatsPostID{})
}

func (d *channelStats) openPost(chat model.Chat, id model.StatsPostID) {
	d.begin(chat, id)
}
func (d *channelStats) begin(chat model.Chat, id model.StatsPostID) {
	if d.page != nil {
		d.dismiss()
	}
	d.chat = chat
	d.modal.back = d.back
	d.modal.Open()
	d.loadPage(id)
}

func (d *channelStats) back() bool {
	if d.menu.open {
		d.menu.open = false
		return true
	}
	if d.page != nil {
		for _, c := range d.page.charts {
			if c.zoomed {
				c.zoomed = false
				return true
			}
		}
	}
	if d.previous != nil {
		d.page.stop()
		d.page, d.previous = d.previous, nil
		return true
	}
	return false
}

func (d *channelStats) load() { d.loadPage(d.page.postID) }
func (d *channelStats) loadPage(id model.StatsPostID) {
	if d.page != nil {
		d.page.stop()
	}
	parent, stop := context.WithCancel(context.Background())
	ctx, cancel := context.WithTimeout(parent, 35*time.Second)
	results := make(chan statsResult, 1)
	d.page = &statsPage{postID: id, list: scroll.List{List: layout.List{Axis: layout.Vertical}}, ctx: parent, stop: stop, results: results}
	store, chat, invalidate := d.store, d.chat.ID, d.invalidate
	go func() {
		defer crash.Recover("channel statistics", func(e *crash.Panic) { results <- statsResult{err: e}; invalidate() })
		defer cancel()
		var r statsResult
		if id.ID > 0 {
			r.post, r.err = store.PostStats(ctx, chat, id)
			r.data.Graphs = r.post.Graphs
		} else {
			r.data, r.err = store.ChatStats(ctx, chat)
		}
		results <- r
		invalidate()
	}()
}

func (d *channelStats) dismiss() {
	if d.page != nil {
		d.page.stop()
	}
	if d.previous != nil {
		d.previous.stop()
	}
	if d.host != nil {
		d.host.previews.media.Release()
		d.host.previews.failed = nil
	}
	*d = channelStats{store: d.store, invalidate: d.invalidate, host: d.host}
}

func (d *channelStats) recoverFrame() bool {
	if d == nil || !d.layingOut {
		return false
	}
	d.dismiss()
	return true
}

func (d *channelStats) layout(gtx layout.Context, l localization.Catalog) {
	if !d.shown() {
		return
	}
	d.layingOut = true
	p := d.page
	select {
	case result := <-p.results:
		p.data, p.err, p.results = result.data, result.err, nil
		p.post = result.post
		p.setCharts()
		if p.err == nil {
			d.startRows()
		}
	default:
	}
	d.receiveGraph(l)
	d.updateRows(gtx, l)
	if d.backButton.Clicked(gtx) {
		d.back()
	}
	d.updateMenu(gtx)
	d.updateExport(gtx, l)
	if d.close.Clicked(gtx) {
		d.modal.Close()
	}
	if d.retry.Clicked(gtx) && p.err != nil && !d.modal.closing {
		d.load()
	}
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		if size.X >= gtx.Dp(listMinWidth+pageMinWidth) {
			size = image.Pt(min(size.X, gtx.Dp(640)), min(size.Y, gtx.Dp(760)))
		}
		gtx.Constraints = layout.Exact(size)
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			defer mediaFrame(gtx, d.host.previews.media)()
			dims := d.slide.layout(gtx, func(gtx layout.Context) pagePath {
				path := pagePath{chat: d.chat.ID}
				if d.page.postID.ID != 0 {
					path.over = pageOverStatsPost
				}
				layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return d.head(gtx, l) }),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions { return d.body(gtx, l) }))
				return path
			})
			d.layoutMenu(gtx, l)
			return dims
		}, 0)
	})
	if !shown {
		d.dismiss()
	} else if d.modal.closing {
		d.page.stop()
		if d.previous != nil {
			d.previous.stop()
		}
	} else if d.nextPost.ID != 0 {
		d.previous, d.page = d.page, nil
		d.loadPage(d.nextPost)
		d.nextPost = model.StatsPostID{}
	} else {
		d.requestGraph()
	}
	d.layingOut = false
}

func statsErrorText(l localization.Catalog, err error) string {
	var wait model.StatsWait
	switch {
	case errors.Is(err, model.ErrStatsDeleted):
		return l.T("stats.deleted")
	case errors.Is(err, model.ErrStatsAccess):
		return l.T("stats.denied")
	case errors.As(err, &wait):
		return l.Format("stats.wait", map[string]string{"time": waitText(wait.Delay, l)})
	default:
		return l.T("stats.error")
	}
}

func (d *channelStats) body(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	p := d.page
	if p.results != nil || p.err != nil {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			if p.results != nil {
				return p.loader.sized(gtx, l, 40)
			}
			return layout.UniformInset(24).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return centeredLabel(gtx, statsErrorText(l, p.err), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 0)
					}),
					vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.retry, l.T("history.retry")) }))
			})
		})
	}
	return p.list.Layout(gtx, 1+len(p.charts)+p.tailCount(), func(gtx layout.Context, i int) layout.Dimensions {
		if i > len(p.charts) {
			return d.tail(gtx, l, i-1-len(p.charts))
		}
		return layout.Inset{Top: 8, Left: 12, Right: 12, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			if i > 0 {
				c := p.charts[i-1]
				return c.height.Card(gtx, func(gtx layout.Context) layout.Dimensions {
					if len(c.data.X) == 0 {
						gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(326)))
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, l.T(c.title), token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 2)
							}),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions { return p.loader.sized(gtx, l, 32) })
							}))
					}
					return c.layout(gtx, l)
				}, 16)
			}
			return card(gtx, func(gtx layout.Context) layout.Dimensions {
				if p.postID.ID > 0 {
					return d.postOverview(gtx, l)
				}
				return p.overview(gtx, l)
			}, 16)
		})
	})
}

func statsNumber(l localization.Catalog, n float64) string {
	s := strconv.FormatFloat(n, 'f', -1, 64)
	return strings.Replace(s, ".", l.T("number.decimal"), 1)
}

func statsDate(l localization.Catalog, t time.Time, year bool) string {
	key := "date.month_day"
	if year {
		key = "date.month_day_year"
	}
	return l.Format(key, map[string]string{"day": strconv.Itoa(t.Day()), "month": l.T("date.month_short." + strconv.Itoa(int(t.Month()))), "year": strconv.Itoa(t.Year())})
}

func statsHeading(gtx layout.Context, title, dates string) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, dates, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
		}))
}

type statsMetric struct {
	key   string
	value model.StatsValue
}

func chatMetrics(b model.ChatStats) []statsMetric {
	if g := b.Group; g != nil {
		return []statsMetric{{"members", g.Members}, {"messages", g.Messages}, {"viewers", g.Viewers}, {"posters", g.Posters}}
	}
	metrics := []statsMetric{
		{"followers", b.Followers}, {"notifications", model.StatsValue{Current: b.Notifications}},
		{"views", b.Views}, {"story_views", b.StoryViews},
		{"shares", b.Shares}, {"story_shares", b.StoryShares},
	}
	if b.Reactions != (model.StatsValue{}) {
		metrics = append(metrics, statsMetric{"reactions", b.Reactions})
	}
	metrics = append(metrics, statsMetric{"story_reactions", b.StoryReactions})
	return metrics
}

func (p *statsPage) overview(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	b := p.data
	return statsGrid(gtx, l, chatMetrics(b), func(gtx layout.Context) layout.Dimensions {
		return statsHeading(gtx, l.T("stats.overview"), statsDate(l, b.Start, true)+" — "+statsDate(l, b.End, true))
	})
}
func statsGrid(gtx layout.Context, l localization.Catalog, metrics []statsMetric, head layout.Widget) layout.Dimensions {
	cells := make([]layout.Widget, len(metrics))
	for i, m := range metrics {
		cells[i] = func(gtx layout.Context) layout.Dimensions { return m.layout(gtx, l) }
	}
	return metricGrid(gtx, head, cells...)
}

// metricGrid draws the cells of an overview under its head, two in a row.
func metricGrid(gtx layout.Context, head layout.Widget, cells ...layout.Widget) layout.Dimensions {
	rows := []layout.FlexChild{layout.Rigid(head)}
	for i := 0; i < len(cells); i += 2 {
		rows = append(rows, vspace(14), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			cell := func(j int) layout.FlexChild {
				return layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if j >= len(cells) {
						return layout.Dimensions{}
					}
					return cells[j](gtx)
				})
			}
			return layout.Flex{}.Layout(gtx, cell(i), layout.Rigid(layout.Spacer{Width: 10}.Layout), cell(i+1))
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

// A red system accent can make the primary color indistinguishable from a loss.
func statsGrowthColor(gtx layout.Context) token.MatColor {
	if isDark(gtx) {
		return token.NewMatColorFromHexRGB(0x6FCF8E)
	}
	return token.NewMatColorFromHexRGB(0x2E7D32)
}

func (m statsMetric) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	n, prev := m.value.Current, m.value.Previous
	// The overview is the only place to read the full per-post averages.
	// Keep the values Telegram sent, rounding only calculated percentages and changes.
	var value string
	if m.key == "notifications" {
		value = statsNumber(l, math.Round(n*100)/100) + "%"
	} else {
		value = statsNumber(l, n)
	}
	change, col := "", scheme(gtx).Error.Color
	if diff := n - prev; prev != 0 && diff != 0 {
		sign := "−"
		if diff > 0 {
			sign, col = "+", statsGrowthColor(gtx)
		}
		tenths := func(v float64) string { return statsNumber(l, math.Round(math.Abs(v)*10)/10) }
		change = sign + tenths(diff) + " (" + tenths(100*diff/prev) + "%)"
	}
	return metricCell(gtx, value, change, l.T("stats."+m.key), col)
}

// metricCell is a number of an overview over what it counts, with a note in
// col beside it, or under it where there is no room.
func metricCell(gtx layout.Context, value, note, caption string, col token.MatColor) layout.Dimensions {
	sc := scheme(gtx)
	text := func(s string, style token.Typestyle, color token.MatColor) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions { return label(gtx, s, style, color, 2) })
	}
	row := layout.Flex{Alignment: layout.Middle}
	numbers := []layout.FlexChild{text(value, token.TypestyleTitleLarge, sc.Surface.OnColor)}
	if note != "" {
		const gap = 6
		width := measureLabel(gtx, value, token.TypestyleTitleLarge).X + gtx.Dp(gap) + measureLabel(gtx, note, token.TypestyleLabelMedium).X
		if width > gtx.Constraints.Max.X {
			row = layout.Flex{Axis: layout.Vertical}
		} else {
			numbers = append(numbers, layout.Rigid(layout.Spacer{Width: gap}.Layout))
		}
		numbers = append(numbers, text(note, token.TypestyleLabelMedium, col))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return row.Layout(gtx, numbers...)
		}),
		text(caption, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor))
}
