// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"io"
	"strings"
	"unicode"
	"unicode/utf8"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/styledtext"
	"komarugram/pkg/ratex"

	"gioui.org/font"
	"gioui.org/text"

	"gio-mw/token"
	"gio-mw/wdk"
	"gioui.org/io/clipboard"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"golang.org/x/image/math/fixed"
)

// messageTextBlock is a flow of inline runs, optionally wrapped in a code or
// quote plate. All hit regions retain offsets into the original message.
type messageTextBlock struct {
	first, end, runeStart int
	trimStart, trimEnd    bool
	clusters              []styledtext.Cluster
	action                surface
	expanded              bool
	height                heightTransition
	maxLines              int
	// code is a code block's colors.
	code codeHighlight
	// style is how a flow of an article is set; a message's text is set
	// with the zero style.
	style flowStyle
	// scratch is what textFlow works out of the block in every frame, kept
	// to be filled again rather than made anew.
	scratch flowScratch
	// place is where a leaf of an article lies (article_flow.go).
	place flowPlace
	// The block's part of the row's profile (row_profile.go), as the layout
	// that took it left it: the pieces of its flow's spans, how wide the
	// flow was and how far in, how much higher than its lines the block is,
	// how high a line is and whether they differ, and how many lines it
	// shows folded.
	spans        []spanProfile
	flowMax      int
	left, chrome int
	foldLines    int
}

// flowScratch holds textFlow's lists of a block between frames.
type flowScratch struct {
	styles, flowStyles      []styledtext.SpanStyle
	indices, flowRuns, base []int
	// edges are where the runs begin, for the spoilers to join.
	edges     []int
	frames    []image.Image
	formulas  []*ratex.List
	formulaEm []float32
	// advances are how far the flow's runes move the pen and extents how
	// far they reach up and down, ends how far what each span is shaped
	// with beside them does, for the row's profile.
	advances []fixed.Int26_6
	extents  []styledtext.Extent
	ends     []styledtext.SpanEnds
}

// zeroed returns s with n zero elements, in its own array when it holds them.
func zeroed[T any](s []T, n int) []T {
	if cap(s) < n {
		return make([]T, n)
	}
	s = s[:n]
	clear(s)
	return s
}

// flowStyle is how a flow of an article is set, against a message's text:
// its size times scale (1 for 0), its weight, its color the supplementary
// one when dim, italic, and its alignment.
type flowStyle struct {
	scale  float32
	weight font.Weight
	dim    bool
	italic bool
	align  text.Alignment
}

func (r *messageRow) prepareTextBlocks() {
	if r.textBlocks != nil {
		return
	}
	runeStart := 0
	for i := 0; i < len(r.runs); {
		end, n := i+1, utf8.RuneCountInString(r.runs[i].Text)
		for end < len(r.runs) && r.runs[end].Block == r.runs[i].Block {
			n += utf8.RuneCountInString(r.runs[end].Text)
			end++
		}
		b := messageTextBlock{first: i, end: end, runeStart: runeStart}
		if r.runs[i].Block == 0 {
			// The block itself supplies a line break. Keep the source newline
			// for copying, but do not draw a second empty line beside it.
			b.trimStart = i > 0 && strings.HasPrefix(r.runs[i].Text, "\n")
			b.trimEnd = end < len(r.runs) && strings.HasSuffix(r.runs[end-1].Text, "\n")
		}
		r.textBlocks = append(r.textBlocks, b)
		runeStart += n
		i = end
	}
}

func (r *messageRow) copyTextBlock(b *messageTextBlock) string {
	if r.noCopy {
		return ""
	}
	return spokenRuns(r.runs[b.first:b.end], r.revealed)
}

// spokenRuns is the text of runs as it is copied and as a screen reader is
// told it: what a spoiler covers is in neither until it is revealed.
func spokenRuns(runs []model.TextRun, revealed bool) string {
	if len(runs) == 1 && (revealed || !runs[0].Spoiler) {
		return runs[0].Text
	}
	var text strings.Builder
	for _, run := range runs {
		if run.Spoiler && !revealed {
			text.WriteString("[•••]")
		} else {
			text.WriteString(run.Text)
		}
	}
	return text.String()
}

// textBlockAction does what b's button was pressed for: a code block's
// copies its text, a collapsed quote's opens or closes it.
func (p *chatPage) textBlockAction(gtx layout.Context, r *messageRow, b *messageTextBlock, l localization.Catalog) {
	if !b.action.Clicked(gtx) {
		return
	}
	run := r.runs[b.first]
	if run.Pre {
		if text := r.copyTextBlock(b); text != "" {
			gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
			p.toast.Show(l.T("text.copied"))
		}
	} else if run.Quote && run.Collapsed {
		b.expanded = !b.expanded
		gtx.Execute(op.InvalidateCmd{})
	}
}

func (p *chatPage) richText(gtx layout.Context, r *messageRow, l localization.Catalog, animate bool) layout.Dimensions {
	end := p.trace.Begin("history.rich-text")
	defer end()
	if r.textBlocks == nil || r.spoken.revealed != r.revealed {
		r.spoken.revealed, r.spoken.text = r.revealed, spokenRuns(r.runs, r.revealed)
	}
	r.prepareTextBlocks()
	for i := range r.textBlocks {
		p.textBlockAction(gtx, r, &r.textBlocks[i], l)
	}
	p.textEvents(gtx, r, animate)
	// The text's profile is taken from the layout the row is drawn with,
	// not from a caption's measures at other widths (captionWidth).
	capture := r.capture.on
	r.capture.textMax = gtx.Constraints.Max.X
	r.text.fragments = r.text.fragments[:0]
	r.text.plates = r.text.plates[:0]
	r.text.fitPlates = true
	gtx.Constraints.Min = image.Point{}
	macro := op.Record(gtx.Ops)
	size := image.Point{}
	for i := range r.textBlocks {
		b := &r.textBlocks[i]
		if b.end-b.first == 1 && r.runs[b.first].Block == 0 && r.runs[b.first].Text == "\n" && (b.trimStart || b.trimEnd) {
			continue
		}
		if size.Y > 0 {
			size.Y += gtx.Dp(6)
		}
		origin := image.Pt(0, size.Y)
		stack := op.Offset(origin).Push(gtx.Ops)
		b.left, b.chrome, b.foldLines = 0, 0, 0
		dims := p.textBlock(gtx, r, b, origin, l, animate)
		stack.Pop()
		size.X = max(size.X, dims.Size.X)
		size.Y += dims.Size.Y
	}
	if capture {
		r.capture.text = r.textProfile(gtx)
	}
	call := macro.Stop()
	r.text.fitPlates = false
	// A quote is as wide as its text, for the bubble to be as wide as
	// what it says; its plate as wide as the whole text, as Telegram
	// Desktop's, under it.
	for _, plate := range r.text.plates {
		plate.Max.X = max(plate.Max.X, size.X)
		offset(gtx, plate.Min, func(gtx layout.Context) layout.Dimensions {
			quotePlate(gtx, plate.Size())
			return layout.Dimensions{Size: plate.Size()}
		})
	}
	typing, lines, height := p.typingStep(gtx, r, size, animate)
	size.Y = height
	r.text.size = size
	area := clip.Rect{Max: size}.Push(gtx.Ops)
	pointer.CursorText.Add(gtx.Ops)
	r.text.clicker.Add(gtx.Ops)
	r.text.dragger.Add(gtx.Ops)
	entityCursors(gtx, r)
	semantic.LabelOp(r.spoken.text).Add(gtx.Ops)
	area.Pop()
	// Controls are registered after the text area, so their presses cannot
	// start a text selection or activate a link underneath a button.
	p.typed(gtx, r, typing, lines, call, size)
	return layout.Dimensions{Size: size}
}

func (p *chatPage) textBlock(gtx layout.Context, r *messageRow, b *messageTextBlock, origin image.Point, l localization.Catalog, animate bool) layout.Dimensions {
	run := r.runs[b.first]
	if run.Block == 0 {
		return p.textFlow(gtx, r, b, origin, animate)
	}
	if run.Quote {
		return p.quoteBlock(gtx, r, b, origin, l, animate)
	}
	pad := min(gtx.Dp(10), gtx.Constraints.Max.X/2)
	inner := gtx
	inner.Constraints.Max.X = max(1, gtx.Constraints.Max.X-2*pad)
	pos := image.Pt(pad, gtx.Dp(6))
	b.left = pad
	macro := op.Record(gtx.Ops)
	if run.Pre {
		stack := op.Offset(pos).Push(gtx.Ops)
		header := layout.Flex{Alignment: layout.Middle}.Layout(inner,
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, codeLanguageLabel(run.Language), token.TypestyleLabelMedium, scheme(gtx).SurfaceVariant.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if r.noCopy {
					return layout.Dimensions{}
				}
				size := min(gtx.Dp(24), gtx.Constraints.Max.X)
				return compactTextIcon(gtx, &b.action, image.Pt(size, gtx.Dp(24)), iconCopy, l.T("text.copy_code"))
			}))
		stack.Pop()
		pos.Y += header.Size.Y + gtx.Dp(4)
	}
	stack := op.Offset(pos).Push(gtx.Ops)
	dims := p.textFlow(inner, r, b, origin.Add(pos), animate)
	stack.Pop()
	b.chrome = pos.Y + gtx.Dp(6)
	pos.Y += dims.Size.Y
	size := image.Pt(gtx.Constraints.Max.X, pos.Y+gtx.Dp(6))
	call := macro.Stop()
	fillRounded(gtx, scheme(gtx).SurfaceVariant.Color.SetOpacity(.55), size, gtx.Dp(6))
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: size}
}

// Language is a label from untrusted input, never a filename or an instruction.
// Bound it before shaping and omit control/bidi characters in the header.
func codeLanguageLabel(language string) string {
	var out strings.Builder
	count := 0
	for _, r := range language {
		if count == 40 {
			break
		}
		count++
		if !unicode.IsControl(r) && !unicode.Is(unicode.Cf, r) {
			out.WriteRune(r)
		}
	}
	return strings.TrimSpace(out.String())
}

// quoteBlock reserves only a narrow right gutter for the disclosure icon.
// While shrinking, keep drawing the full text through the moving clip.
func (p *chatPage) quoteBlock(gtx layout.Context, r *messageRow, b *messageTextBlock, origin image.Point, l localization.Catalog, animate bool) layout.Dimensions {
	run := r.runs[b.first]
	pad := min(gtx.Dp(10), gtx.Constraints.Max.X/2)
	top := gtx.Dp(6)
	cell := 0
	if run.Collapsed {
		cell = min(gtx.Dp(24), max(0, gtx.Constraints.Max.X-2*pad))
	}
	inner := gtx
	inner.Constraints.Max.X = max(1, gtx.Constraints.Max.X-2*pad-cell)
	pos := image.Pt(pad, top)
	b.left, b.chrome = pad, 2*top
	first := len(r.text.fragments)
	draw := func(limit int) (op.CallOp, layout.Dimensions) {
		b.maxLines = limit
		r.text.fragments = r.text.fragments[:first]
		macro := op.Record(gtx.Ops)
		stack := op.Offset(pos).Push(gtx.Ops)
		dims := p.textFlow(inner, r, b, origin.Add(pos), animate)
		stack.Pop()
		return macro.Stop(), dims
	}
	limit := 0
	if run.Collapsed && !b.expanded {
		limit = 3
	}
	b.foldLines = limit
	if limit > 0 && r.capture.on {
		// The row's profile takes the whole text, not the lines shown: they
		// would fill fewer in a wider history.
		draw(0)
		r.capture.on = false
		defer func() { r.capture.on = true }()
	}
	call, dims := draw(limit)
	target := dims.Size.Y + 2*top
	size := image.Pt(gtx.Constraints.Max.X, b.height.Value(gtx, target, animate && wdk.AnimationAllowed(gtx, wdk.AnimationMessageContent)))
	if size.Y > target && limit > 0 {
		call, _ = draw(0)
	}
	// One that does not fold is as wide as its text, where richText draws
	// its plate (fitPlates); one that folds keeps the width, its button at
	// the right.
	fit := cell == 0 && r.text.fitPlates
	if fit {
		size.X = min(size.X, dims.Size.X+2*pad)
	}
	visible := image.Rect(pad, top, max(pad, size.X-pad-cell), max(top, size.Y-top)).Add(origin)
	clipTextFragments(&r.text, first, visible)
	if fit {
		r.text.plates = append(r.text.plates, image.Rectangle{Min: origin, Max: origin.Add(size)})
	} else {
		quotePlate(gtx, size)
	}
	area := clip.Rect(visible.Sub(origin)).Push(gtx.Ops)
	call.Add(gtx.Ops)
	area.Pop()
	if cell > 0 {
		at := image.Pt(size.X-pad-cell, max(0, size.Y-top-cell))
		offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			key, icon := "text.expand_quote", iconExpandMore
			if b.expanded {
				key, icon = "text.collapse_quote", iconExpandLess
			}
			return compactTextIcon(gtx, &b.action, image.Pt(cell, cell), icon, l.T(key))
		})
	}
	return layout.Dimensions{Size: size}
}

// quotePlate draws the plate of a quote of size: tinted, with the bar of
// the primary color at its left.
func quotePlate(gtx layout.Context, size image.Point) {
	fillRounded(gtx, scheme(gtx).SurfaceVariant.Color.SetOpacity(.55), size, gtx.Dp(6))
	paint.FillShape(gtx.Ops, scheme(gtx).Primary.Color.AsNRGBA(), clip.UniformRRect(image.Rect(0, 0, min(size.X, gtx.Dp(3)), size.Y), gtx.Dp(1)).Op(gtx.Ops))
}

func compactTextIcon(gtx layout.Context, action *surface, size image.Point, icon wdk.IconWidget, label string) layout.Dimensions {
	col := scheme(gtx).Primary.Color
	return action.Layout(gtx, size, surfaceStyle{radius: gtx.Dp(4), background: col.SetOpacity(0), content: col, button: label}, func(gtx layout.Context) layout.Dimensions {
		px := min(gtx.Dp(16), size.X, size.Y)
		return offset(gtx, size.Sub(image.Pt(px, px)).Div(2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return icon(gtx, col) })
		})
	})
}

// Text selection uses model coordinates, not Gio's pointer clip. Prune it
// too so a hidden link or spoiler cannot be hit through the remaining area.
func clipTextFragments(text *textInteraction, first int, visible image.Rectangle) {
	fragments := text.fragments[first:]
	text.fragments = text.fragments[:first]
	for _, f := range fragments {
		f.Bounds = f.Bounds.Intersect(visible)
		if f.Bounds.Empty() {
			continue
		}
		clusters := f.Clusters[:0]
		for _, c := range f.Clusters {
			c.Bounds = c.Bounds.Intersect(visible)
			if !c.Bounds.Empty() {
				clusters = append(clusters, c)
			}
		}
		f.Clusters = clusters
		text.fragments = append(text.fragments, f)
	}
}

// lastLine is where the text drawn last ends: the right of its last line
// and that line's bottom, in the text's coordinates. Not when the text
// ends in a block of its own, as a quote or code, nor when its last line
// does not start at the left, as one written right to left: the time
// stays off it, as Telegram Desktop keeps it off such a line.
func (r *messageRow) lastLine() (right, bottom int, ok bool) {
	if len(r.textBlocks) == 0 || len(r.text.fragments) == 0 {
		return 0, 0, false
	}
	if last := r.textBlocks[len(r.textBlocks)-1]; r.runs[last.first].Block != 0 {
		return 0, 0, false
	}
	top := 0
	for _, f := range r.text.fragments {
		top = max(top, f.Bounds.Min.Y)
	}
	left := -1
	for _, f := range r.text.fragments {
		// A fragment of the last line reaches below the top of it; one
		// of the line above ends where it starts.
		if f.Bounds.Max.Y <= top+1 || f.Bounds.Empty() {
			continue
		}
		right, bottom = max(right, f.Bounds.Max.X), max(bottom, f.Bounds.Max.Y)
		if left < 0 || f.Bounds.Min.X < left {
			left = f.Bounds.Min.X
		}
	}
	if left != 0 || bottom != r.text.size.Y {
		return 0, 0, false
	}
	return right, bottom, true
}
