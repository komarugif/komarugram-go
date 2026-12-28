// SPDX-License-Identifier: Unlicense OR MIT

package preferences

import (
	"fmt"
	"path/filepath"
	"sync"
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

// A change of one client reaches the other, once, and its own change tells
// nobody twice.
func TestSharedStoreFollowsTheOther(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	open := func() *Store {
		s, err := OpenPath(path)
		if err != nil {
			t.Fatal(err)
		}
		s.Share()
		return s
	}
	one, two := open(), open()
	told := 0
	two.Subscribe(func() { told++ })
	if err := one.SetLanguage("en"); err != nil {
		t.Fatal(err)
	}
	if err := one.PinVisibility("7", true); err != nil {
		t.Fatal(err)
	}
	two.look()
	two.look()
	if two.Global().Language != "en" || !two.VisibilityPinned("7") || told != 1 {
		t.Errorf("language %q, pinned %v, told %d times", two.Global().Language, two.VisibilityPinned("7"), told)
	}
	if err := two.SetTheme(ThemeDark); err != nil {
		t.Fatal(err)
	}
	two.look()
	if told != 2 {
		t.Errorf("told %d times after a change of its own, want 2", told)
	}
	// What the other has changed is told even when the change adds nothing.
	if err := one.SetNeutralSurfaces(true); err != nil {
		t.Fatal(err)
	}
	if err := two.SetNeutralSurfaces(true); err != nil {
		t.Fatal(err)
	}
	if told != 3 || one.Global().Theme != ThemeDark {
		t.Errorf("told %d times, want 3; theme %v", told, one.Global().Theme)
	}
}

// Changes that come at once, as from two processes, are all kept.
func TestSharedStoresTakeTurns(t *testing.T) {
	path := filepath.Join(t.TempDir(), "settings.json")
	var all sync.WaitGroup
	for i := range 8 {
		s, err := OpenPath(path)
		if err != nil {
			t.Fatal(err)
		}
		s.Share()
		all.Go(func() {
			if err := s.AddTrustedSite(fmt.Sprintf("site%d.example", i)); err != nil {
				t.Error(err)
			}
		})
	}
	all.Wait()
	s, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(s.Global().TrustedSites); n != 9 {
		t.Errorf("%d sites, want 9: %v", n, s.Global().TrustedSites)
	}
}
