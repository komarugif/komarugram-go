// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
)

// The player's overflow button lets go of its hover and focus once its
// menu opens over it, as the app's other menu buttons do: the pointer is
// over the menu's dimming now.
func TestMusicMenuButtonLetsGoOnOpen(t *testing.T) {
	p, _, find := audioHarnessPage(t)
	m := find("demo/music")
	p.chat = m.Key.ChatID
	p.audio.toggle(p, m, 0.5)
	waitAudio(t, "song did not start", func() bool { return p.audio.state(m).playing })
	p.audio.pause()
	w := &musicWindow{w: &appwindow.Window{}, player: p.audio, l: localization.For("ru"), media: p.media, source: p.source, ownerChanged: func() {}}
	defer w.images.Release()
	var router input.Router
	gtx := layout.Context{Source: router.Source(), Now: time.Unix(100, 0), Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	theme := testTheme(gtx, schemes.SchemeBaselineDark())
	frame := func() {
		settleBubble()
		gtx.Ops.Reset()
		gtx.Constraints = layout.Exact(image.Pt(420, 820))
		gtx.Now = gtx.Now.Add(frameStep)
		wdk.InitMaterialThemeInContext(gtx, theme)
		w.Update(gtx)
		w.Layout(gtx)
		router.Frame(gtx.Ops)
	}
	frame()
	at := hoverLabel(t, &router, w.l.T("player.menu"))
	frame()
	if !w.menu.more.click.Hovered() {
		t.Fatal("the pointer over the overflow button does not hover it")
	}
	// Focused from the keyboard before, as Tab leaves it.
	gtx.Execute(key.FocusCmd{Tag: &w.menu.more.click})
	frame()
	if !gtx.Focused(&w.menu.more.click) {
		t.Fatal("the overflow button did not take the focus")
	}
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	frame()
	router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	for range 3 {
		frame()
	}
	if w.menu.page != "more" {
		t.Fatalf("a click on the overflow button opened %q", w.menu.page)
	}
	if w.menu.more.click.Hovered() || gtx.Focused(&w.menu.more.click) {
		t.Fatalf("under its open menu the overflow button keeps hover %v, focus %v", w.menu.more.click.Hovered(), gtx.Focused(&w.menu.more.click))
	}
}
