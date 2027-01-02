// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/scroll"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/settingrules"
)

// languagePicker is the dialog that picks the languages of translation,
// as Telegram Desktop's ChooseTranslateToBox and its Do Not Translate
// box: one language, picked by a click, or several, ticked and saved
// with Done. The picked ones come first, then the others by name; a
// search finds a language by its name, in the interface's language and
// in English, or by its code.
type languagePicker struct {
	modal  modal
	search widget.Editor
	clear  searchClear
	list   scroll.List
	rows   map[string]*surface
	cancel surface
	done   surface
	keys   keynav.Keys

	// title is the dialog's heading; multi ticks languages instead of
	// picking one; picked are those ticked, or the one picked.
	title  string
	multi  bool
	picked map[string]bool
	// codes are the languages there are to pick, nil for those Telegram
	// translates into.
	codes []string
	// order is every language, the picked first, fixed as the dialog
	// opens so that a tick does not move its row; shown, those the search
	// matches.
	order   []string
	catalog localization.Catalog
	query   string
	shown   []string
}

// OpenOne opens the dialog to pick one language, to the current one.
func (c *languagePicker) OpenOne(gtx layout.Context, title, current string) {
	c.open(gtx, title, false, []string{current})
}

// OpenMany opens the dialog to tick languages, those in picked ticked.
func (c *languagePicker) OpenMany(gtx layout.Context, title string, picked []string) {
	c.open(gtx, title, true, picked)
}

func (c *languagePicker) open(gtx layout.Context, title string, multi bool, picked []string) {
	c.title, c.multi = title, multi
	c.picked = map[string]bool{}
	for _, code := range picked {
		if code != "" {
			c.picked[code] = true
		}
	}
	if c.rows == nil {
		c.rows = map[string]*surface{}
	}
	c.search = widget.Editor{SingleLine: true, Submit: true}
	c.keys = keynav.Keys{}
	c.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	c.order, c.catalog, c.query = nil, localization.Catalog{}, "\x00"
	c.modal.field = &c.search
	c.modal.Open()
	gtx.Execute(op.InvalidateCmd{})
}

// Shown reports whether the dialog is open.
func (c *languagePicker) Shown() bool { return c.modal.Shown() }

func (c *languagePicker) refresh(l localization.Catalog) {
	if c.order == nil || c.catalog != l {
		c.catalog = l
		codes := slices.Clone(settingrules.TranslationTargets)
		if c.codes != nil {
			codes = slices.Clone(c.codes)
		}
		// A language ticked that Telegram no longer lists stays, to be
		// unticked.
		for code := range c.picked {
			if !slices.Contains(codes, code) {
				codes = append(codes, code)
			}
		}
		codes = settingrules.SortedLanguages(l, codes)
		slices.SortStableFunc(codes, func(a, b string) int {
			switch {
			case c.picked[a] == c.picked[b]:
				return 0
			case c.picked[a]:
				return -1
			}
			return 1
		})
		c.order, c.query = codes, "\x00"
	}
	query := strings.ToLower(strings.TrimSpace(c.search.Text()))
	if query == c.query {
		return
	}
	c.query = query
	c.shown = c.shown[:0]
	english := localization.For("en")
	for _, code := range c.order {
		if query == "" || code == query ||
			strings.Contains(strings.ToLower(settingrules.LanguageName(l, code)), query) ||
			strings.Contains(strings.ToLower(settingrules.LanguageName(english, code)), query) {
			c.shown = append(c.shown, code)
		}
	}
}

// Layout draws the dialog when it is open. It returns the languages
// chosen in this frame, ok then: the one picked, or those ticked at Done.
func (c *languagePicker) Layout(gtx layout.Context, l localization.Catalog) ([]string, bool) {
	if !c.modal.Shown() {
		return nil, false
	}
	c.refresh(l)
	var result []string
	ok := false
	finish := func() {
		if ok {
			return
		}
		ok = true
		for _, code := range c.order {
			if c.picked[code] {
				result = append(result, code)
			}
		}
		c.modal.Close()
	}
	if !c.modal.closing {
		if c.keys.Entered(fieldSubmitted(gtx, &c.search)) && len(c.shown) > 0 {
			switch {
			case !c.multi:
				c.picked = map[string]bool{c.shown[0]: true}
				finish()
			case c.query != "":
				c.keys.EnterFirst()
			default:
				c.modal.enter()
			}
		}
		if c.cancel.Clicked(gtx) {
			c.modal.Close()
		}
		if c.multi && c.done.Clicked(gtx) {
			finish()
		}
		for _, code := range c.shown {
			if r := c.rows[code]; r != nil && r.Clicked(gtx) {
				if c.multi {
					c.picked[code] = !c.picked[code]
					continue
				}
				c.picked = map[string]bool{code: true}
				finish()
			}
		}
	}
	sc := scheme(gtx)
	if c.multi {
		c.modal.confirms(&c.done.click)
	}
	c.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		width := min(gtx.Constraints.Max.X, gtx.Dp(420))
		height := min(gtx.Constraints.Max.Y-gtx.Dp(48), gtx.Dp(560))
		gtx.Constraints = layout.Exact(image.Pt(width, max(height, 0)))
		return c.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, c.title, token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					dims, _ := layoutDialogSearch(gtx, &c.search, &c.clear, l)
					return dims
				}),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if len(c.shown) == 0 {
						return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: 24}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return label(gtx, l.T("chat.not_found"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
							})
						})
					}
					return c.keys.Field(gtx, &c.search, func(gtx layout.Context) layout.Dimensions {
						return c.list.Layout(gtx, len(c.shown), func(gtx layout.Context, i int) layout.Dimensions {
							return c.row(gtx, l, c.shown[i])
						})
					})
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						if !c.multi {
							return textButton(gtx, &c.cancel, l.T("history.cancel"))
						}
						return layout.Flex{}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return textButton(gtx, &c.cancel, l.T("history.cancel"))
							}),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return textButton(gtx, &c.done, l.T("translate.done"))
							}))
					})
				}),
			)
		}, defaultCardPadding)
	})
	return result, ok
}

// row draws a language of the list: its name, its own name under it when
// that differs, and its mark.
func (c *languagePicker) row(gtx layout.Context, l localization.Catalog, code string) layout.Dimensions {
	r := c.rows[code]
	if r == nil {
		r = new(surface)
		c.rows[code] = r
	}
	sc := scheme(gtx)
	name := settingrules.LanguageName(l, code)
	native := settingrules.NativeLanguageName(code)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(52))
	style := surfaceStyle{radius: gtx.Dp(10), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: name, selected: c.picked[code]}
	return r.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		pad, mark := gtx.Dp(12), gtx.Dp(22)
		textWidth := size.X - 2*pad - mark - gtx.Dp(12)
		offset(gtx, image.Pt(pad, 0), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(max(textWidth, 0), size.Y))
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, name, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						if native == name || native == code {
							return layout.Dimensions{}
						}
						return label(gtx, native, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
					}))
			})
		})
		if c.multi || c.picked[code] {
			offset(gtx, image.Pt(size.X-pad-mark, (size.Y-mark)/2), func(gtx layout.Context) layout.Dimensions {
				return selectionMark(gtx, mark, c.picked[code])
			})
		}
		return layout.Dimensions{Size: size}
	})
}
