// SPDX-License-Identifier: Unlicense OR MIT

package fonts

import (
	"image"
	"testing"

	"gio-mw/defaults"

	giofont "gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/text"
)

// fakeScripts has the fonts of key, "" for none.
type fakeScripts struct {
	key     string
	covered func(rune) bool
}

func (*fakeScripts) Preload()                                                {}
func (s *fakeScripts) Configure(covered func(rune) bool, languages []string) { s.covered = covered }
func (s *fakeScripts) Key() string                                           { return s.key }
func (s *fakeScripts) Watch(text.EmojiImages) text.EmojiImages               { return noImages{} }
func (s *fakeScripts) Faces() []giofont.FontFace {
	if s.key == "" {
		return nil
	}
	return gofont.Regular()
}

type noImages struct{}

func (noImages) Match([]rune) (id, length int)  { return 0, 0 }
func (noImages) Image(id, size int) image.Image { return nil }

// TestScriptFontsReachTheThemes checks that a font fetched for a script is
// applied without anyone asking: the windows are told, and what was
// measured without it is not taken for its own.
func TestScriptFontsReachTheThemes(t *testing.T) {
	fake := &fakeScripts{}
	was := scripts
	reset(t)
	t.Cleanup(func() { scripts = was; appliedSet = false })
	scripts, appliedSet = fake, false
	if err := Apply(Files{}, nil); err != nil {
		t.Fatal(err)
	}
	if Revision() != 1 {
		t.Errorf("revision %d with no fonts of scripts", Revision())
	}
	if fake.covered == nil || !fake.covered('ж') || fake.covered('ก') {
		t.Error("the loader is not told what the client's fonts have")
	}
	told := 0
	defer defaults.SubscribeFonts(func() { told++ })()
	fake.key = "thai"
	scriptsChanged()
	first := Revision()
	if told != 1 || first == 1 {
		t.Errorf("after a font came: windows told %d times, revision %d", told, first)
	}
	scriptsChanged()
	if told != 1 {
		t.Error("the same fonts were applied again")
	}
	fake.key = "thai,arabic"
	scriptsChanged()
	if Revision() == first {
		t.Error("another set of fonts has the revision of the first")
	}
}
