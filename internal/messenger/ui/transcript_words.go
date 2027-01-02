// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/font"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/styledtext"
)

// transcriptWord returns rune offsets for the shaper. Stamps refer to
// UTF-8 bytes and the next stamp is the end of the current unit.
func transcriptWord(tr *model.Transcript, elapsed time.Duration) (int, int) {
	i := sort.Search(len(tr.Stamps), func(i int) bool { return int64(tr.Stamps[i].TimeMS) > elapsed.Milliseconds() })
	if i == 0 {
		return 0, 0
	}
	from, to := tr.Stamps[i-1].Offset, len(tr.Text)
	if i < len(tr.Stamps) {
		to = tr.Stamps[i].Offset
	}
	if from < 0 || to > len(tr.Text) || from >= to {
		return 0, 0
	}
	word := strings.TrimLeftFunc(tr.Text[from:to], unicode.IsSpace)
	start := utf8.RuneCountInString(tr.Text[:to-len(word)])
	return start, start + utf8.RuneCountInString(strings.TrimRightFunc(word, unicode.IsSpace))
}

func (p *chatPage) transcriptText(gtx layout.Context, m model.Message, tr *model.Transcript, ink token.MatColor) layout.Dimensions {
	if len(tr.Stamps) == 0 || m.Kind != model.MessageVoice {
		return label(gtx, tr.Text, token.TypestyleBodyMedium, ink, 0)
	}
	// Shape the whole text identically while paused, playing or seeking.
	// Only the background behind the current word changes.
	theme := wdk.GetMaterialTheme(gtx)
	ty := theme.Typescale[token.TypestyleBodyMedium]
	text := styledtext.Text(theme.TextShaper, styledtext.SpanStyle{Content: tr.Text, Color: ink.AsNRGBA(), Font: font.Font{Typeface: ty.Font, Weight: ty.Weight}, Size: ty.Size})
	if state := p.audio.state(m); state.active && !state.loading {
		from, to := transcriptWord(tr, state.elapsed)
		bg := scheme(gtx).Primary.Color.SetOpacity(.28).AsNRGBA()
		text.Decorate = func(gtx layout.Context, f styledtext.Fragment, draw func()) {
			var rect image.Rectangle
			for _, c := range f.Clusters {
				if c.End > from && c.Start < to {
					rect = rect.Union(c.Bounds)
				}
			}
			if !rect.Empty() {
				paint.FillShape(gtx.Ops, bg, clip.UniformRRect(rect.Sub(f.Bounds.Min), gtx.Dp(3)).Op(gtx.Ops))
			}
			draw()
		}
	}
	dims := text.Layout(gtx, nil)
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	semantic.LabelOp(tr.Text).Add(gtx.Ops)
	return dims
}
