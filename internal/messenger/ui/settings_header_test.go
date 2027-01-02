// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
)

// The header of a section stays at the top as the section scrolls, past its
// end too: its button goes back, and a click beside it reaches no card under
// it.
func TestSettingsHeaderStays(t *testing.T) {
	h := newColumnHarnessLanguage(t, image.Pt(900, 600), "en")
	p := h.a.settings
	h.a.openSection(h.context(), section{kind: sectionSettings})
	p.show(settingsPlayers)
	h.frames(3)
	back := func() image.Rectangle {
		t.Helper()
		return semanticsOf(&h.router).control(t, semantic.Button, h.a.catalog().T("settings.back")).Desc.Bounds
	}
	for _, offset := range []int{200, 1 << 20} {
		p.list.Position = layout.Position{BeforeEnd: true, Offset: offset}
		h.frame()
		if at := back(); at.Min.Y < 0 || at.Max.Y > 72*2 || at.Dy() < 20 {
			t.Fatalf("scrolled by %d, the button is at %v", offset, at)
		}
	}
	click := func(at image.Point) {
		for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
			h.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: layout.FPt(at)})
			h.frame()
		}
	}
	at := back()
	// Over each place a card's control may be under the title.
	for offset := 100; offset < 900; offset += 20 {
		p.list.Position = layout.Position{BeforeEnd: true, Offset: offset}
		h.frame()
		before := h.a.preferences.Global()
		click(image.Pt(at.Max.X+30, (at.Min.Y+at.Max.Y)/2))
		after := h.a.preferences.Global()
		if p.section != settingsPlayers || before.StickerPlayer != after.StickerPlayer || before.AnimationPlayer != after.AnimationPlayer || before.AudioPlayer != after.AudioPlayer || before.VideoPlayer != after.VideoPlayer {
			t.Fatalf("scrolled by %d, a click on the header reached a card", offset)
		}
	}
	click(layout.FPt(at.Min.Add(at.Max)).Div(2).Round())
	if p.section != settingsIntegrations {
		t.Fatal("the button did not go back")
	}
}
