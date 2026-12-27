// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"image/color"
	"testing"
	"time"

	"gio-mw/wdk"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func TestChartDay(t *testing.T) {
	old := time.Local
	defer func() { time.Local = old }()
	day := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	c := newChart(&model.Chart{X: []int64{day.UnixMilli(), day.Add(24 * time.Hour).UnixMilli()}}, "")
	l := localization.For("ru")
	for _, offset := range []int{-8, 10} {
		time.Local = time.FixedZone("local", offset*3600)
		if got := c.date(l, 0, true); got != "1 дек 2026" {
			t.Fatal(got)
		}
	}
}

func chartBounds(t *testing.T, h *columnHarness, c *chart) image.Rectangle {
	t.Helper()
	l := h.a.catalog()
	return semanticsOf(&h.router).node(t, l.T(c.title)+" "+c.rangeText(l)).Desc.Bounds
}

func statsLines(t *testing.T, h *columnHarness) *chart {
	t.Helper()
	p := h.a.stats.page
	if len(p.charts) < 2 {
		t.Fatalf("got %d charts", len(p.charts))
	}
	p.list.ScrollTo(2)
	h.frames(3)
	return p.charts[1]
}

func TestChannelStatsChart(t *testing.T) {
	h := statsWindow(t, phoneSize)
	h.a.stats.open(h.a.history.chatShown())
	statsLoaded(t, h)
	c := statsLines(t, h)
	if c.lines[2].on {
		t.Fatal("hidden line enabled")
	}
	h.tap("Left")
	h.tap("Joined")
	if c.lines[1].on || !c.lines[0].on {
		t.Fatal("last line switched off")
	}
	h.tap("Left")
	h.tap("Invited by other members")
	if !c.lines[1].on || !c.lines[2].on {
		t.Fatal("line not restored")
	}
	at := center(chartBounds(t, h, c))
	f := h.finger()
	f.tap(at)
	if c.selected < 0 {
		t.Fatal("no point on tap")
	}
	f.tap(at)
	if c.selected >= 0 {
		t.Fatal("second tap kept point")
	}
	list := &h.a.stats.page.list
	before := list.Position
	f.down(at)
	end := at.Add(f32.Pt(70, 0))
	f.move(at, end)
	f.up(end)
	if c.selected < 0 || list.Position.First != before.First || list.Position.Offset != before.Offset {
		t.Fatal("horizontal drag lost to list")
	}
	f.down(at)
	end = at.Sub(f32.Pt(0, 100))
	f.move(at, end)
	f.up(end)
	if list.Position.First == before.First && list.Position.Offset == before.Offset {
		t.Fatal("vertical drag did not scroll")
	}
}

func TestChartRangeAndIdle(t *testing.T) {
	h := statsWindow(t, phoneSize)
	h.a.stats.open(h.a.history.chatShown())
	statsLoaded(t, h)
	c := statsLines(t, h)
	r := chartBounds(t, h, c)
	left, right := c.barEdges(r.Dx())
	at := f32.Pt(float32(r.Min.X+(left+right)/2), float32(r.Max.Y+50))
	before := c.from
	span := c.to - c.from
	f := h.finger()
	f.down(at)
	end := at.Sub(f32.Pt(40, 0))
	f.move(at, end)
	f.up(end)
	if c.from >= before || c.to-c.from != span {
		t.Fatal("window", c.from, c.to)
	}
	// Each grip moves independently of the other.
	for _, edge := range []int{-1, 1} {
		left, right = c.barEdges(r.Dx())
		x := left + 3
		if edge > 0 {
			x = right - 3
		}
		at = f32.Pt(float32(r.Min.X+x), at.Y)
		from, to := c.from, c.to
		f.down(at)
		end = at.Add(f32.Pt(float32(edge*20), 0))
		f.move(at, end)
		f.up(end)
		if edge < 0 && (c.from >= from || c.to != to) || edge > 0 && (c.to <= to || c.from != from) {
			t.Fatal("grip", edge, c.from, c.to)
		}
	}
	before = c.from
	queueClick(&h.router, f32.Pt(float32(r.Min.X+3), at.Y))
	h.frames(2)
	if c.from >= before {
		t.Fatal("click outside the window did not move it")
	}
	at = center(r)
	queueClick(&h.router, at)
	h.frames(3)
	if c.selected < 0 {
		t.Fatal("mouse did not select")
	}
	h.animated = true
	h.frames(50)
	h.router.WakeupTime()
	h.frame()
	if wake, ok := h.router.WakeupTime(); ok && !wake.After(h.now) {
		t.Fatal("idle chart requested a frame", wake)
	}
}

func TestChartSmallSeries(t *testing.T) {
	h := statsWindow(t, phoneSize)
	h.a.stats.open(h.a.history.chatShown())
	statsLoaded(t, h)
	for _, ys := range [][]int64{{0}, {5, 5}, {-1, 4, -1}, {0, 0, 0}} {
		data := model.Chart{X: make([]int64, len(ys)), Lines: []model.ChartLine{{Name: "Series", Y: ys, Hidden: true}}}
		c := newChart(&data, "stats.chart.growth")
		h.a.stats.page.charts = []*chart{c}
		h.a.stats.page.list.ScrollTo(1)
		h.frames(2)
		h.finger().tap(center(chartBounds(t, h, c)))
		if c.selected < 0 || !c.lines[0].on {
			t.Fatal("cannot inspect series", ys)
		}
	}
}

func renderStatsLines(t *testing.T, h *columnHarness, dir string, save func(string)) {
	t.Helper()
	c := statsLines(t, h)
	save("lines")
	r := chartBounds(t, h, c)
	for _, p := range []struct {
		name string
		x    int
	}{{"left", r.Min.X + 3}, {"middle", r.Min.X + r.Dx()/2}, {"right", r.Max.X - 3}} {
		queueClick(&h.router, f32.Pt(float32(p.x), center(r).Y))
		save(p.name)
	}
	h.dark = true
	save("lines-dark")
	h.dark = false
	hoverLabel(t, &h.router, "Joined")
	save("hover-toggle")
	left, _ := c.barEdges(r.Dx())
	move := func(x, y int) {
		h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(float32(x), float32(y))})
	}
	move(r.Max.X-90, r.Min.Y+36)
	save("hover-details")
	move(r.Min.X+left+3, r.Max.Y+50)
	save("hover-handle")
	c.selected = -1
	h.tap("Left")
	save("disabled")
	h.tap("Left")
	h.a.setLanguage("en")
	save("english")
	h.a.setLanguage("ru")
	h.animated = true
	h.frames(3)
	strip := filmstrip{h: h, dir: dir, area: image.Rect(r.Min.X-10, r.Min.Y-6, r.Max.X+10, r.Max.Y+174), scale: 1, cols: 2}
	h.tap("Left")
	strip.film(6, 3)
	strip.save("toggle-motion")
	f := h.finger()
	at := f32.Pt(float32(r.Min.X+left+3), float32(r.Max.Y+50))
	f.down(at)
	for i := range 6 {
		end := at.Sub(f32.Pt(float32(10*i), 0))
		f.send(pointer.Move, end)
		h.frames(2)
		strip.take()
	}
	f.up(at.Sub(f32.Pt(50, 0)))
	strip.save("range-motion")
	h.animated = false
	h.a.stats.page.list.ScrollTo(4)
	save("hours")
	h.dark = true
	save("hours-dark")
	h.dark = false
}

func BenchmarkChartRange(b *testing.B) {
	data := model.Chart{X: make([]int64, 365), From: 180, To: 364}
	for i := range data.X {
		data.X[i] = int64(i+1) * 86400000
	}
	for i := range 50 {
		line := model.ChartLine{Y: make([]int64, 365), Name: "Series", Color: color.NRGBA{B: 200, A: 255}}
		for j := range line.Y {
			line.Y[j] = int64((j*37 + i*11) % 100)
		}
		data.Lines = append(data.Lines, line)
	}
	for _, name := range []string{"redraw", "cached"} {
		b.Run(name, func(b *testing.B) {
			c := newChart(&data, "stats.chart.growth")
			var ops op.Ops
			var router input.Router
			l := localization.For("en")
			gtx := layout.Context{Ops: &ops, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}, Constraints: layout.Exact(image.Pt(584, 2000))}
			wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, appColors{}.scheme(false)))
			wdk.SetAnimationsEnabled(gtx, false)
			draw := func() {
				ops.Reset()
				gtx.Source = router.Source()
				c.layout(gtx, l)
				router.Frame(&ops)
			}
			draw()
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				if name == "redraw" {
					c.plot.key = chartCacheKey{}
					c.mini.key = chartCacheKey{}
				}
				c.from = float64(180 - i%160)
				draw()
			}
		})
	}
}

type statsGraphStore struct {
	model.StatsStore
	fail bool
}

func (s statsGraphStore) ChatStats(ctx context.Context, chat int64) (model.ChatStats, error) {
	data, err := s.StatsStore.ChatStats(ctx, chat)
	if err == nil {
		data.Graphs[8].StatsGraph, err = s.StatsStore.StatsGraph(ctx, chat, "instant", nil)
	}
	return data, err
}
func (s statsGraphStore) StatsGraph(ctx context.Context, chat int64, token string, x *int64) (model.StatsGraph, error) {
	if s.fail && token == "views_source" {
		return model.StatsGraph{}, context.DeadlineExceeded
	}
	return s.StatsStore.StatsGraph(ctx, chat, token, x)
}
func TestChannelStatsGraphs(t *testing.T) {
	h := statsWindow(t, phoneSize)
	d := h.a.stats
	orig := d.store
	for _, fail := range []bool{false, true} {
		d.store = statsGraphStore{orig, fail}
		d.open(h.a.history.chatShown())
		statsLoaded(t, h)
		p := d.page
		want := 12
		if fail {
			want--
		}
		if len(p.charts) != want {
			t.Fatal(len(p.charts))
		}
		for i, c := range p.charts {
			if len(c.lines) == 0 || p.graphs[i].Token != "" {
				t.Fatal("unloaded", c.title)
			}
			if c.kind == chartDual {
				clear(c.data.Lines[0].Y)
				p.list.ScrollTo(i + 1)
				h.frames(2)
				h.finger().tap(center(chartBounds(t, h, c)))
				if c.selected < 0 {
					t.Fatal("zero line blocked selection")
				}
			}
		}
		h.escape()
	}
}

func renderStatsKinds(t *testing.T, h *columnHarness, save func(string)) {
	t.Helper()
	d := h.a.stats
	orig := d.store
	d.store = statsGraphStore{orig, false}
	d.open(h.a.history.chatShown())
	statsLoaded(t, h)
	d.store = orig
	p := d.page
	seen := map[chartKind]bool{chartLines: true}
	for i, c := range p.charts {
		p.list.ScrollTo(i + 1)
		name := p.graphs[i].Name
		save(name)
		h.dark = true
		save(name + "-dark")
		h.dark = false
		if seen[c.kind] {
			continue
		}
		seen[c.kind] = true
		for _, at := range []struct {
			name  string
			point float64
		}{{"left", c.from}, {"middle", (c.from + c.to) / 2}, {"right", c.to}} {
			c.selected = int(at.point)
			save(name + "-" + at.name)
		}
		c.selected = -1
		c.lines[1].on = false
		save(name + "-disabled")
		c.lines[1].on = true
	}
	// Draw a reserved card before its reply.
	p.list.ScrollTo(5)
	origChart := p.charts[4]
	p.charts[4] = newChart(&model.Chart{}, origChart.title)
	save("graph-loading")
	p.charts[4] = origChart
}

func selectStatsDay(t *testing.T, h *columnHarness, index int) *chart {
	t.Helper()
	p := h.a.stats.page
	p.list.ScrollTo(index + 1)
	c := p.charts[index]
	c.selected = -1
	h.frames(3)
	h.finger().tap(center(chartBounds(t, h, c)))
	if c.selected < 0 {
		t.Fatal("point not selected")
	}
	return c
}
func zoomLabel(h *columnHarness, c *chart) string {
	l := h.a.catalog()
	return l.Format("stats.zoom", map[string]string{"date": c.date(l, c.selected, true)})
}
func TestChannelStatsZoom(t *testing.T) {
	h := statsWindow(t, phoneSize)
	d := h.a.stats
	d.open(h.a.history.chatShown())
	statsLoaded(t, h)
	c := selectStatsDay(t, h, 1)
	from, to := c.from, c.to
	stamp := c.data.X[c.selected]
	h.tap(zoomLabel(h, c))
	waitFor(t, "zoom", h.frame, func() bool { return c.zoomed })
	if c.child.data.X[0] != stamp {
		t.Fatal("wrong timestamp")
	}
	h.tap("Отдалить")
	if c.zoomed || c.from != from || c.to != to {
		t.Fatal("zoom lost original range")
	}
	series := d.page.graphs[6]
	series.StatsGraph, _ = d.store.StatsGraph(t.Context(), 8, "weekdays", nil)
	d.page.charts[6] = statsChart(series)
	c = selectStatsDay(t, h, 6)
	h.tap(zoomLabel(h, c))
	if !c.zoomed || c.child.pie == nil || len(c.child.data.X) != 7 || c.child.from != c.child.to {
		t.Fatal("short pie window")
	}
	h.escape()
	if c.zoomed || !d.shown() {
		t.Fatal("escape missed zoom")
	}
}
func TestChartPiePercent(t *testing.T) {
	for _, values := range [][]float64{{3}, {1, 1, 1}, {5, 40, 9, 80}, {0, 0}} {
		pct, sum := piePercent(values)
		total := 0
		for _, n := range pct {
			total += n
		}
		if sum > 0 && total != 100 || sum == 0 && total != 0 {
			t.Fatal(pct)
		}
	}
}
func renderStatsZoom(t *testing.T, h *columnHarness, dir string, save func(string)) {
	t.Helper()
	c := selectStatsDay(t, h, 1)
	h.tap(zoomLabel(h, c))
	waitFor(t, "zoom", h.frame, func() bool { return c.zoomed })
	save("zoom")
	h.tap("Отдалить")
	c = selectStatsDay(t, h, 6)
	r := chartBounds(t, h, c)
	hoverLabel(t, &h.router, zoomLabel(h, c))
	save("zoom-hover")
	h.animated = true
	h.tap(zoomLabel(h, c))
	strip := filmstrip{h: h, dir: dir, area: image.Rect(r.Min.X-10, r.Min.Y-60, r.Max.X+10, r.Max.Y+145), scale: 1, cols: 2}
	strip.film(6, 3)
	strip.save("zoom-motion")
	h.animated = false
	save("pie")
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(r).Add(f32.Pt(50, -34))})
	save("pie-hover")
	h.dark = true
	save("pie-dark")
	h.dark = false
	for i := 1; i < len(c.child.lines); i++ {
		c.child.lines[i].on = false
	}
	save("pie-single")
	h.escape()
	data := &model.Chart{X: []int64{0}}
	for i := range 32 {
		line := c.data.Lines[i%len(c.data.Lines)]
		line.Y = []int64{1}
		data.Lines = append(data.Lines, line)
	}
	many := newChart(data, c.title)
	many.pie = &chartPie{picked: -1}
	c.child, c.zoomed = many, true
	save("pie-many")
	h.escape()
}
