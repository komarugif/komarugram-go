// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"hash/fnv"
	"image"
	"strings"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"

	"komarugram/internal/messenger/countries"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// A location, a venue and a contact in the history, as cards in the
// bubble (docs/INLINE_BOTS.md, 4.4): Telegram Desktop draws a location on
// a map of Telegram's, which this client does not fetch, and a contact
// with its userpic and buttons. A place opens on a map in the browser,
// asked as any link; a contact Telegram knows opens its chat.

// placeCardIcon is the side of the circle a card's picture is in.
const placeCardIcon = 44

// updatePlace takes the clicks on the row's place or contact.
func (p *chatPage) updatePlace(gtx layout.Context, r *messageRow, m model.Message) {
	// A contact's are taken where it is drawn: contactLayout.
	if m.Place != nil && r.place.Clicked(gtx) {
		p.askLink(m.Place.MapURL())
	}
}

// placeLayout draws the location or venue of m: a pin, its name, and its
// address or coordinates.
func (p *chatPage) placeLayout(gtx layout.Context, r *messageRow, m *model.Message, l localization.Catalog) layout.Dimensions {
	place := m.Place
	title, about := place.Title, place.Address
	switch {
	case title != "":
	case place.Live > 0:
		title = l.T("history.live_location")
	default:
		title = l.T("history.location")
	}
	if about == "" {
		about = place.Coordinates()
	}
	picture := func(gtx layout.Context, col cardColors) layout.Dimensions {
		side := gtx.Dp(placeCardIcon)
		fillRounded(gtx, col.accent, image.Pt(side, side), side/2)
		icon := gtx.Dp(24)
		return offset(gtx, image.Pt((side-icon)/2, (side-icon)/2), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(icon, icon))
			return iconPlace(gtx, col.onAccent)
		})
	}
	return p.placeCard(gtx, r, m, title, about, l.T("history.open_map"), picture)
}

// contactLayout draws the contact of m as Telegram Desktop's Contact: a
// quote in the contact's color with its pattern, its userpic, name and
// phone, and under a line the buttons that write to it and add it, of a
// user Telegram knows. A click on the card writes to it.
func (p *chatPage) contactLayout(gtx layout.Context, r *messageRow, m *model.Message, l localization.Catalog) layout.Dimensions {
	c := m.Contact
	sc := scheme(gtx)
	name := c.Name()
	phone := contactPhone(c.Phone)
	if name == "" {
		name, phone = phone, ""
	}
	look := quoteLook{accent: sc.Primary.Color}
	switch {
	case c.UserID != 0:
		look = p.peerLook(gtx, c.UserID)
	case !m.Outgoing:
		// As Telegram Desktop's FakePeerIdForJustName: a color of the name.
		look.accent = indexColor(gtx, int(nameHash(name)%7))
	}
	if m.Outgoing && c.UserID != 0 {
		// An outgoing bubble's quotes are of its own color.
		look = quoteLook{accent: sc.Primary.Color, pattern: look.pattern}
	}
	type contactButton struct {
		text string
		do   func()
	}
	var buttons []contactButton
	if c.UserID != 0 && p.openSender != nil {
		buttons = append(buttons, contactButton{l.T("history.contact_message"), func() {
			p.openSender(model.Message{Key: m.Key, SenderID: c.UserID, SenderName: c.Name()})
		}})
	}
	if source, ok := p.source.(model.ContactSource); ok && c.UserID != 0 && !source.IsContact(c.UserID) {
		buttons = append(buttons, contactButton{l.T("history.contact_add"), func() {
			p.toast.Show(l.T("history.contact_add_soon"))
		}})
	}
	if r.place.Clicked(gtx) && len(buttons) > 0 {
		buttons[0].do()
	}
	for i := range buttons {
		if i < len(r.contactButtons) && r.contactButtons[i].Clicked(gtx) {
			buttons[i].do()
		}
	}

	gtx.Constraints.Min = image.Point{}
	pad := layout.Inset{Top: 7, Bottom: 7, Left: 11, Right: 10}
	side := gtx.Dp(placeCardIcon - 2)
	gap := gtx.Dp(10)
	text := gtx
	text.Constraints.Max.X = max(1, gtx.Constraints.Max.X-gtx.Dp(pad.Left+pad.Right)-side-gap)
	macro := op.Record(gtx.Ops)
	words := layout.Flex{Axis: layout.Vertical}.Layout(text,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, name, token.TypestyleLabelLargeEmphasized, look.accent, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if phone == "" {
				return layout.Dimensions{}
			}
			return label(gtx, phone, token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
		}),
	)
	call := macro.Stop()
	top := image.Pt(gtx.Dp(pad.Left)+side+gap+words.Size.X+gtx.Dp(pad.Right), gtx.Dp(pad.Top)+max(side, words.Size.Y)+gtx.Dp(pad.Bottom))
	// The buttons share the width, which is as wide as they need.
	buttonHeight := gtx.Dp(36)
	var labels []layout.Dimensions
	var labelCalls []op.CallOp
	widest := 0
	for _, b := range buttons {
		macro := op.Record(gtx.Ops)
		dims := label(gtx, strings.ToUpper(b.text), token.TypestyleLabelLargeEmphasized, look.accent, 1)
		labelCalls = append(labelCalls, macro.Stop())
		labels = append(labels, dims)
		widest = max(widest, dims.Size.X)
	}
	size := top
	if len(buttons) > 0 {
		size.X = max(size.X, len(buttons)*(widest+gtx.Dp(26))+gtx.Dp(pad.Left+pad.Right))
		size.Y += buttonHeight
	}
	size.X = min(max(size.X, gtx.Dp(200)), gtx.Constraints.Max.X)
	radius := gtx.Dp(6)
	defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
	// The background under everything, the card and its buttons, as one
	// quote.
	fillRect(gtx, look.accent.SetOpacity(.12), size)
	p.drawQuote(gtx, image.Pt(size.X, top.Y), look)
	fillRect(gtx, look.accent, image.Pt(gtx.Dp(quoteBarWidth), size.Y))
	card := func(gtx layout.Context) layout.Dimensions {
		offset(gtx, image.Pt(gtx.Dp(pad.Left), gtx.Dp(pad.Top)), func(gtx layout.Context) layout.Dimensions {
			defer clip.Ellipse{Max: image.Pt(side, side)}.Push(gtx.Ops).Pop()
			if p.avatar != nil && c.UserID != 0 {
				return p.avatar(gtx, c.UserID, model.KindUser, name, unit.Dp(float32(side)/gtx.Metric.PxPerDp))
			}
			fillRect(gtx, look.accent, image.Pt(side, side))
			gtx.Constraints = layout.Exact(image.Pt(side, side))
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, initials(name), token.TypestyleTitleMedium, white, 1)
			})
		})
		offset(gtx, image.Pt(gtx.Dp(pad.Left)+side+gap, gtx.Dp(pad.Top)+(max(side, words.Size.Y)-words.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return words
		})
		return layout.Dimensions{Size: image.Pt(size.X, top.Y)}
	}
	cardSize := image.Pt(size.X, top.Y)
	if len(buttons) == 0 {
		card(gtx)
		return layout.Dimensions{Size: size}
	}
	transparent := quoteStyle(0, look, buttons[0].text+": "+name)
	transparent.background = token.MatColor{}
	r.place.Layout(gtx, cardSize, transparent, card)
	// A line over the buttons, of the inner width, as Telegram Desktop's
	// historyPageButtonLine.
	inner := size.X - gtx.Dp(pad.Left+pad.Right)
	offset(gtx, image.Pt(gtx.Dp(pad.Left), top.Y), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, look.accent.SetOpacity(.3), image.Pt(inner, max(1, gtx.Dp(1)/2)))
		return layout.Dimensions{}
	})
	cell := (size.X - gtx.Dp(quoteBarWidth)) / len(buttons)
	for i := range buttons {
		at := image.Pt(gtx.Dp(quoteBarWidth)+i*cell, top.Y)
		style := quoteStyle(0, look, buttons[i].text+": "+name)
		style.background = token.MatColor{}
		offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			return r.contactButtons[i].Layout(gtx, image.Pt(cell, buttonHeight), style, func(gtx layout.Context) layout.Dimensions {
				d := labels[i]
				offset(gtx, image.Pt((cell-d.Size.X)/2, (buttonHeight-d.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
					labelCalls[i].Add(gtx.Ops)
					return d
				})
				return layout.Dimensions{Size: image.Pt(cell, buttonHeight)}
			})
		})
	}
	return layout.Dimensions{Size: size}
}

// contactPhone is a shared contact's phone as it is read, grouped by its
// country, as Telegram Desktop's Ui::FormatPhone; as it was when it has
// no digits.
func contactPhone(phone string) string {
	digits := countries.Digits(phone)
	if digits == "" {
		return strings.TrimSpace(phone)
	}
	return countries.Format(digits)
}

// nameHash is a stable number of a name, for the color of a contact
// Telegram does not know.
func nameHash(name string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(name))
	return h.Sum32()
}

// cardColors are a card's: its accent, which its picture's circle is in,
// and the color on it.
type cardColors struct {
	accent, onAccent token.MatColor
}

// placeCard draws a card of the bubble: a picture in a circle beside a
// title and a line under it, as wide as they are; clickable, named button
// to accessibility, when button is set.
func (p *chatPage) placeCard(gtx layout.Context, r *messageRow, m *model.Message, title, about, button string, picture func(layout.Context, cardColors) layout.Dimensions) layout.Dimensions {
	sc := scheme(gtx)
	col := cardColors{accent: sc.Primary.Color, onAccent: sc.Primary.OnColor}
	if !m.Outgoing && m.SenderID != 0 {
		col.accent = p.peerAccent(gtx, m.SenderID)
		col.onAccent = sc.Surface.Color
	}
	gtx.Constraints.Min = image.Point{}
	side := gtx.Dp(placeCardIcon)
	gap := gtx.Dp(12)
	pad := gtx.Dp(4)
	text := gtx
	text.Constraints.Max.X = max(1, gtx.Constraints.Max.X-side-gap-2*pad)
	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(text,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, title, token.TypestyleTitleSmall, sc.Surface.OnColor, 2)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			if about == "" {
				return layout.Dimensions{}
			}
			return label(gtx, about, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
		}),
	)
	words := macro.Stop()
	size := image.Pt(side+gap+dims.Size.X+2*pad, max(side, dims.Size.Y)+2*pad)
	draw := func(gtx layout.Context) layout.Dimensions {
		offset(gtx, image.Pt(pad, pad+(size.Y-2*pad-side)/2), func(gtx layout.Context) layout.Dimensions {
			defer clip.Ellipse{Max: image.Pt(side, side)}.Push(gtx.Ops).Pop()
			return picture(gtx, col)
		})
		offset(gtx, image.Pt(pad+side+gap, pad+(size.Y-2*pad-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			words.Add(gtx.Ops)
			return dims
		})
		return layout.Dimensions{Size: size}
	}
	if button == "" {
		return draw(gtx)
	}
	style := surfaceStyle{radius: gtx.Dp(8), content: col.accent, button: button + ": " + title}
	return r.place.Layout(gtx, size, style, draw)
}
