// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"slices"
	"time"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func statsChart(s *model.StatsSeries) *chart {
	if s.Error != "" || s.Token == "" && (len(s.Chart.X) == 0 || len(s.Chart.Lines) == 0) {
		return nil
	}
	c := newChart(&s.Chart, "stats.chart."+s.Name)
	switch s.Name {
	case "views_source", "followers_source", "members_source", "messages":
		c.kind = chartBars
	case "languages", "group_languages", "weekdays":
		c.kind = chartShares
	case "interactions", "instant", "story_interactions", "actions":
		if len(s.Chart.Lines) == 2 {
			c.kind = chartDual
		}
	case "reactions", "story_reactions":
		c.kind = chartSteps
	}
	c.zoomable = s.ZoomToken != "" || c.kind == chartShares
	return c
}

func (p *statsPage) setCharts() {
	for i := range p.data.Graphs {
		g := &p.data.Graphs[i]
		if c := statsChart(g); c != nil {
			p.charts = append(p.charts, c)
			p.graphs = append(p.graphs, g)
		}
	}
}

type statsGraphResult struct {
	index int
	zoom  int
	graph model.StatsGraph
	err   error
}

// Only the page that issued the request owns its inbox. Never hold the
// page itself in the worker while it waits on the network.
func (d *channelStats) requestGraph() {
	p := d.page
	if p.graphResult != nil || p.err != nil {
		return
	}
	pos := p.list.Position
	index := -1
	zoom := -1
	for i, c := range p.charts {
		if c.zoomPoint >= 0 {
			index, zoom = i, c.zoomPoint
			break
		}
	}
	if zoom < 0 {
		for i, g := range p.graphs {
			if g.Token == "" {
				continue
			}
			if index < 0 {
				index = i
			}
			if i+1 >= pos.First && i+1 < pos.First+pos.Count {
				index = i
				break
			}
		}
	}
	if index < 0 {
		return
	}
	token := p.graphs[index].Token
	var x *int64
	if zoom >= 0 {
		token = p.graphs[index].ZoomToken
		stamp := p.charts[index].data.X[zoom]
		x = &stamp
	}
	result := make(chan statsGraphResult, 1)
	p.graphResult = result
	store, chat, invalidate := d.store, d.chat.ID, d.invalidate
	ctx, cancel := context.WithTimeout(p.ctx, 35*time.Second)
	go func() {
		defer crash.Recover("statistics graph", func(e *crash.Panic) { result <- statsGraphResult{index: index, zoom: zoom, err: e}; invalidate() })
		defer cancel()
		g, err := store.StatsGraph(ctx, chat, token, x)
		result <- statsGraphResult{index, zoom, g, err}
		invalidate()
	}()
}

func (d *channelStats) receiveGraph(l localization.Catalog) {
	p := d.page
	select {
	case r := <-p.graphResult:
		p.graphResult = nil
		if errors.Is(r.err, model.ErrStatsReload) && !p.reloaded {
			if r.zoom >= 0 {
				d.modal.Toast(l.T("stats.updated"))
			}
			d.load()
			d.page.export.pending = p.export.pending
			d.page.reloaded = true
			return
		}
		if errors.Is(r.err, model.ErrStatsAccess) {
			p.err = r.err
			return
		}
		i := r.index
		g := p.graphs[i]
		if r.zoom >= 0 {
			c := p.charts[i]
			c.zoomPoint = -1
			switch {
			case r.err != nil:
				d.modal.Toast(statsErrorText(l, r.err))
			case r.graph.Error != "":
				d.modal.Toast(r.graph.Error)
			case len(r.graph.Chart.X) == 0 || len(r.graph.Chart.Lines) == 0:
				d.modal.Toast(l.T("stats.error"))
			default:
				child := statsChart(&model.StatsSeries{Name: g.Name, StatsGraph: r.graph})
				child.zoomable = false
				child.zoomDay = c.date(l, r.zoom, true)
				c.child, c.zoomed = child, true
			}
			return
		}
		if r.err != nil || r.graph.Token != "" {
			d.modal.Toast(statsErrorText(l, r.err))
			r.graph = model.StatsGraph{Error: "unavailable"}
		}
		g.StatsGraph = r.graph
		if c := statsChart(g); c != nil {
			p.charts[i] = c
		} else {
			// Keep the first visible card anchored if an earlier one disappears.
			pos := &p.list.Position
			if i+1 < pos.First {
				pos.First--
			} else if i+1 == pos.First {
				pos.Offset = 0
			}
			p.graphs = slices.Delete(p.graphs, i, i+1)
			p.charts = slices.Delete(p.charts, i, i+1)
		}
	default:
	}
}
