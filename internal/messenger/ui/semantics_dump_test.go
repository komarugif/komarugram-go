// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/input"
)

// TestDumpSemantics saves the semantic trees of the window's screens as
// text, for looking at them, as the render tests save pictures:
//
//	SEMANTICS_DIR=/tmp/semantics go test ./internal/messenger/ui -run DumpSemantics
//
// Each screen gets <name>.tree.txt, the tree a reader is given, and
// <name>.unnamed.txt, what takes clicks there but tells no class or name
// (semanticTree.unnamed): the list to work from when the semantics of a
// screen are looked over.
func TestDumpSemantics(t *testing.T) {
	dir := os.Getenv("SEMANTICS_DIR")
	if dir == "" {
		t.Skip("set SEMANTICS_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newWalletApp(t, image.Pt(1100, 900))
	a := h.app
	var router input.Router
	draw := func() {
		gtx := h.context()
		gtx.Source = router.Source()
		a.window.Motion.Frame(gtx)
		a.Update(gtx)
		a.Layout(gtx)
		router.Frame(gtx.Ops)
	}
	save := func(name string) {
		t.Helper()
		// What moves comes to rest, what loads comes in.
		for range 30 {
			h.now = h.now.Add(frameStep)
			draw()
		}
		h.now = h.now.Add(time.Second)
		draw()
		tree := semanticsOf(&router)
		for file, text := range map[string]string{name + ".tree.txt": tree.String(), name + ".unnamed.txt": tree.unnamed()} {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, s := range []struct {
		name string
		sec  section
	}{
		{"chats", folderSection(0, false)}, {"archive", folderSection(0, true)},
		{"money", section{kind: sectionMoney}}, {"gift-market", section{kind: sectionMarket}}, {"downloads", section{kind: sectionDownloads}},
		{"news", section{kind: sectionNews}}, {"search", section{kind: sectionSearch}},
		{"saved", section{kind: sectionSaved}}, {"profile", section{kind: sectionProfile}},
	} {
		a.openSection(h.context(), s.sec)
		save(s.name)
	}
	a.openSection(h.context(), folderSection(0, false))
	for _, chat := range []int64{2, 5} {
		a.open(chatPick{ID: chat})
		save(fmt.Sprintf("chat-%d", chat))
	}
	a.history.composer.draft(5).editor.SetText("@")
	save("inline-recent")
	a.history.composer.draft(5).editor.SetText("@demo_bot q")
	waitFor(t, "inline answers", draw, func() bool { return len(a.history.composer.inline.rows) > 0 })
	save("inline")
	a.history.composer.draft(5).editor.SetText("@gallery_bot q")
	waitFor(t, "inline gallery", draw, func() bool { return a.history.composer.inline.gallery })
	save("inline-gallery")
	a.history.composer.draft(5).editor.SetText("@weather_bot app")
	waitFor(t, "inline switch", draw, func() bool { return a.history.composer.inline.switchTo != nil })
	save("inline-switch")
	a.openSection(h.context(), section{kind: sectionSettings})
	save("settings")
	h.size.Y = 6000
	titles := settingsTitles(a.catalog())
	for s := settingsAppearance; s <= settingsFolders; s++ {
		if _, ok := titles[s]; !ok {
			continue
		}
		a.settings.show(s)
		save(fmt.Sprintf("settings-%02d", int(s)))
	}
}
