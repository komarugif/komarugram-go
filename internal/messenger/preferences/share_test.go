// SPDX-License-Identifier: Unlicense OR MIT

package preferences

import (
	"path/filepath"
	"testing"
)

// A client beside another one keeps what the other changed since it read
// the settings, those of an account too.
func TestSharedStoreKeepsTheOthersChanges(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	other, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	shared, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	shared.Share()
	if err := other.SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	if err := other.PinVisibility("7", true); err != nil {
		t.Fatal(err)
	}
	if err := shared.SetTheme(ThemeDark); err != nil {
		t.Fatal(err)
	}
	if err := shared.ChangeVisibility("7", func(v *Visibility) { v.Ghost.On = true }); err != nil {
		t.Fatal(err)
	}
	again, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if g := again.Global(); g.Language != "en" || g.Theme != ThemeDark || g.Ghost.On {
		t.Errorf("language %q, theme %v, everyone's ghost %v", g.Language, g.Theme, g.Ghost.On)
	}
	if !again.VisibilityOf("7").Ghost.On {
		t.Error("the account's own Ghost Mode was not saved")
	}
}
