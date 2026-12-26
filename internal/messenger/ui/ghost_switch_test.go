// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"

	"gio-mw/token"
	"gio-mw/wdk"

	"komarugram/internal/messenger/preferences"
)

// Ghost Mode is turned on and off from the sidebar, its More menu and the
// drawer, which show it and leave the section open. FOLDER_MENU_PNG_DIR saves
// them, with the pointer over the switch.
func TestGhostSwitch(t *testing.T) {
	for _, tc := range []struct {
		name string
		size image.Point
		// first moves the switch among the entries the sidebar has room for.
		first, dark, drawer bool
	}{
		{name: "more", size: image.Pt(1150, 850)},
		{name: "sidebar", size: image.Pt(1150, 850), first: true},
		{name: "sidebar-dark", size: image.Pt(1150, 850), first: true, dark: true},
		{name: "drawer", size: image.Pt(900, 600), drawer: true},
	} {
		renderingRun(t, tc.name, "FOLDER_MENU_PNG_DIR", func(t *testing.T) {
			f := newFolderMenuFixture(t, tc.name, tc.size)
			a := f.app
			if tc.drawer {
				// Above the folders: the window is too low for all of them.
				if err := a.preferences.SetMenus(preferences.Menus{menuSidebar: {Order: []string{"settings", "theme", "ghost"}}}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.first {
				if err := a.preferences.SetMenus(preferences.Menus{menuSidebar: {Order: []string{"folders", "ghost", "theme", "settings"}}}); err != nil {
					t.Fatal(err)
				}
			}
			if tc.dark {
				a.setThemeMode(themeDark)
			}
			f.frame()
			f.frame()
			l := a.catalog()
			section := a.section
			label := l.T("ghost.title")
			open := func() {}
			switch {
			case tc.first:
				label = l.T("nav.ghost")
			case tc.drawer:
				open = func() { a.drawer.open(a.overlay, a.layoutDrawer); f.frame(); f.frame() }
			default:
				open = func() { f.click(l.T("nav.more"), pointer.ButtonPrimary); f.frame(); f.frame() }
			}
			for _, on := range []bool{true, false} {
				open()
				f.capture(map[bool]string{true: "ghost-off", false: "ghost-on"}[on])
				hoverLabel(t, f.router, label)
				f.frame()
				f.frame()
				f.capture(map[bool]string{true: "ghost-off-hover", false: "ghost-on-hover"}[on])
				f.click(label, pointer.ButtonPrimary)
				f.frame()
				if got := a.visibility().Ghost.On; got != on {
					t.Fatalf("Ghost Mode is %t, want %t", got, on)
				}
				want := l.T(map[bool]string{true: "ghost.turned_on", false: "ghost.turned_off"}[on])
				if got := a.toast.Text(); got != want {
					t.Fatalf("toast %q, want %q", got, want)
				}
				if a.section != section {
					t.Fatalf("the switch opened %+v", a.section)
				}
				if tc.first {
					if got := semanticsOf(f.router).control(t, semantic.Button, label).Desc.Selected; got != on {
						t.Fatalf("the switch is told selected %t, want %t", got, on)
					}
				}
			}
		})
	}
}

// TestRenderGhostIcon saves the ghost off and on beside Material's icons, at
// the sizes of the menus and large:
//
//	GHOST_ICON_PNG=/tmp/ghost.png go test ./internal/messenger/ui -run RenderGhostIcon
func TestRenderGhostIcon(t *testing.T) { rendering(t, ghostIconRender) }

func ghostIconRender(t *testing.T) {
	path := os.Getenv("GHOST_ICON_PNG")
	if path == "" {
		t.Skip("set GHOST_ICON_PNG to a file name")
	}
	size := image.Pt(1100, 460)
	var ops op.Ops
	gtx := sharedContext(&ops, size)
	gtx.Now = time.Now()
	sc := scheme(gtx)
	fillRect(gtx, sc.SurfaceContainer, size)
	icons := []wdk.IconWidget{iconGhost, iconGhostOn, iconDark, iconSettings, iconSaved, iconNews}
	y := 10
	for _, px := range []int{24, 28, 35, 160} {
		for i, icon := range icons {
			col := sc.SurfaceVariant.OnColor
			if i == 1 {
				col = sc.Primary.Color
			}
			offset(gtx, image.Pt(10+i*180, y), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return icon(gtx, token.MatColor(col)) })
			})
		}
		y += px + 20
	}
	img, err := renderSnapshot(&ops, size)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
