// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

// A window hidden keeps neither its wallpaper nor its fonts, and does not
// make them again until it is shown: hidden, it drew the chat's wallpaper
// anew at once, and its fields kept the fonts, tens of MB of them.
func TestHiddenWindowKeepsNothingToDrawWith(t *testing.T) {
	rendering(t, func(t *testing.T) {
		h := themedChats(t, image.Pt(1100, 800), true)
		h.a.open(chatPick{ID: 2})
		h.frames(3)
		time.Sleep(2 * time.Second)
		h.frames(3)
		if drawnWallpaper(h) == nil {
			t.Fatal("no wallpaper is drawn")
		}
		gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
		first := h.a.Theme(gtx)
		drawn := first.TextShaper

		h.a.SetSuspended(true)
		h.a.SetSuspended(false)
		if back := h.a.Theme(gtx); back.TextShaper == drawn {
			t.Error("a window shown again at once draws with the shaper its fields were left with")
		} else if back.Scheme != first.Scheme {
			t.Error("a window shown again at once has another theme")
		}

		h.a.SetSuspended(true)
		time.Sleep(time.Minute)
		if h.a.lightTheme != nil || h.a.darkTheme != nil || h.a.away.Load() != nil {
			t.Error("a hidden window keeps its themes")
		}
		if themes := h.a.themes; themes.image != nil || themes.background != nil || themes.loading || len(themes.kept) > 0 {
			t.Error("a hidden window keeps a wallpaper, or makes one")
		}
		h.a.SetSuspended(false)
		h.frames(3)
		time.Sleep(2 * time.Second)
		h.frames(3)
		if im := drawnWallpaper(h); !looksLike(im, wallpaperOf(t, h, 2)) {
			t.Error("a window shown again is not on its chat's wallpaper")
		}
	})
}

// The light theme and the dark one draw with the same fonts, loaded once.
func TestThemesShareTheirFonts(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1100, 800))
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	light := h.a.Theme(gtx)
	h.a.setThemeMode(themeDark)
	dark := h.a.Theme(gtx)
	if light == dark || light.TextShaper != dark.TextShaper {
		t.Error("the dark theme has fonts of its own")
	}
}
