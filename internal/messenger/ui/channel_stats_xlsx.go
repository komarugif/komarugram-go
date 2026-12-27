// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"archive/zip"
	"bufio"
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// Sheet names are unique without regard to case. Excel counts UTF-16
// units, including the suffix added to resolve a collision.
func statsSheetName(name string, used map[string]bool) string {
	name = strings.Map(func(r rune) rune {
		if r < 32 || strings.ContainsRune("[]:*?/\\", r) {
			return '_'
		}
		return r
	}, name)
	name = strings.Trim(name, " '")
	if name == "" {
		name = "Sheet"
	}
	for n := 1; ; n++ {
		suffix := ""
		if n > 1 {
			suffix = " (" + strconv.Itoa(n) + ")"
		}
		left := 31 - len(suffix)
		end := len(name)
		for i, r := range name {
			left -= utf16.RuneLen(r)
			if left < 0 {
				end = i
				break
			}
		}
		sheet := strings.TrimRight(name[:end], " '") + suffix
		key := strings.ToLower(sheet)
		if !used[key] {
			used[key] = true
			return sheet
		}
	}
}

const (
	statsXMLNS     = "http://schemas.openxmlformats.org/spreadsheetml/2006/main"
	statsRelNS     = "http://schemas.openxmlformats.org/officeDocument/2006/relationships"
	statsRelations = `<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">`
	statsStyles    = `<styleSheet xmlns="` + statsXMLNS + `">
<numFmts count="2"><numFmt numFmtId="164" formatCode="yyyy-mm-dd"/><numFmt numFmtId="165" formatCode="yyyy-mm-dd hh:mm"/></numFmts>
<fonts count="2"><font><sz val="11"/><name val="Calibri"/></font><font><b/><sz val="11"/><name val="Calibri"/></font></fonts>
<fills count="2"><fill><patternFill patternType="none"/></fill><fill><patternFill patternType="gray125"/></fill></fills>
<borders count="1"><border/></borders>
<cellStyleXfs count="1"><xf numFmtId="0" fontId="0" fillId="0" borderId="0"/></cellStyleXfs>
<cellXfs count="5">
<xf numFmtId="0" fontId="0" fillId="0" borderId="0" xfId="0"/>
<xf numFmtId="0" fontId="1" fillId="0" borderId="0" xfId="0" applyFont="1"/>
<xf numFmtId="164" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>
<xf numFmtId="165" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>
<xf numFmtId="10" fontId="0" fillId="0" borderId="0" xfId="0" applyNumberFormat="1"/>
</cellXfs><cellStyles count="1"><cellStyle name="Normal" xfId="0" builtinId="0"/></cellStyles></styleSheet>`
)

func statsWorkbook(ctx context.Context, w io.Writer, l localization.Catalog, metrics []statsMetric, graphs []model.StatsSeries) error {
	z := zip.NewWriter(w)
	var types, book, links strings.Builder
	types.WriteString(`<Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types">
<Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/>
<Default Extension="xml" ContentType="application/xml"/>
<Override PartName="/xl/workbook.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"/>
<Override PartName="/xl/styles.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.styles+xml"/>`)
	book.WriteString(`<workbook xmlns="` + statsXMLNS + `" xmlns:r="` + statsRelNS + `"><sheets>`)
	links.WriteString(statsRelations + `<Relationship Id="styles" Type="` + statsRelNS + `/styles" Target="styles.xml"/>`)
	used := map[string]bool{}
	for i := 0; i <= len(graphs); i++ {
		id := i + 1
		title := l.T("stats.overview")
		if i > 0 {
			title = l.T("stats.chart." + graphs[i-1].Name)
		}
		fmt.Fprintf(&types, `<Override PartName="/xl/worksheets/sheet%d.xml" ContentType="application/vnd.openxmlformats-officedocument.spreadsheetml.worksheet+xml"/>`, id)
		fmt.Fprintf(&links, `<Relationship Id="rId%d" Type="%s/worksheet" Target="worksheets/sheet%d.xml"/>`, id, statsRelNS, id)
		book.WriteString(`<sheet name="`)
		if err := xml.EscapeText(&book, []byte(statsSheetName(title, used))); err != nil {
			return err
		}
		fmt.Fprintf(&book, `" sheetId="%d" r:id="rId%d"/>`, id, id)
		part, err := z.Create(fmt.Sprintf("xl/worksheets/sheet%d.xml", id))
		if err != nil {
			return err
		}
		sheet := statsSheet{Writer: bufio.NewWriter(part)}
		sheet.WriteString(xml.Header + `<worksheet xmlns="` + statsXMLNS + `"><sheetViews><sheetView workbookViewId="0"><pane ySplit="1" topLeftCell="A2" activePane="bottomLeft" state="frozen"/></sheetView></sheetViews><sheetFormatPr defaultRowHeight="16" defaultColWidth="22"/><cols><col min="1" max="1" width="36" customWidth="1"/></cols><sheetData>`)
		if i == 0 {
			sheet.overview(l, metrics)
		} else if err := sheet.series(ctx, l, &graphs[i-1].Chart); err != nil {
			return err
		}
		sheet.WriteString("</sheetData></worksheet>")
		if err := sheet.Flush(); err != nil {
			return err
		}
	}
	for _, part := range []struct{ name, data string }{
		{"[Content_Types].xml", types.String() + "</Types>"},
		{"_rels/.rels", statsRelations + `<Relationship Id="rId1" Type="` + statsRelNS + `/officeDocument" Target="xl/workbook.xml"/></Relationships>`},
		{"xl/workbook.xml", book.String() + "</sheets></workbook>"},
		{"xl/_rels/workbook.xml.rels", links.String() + "</Relationships>"},
		{"xl/styles.xml", statsStyles},
	} {
		f, err := z.Create(part.name)
		if err != nil {
			return err
		}
		if _, err = io.WriteString(f, xml.Header+part.data); err != nil {
			return err
		}
	}
	return z.Close()
}

type statsSheet struct {
	*bufio.Writer
	row, col int
}

func (s *statsSheet) begin() {
	s.row++
	s.col = 0
	fmt.Fprintf(s, `<row r="%d">`, s.row)
}
func (s *statsSheet) cell(style int) {
	s.col++
	var col string
	for n := s.col; n > 0; n = (n - 1) / 26 {
		col = string(rune('A'+(n-1)%26)) + col
	}
	fmt.Fprintf(s, `<c r="%s%d" s="%d"`, col, s.row, style)
}

// Names are untrusted, including those starting with formula markers.
func (s *statsSheet) text(value string) {
	style := 0
	if s.row == 1 {
		style = 1
	}
	s.cell(style)
	s.WriteString(` t="inlineStr"><is><t xml:space="preserve">`)
	xml.EscapeText(s, []byte(value))
	s.WriteString("</t></is></c>")
}
func (s *statsSheet) number(value float64, style int) {
	s.cell(style)
	s.WriteString("><v>" + strconv.FormatFloat(value, 'f', -1, 64) + "</v></c>")
}
func (s *statsSheet) overview(l localization.Catalog, metrics []statsMetric) {
	s.begin()
	for _, key := range []string{"metric", "current", "previous"} {
		s.text(l.T("stats." + key))
	}
	s.WriteString("</row>")
	for _, m := range metrics {
		s.begin()
		s.text(l.T("stats." + m.key))
		if m.key == "notifications" {
			s.number(m.value.Current/100, 4)
		} else {
			s.number(m.value.Current, 0)
			switch m.key {
			case "post_views", "post_reactions", "public", "private":
			// Telegram gives totals for one post, with no preceding period.
			default:
				s.number(m.value.Previous, 0)
			}
		}
		s.WriteString("</row>")
	}
}
func (s *statsSheet) series(ctx context.Context, l localization.Catalog, c *model.Chart) error {
	s.begin()
	hours := len(c.X) > 0 && c.X[0] >= 0 && c.X[0] < 24
	if hours {
		s.text(l.T("stats.hour"))
	} else {
		s.text(l.T("stats.date"))
	}
	for _, line := range c.Lines {
		s.text(line.Name)
	}
	s.WriteString("</row>")
	const day = int64(24 * time.Hour / time.Millisecond)
	intraday := len(c.X) > 1 && c.X[1]-c.X[0] < day
	for i, x := range c.X {
		if err := ctx.Err(); err != nil {
			return err
		}
		s.begin()
		if hours {
			s.number(float64(x), 0)
		} else {
			// Excel serial dates count days from 1899-12-30. Daily points are
			// UTC calendar dates, shorter intervals follow the chart's local time.
			style := 2
			if intraday {
				style = 3
				_, offset := time.UnixMilli(x).Zone()
				x += int64(offset) * 1000
			}
			s.number(25569+float64(x)/float64(day), style)
		}
		for _, line := range c.Lines {
			s.cell(0)
			s.WriteString("><v>" + strconv.FormatInt(line.Y[i], 10) + "</v></c>")
		}
		s.WriteString("</row>")
	}
	return nil
}
