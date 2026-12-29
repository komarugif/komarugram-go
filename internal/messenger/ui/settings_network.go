// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/traffic"
)

type networkView struct {
	meter                  *traffic.Meter
	scopes                 tabRow
	scope                  int
	reset, cancel, confirm surface
	dialog                 modal
	target                 string
}

func (n *networkView) init(store model.Store, current func() string) {
	n.meter = traffic.App
	if demo, ok := store.(interface{ DemoTraffic(string) *traffic.Meter }); ok {
		n.meter = demo.DemoTraffic(current())
	}
}

func (p *settingsPage) networkSnapshot(gtx layout.Context, all bool) traffic.Snapshot {
	// All windows see transfers and resets without an invalidation per packet.
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(time.Second)})
	return p.network.meter.Snapshot(p.accountID(), all)
}

func (p *settingsPage) layoutData(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	s := p.networkSnapshot(gtx, false)
	network := l.T("network.missing")
	if !s.Missing {
		b := s.Counts.Total()
		network = usageSize(l, b.Received+b.Sent) + " · " + l.T("usage.current")
	}
	storage := l.T("usage.cached")
	if n := p.usage.footprint; n > 0 {
		storage = usageSize(l, n) + " · " + l.T("usage.all")
	}
	usage := func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.items[settingsStorage].Layout(gtx, iconFolder, l.T("usage.usage"), storage)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.items[settingsNetwork].Layout(gtx, iconNetworkUsage, l.T("network.title"), network)
			}))
	}
	if p.autoload.prefs == nil {
		return card(gtx, usage, 6)
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return card(gtx, usage, 6) }),
		vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return p.autoload.layout(gtx, l) }))
}

func (p *settingsPage) updateNetwork(gtx layout.Context, l localization.Catalog) {
	n := &p.network
	if n.dialog.Shown() {
		n.dialog.Update(gtx, false)
		if n.dialog.closing {
			return
		}
		if n.cancel.Clicked(gtx) {
			n.dialog.Close()
			return
		}
		if n.confirm.Clicked(gtx) {
			n.meter.Reset(n.target, n.scope == 1, time.Now())
			n.dialog.Close()
			p.toast.Show(l.T("network.done"))
		}
		return
	}
	if e, ok := gtx.Event(key.Filter{Name: key.NameEscape}); ok && e.(key.Event).State == key.Press {
		p.goBack(gtx)
		return
	}
	if i, ok := n.scopes.Clicked(gtx, n.scope, 2); ok {
		n.scope = i
		p.list.Position = layout.Position{}
	}
	if n.reset.Clicked(gtx) {
		n.target = p.accountID()
		n.dialog.Open()
	}
}

func (n *networkView) overlay(gtx layout.Context, l localization.Catalog) {
	n.dialog.confirms(&n.confirm.click)
	n.dialog.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return n.dialog.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			ask := "network.ask"
			if n.scope == 1 {
				ask = "network.ask_all"
			}
			return storageDialog(gtx, l.T("network.reset"), []string{l.T(ask)}, "", vspace(16), storageButtons(
				func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &n.cancel, l.T("account.cancel")) },
				func(gtx layout.Context) layout.Dimensions {
					return textButtonColor(gtx, &n.confirm, l.T("network.confirm"), scheme(gtx).Error.Color)
				}))
		}, defaultCardPadding)
	})
}

var networkKeys = [...]string{
	traffic.Telegram: "network.telegram", traffic.Files: "network.files", traffic.CDN: "network.cdn",
	traffic.Service: "network.service", traffic.Web: "network.web", traffic.Resources: "network.resources",
}

func (p *settingsPage) layoutNetwork(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	n := &p.network
	sc := scheme(gtx)
	s := p.networkSnapshot(gtx, n.scope == 1)
	total := s.Counts.Total()
	size := func(v int64) string { return usageSize(l, v) }
	note := func(text string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		})
	}
	dateSep, directionSep := " · ", "    ·    "
	if gtx.Constraints.Max.X < gtx.Dp(360) {
		dateSep, directionSep = "\n", "\n"
	}
	var rows []layout.FlexChild
	rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return n.scopes.card(gtx, []string{l.T("usage.current"), l.T("usage.all")}, n.scope, layout.UniformInset(defaultCardPadding), func(gtx layout.Context) layout.Dimensions {
			if s.Missing {
				return label(gtx, l.T("network.missing"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, size(total.Sent+total.Received), token.TypestyleHeadlineMedium, sc.Surface.OnColor, 1)
				}), vspace(4),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, l.T("network.since")+dateSep+s.Since.Local().Format("02.01.2006 15:04"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
				}), vspace(18),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{}.Layout(gtx,
						networkDirection(l.T("network.received"), size(total.Received), sc.Primary.Color),
						networkDirection(l.T("network.sent"), size(total.Sent), sc.Primary.Color))
				}))
		})
	}))
	if s.Missing {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	}
	if s.Mixed {
		rows = append(rows, vspace(8), note(l.T("network.mixed")))
	}
	if s.Unsaved {
		rows = append(rows, vspace(8), note(l.T("network.unsaved")))
	}
	if total.Sent+total.Received == 0 {
		rows = append(rows, vspace(14), note(l.T("network.empty")))
	} else {
		rows = append(rows, vspace(14), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return card(gtx, func(gtx layout.Context) layout.Dimensions {
				var items []layout.FlexChild
				for kind, b := range s.Counts {
					if b.Sent+b.Received == 0 {
						continue
					}
					if len(items) > 0 {
						items = append(items, vspace(18))
					}
					items = append(items, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								return label(gtx, l.T(networkKeys[kind]), token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
							}),
							layout.Rigid(layout.Spacer{Width: 8}.Layout),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, size(b.Sent+b.Received), token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
							}))
					}), vspace(6), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						w, h := gtx.Constraints.Max.X, gtx.Dp(6)
						defer clip.UniformRRect(image.Rect(0, 0, w, h), h/2).Push(gtx.Ops).Pop()
						received := int(float64(w) * float64(b.Received) / float64(b.Received+b.Sent))
						fillRect(gtx, sc.Surface.OnColor.SetOpacity(.09), image.Pt(w, h))
						if received > 0 {
							fillRect(gtx, sc.Primary.Color.SetOpacity(.33), image.Pt(received, h))
						}
						return layout.Dimensions{Size: image.Pt(w, h)}
					}), vspace(4), note(l.T("network.received")+" "+size(b.Received)+directionSep+l.T("network.sent")+" "+size(b.Sent)))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, items...)
			}, defaultCardPadding)
		}))
	}
	if shared := s.Shared.Received + s.Shared.Sent; shared > 0 {
		rows = append(rows, vspace(10), note(l.T("network.shared")+" · "+size(shared)))
	}
	rows = append(rows, vspace(14), note(l.T("network.about")), vspace(10), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return textButtonColor(gtx, &n.reset, l.T("network.reset"), sc.Error.Color)
		})
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
}

func networkDirection(title, value string, ink token.MatColor) layout.FlexChild {
	return layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, title, token.TypestyleBodyMedium, ink, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return centeredLabel(gtx, value, token.TypestyleTitleMedium, ink, 1)
			}))
	})
}
