// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"slices"
	"time"
)

func statsChart(s *model.StatsSeries) *chart {
	if s.Error != "" || s.Token == "" && (len(s.Chart.X) == 0 || len(s.Chart.Lines) == 0) {
		return nil
	}
	c := newChart(&s.Chart, "stats.chart."+s.Name)
	switch s.Name {
	case "views_source", "followers_source":
		c.kind = chartBars
	case "languages":
		c.kind = chartShares
	case "interactions", "instant", "story_interactions":
		if len(s.Chart.Lines) == 2 {
			c.kind = chartDual
		}
	case "reactions", "story_reactions":
		c.kind = chartSteps
	}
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
	if index < 0 {
		return
	}
	token := p.graphs[index].Token
	result := make(chan statsGraphResult, 1)
	p.graphResult = result
	store, chat, invalidate := d.store, d.chat.ID, d.invalidate
	ctx, cancel := context.WithTimeout(p.ctx, 35*time.Second)
	go func() {
		defer crash.Recover("statistics graph", func(e *crash.Panic) { result <- statsGraphResult{index: index, err: e}; invalidate() })
		defer cancel()
		g, err := store.StatsGraph(ctx, chat, token, nil)
		result <- statsGraphResult{index, g, err}
		invalidate()
	}()
}

func (d *channelStats) receiveGraph(l localization.Catalog) {
	p := d.page
	select {
	case r := <-p.graphResult:
		p.graphResult = nil
		if errors.Is(r.err, model.ErrStatsReload) && !p.reloaded {
			d.load()
			d.page.reloaded = true
			return
		}
		if errors.Is(r.err, model.ErrStatsAccess) {
			p.err = r.err
			return
		}
		i := r.index
		g := p.graphs[i]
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
