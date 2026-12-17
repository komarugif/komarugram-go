// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The menu belongs to the query. Resetting it also drops its target.
type inlineMenu struct {
	menu                   contextMenu
	target, dismiss, panel byte
	open                   bool
	at                     image.Point
	index                  int
	send, preview, save    surface
}

func (b *inlinePanel) resultAt(point image.Point) int {
	pos := b.list.Position
	point.Y += pos.Offset
	for n := pos.First; n < min(pos.First+pos.Count, len(b.grid.lines)); n++ {
		line := b.grid.lines[n]
		if point.Y < line.height {
			for i := line.first; i < line.end; i++ {
				if point.In(b.rows[i].box) && !b.rows[i].disabled() {
					return i
				}
			}
			break
		}
		point.Y -= line.height
	}
	return -1
}

func (c *messageComposer) layoutInlineMenu(gtx layout.Context, p *chatPage, body image.Rectangle, l localization.Catalog) {
	b := &c.inline
	m := &b.menu
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.target, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Source == pointer.Mouse && e.Buttons == pointer.ButtonSecondary {
			at := e.Position.Round()
			if i := b.resultAt(at.Sub(body.Min)); i >= 0 {
				*m = inlineMenu{open: true, index: i, at: at}
				gtx.Execute(op.InvalidateCmd{})
			}
		}
	}
	pass := pointer.PassOp{}.Push(gtx.Ops)
	area := clip.Rect(body).Push(gtx.Ops)
	event.Op(gtx.Ops, &m.target)
	area.Pop()
	pass.Pop()

	if !m.open && m.menu.bounds.Empty() {
		return
	}
	r := b.rows[m.index].result
	items := []infoMenuItem{{item: &m.send, icon: iconSend, text: l.T("composer.send")}}
	if r.Kind == model.InlinePhoto || r.Kind == model.InlineVideo && (r.Content != nil || r.Thumb != nil) {
		items = append(items, infoMenuItem{item: &m.preview, icon: iconOpenInNew, text: l.T("inline.open")})
	}
	if gifs, ok := p.source.(model.SavedGIFStore); ok && r.Kind == model.InlineGIF && r.DocumentID != 0 && r.Content != nil && !gifs.SavedGIF(r.Content.ID) {
		items = append(items, infoMenuItem{item: &m.save, icon: iconGIF, text: l.T("composer.save_gif")})
	}
	if m.open {
		if _, ok := gtx.Event(pointer.Filter{Target: &m.dismiss, Kinds: pointer.Press}); ok {
			m.open = false
		}
		for _, it := range items {
			if !m.open || !it.item.Clicked(gtx) {
				continue
			}
			m.open = false
			if it.item == &m.save {
				p.saveGIF(model.Message{Kind: r.ContentKind, Media: r.Content}, l)
			} else {
				c.actInline(p, m.index, it.item == &m.preview)
			}
			gtx.Execute(op.InvalidateCmd{})
		}
	}
	layoutActionMenu(gtx, &m.menu, m.open, m.at, &m.dismiss, &m.panel, items, nil, 0, p.menuBackdrop())
}
