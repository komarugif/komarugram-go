// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"strings"
	"testing"

	"github.com/srwiley/oksvg"

	"komarugram/internal/messenger/preferences"
)

// The privacy section lists the sites opened in the browser of the Mini
// Apps under the Mini Apps card, one row each, however many there are.
func TestPrivacyListsTrustedSites(t *testing.T) {
	prefs := newSettingsPrefs(t)
	if err := prefs.AddTrustedSite("example.org"); err != nil {
		t.Fatal(err)
	}
	h := newSettingsApp(t, prefs, Services{}, false, image.Pt(900, 1400))
	h.show(settingsPrivacy)
	h.frame(nil)
	p := h.app.settings
	for _, host := range prefs.Global().TrustedSites {
		if _, ok := p.trusted.remove[host]; !ok {
			t.Fatalf("no row for %s", host)
		}
	}
	if err := prefs.RemoveTrustedSite("example.org"); err != nil {
		t.Fatal(err)
	}
	h.frame(nil)
	if _, ok := p.trusted.remove["example.org"]; ok {
		t.Fatal("the row of a removed site stayed")
	}
	if len(prefs.Global().TrustedSites) != 1 || prefs.Global().TrustedSites[0] != preferences.DefaultTrustedSite {
		t.Fatalf("the default site was removed: %v", prefs.Global().TrustedSites)
	}
}

// A vector icon is drawn at the size asked, as sharp as the screen, and
// as it is, not rounded: an icon is its own shape.
func TestVectorIconDrawing(t *testing.T) {
	square := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="#f00"/></svg>`
	wide := `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 16"><rect width="32" height="16" fill="#f00"/></svg>`
	for _, test := range []struct {
		svg  string
		px   int
		w, h int
	}{
		{square, 48, 48, 48},
		{square, 32, 32, 32},
		{wide, 48, 48, 24},
	} {
		icon, err := oksvg.ReadIconStream(strings.NewReader(test.svg))
		if err != nil {
			t.Fatal(err)
		}
		im := drawVector(icon, test.px)
		if im == nil || im.Bounds().Dx() != test.w || im.Bounds().Dy() != test.h {
			t.Fatalf("%s drawn %v", test.svg, im.Bounds())
		}
	}
}

// A vector drawn in currentColor takes the color of the theme's text: the
// original is kept, the parser gets the substituted copy, and a change of
// theme draws the icon again in the new color.
func TestVectorInCurrentColor(t *testing.T) {
	theme := []byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 32 32"><rect width="32" height="32" fill="currentColor"/></svg>`)
	v := &trustedSitesView{vectors: map[string]*vectorIcon{}}
	light := color.NRGBA{R: 0x11, G: 0x22, B: 0x33, A: 0xff}
	im := v.vectorAt("flathub.org", theme, 24, light)
	if im == nil {
		t.Fatal("the currentColor vector did not draw")
	}
	if r, g, b, a := im.At(12, 12).RGBA(); r != 0x1111 || g != 0x2222 || b != 0x3333 || a != 0xffff {
		t.Fatalf("drawn in %v, want the light text color", im.At(12, 12))
	}
	// The same size again comes from the drawing made once.
	if v.vectorAt("flathub.org", theme, 24, light) != im {
		t.Fatal("the drawing was made again for the same color")
	}
	// Another theme draws the icon again, in its color.
	dark := color.NRGBA{R: 0xee, G: 0xdd, B: 0xcc, A: 0xff}
	im = v.vectorAt("flathub.org", theme, 24, dark)
	if r, _, _, _ := im.At(12, 12).RGBA(); r != 0xeeee {
		t.Fatalf("drawn in %v, want the dark text color", im.At(12, 12))
	}
}
