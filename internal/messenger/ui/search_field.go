// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
)

const (
	// searchFieldHeight is how high every search field is.
	searchFieldHeight unit.Dp = 40
	// searchClearSize is the button of a searchClear, and searchClearIcon its
	// cross.
	searchClearSize unit.Dp = 32
	searchClearIcon unit.Dp = 20
)

// searchClear is the button at the end of a search field, inside it, that
// empties it. It is there while there is something to clear.
type searchClear struct{ surface }

// update empties field if the button was clicked, and tells whether it did.
// The field keeps the keyboard, or takes it.
func (c *searchClear) update(gtx layout.Context, field *widget.Editor) bool {
	if !c.Clicked(gtx) || field.Len() == 0 {
		return false
	}
	field.SetText("")
	gtx.Execute(key.FocusCmd{Tag: field})
	// What the text finds is worked out before the field is drawn.
	gtx.Execute(op.InvalidateCmd{})
	return true
}

// room is how much narrower the button makes the text of field.
func (c *searchClear) room(gtx layout.Context, field *widget.Editor) int {
	if field.Len() == 0 {
		return 0
	}
	return gtx.Dp(searchClearSize - 4)
}

// layout draws the button at the end of the field's area.
func (c *searchClear) layout(gtx layout.Context, area image.Rectangle, field *widget.Editor, l localization.Catalog) {
	if field.Len() == 0 {
		return
	}
	d := min(gtx.Dp(searchClearSize), area.Dy())
	inset := (area.Dy() - d) / 2
	offset(gtx, image.Pt(area.Max.X-inset-d, area.Min.Y+inset), func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		size := image.Pt(d, d)
		style := surfaceStyle{radius: d / 2, background: sc.SurfaceContainerHigh.SetOpacity(0), content: sc.Surface.OnColor, button: l.T("chat.clear")}
		return c.surface.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
			px := gtx.Dp(searchClearIcon)
			return offset(gtx, image.Pt((d-px)/2, (d-px)/2), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
					return iconClear(gtx, sc.SurfaceVariant.OnColor)
				})
			})
		})
	})
}

// searchBar is a search field on its own, at the top of a list.
type searchBar struct {
	hint  string
	field widget.Editor
	clear searchClear
}

func newSearchBar() *searchBar {
	return &searchBar{field: widget.Editor{SingleLine: true, Submit: true}}
}

func (b *searchBar) Text() string     { return b.field.Text() }
func (b *searchBar) SetText(s string) { b.field.SetText(s) }

// Focus gives the field the keyboard.
func (b *searchBar) Focus(gtx layout.Context) {
	gtx.Execute(key.FocusCmd{Tag: &b.field})
}

// Update takes what was typed and the click on the button that clears it,
// and reports whether Enter was pressed in the field.
func (b *searchBar) Update(gtx layout.Context) bool {
	b.clear.update(gtx, &b.field)
	return fieldSubmitted(gtx, &b.field)
}

// fieldSubmitted takes what was typed in field, and reports whether Enter
// was among it.
func fieldSubmitted(gtx layout.Context, field *widget.Editor) bool {
	submitted := false
	for {
		ev, ok := field.Update(gtx)
		if !ok {
			return submitted
		}
		if _, ok := ev.(widget.SubmitEvent); ok {
			submitted = true
		}
	}
}

// Layout draws the field across the width.
func (b *searchBar) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, gtx.Dp(searchFieldHeight)))
	return layoutSearchFieldHint(gtx, &b.field, &b.clear, b.hint, l)
}

// layoutDialogSearch draws field as the pill over the list of a dialog.
// cleared tells that its button emptied it.
func layoutDialogSearch(gtx layout.Context, field *widget.Editor, clear *searchClear, l localization.Catalog) (dims layout.Dimensions, cleared bool) {
	cleared = clear.update(gtx, field)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(searchFieldHeight))
	fillRounded(gtx, scheme(gtx).SurfaceContainerHigh, size, size.Y/2)
	dims = layout.Inset{Top: 10, Bottom: 8, Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		width := gtx.Constraints.Max.X
		gtx.Constraints.Max.X = max(0, width-clear.room(gtx, field))
		gtx.Constraints.Min.X = min(gtx.Constraints.Min.X, gtx.Constraints.Max.X)
		dims := flatEditor(gtx, field, l.T("chat.search"))
		dims.Size.X = width
		return dims
	})
	clear.layout(gtx, image.Rectangle{Max: size}, field, l)
	return dims, cleared
}

// layoutSearchField draws field as a pill with the search icon, across
// the middle of gtx, as a search over a chat's header has it.
func layoutSearchField(gtx layout.Context, field *widget.Editor, clear *searchClear, l localization.Catalog) layout.Dimensions {
	return layoutSearchFieldHint(gtx, field, clear, l.T("chat_search.hint"), l)
}

// layoutSearchFieldHint is layoutSearchField with hint in the empty field.
func layoutSearchFieldHint(gtx layout.Context, field *widget.Editor, clear *searchClear, hint string, l localization.Catalog) layout.Dimensions {
	clear.update(gtx, field)
	sc := scheme(gtx)
	theme := wdk.GetMaterialTheme(gtx)
	size := gtx.Constraints.Max
	height := gtx.Dp(searchFieldHeight)
	top := (size.Y - height) / 2
	offset(gtx, image.Pt(0, top), func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, sc.SurfaceContainerHigh, image.Pt(size.X, height), height/2)
		return layout.Dimensions{}
	})
	px := gtx.Dp(20)
	offset(gtx, image.Pt(gtx.Dp(12), (size.Y-px)/2), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
			return iconSearch(gtx, sc.SurfaceVariant.OnColor)
		})
	})
	style := theme.Typescale[token.TypestyleBodyLarge]
	field.LineHeight = style.LineHeight
	field.Label = hint
	textX := gtx.Dp(12) + px + gtx.Dp(10)
	line := gtx.Sp(style.LineHeight)
	fieldGtx := gtx
	fieldGtx.Constraints = layout.Exact(image.Pt(max(size.X-textX-gtx.Dp(12)-clear.room(gtx, field), 0), line))
	offset(fieldGtx, image.Pt(textX, (size.Y-line)/2), func(gtx layout.Context) layout.Dimensions {
		if field.Len() == 0 {
			label(gtx, hint, token.TypestyleBodyLarge, sc.SurfaceVariant.OnColor, 1)
		}
		color := op.Record(gtx.Ops)
		paint.ColorOp{Color: sc.Surface.OnColor.AsNRGBA()}.Add(gtx.Ops)
		text := color.Stop()
		color = op.Record(gtx.Ops)
		paint.ColorOp{Color: sc.Primary.Color.SetOpacity(token.OpacityLevel3).AsNRGBA()}.Add(gtx.Ops)
		selection := color.Stop()
		dims := field.Layout(gtx, theme.TextShaper, style.AsRegularFont(), style.Size, text, selection)
		keynav.AddField(gtx, field, dims.Size)
		return dims
	})
	clear.layout(gtx, image.Rect(0, top, size.X, top+height), field, l)
	return layout.Dimensions{Size: size}
}
