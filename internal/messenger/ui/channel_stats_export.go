// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/savefile"
)

type statsExport struct {
	pending bool
	result  chan statsExportResult
	loader  loadingIndicator
	choose  func(context.Context, string, string) (string, error)
}
type statsExportResult struct {
	path    string
	partial bool
	err     error
}

func (e *statsExport) busy() bool { return e.pending || e.result != nil }

func statsFilename(title string, id int, now time.Time) string {
	name := []rune(strings.TrimSpace(title))
	stem := string(name[:min(48, len(name))])
	if id > 0 {
		stem += "_" + strconv.Itoa(id)
	}
	return savefile.SafeName(stem + "_" + now.Format("2006-01-02") + ".xlsx")
}

// A pending export drains the same queue as the page. Only immutable
// datasets are handed to the writer, never the state of their controls.
func (d *channelStats) updateExport(gtx layout.Context, l localization.Catalog) {
	p := d.page
	e := &p.export
	select {
	case r := <-e.result:
		e.result = nil
		if r.err != nil {
			d.modal.Toast(l.T("stats.export_error"))
		} else if r.path != "" {
			key := "stats.export_done"
			if r.partial {
				key = "stats.export_partial"
			}
			d.modal.Toast(l.Format(key, map[string]string{"file": r.path}))
		}
	default:
	}
	if !e.pending || p.graphResult != nil || p.err != nil || p.results != nil {
		return
	}
	for _, g := range p.graphs {
		if g.Token != "" {
			return
		}
	}
	e.pending = false
	metrics := chatMetrics(p.data)
	if p.postID.ID != 0 {
		metrics = postMetrics(p.post)
	}
	graphs := make([]model.StatsSeries, 0, len(p.graphs))
	for _, g := range p.graphs {
		graphs = append(graphs, *g)
	}
	partial := len(graphs) != len(p.data.Graphs) || p.post.GraphError != nil
	name := statsFilename(l.ChatTitle(d.chat), p.postID.ID, gtx.Now)
	choose := e.choose
	if choose == nil {
		choose = chooseSavePath
	}
	result := make(chan statsExportResult, 1)
	e.result = result
	ctx, invalidate := p.ctx, d.invalidate
	go func() {
		defer crash.Recover("export statistics", func(err *crash.Panic) { result <- statsExportResult{err: err}; invalidate() })
		path, err := choose(ctx, name, l.T("stats.workbook"))
		if path != "" && err == nil {
			path, err = finishExport(path, saveStatistics(ctx, path, l, metrics, graphs))
		}
		result <- statsExportResult{path, partial, err}
		invalidate()
	}()
}

func saveStatistics(ctx context.Context, path string, l localization.Catalog, metrics []statsMetric, graphs []model.StatsSeries) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := statsWorkbook(ctx, f, l, metrics, graphs); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
