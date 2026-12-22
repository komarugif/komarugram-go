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

// TestPageFrameEffects drives the same host interface the messenger calls.
func TestPageFrameEffects(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("needs the browser test page")
	}
	root := doc.Call("getElementById", "giowindow")
	primary := root.Call("gioCreateWindow")
	defer primary.Call("gioDispose")
	defer root.Call("gioPreferences", false, false)
	opacity := func(el js.Value) string {
		return js.Global().Call("getComputedStyle", el).Get("opacity").String()
	}
	child := func(initial string) (js.Value, js.Value) {
		view := root.Call("gioCreateWindow")
		view.Call("gioConfigure", map[string]any{
			"title": "Child", "width": 320, "height": 160, "mode": "windowed",
			"minWidth": 0, "minHeight": 0,
		})
		// Check before the first requestAnimationFrame. Counting animations
		// after it missed a fully opaque frame before the fade started.
		if got := opacity(view.Get("parentElement")); got != initial {
			t.Errorf("initial opacity %s, want %s", got, initial)
		}
		ready := make(chan struct{})
		frame := js.FuncOf(func(js.Value, []js.Value) any { close(ready); return nil })
		defer frame.Release()
		js.Global().Call("requestAnimationFrame", frame)
		<-ready
		return view, view.Get("parentElement")
	}
	root.Call("gioPreferences", true, true)
	view, frame := child("0")
	if frame.Call("getAnimations").Length() != 1 || primary.Get("parentElement").Call("getAnimations").Length() != 0 {
		t.Fatal("only the child should animate on entry")
	}
	color := func() string {
		return js.Global().Call("getComputedStyle", frame).Get("backgroundColor").String()
	}
	frame.Call("getAnimations").Index(0).Call("finish")
	if opacity(frame) != "1" {
		t.Fatal("child did not become opaque after entry")
	}
	dark := color()
	root.Call("gioPreferences", false, true)
	if color() == dark {
		t.Fatal("open title bar did not follow theme change")
	}
	view.Call("gioDispose")
	copy := root.Call("querySelector", ".gio-leaving")
	if !copy.Truthy() || !copy.Get("inert").Bool() || copy.Call("getAnimations").Length() != 1 {
		t.Fatal("missing inert closing animation")
	}
	root.Call("gioPreferences", false, false)
	if copy.Get("isConnected").Bool() {
		t.Fatal("disabling animations should stop an active exit")
	}
	view, frame = child("1")
	if frame.Call("getAnimations").Length() != 0 {
		t.Fatal("unexpected opening animation")
	}
	view.Call("gioDispose")
	if root.Call("querySelector", ".gio-frame").Truthy() {
		t.Fatal("closing should be immediate")
	}
}
