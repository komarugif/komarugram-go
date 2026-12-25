// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"hash/fnv"
	"image"
	"image/color"
	"math"
	"slices"

	"github.com/srwiley/oksvg"
	"github.com/srwiley/rasterx"

	"gio-mw/token"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/favicons"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/pkg/resample"
)

// trustedSitesView is the settings of the sites the client opens in the
// browser of its Mini Apps: the trusted list, a site a row, with the site's
// icon and a button that takes the site off the list.
type trustedSitesView struct {
	prefs  *preferences.Store
	icons  *favicons.Store
	images *imageOps
	// remove is a row's button, keyed by the host it removes.
	remove map[string]*surface
	// vectors are the sites' vector icons, parsed once and drawn at the
	// sizes the rows asked, keyed by host.
	vectors map[string]*vectorIcon
	// unsubscribe ends what the view hears of icons: they outlive its window.
	unsubscribe func()
}

// vectors are the sites' vector icons, keyed by host: the SVG as it came
// is kept, and what was parsed of it, with the color currentColor was
// replaced with and the pictures drawn by size.
type vectorIcon struct {
	orig   []byte
	color  color.NRGBA
	icon   *oksvg.SvgIcon
	broken bool
	raster map[int]image.Image
}

// newTrustedSitesView returns the settings of the trusted sites. icons and
// images may be nil, as in tests: the rows show the sites' first letters.
func newTrustedSitesView(prefs *preferences.Store, icons *favicons.Store, images *imageOps, invalidate func()) *trustedSitesView {
	v := &trustedSitesView{prefs: prefs, icons: icons, images: images, remove: map[string]*surface{}, vectors: map[string]*vectorIcon{}}
	if icons != nil && invalidate != nil {
		// An icon arrives after its row was drawn; the window draws again.
		v.unsubscribe = icons.Subscribe(invalidate)
	}
	return v
}

// Layout draws the section: what it is about, then the sites.
func (v *trustedSitesView) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	sites := v.prefs.Global().TrustedSites
	for host := range v.remove {
		if !slices.Contains(sites, host) {
			delete(v.remove, host)
		}
	}
	for host := range v.vectors {
		if !slices.Contains(sites, host) {
			delete(v.vectors, host)
		}
	}
	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("miniapp.open_in_browser"), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
		}),
		vspace(4),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("miniapp.trusted_body"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		}),
	}
	if len(sites) == 0 {
		children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T("miniapp.trusted_none"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		}))
	}
	for _, host := range sites {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return v.layoutSite(gtx, l, host)
		}))
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// layoutSite draws one trusted site: its icon, its host, and the button
// that takes it off the list, so its links ask again which browser to open.
func (v *trustedSitesView) layoutSite(gtx layout.Context, l localization.Catalog, host string) layout.Dimensions {
	sc := scheme(gtx)
	row, ok := v.remove[host]
	if !ok {
		row = &surface{}
		v.remove[host] = row
	}
	if row.Clicked(gtx) {
		if err := v.prefs.RemoveTrustedSite(host); err == nil {
			v.icons.Forget(host)
			delete(v.remove, host)
		}
	}
	return layout.Inset{Top: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Right: 12}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return v.layoutIcon(gtx, host)
				})
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, host, token.TypestyleBodyLarge, sc.Surface.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, row, iconClear, l.T("viewer.close"))
			}),
		)
	})
}

// trustedSiteIcon is how big a site's icon is drawn in the list.
const trustedSiteIcon = 24

// layoutIcon draws the site's favicon as it is, as Chromium shows them:
// an icon is its own shape — the ICOs that carry no alpha of their own
// take their cutout from the mask under the picture — and is rounded by
// nothing. A vector drawn in currentColor takes the color of the text
// around it, as the theme has it. Until an icon is fetched, and a site
// without one, shows the site's first letter.
func (v *trustedSitesView) layoutIcon(gtx layout.Context, host string) layout.Dimensions {
	px := gtx.Dp(trustedSiteIcon)
	size := image.Pt(px, px)
	var im image.Image
	if v.images != nil {
		if icon, known := v.icons.Icon(host); known && icon != nil {
			switch {
			case icon.Pixels != nil:
				im = icon.Pixels
			case icon.Vector != nil:
				im = v.vectorAt(host, icon.Vector, px, scheme(gtx).Surface.OnColor.AsNRGBA())
			}
		}
	}
	if im == nil {
		return avatar(gtx, siteID(host), model.KindUser, host, trustedSiteIcon)
	}
	gtx.Constraints = layout.Exact(size)
	return widget.Image{Src: v.images.Op(im), Fit: widget.Contain}.Layout(gtx)
}

// vectorAt draws the site's vector icon px wide, in the color the theme
// gives the text around it. The SVG is kept as it came and drawn at the
// size asked, sharp at any scale, as the client draws its own marks;
// currentColor the renderer does not take is replaced with the theme's
// color before parsing — the original stays, and a change of theme
// parses it again in the new color. A drawing is made once for a size
// and a color.
func (v *trustedSitesView) vectorAt(host string, svg []byte, px int, col color.NRGBA) image.Image {
	vec := v.vectors[host]
	if vec == nil || !bytes.Equal(vec.orig, svg) || vec.color != col {
		vec = &vectorIcon{orig: svg, color: col, raster: map[int]image.Image{}}
		if icon, err := oksvg.ReadIconStream(bytes.NewReader(favicons.ReplaceCurrentColor(svg, col))); err == nil {
			vec.icon = icon
		} else {
			vec.broken = true
		}
		v.vectors[host] = vec
	}
	if vec.broken {
		return nil
	}
	if im, ok := vec.raster[px]; ok {
		return im
	}
	im := drawVector(vec.icon, px)
	vec.raster[px] = im
	return im
}

// drawVector draws icon into a picture px wide. The picture is drawn at
// least at its own size, for oksvg draws a stroke as wide as the SVG's
// units say whatever the scale — and at least at the size asked, for a
// vector drawn small and scaled up is pixelated (flathub.org's icon is 16
// units big, github.com's 32); drawing bigger than asked, the picture is
// resized down, which stays smooth.
func drawVector(icon *oksvg.SvgIcon, px int) image.Image {
	w := max(int(math.Round(icon.ViewBox.W)), 1)
	h := max(int(math.Round(icon.ViewBox.H)), 1)
	if scale := float64(px) / float64(w); scale > 1 {
		w, h = int(math.Round(float64(w)*scale)), max(int(math.Round(float64(h)*scale)), 1)
	}
	src := image.NewRGBA(image.Rect(0, 0, w, h))
	icon.SetTarget(0, 0, float64(w), float64(h))
	icon.Draw(rasterx.NewDasher(w, h, rasterx.NewScannerGV(w, h, src, src.Bounds())), 1)
	if w == px {
		return src
	}
	if w >= h {
		return resample.Resize(src, px, max(px*h/w, 1))
	}
	return resample.Resize(src, max(px*w/h, 1), px)
}

// siteID is a site's id for the color of its letter avatar, one color a
// site, however deep the link that trusted it was.
func siteID(host string) int64 {
	h := fnv.New32a()
	_, _ = h.Write([]byte(host))
	return int64(h.Sum32())
}
