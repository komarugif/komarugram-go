// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"komarugram/internal/appicon"
)

// A tile saves its icon, and the automatic choice can be taken back.
func TestAppIconChoice(t *testing.T) {
	prefs := newSettingsPrefs(t)
	h := newSettingsApp(t, prefs, Services{}, false, image.Pt(900, 1300))
	s := h.app.settings.appIcon
	if s.shown() != appicon.Offered() {
		t.Fatalf("shown %v, offered %v", s.shown(), appicon.Offered())
	}
	if !s.shown() {
		t.Skip("the icon is not chosen here")
	}
	h.show(settingsAppearance)
	for _, i := range []int{2, 1, 0} {
		s.tiles[i].click.Click()
		h.frame(nil)
		if got, want := prefs.Global().AppIcon, appicon.Choices[i]; got != want {
			t.Errorf("chose %q, saved %q", want, got)
		}
	}
}
