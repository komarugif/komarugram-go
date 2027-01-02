// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"strconv"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/wdk/keynav"
	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// marketSortMenu is the menu of the orders, under its chip.
type marketSortMenu struct {
	menu           contextMenu
	open           bool
	items          [model.GiftSorts]surface
	dismiss, panel byte
	// at is where it opens on the page: under its chip.
	at image.Point
}

var marketSorts = [model.GiftSorts]struct {
	key  string
	icon wdk.IconWidget
}{
	model.GiftSortPrice:     {"gift_market.sort_price", iconSortUp},
	model.GiftSortPriceDown: {"gift_market.sort_price_down", iconSortDown},
	model.GiftSortDate:      {"gift_market.sort_date", iconSortDate},
	model.GiftSortNumber:    {"gift_market.sort_number", iconSortNumber},
}

func marketSortTitle(s model.GiftMarketSort, l localization.Catalog) string {
	return l.T(marketSorts[s].key)
}

func (m *marketSortMenu) show(gtx layout.Context) {
	m.open, m.menu = true, contextMenu{}
	gtx.Execute(op.InvalidateCmd{})
}

func (m *marketSortMenu) update(gtx layout.Context, p *giftMarketPage) {
	if !m.open {
		return
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, ok := ev.(key.Event); ok && e.State != key.Press {
			continue
		}
		m.open = false
	}
	for i := range m.items {
		if m.items[i].Clicked(gtx) {
			m.open = false
			if f := p.filter; f.Sort != model.GiftMarketSort(i) {
				f.Sort = model.GiftMarketSort(i)
				p.apply(f)
			}
		}
	}
}

func (m *marketSortMenu) layout(gtx layout.Context, l localization.Catalog, p *giftMarketPage) {
	if !m.open && m.menu.bounds.Empty() {
		return
	}
	items := make([]infoMenuItem, len(m.items))
	for i := range m.items {
		items[i] = infoMenuItem{item: &m.items[i], icon: marketSorts[i].icon, text: l.T(marketSorts[i].key), chosen: p.filter.Sort == model.GiftMarketSort(i)}
	}
	layoutActionMenu(gtx, &m.menu, m.open, image.Pt(max(gtx.Dp(8), m.at.X), m.at.Y), &m.dismiss, &m.panel, items, nil, 0, nil)
}

// marketPicker is the dialog that ticks the collections, or the attributes of
// a kind, to filter by: a search, the rows, and the buttons that untick all of
// them and that show what is ticked.
type marketPicker struct {
	modal       modal
	collections bool
	kind        model.GiftAttributeKind
	limit       int
	rows        []marketOption
	picked      map[string]bool
	marks       map[string]*marketOptionRow
	search      widget.Editor
	clear       searchClear
	list        scroll.List
	keys        keynav.Keys
	reset, show surface
}

// marketOption is a row of the picker.
type marketOption struct {
	id, name, detail string
	attribute        model.GiftAttributeID
	sticker          *model.MessageMedia
	center, edge     uint32
}

type marketOptionRow struct {
	surface
	hover byte
}

func (d *marketPicker) open() {
	d.search = widget.Editor{SingleLine: true, Submit: true}
	d.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	d.marks, d.keys = map[string]*marketOptionRow{}, keynav.Keys{}
	d.modal.field = &d.search
	d.modal.Open()
}

func (d *marketPicker) openCollections(p *giftMarketPage) {
	d.collections, d.limit = true, max(1, p.store.GiftMarketTerms().Collections)
	d.picked = map[string]bool{}
	for _, id := range p.filter.Collections {
		d.picked[id] = true
	}
	d.open()
}

func (d *marketPicker) openAttributes(p *giftMarketPage, kind model.GiftAttributeKind) {
	d.collections, d.kind, d.limit = false, kind, 0
	d.picked = map[string]bool{}
	for _, a := range p.filter.Chosen(kind) {
		d.picked[marketAttributeKey(a)] = true
	}
	d.open()
}

func marketAttributeKey(a model.GiftAttributeID) string { return strconv.FormatInt(a.ID, 10) }

// options are the rows there are, in the market's order.
func (d *marketPicker) options(p *giftMarketPage, l localization.Catalog) []marketOption {
	var out []marketOption
	if d.collections {
		for _, c := range p.collections {
			detail := l.Count("gift_market.for_sale", c.Listed, nil)
			if c.Stars > 0 {
				detail = l.Format("gift_market.from", map[string]string{"price": marketCost(model.PayStars, c.Stars, l)})
			}
			out = append(out, marketOption{id: c.ID, name: c.Title, detail: detail, sticker: c.Sticker})
		}
		return out
	}
	for _, a := range p.attributes[d.kind] {
		detail := giftRarityText(a.Rarity, l)
		count := l.Count("gift_market.for_sale", a.Count, nil)
		if detail != "" {
			detail += " · "
		}
		out = append(out, marketOption{id: marketAttributeKey(a.GiftAttributeID), name: a.Name, detail: detail + count, attribute: a.GiftAttributeID,
			sticker: a.Sticker, center: a.CenterColor, edge: a.EdgeColor})
	}
	return out
}

// toggle ticks a row, or unticks it.
func (d *marketPicker) toggle(id string, l localization.Catalog) {
	if d.picked[id] {
		delete(d.picked, id)
		return
	}
	if d.limit > 0 && len(d.picked) >= d.limit {
		if d.limit > 1 {
			d.modal.Toast(l.Count("gift_market.collections_limit", d.limit, nil))
			return
		}
		clear(d.picked)
	}
	d.picked[id] = true
}

// filter is the page's with what is ticked.
func (d *marketPicker) filter(p *giftMarketPage) model.GiftMarketFilter {
	f := p.filter
	f.Unlisted = false
	if d.collections {
		var ids []string
		for _, c := range p.collections {
			if d.picked[c.ID] {
				ids = append(ids, c.ID)
			}
		}
		return f.WithCollections(ids)
	}
	var ids []model.GiftAttributeID
	for _, a := range p.attributes[d.kind] {
		if d.picked[marketAttributeKey(a.GiftAttributeID)] {
			ids = append(ids, a.GiftAttributeID)
		}
	}
	return f.WithAttributes(d.kind, ids)
}

func (d *marketPicker) title(l localization.Catalog) string {
	if d.collections {
		return l.T("gift_market.collections_title")
	}
	return l.T("gift_market." + marketKindKeys[d.kind] + "s_title")
}

// layout draws the dialog while it is open. It returns the filter to show,
// ok in the frame it was agreed to.
func (d *marketPicker) layout(gtx layout.Context, p *giftMarketPage, l localization.Catalog, animate bool) (f model.GiftMarketFilter, ok bool) {
	if !d.modal.Shown() {
		return f, false
	}
	query := strings.ToLower(strings.TrimSpace(d.search.Text()))
	d.rows = slices.DeleteFunc(d.options(p, l), func(o marketOption) bool {
		return query != "" && !strings.Contains(strings.ToLower(o.name), query)
	})
	if !d.modal.closing {
		if d.keys.Entered(fieldSubmitted(gtx, &d.search)) && len(d.rows) > 0 {
			if query != "" {
				d.keys.EnterFirst()
			} else {
				d.modal.enter()
			}
		}
		if d.reset.Clicked(gtx) {
			clear(d.picked)
		}
		if d.show.Clicked(gtx) {
			f, ok = d.filter(p), true
			d.modal.Close()
		}
		for _, o := range d.rows {
			if r := d.marks[o.id]; r != nil && r.Clicked(gtx) {
				d.toggle(o.id, l)
			}
		}
	}
	sc := scheme(gtx)
	d.modal.confirms(&d.show.click)
	d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(420)), max(0, min(gtx.Constraints.Max.Y-gtx.Dp(48), gtx.Dp(560)))))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = gtx.Constraints.Max
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, d.title(l), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					dims, _ := layoutDialogSearch(gtx, &d.search, &d.clear, l)
					return dims
				}),
				vspace(8),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					if len(d.rows) == 0 {
						return layout.N.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
							return layout.Inset{Top: 24}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								return label(gtx, l.T("chat.not_found"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 1)
							})
						})
					}
					return d.keys.Field(gtx, &d.search, func(gtx layout.Context) layout.Dimensions {
						return d.list.Layout(gtx, len(d.rows), func(gtx layout.Context, i int) layout.Dimensions {
							return d.row(gtx, p, d.rows[i], animate)
						})
					})
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Spacing: layout.SpaceBetween, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if len(d.picked) == 0 {
								return layout.Dimensions{}
							}
							return textButton(gtx, &d.reset, l.T("gift_market.reset"))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return tonalButton(gtx, &d.show, l.T("gift_market.show"), 0)
						}),
					)
				}),
			)
		}, defaultCardPadding)
	})
	return f, ok
}

// row draws an option: its picture or its color, its name over its rarity and
// how many gifts have it, and its mark.
func (d *marketPicker) row(gtx layout.Context, p *giftMarketPage, o marketOption, animate bool) layout.Dimensions {
	r := d.marks[o.id]
	if r == nil {
		r = &marketOptionRow{}
		d.marks[o.id] = r
	}
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(56))
	style := surfaceStyle{radius: gtx.Dp(10), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor,
		button: o.name, role: semantic.CheckBox, checkable: true, selected: d.picked[o.id]}
	return r.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		pad, art, mark := gtx.Dp(8), gtx.Dp(40), gtx.Dp(22)
		offset(gtx, image.Pt(pad, (size.Y-art)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(art, art), func(gtx layout.Context) layout.Dimensions {
				if o.sticker != nil {
					m := model.Message{Kind: model.MessageSticker, Media: o.sticker}
					p.page.drawGiftArt(gtx, m, &r.hover, animate, r.click.Hovered())
				} else {
					fillGradientCircle(gtx, o.center, o.edge)
				}
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
		})
		x := pad + art + gtx.Dp(12)
		offset(gtx, image.Pt(x, 0), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(max(0, size.X-x-mark-2*pad), size.Y))
			return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Point{}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, o.name, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, o.detail, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
					}),
				)
			})
		})
		offset(gtx, image.Pt(size.X-pad-mark, (size.Y-mark)/2), func(gtx layout.Context) layout.Dimensions {
			return selectionMark(gtx, mark, d.picked[o.id])
		})
		return layout.Dimensions{Size: size}
	})
}

// fillGradientCircle draws a backdrop's colors, its middle and its edge.
func fillGradientCircle(gtx layout.Context, center, edge uint32) {
	size := gtx.Constraints.Max
	defer clip.Ellipse{Max: size}.Push(gtx.Ops).Pop()
	paint.LinearGradientOp{
		Stop1: f32.Pt(0, 0), Color1: token.NewMatColorFromHexRGB(center).AsNRGBA(),
		Stop2: layout.FPt(size), Color2: token.NewMatColorFromHexRGB(edge).AsNRGBA(),
	}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}
