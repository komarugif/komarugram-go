// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"syscall/js"
	"testing"

	"gio-mw/exp/appearance"
	"gio-mw/exp/powersave"
	"gio-mw/wdk"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/motion"
)

func TestPageWindowPreferences(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("needs the browser test page")
	}
	root := doc.Call("getElementById", "giowindow")
	old := root.Get("gioPreferences")
	var calls int
	var dark, animate bool
	receive := js.FuncOf(func(_ js.Value, args []js.Value) any {
		calls++
		dark, animate = args[0].Bool(), args[1].Bool()
		return nil
	})
	defer receive.Release()
	root.Set("gioPreferences", receive)
	defer root.Set("gioPreferences", old)
	a := &App{preferences: preferences.Memory(), window: &appwindow.Window{
		Appearance: appearance.Fixed(appearance.Dark), Motion: motion.Unwatched(),
	}}
	for i, tc := range []struct {
		theme         preferences.Theme
		mode          powersave.Mode
		disabled      wdk.AnimationKind
		dark, animate bool
	}{
		{preferences.ThemeAuto, powersave.ModeOn, 0, true, true},
		{preferences.ThemeLight, powersave.ModeOn, wdk.AnimationDialog, false, false},
		{preferences.ThemeDark, powersave.ModeOff, 0, true, false},
		{preferences.ThemeDark, powersave.ModeOn, wdk.AnimationMenu, true, true},
	} {
		if err := a.preferences.SetTheme(tc.theme); err != nil {
			t.Fatal(err)
		}
		a.window.Motion.ApplyPreferences(tc.mode, 20, tc.disabled)
		a.syncPageWindows(a.dark())
		a.syncPageWindows(a.dark())
		if calls != i+1 || dark != tc.dark || animate != tc.animate {
			t.Fatalf("case %d: calls %d, dark %v, animate %v", i, calls, dark, animate)
		}
	}
}
