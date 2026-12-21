// SPDX-License-Identifier: Unlicense OR MIT

package web

import (
	"syscall/js"
	"testing"

	"gioui.org/app"
	"gioui.org/io/system"
	"gioui.org/op"
)

// Run in test.html. Exercise the real Go driver and host together, including
// the two different ways of closing a window.
func TestBrowserWindows(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("needs the browser test page")
	}
	root := doc.Call("getElementById", "giowindow")
	open := func(title string) (*app.Window, js.Value) {
		t.Helper()
		w := new(app.Window)
		w.Option(app.Title(title), app.Size(360, 220))
		for {
			switch e := w.Event().(type) {
			case app.JSViewEvent:
				return w, e.Element
			case app.DestroyEvent:
				t.Fatalf("opening %s: %v", title, e.Err)
			case app.FrameEvent:
				e.Frame(new(op.Ops))
			}
		}
	}
	closed := func(w *app.Window, view js.Value) {
		t.Helper()
		invalid := false
		for {
			switch e := w.Event().(type) {
			case app.JSViewEvent:
				invalid = !e.Valid()
			case app.DestroyEvent:
				if e.Err != nil || !invalid || view.Get("isConnected").Bool() {
					t.Fatalf("closing window: invalid view %v, error %v", invalid, e.Err)
				}
				return
			case app.FrameEvent:
				e.Frame(new(op.Ops))
			}
		}
	}

	main, base := open("Main")
	first, a := open("First")
	second, b := open("Second")
	if !base.Get("gioPrimary").Bool() || doc.Get("title").String() != "Main" {
		t.Fatal("child replaced the main window")
	}
	main.Perform(system.ActionMinimize)
	if base.Get("gioMode").String() != "windowed" {
		t.Fatal("the main window was minimized")
	}
	frame := a.Get("parentElement")
	first.Perform(system.ActionRaise)
	if !frame.Get("classList").Call("contains", "active").Bool() {
		t.Fatal("raise did not activate first child")
	}
	// Even the inside half of a resize handle must receive pointer events
	// when a canvas and another child are underneath it.
	for _, edge := range []string{"n", "s", "e", "w", "nw", "ne", "sw", "se"} {
		handle := frame.Call("querySelector", ".gio-edge."+edge)
		r := handle.Call("getBoundingClientRect")
		x := r.Get("left").Float() + r.Get("width").Float()/2
		y := r.Get("top").Float() + r.Get("height").Float()/2
		if x >= 0 && y >= 0 && x < root.Get("clientWidth").Float() && y < root.Get("clientHeight").Float() &&
			!doc.Call("elementFromPoint", x, y).Equal(handle) {
			t.Errorf("resize handle %s is obscured", edge)
		}
	}
	first.Perform(system.ActionMaximize)
	if a.Get("clientWidth").Int() != root.Get("clientWidth").Int() {
		t.Fatal("maximized child does not fill the page")
	}
	frame.Call("querySelector", ".gio-fold").Call("click")
	if a.Get("clientHeight").Int() != 0 || frame.Get("clientHeight").Int() == 0 {
		t.Fatal("folded window should show only the title bar")
	}
	frame.Call("querySelector", ".gio-fold").Call("click")
	if a.Get("gioMode").String() != "maximized" {
		t.Fatal("lost maximized state on restore")
	}
	first.Perform(system.ActionUnmaximize | system.ActionCenter)
	first.Option(app.Title("Renamed"))
	if frame.Call("querySelector", ".gio-caption").Get("textContent").String() != "Renamed" {
		t.Fatal("title not updated")
	}
	frame.Call("querySelector", ".gio-close").Call("click")
	closed(first, a)
	second.Perform(system.ActionClose)
	closed(second, b)
	if root.Call("querySelectorAll", "canvas").Length() != 1 || root.Call("querySelectorAll", "textarea").Length() != 1 {
		t.Fatal("child controls leaked or main window removed")
	}
	main.Perform(system.ActionClose)
	closed(main, base)
}
