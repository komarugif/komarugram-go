// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/appicon"
	"komarugram/internal/messenger/localization"
)

// appIconSettings is the card that chooses the application's icon, where it
// can be changed (appicon.Offered): choice is one of appicon.Choices.
type appIconSettings struct {
	choice func() string
	choose func(string)
	// now is the day the automatic choice shows its icon of.
	now func() time.Time

	tiles []surface
	// images are the icons by name, px wide.
	images map[string]paint.ImageOp
	px     int
}

const (
	appIconSize      = unit.Dp(56)
	appIconTileWidth = unit.Dp(120)
)

func newAppIconSettings() *appIconSettings {
	return &appIconSettings{now: time.Now, tiles: make([]surface, len(appicon.Choices))}
}

func (s *appIconSettings) shown() bool { return s.choice != nil }

func (s *appIconSettings) Update(gtx layout.Context) {
	if !s.shown() {
		return
	}
	for i, name := range appicon.Choices {
		if s.tiles[i].Clicked(gtx) {
			s.choose(name)
		}
	}
}

// image is the icon called name, px wide.
func (s *appIconSettings) image(name string, px int) paint.ImageOp {
	if s.px != px {
		s.px, s.images = px, map[string]paint.ImageOp{}
	}
	im, ok := s.images[name]
	if !ok {
		im = paint.NewImageOp(appicon.ImagesOf(name, px)[0])
		s.images[name] = im
	}
	return im
}

func (s *appIconSettings) Layout(gtx layout.Context, height *heightTransition, l localization.Catalog) layout.Dimensions {
	return settingsChoiceCard(gtx, height, l.T("settings.app_icon"), l.T("settings.app_icon_hint"), func(gtx layout.Context) layout.Dimensions {
		return s.layoutTiles(gtx, l)
	})
}

// layoutTiles draws the choices beside each other, narrower where they would
// not fit.
func (s *appIconSettings) layoutTiles(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	names := map[string]string{
		appicon.Auto:    l.T("settings.app_icon_auto"),
		appicon.Default: l.T("settings.app_icon_default"),
		appicon.NewYear: l.T("settings.app_icon_newyear"),
	}
	current, now := s.choice(), s.now()
	gap, icon := gtx.Dp(8), gtx.Dp(appIconSize)
	n := len(appicon.Choices)
	width := min(gtx.Dp(appIconTileWidth), (gtx.Constraints.Max.X-gap*(n-1))/n)
	size := image.Pt(width, icon+gtx.Dp(44))
	for i, name := range appicon.Choices {
		style := surfaceStyle{radius: gtx.Dp(16), content: sc.Surface.OnColor, button: names[name]}
		if name == current {
			style.background, style.content = sc.SecondaryContainer.Color, sc.SecondaryContainer.OnColor
		}
		offset(gtx, image.Pt(i*(width+gap), 0), func(gtx layout.Context) layout.Dimensions {
			return s.tiles[i].Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
				offset(gtx, image.Pt((width-icon)/2, gtx.Dp(8)), func(gtx layout.Context) layout.Dimensions {
					s.image(appicon.Resolve(name, now), icon).Add(gtx.Ops)
					paint.PaintOp{}.Add(gtx.Ops)
					return layout.Dimensions{Size: image.Pt(icon, icon)}
				})
				macro := op.Record(gtx.Ops)
				in := gtx
				in.Constraints = layout.Constraints{Max: image.Pt(width-gtx.Dp(8), size.Y)}
				text := label(in, names[name], token.TypestyleLabelMedium, style.content, 1)
				call := macro.Stop()
				offset(gtx, image.Pt((width-text.Size.X)/2, icon+gtx.Dp(16)), func(gtx layout.Context) layout.Dimensions {
					call.Add(gtx.Ops)
					return text
				})
				return layout.Dimensions{Size: size}
			})
		})
	}
	return layout.Dimensions{Size: image.Pt(n*width+(n-1)*gap, size.Y)}
}
