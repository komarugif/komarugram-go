// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"image"
	"io"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf16"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

func TestStatsWorkbook(t *testing.T) {
	c := model.Chart{X: []int64{86400000, 172800000}, Lines: []model.ChartLine{
		{Name: "=SUM(2,3) & <test>", Hidden: true, Y: []int64{42, 43}}, {Name: "@item", Y: []int64{1, 2}}}}
	series := model.StatsSeries{Name: "instant", StatsGraph: model.StatsGraph{Chart: c}}
	var buf bytes.Buffer
	if err := statsWorkbook(t.Context(), &buf, localization.For("ru"), []statsMetric{{"views", model.StatsValue{Current: 1234.5, Previous: 1}}}, []model.StatsSeries{series, series}); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range z.File {
		f, err := part.Open()
		if err != nil {
			t.Fatal(err)
		}
		data, err := io.ReadAll(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		var root struct {
			Sheets []struct {
				Name string `xml:"name,attr"`
			} `xml:"sheets>sheet"`
			Rows []struct {
				Cells []struct {
					Type    string  `xml:"t,attr"`
					Style   int     `xml:"s,attr"`
					Text    string  `xml:"is>t"`
					Value   string  `xml:"v"`
					Formula *string `xml:"f"`
				} `xml:"c"`
			} `xml:"sheetData>row"`
		}
		if err := xml.Unmarshal(data, &root); err != nil {
			t.Fatal(part.Name, err)
		}
		switch part.Name {
		case "xl/workbook.xml":
			if len(root.Sheets) != 3 || root.Sheets[0].Name != "Обзор" || root.Sheets[1].Name == root.Sheets[2].Name {
				t.Fatal(root.Sheets)
			}
		case "xl/worksheets/sheet1.xml":
			if len(root.Rows) != 2 || root.Rows[1].Cells[1].Value != "1234.5" || root.Rows[1].Cells[2].Value != "1" {
				t.Fatal(root.Rows)
			}
		case "xl/worksheets/sheet2.xml":
			rows := root.Rows
			if len(rows) != 3 || len(rows[0].Cells) != 3 || rows[1].Cells[0].Style != 2 || rows[1].Cells[0].Value != "25570" || rows[1].Cells[1].Value != "42" {
				t.Fatal(rows)
			}
			for i, line := range c.Lines {
				cell := rows[0].Cells[i+1]
				if cell.Text != line.Name || cell.Formula != nil || cell.Type != "inlineStr" {
					t.Fatal(cell)
				}
			}
		}
	}
	if len(z.File) != 8 {
		t.Fatal("missing workbook parts", len(z.File))
	}
}
func TestStatsNames(t *testing.T) {
	used := map[string]bool{}
	for range 3 {
		name := statsSheetName("'/[]:?*"+strings.Repeat("💡", 30), used)
		if strings.ContainsAny(name, "'/[]:?*") || len(utf16.Encode([]rune(name))) > 31 {
			t.Fatal(name)
		}
	}
	if len(used) != 3 {
		t.Fatal(used)
	}
	got := statsFilename("A/B", 123, time.Date(2026, 12, 27, 0, 0, 0, 0, time.UTC))
	if got != "A_B_123_2026-12-27.xlsx" {
		t.Fatal(got)
	}
}

func TestChannelStatsExport(t *testing.T) {
	h := statsWindow(t, image.Pt(980, 820))
	d := h.a.stats
	d.open(h.a.history.chatShown())
	statsOverviewLoaded(t, h)
	p := d.page
	path := filepath.Join(t.TempDir(), "stats.xlsx")
	p.export.choose = func(context.Context, string, string) (string, error) { return path, nil }
	h.tap(h.a.catalog().T("nav.more"))
	if !d.menu.open {
		t.Fatal("menu closed early")
	}
	h.tap(h.a.catalog().T("stats.export"))
	if d.menu.open {
		t.Fatal("export menu item did not activate")
	}
	waitFor(t, "statistics file", h.frame, func() bool { return !p.export.busy() })
	book, err := zip.OpenReader(path)
	if err != nil {
		t.Fatal(err)
	}
	defer book.Close()
	// Overview and eleven graphs. Both deferred graphs loaded and the
	// one marked unavailable did not leave an empty worksheet.
	if len(book.File) != 17 {
		t.Fatal(len(book.File))
	}
}
