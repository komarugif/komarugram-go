// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"net/url"

	"gio-mw/token"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
)

var walletExplorers = [...]struct {
	host, addressPath, transactionPath, description string
}{
	{"gram.org", "/address/", "/tx/", "wallet.explorer_gram"},
	{"tonviewer.com", "/", "/transaction/", "wallet.explorer_tonviewer"},
	{"tonscan.org", "/address/", "/tx/", "wallet.explorer_tonscan"},
}

type walletTransactionLink struct {
	hash string
	row  *surface
}

type walletExplorer struct {
	button, help, close      surface
	items                    [len(walletExplorers)]surface
	menu                     contextMenu
	guide                    modal
	open, focus              bool
	address, transaction     string
	press, at                image.Point
	area, dismissArea, panel byte
	testnet                  bool
}

func (m *walletExplorer) dismiss() bool {
	active := m.open || m.guide.Shown()
	m.open, m.focus, m.address, m.transaction = false, false, "", ""
	m.press = image.Point{}
	m.menu = contextMenu{}
	m.guide.Hide()
	return active
}

// update handles the explorer controls before the other wallet controls.
func (m *walletExplorer) update(gtx layout.Context, address string, links []walletTransactionLink) bool {
	if m.guide.Shown() {
		if m.close.Clicked(gtx) {
			m.guide.Close()
		}
		return true
	}
	if m.open {
		if address == "" || address != m.address {
			m.dismiss()
			return true
		}
		for {
			ev, ok := gtx.Event(pointer.Filter{Target: &m.dismissArea, Kinds: pointer.Press},
				key.FocusFilter{Target: &m.dismissArea}, key.Filter{Focus: &m.dismissArea, Name: key.NameEscape})
			if !ok {
				break
			}
			switch e := ev.(type) {
			case pointer.Event:
				m.open = false
			case key.Event:
				if e.State == key.Press {
					m.open = false
				}
			}
		}
		if m.open {
			for i, explorer := range walletExplorers {
				if m.items[i].Clicked(gtx) {
					m.open = false
					path, value := explorer.addressPath, m.address
					if m.transaction != "" {
						path, value = explorer.transactionPath, m.transaction
					}
					openLater("https://" + explorer.host + path + url.PathEscape(value))
					break
				}
			}
		}
		if m.open && m.help.Clicked(gtx) {
			m.open = false
			m.menu = contextMenu{}
			m.guide.Open()
		}
		return true
	}
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &m.area, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok {
			m.press = e.Position.Round()
		}
	}
	if m.button.Clicked(gtx) && address != "" {
		m.show(gtx, address, "")
		return true
	}
	pressed := m.button.click.Pressed()
	for _, link := range links {
		if link.row.Clicked(gtx) && address != "" {
			m.show(gtx, address, link.hash)
			return true
		}
		pressed = pressed || link.row.click.Pressed()
	}
	if !pressed {
		m.press = image.Point{}
	}
	return false
}

func (m *walletExplorer) show(gtx layout.Context, address, transaction string) {
	if m.testnet {
		openLater(walletTestnetExplorerURL(address, transaction))
		return
	}
	m.at, m.press = m.press, image.Point{}
	if m.at == (image.Point{}) {
		// A keyboard activation has no pointer position.
		m.at = image.Pt(gtx.Constraints.Max.X/2, gtx.Dp(96))
	}
	m.address, m.transaction, m.open, m.focus = address, transaction, true, true
	m.menu = contextMenu{}
}

func walletTestnetExplorerURL(address, transaction string) string {
	const root = "https://testnet.tonviewer.com/"
	if transaction != "" {
		return root + "transaction/" + url.PathEscape(transaction)
	}
	return root + url.PathEscape(address)
}

func (m *walletExplorer) layout(gtx layout.Context, l localization.Catalog) {
	if m.guide.Shown() {
		m.layoutGuide(gtx, l)
		return
	}
	if !m.open {
		// Record the pointer position in page coordinates, even when the
		// card button or transaction row takes the press.
		pass := pointer.PassOp{}.Push(gtx.Ops)
		area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
		event.Op(gtx.Ops, &m.area)
		area.Pop()
		pass.Pop()
	}
	if !m.open && m.menu.bounds.Empty() {
		return
	}
	if m.focus {
		gtx.Execute(key.FocusCmd{Tag: &m.dismissArea})
		m.focus = false
	}
	items := make([]infoMenuItem, 0, len(walletExplorers)+1)
	for i, explorer := range walletExplorers {
		items = append(items, infoMenuItem{item: &m.items[i], icon: iconOpenInNew, text: explorer.host})
	}
	items = append(items, infoMenuItem{item: &m.help, icon: iconInfo, text: l.T("wallet.explorer_help")})
	m.menu.holder = &m.dismissArea
	layoutActionMenu(gtx, &m.menu, m.open, m.at, &m.dismissArea, &m.panel, items, nil, 0, nil)
}

func (m *walletExplorer) layoutGuide(gtx layout.Context, l localization.Catalog) {
	m.guide.confirms(&m.close.click)
	m.guide.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return m.guide.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("wallet.explorer_help"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
			}
			for _, explorer := range walletExplorers {
				children = append(children, vspace(12),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, explorer.host, token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T(explorer.description), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
					}),
				)
			}
			children = append(children, vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("wallet.explorer_summary"), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &m.close, l.T("frozen.close"))
					})
				}),
			)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		}, defaultCardPadding)
	})
}
