// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"

	"gio-mw/token"
	"gio-mw/widget/toggle"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op/clip"
)

// newsSiteKey is the setting of the feed's own site panel: the only one
// offered where the machine can host it.
const newsSiteKey = "news.site"

func (p *newsPage) openSettings(a *App) {
	// The webview the site panel needs was looked for as the feed was
	// first shown; the setting is offered where the machine can host it
	// and this window too, for a Wayland window has no native view of
	// its own to place a webview in.
	g := a.preferences.Global()
	var selected []string
	if g.NewsReactions {
		selected = append(selected, "news.show_reactions")
	}
	if g.NewsFollow {
		selected = append(selected, "news.follow_comments")
	}
	if g.NewsTelemetry {
		selected = append(selected, "news.telemetry")
	}
	keys := []string{"news.show_reactions", "news.follow_comments", "news.telemetry"}
	site := newsSiteSupported(a)
	if site {
		keys = append(keys, newsSiteKey)
		if g.NewsBrowser {
			selected = append(selected, newsSiteKey)
		}
	}
	p.switches = toggle.NewToggle(keys, selected, func(values []string) {
		if err := a.preferences.SetNewsOptions(slices.Contains(values, "news.show_reactions"), slices.Contains(values, "news.follow_comments"), slices.Contains(values, "news.telemetry")); err != nil {
			a.toast.Show(err.Error())
		}
		if site {
			on := slices.Contains(values, newsSiteKey)
			if err := a.preferences.SetNewsBrowser(on); err != nil {
				a.toast.Show(err.Error())
			}
			// Off closes the site the panel is showing: what is off was
			// not to stay open either.
			if !on && p.site != nil {
				p.closeSite()
				a.window.Invalidate()
			}
		}
	})
	p.settings.Open()
}

func (p *newsPage) layoutSettings(gtx layout.Context, a *App) {
	if !p.settings.Shown() {
		return
	}
	if p.settingsClose.Clicked(gtx) {
		p.settings.Close()
	}
	l := a.catalog()
	p.settings.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Dp(500), gtx.Constraints.Max.X)
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return p.settings.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("nav.settings"), token.TypestyleTitleLarge, scheme(gtx).Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.switches.LayoutWithLabel(gtx, func(gtx layout.Context, key string) layout.Dimensions {
						dims := label(gtx, l.T(key), token.TypestyleBodyLarge, scheme(gtx).Surface.OnColor, 0)
						area := clip.Rect{Max: dims.Size}.Push(gtx.Ops)
						semantic.DescriptionOp(l.T(key)).Add(gtx.Ops)
						semantic.CheckBox.Add(gtx.Ops)
						semantic.SelectedOp(slices.Contains(p.switches.GetValues(), key)).Add(gtx.Ops)
						area.Pop()
						return dims
					})
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &p.settingsClose, l.T("audio.close"))
					})
				}))
		}, defaultCardPadding)
	})
}
