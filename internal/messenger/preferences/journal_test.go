// SPDX-License-Identifier: Unlicense OR MIT

package preferences

import (
	"path/filepath"
	"testing"
)

func TestJournalVisibility(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prefs")
	s, err := OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.VisibilityOf("a").Journal; got != (Journal{Days: 30}) {
		t.Fatal(got)
	}
	if err = s.PinVisibility("a", true); err != nil {
		t.Fatal(err)
	}
	if err = s.ChangeVisibility("a", func(v *Visibility) { v.Journal = Journal{On: true, Days: 12} }); err != nil {
		t.Fatal(err)
	}
	if err = s.ChangeVisibility("b", func(v *Visibility) { v.Journal.Sidebar = true }); err != nil {
		t.Fatal(err)
	}
	s, err = OpenPath(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := s.VisibilityOf("a").Journal; got != (Journal{On: true, Days: 12}) {
		t.Fatal(got)
	}
	if got := s.VisibilityOf("b").Journal; got != (Journal{Sidebar: true, Days: 30}) {
		t.Fatal(got)
	}
	if err = s.ChangeVisibility("a", func(v *Visibility) { v.Journal.Days = 366 }); err == nil {
		t.Fatal("accepted over a year")
	}
}
