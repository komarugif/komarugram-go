// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/io/input"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// longArticle is an article of more lines and spans than the shaper keeps,
// as a file of some 30 KB is: headings, paragraphs of several styles,
// lists, code and tables.
func longArticle() model.RichPage {
	// Every sentence is its own, for no line to come from another's.
	styled := func(n int) model.RichText {
		var text model.RichText
		for i := range 6 {
			at := i * 37
			text.Text += fmt.Sprintf("Т%04d абзаца, жирный и моноширинный. ", n*6+i)
			text.Entities = append(text.Entities, model.Entity{Kind: "bold", Offset: at + 14, Length: 6}, model.Entity{Kind: "code", Offset: at + 23, Length: 12})
		}
		return text
	}
	cell := func(s string) model.RichTableCell { return model.RichTableCell{Text: model.RichText{Text: s}} }
	var blocks []model.RichBlock
	for i := range 120 {
		n := fmt.Sprint(i, " ")
		blocks = append(blocks,
			model.RichBlock{Kind: model.RichHeading, Level: 2, Text: richText("Раздел " + n)},
			model.RichBlock{Kind: model.RichParagraph, Text: styled(i)},
			model.RichBlock{Kind: model.RichList, Items: []model.RichListItem{{Text: richText(n + strings.Repeat("пункт списка ", 12))}, {Text: richText(n + "второй")}}},
			model.RichBlock{Kind: model.RichCode, Text: richText("code " + n + "\n\tsecond line")},
			model.RichBlock{Kind: model.RichTable, Bordered: true, Rows: []model.RichTableRow{
				{Cells: []model.RichTableCell{cell(n + "Имя"), cell("Значение")}},
				{Cells: []model.RichTableCell{cell("a"), cell(n + strings.Repeat("длинное значение ", 10))}},
			}})
	}
	return model.RichPage{Blocks: blocks}
}

// longArticleView is the window of page, and what draws a frame of it.
func longArticleView(t testing.TB, page model.RichPage) (*articleWindow, func()) {
	skipFrames(t)
	v := newArticleView(articleStore{}, localization.For("ru"), richMessage(page), "", func() {})
	v.whole = true
	t.Cleanup(v.Close)
	var router input.Router
	ops, now := new(op.Ops), time.Unix(1_790_000_000, 0)
	return v, func() {
		ops.Reset()
		gtx := layout.Context{Ops: ops, Source: router.Source(), Now: now, Constraints: layout.Exact(image.Pt(760, 860)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		v.layout(gtx, false)
		router.Frame(ops)
		now = now.Add(16 * time.Millisecond)
	}
}

func articleRow1(v *articleWindow) *messageRow { return v.page.rows[v.message.Key.MessageID] }

// placesOf is where each letter of the article of r lies.
func placesOf(r *messageRow) string {
	var s strings.Builder
	for _, f := range r.text.fragments {
		for _, c := range f.Clusters {
			fmt.Fprintln(&s, c.Start, c.End, c.Bounds)
		}
	}
	return s.String()
}

// Text out of the window's view is not laid out again, and lies where it
// does when all of the article is: selection, copying, the search and the
// anchors go by it.
func TestArticleTextOutOfViewKeepsItsPlace(t *testing.T) {
	for name, page := range map[string]model.RichPage{"long": longArticle(), "fixture": articleFixture()} {
		t.Run(name, func(t *testing.T) {
			v, frame := longArticleView(t, page)
			for range 3 {
				frame()
			}
			settleArticle(t, v, frame)
			height := articleRow1(v).text.size.Y
			for _, y := range []int{0, height / 3, height / 2, height - 860, 0} {
				v.list.Position.Offset, v.list.Position.BeforeEnd = max(y, 0), true
				frame()
				r := articleRow1(v)
				got, size := placesOf(r), r.text.size
				// The same article, drawn whole.
				p := v.page
				view := p.viewHeight
				ops := new(op.Ops)
				gtx := layout.Context{Ops: ops, Now: time.Unix(1_790_000_000, 0), Constraints: layout.Constraints{Max: image.Pt(size.X, 1e6)}, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
				if r.article.wide {
					gtx.Constraints.Max.X = articleWindowWidth
				}
				wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
				p.viewHeight = 0
				p.articleLayout(gtx, r, v.message, v.catalog, false)
				p.viewHeight = view
				if want := placesOf(r); got != want || size != r.text.size {
					t.Fatalf("scrolled by %d, the text lies elsewhere than drawn whole: %d and %d letters, %v and %v", y, strings.Count(got, "\n"), strings.Count(want, "\n"), size, r.text.size)
				}
			}
		})
	}
}

// settleArticle draws frames until the article's formulas and colors have come.
func settleArticle(t *testing.T, v *articleWindow, frame func()) {
	last, same := "", 0
	for deadline := time.Now().Add(5 * time.Second); same < 5 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
		frame()
		if got := placesOf(articleRow1(v)); got == last {
			same++
		} else {
			last, same = got, 0
		}
	}
}

// A long Markdown file scrolled a few frames a second: each frame laid out
// all of its text anew, 140 ms and 500,000 allocations for one of 30 KB.
func TestLongArticleFrameLaysOutTheViewAlone(t *testing.T) {
	v, frame := longArticleView(t, longArticle())
	for range 3 {
		frame()
	}
	height, y := articleRow1(v).text.size.Y, 0
	if n := testing.AllocsPerRun(20, func() {
		y = (y + 37) % (height - 860)
		v.list.Position.Offset, v.list.Position.BeforeEnd = y, true
		frame()
	}); n > 20_000 {
		t.Fatalf("a frame of a long article makes %.0f allocations", n)
	}
}

// BenchmarkArticleWindowFrame scrolls a window over an article longer than
// the shaper's cache.
func BenchmarkArticleWindowFrame(b *testing.B) {
	v, frame := longArticleView(b, longArticle())
	for range 3 {
		frame()
	}
	height, y := articleRow1(v).text.size.Y, 0
	b.ReportAllocs()
	for b.Loop() {
		y = (y + 37) % (height - 860)
		v.list.Position.Offset, v.list.Position.BeforeEnd = y, true
		frame()
	}
}
