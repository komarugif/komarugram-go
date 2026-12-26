// SPDX-License-Identifier: Unlicense OR MIT

package web

import (
	"image"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall/js"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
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

// A window that asks for transparency lets show what is behind it, blurred
// when it asks so, and an opaque one nothing; the options may change while
// it is open.
func TestTransparentWindow(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("needs the browser test page")
	}
	next := func(w *app.Window) app.Config {
		t.Helper()
		for {
			switch e := w.Event().(type) {
			case app.ConfigEvent:
				return e.Config
			case app.DestroyEvent:
				t.Fatalf("closed: %v", e.Err)
			case app.FrameEvent:
				e.Frame(new(op.Ops))
			}
		}
	}
	open := func(opts ...app.Option) (*app.Window, js.Value) {
		w := new(app.Window)
		w.Option(append(opts, app.Size(360, 220))...)
		for {
			switch e := w.Event().(type) {
			case app.JSViewEvent:
				return w, e.Element.Get("parentElement")
			case app.FrameEvent:
				e.Frame(new(op.Ops))
			}
		}
	}
	shows := func(frame js.Value) (clear, blurred bool) {
		style := js.Global().Call("getComputedStyle", frame)
		return style.Get("backgroundColor").String() == "rgba(0, 0, 0, 0)", style.Get("backdropFilter").String() != "none"
	}
	main, _ := open()
	defer main.Perform(system.ActionClose)
	w, frame := open(app.Transparent(true), app.BlurBehind(true))
	defer w.Perform(system.ActionClose)
	for _, c := range []struct{ transparent, blur bool }{{true, true}, {true, false}, {false, true}, {false, false}, {true, true}} {
		w.Option(app.Transparent(c.transparent), app.BlurBehind(c.blur))
		for cnf := next(w); cnf.Transparent != c.transparent || cnf.BlurBehind != c.blur; {
			cnf = next(w)
		}
		if clear, blurred := shows(frame); clear != c.transparent || blurred != (c.transparent && c.blur) {
			t.Errorf("asked for %+v: clear %v, blurred %v", c, clear, blurred)
		}
	}
}

// A window grows as it opens: what it is told meanwhile must not leave it
// with the size it is shown at, nor its clicks where they are not.
func TestOpeningWindowSize(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("needs the browser test page")
	}
	root := doc.Call("getElementById", "giowindow")
	ops := new(op.Ops)
	var size image.Point
	var pressed []f32.Point
	// frames handles the events of w until done, asked after each.
	frames := func(w *app.Window, done func(js.Value) bool) {
		t.Helper()
		var view js.Value
		for {
			switch e := w.Event().(type) {
			case app.JSViewEvent:
				view = e.Element
			case app.DestroyEvent:
				t.Fatalf("closed: %v", e.Err)
			case app.FrameEvent:
				size = e.Size
				gtx := app.NewContext(ops, e)
				event.Op(gtx.Ops, w)
				for {
					ev, ok := gtx.Event(pointer.Filter{Target: w, Kinds: pointer.Press})
					if !ok {
						break
					}
					pressed = append(pressed, ev.(pointer.Event).Position)
				}
				gtx.Execute(op.InvalidateCmd{})
				e.Frame(gtx.Ops)
				if done(view) {
					return
				}
			}
		}
	}
	main := new(app.Window)
	frames(main, func(js.Value) bool { return true })
	defer main.Perform(system.ActionClose)
	root.Call("gioPreferences", false, true)
	defer root.Call("gioPreferences", false, false)

	w := new(app.Window)
	w.Option(app.Size(400, 200))
	defer w.Perform(system.ActionClose)
	var opening js.Value
	step := 0
	var laidOut image.Point
	frames(w, func(view js.Value) bool {
		frame := view.Get("parentElement")
		canvas := view.Call("querySelector", "canvas")
		switch {
		case !opening.Truthy():
			if a := frame.Call("getAnimations"); a.Length() > 0 {
				// Held at its start, where the window is the smallest.
				opening = a.Index(0)
				opening.Call("pause")
				opening.Set("currentTime", 0)
				laidOut = size
				view.Call("dispatchEvent", js.Global().Get("Event").New("giochange"))
				rect := canvas.Call("getBoundingClientRect")
				if shown := rect.Get("width").Float(); shown > 370 {
					t.Errorf("the window is shown %v wide: it does not grow", shown)
				}
				at := map[string]any{
					"button": 0, "buttons": 1, "bubbles": true,
					"clientX": rect.Get("left").Float() + rect.Get("width").Float()*3/4,
					"clientY": rect.Get("top").Float() + rect.Get("height").Float()/4,
				}
				canvas.Call("dispatchEvent", js.Global().Get("MouseEvent").New("mousedown", at))
			}
		default:
			step++
		}
		return step > 3
	})
	if size != laidOut {
		t.Errorf("the window is %v, laid out at %v", size, laidOut)
	}
	want := f32.Pt(float32(laidOut.X)*3/4, float32(laidOut.Y)/4)
	if len(pressed) != 1 || max(pressed[0].X-want.X, want.X-pressed[0].X, pressed[0].Y-want.Y, want.Y-pressed[0].Y) > 2 {
		t.Errorf("pressed at %v, want %v", pressed, want)
	}
}

// Run in test.html, after the tests that make the first window. Pasted text and files, files dropped, and shortcuts of
// another layout reach a window as on the desktop, and the browser is kept
// from its own at the keys the window takes, and at nothing else.
func TestPageInput(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("needs the browser test page")
	}
	w := new(app.Window)
	ops := new(op.Ops)
	tag := new(byte)
	var view js.Value
	var pasted []transfer.DataEvent
	var contents []string
	var drops []app.DropEvent
	// frames draws until done, asked after each frame.
	frames := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); ; {
			switch e := w.Event().(type) {
			case app.JSViewEvent:
				view = e.Element
			case app.DropEvent:
				drops = append(drops, e)
			case app.DestroyEvent:
				t.Fatalf("closed: %v", e.Err)
			case app.FrameEvent:
				gtx := app.NewContext(ops, e)
				event.Op(gtx.Ops, tag)
				if !gtx.Focused(tag) {
					gtx.Execute(key.FocusCmd{Tag: tag})
				}
				types := []string{clipboard.TypeURIList, clipboard.TypePNG, clipboard.TypeText}
				filters := []event.Filter{
					key.FocusFilter{Target: tag},
					key.Filter{Focus: tag, Name: "V", Required: key.ModShortcut},
					key.Filter{Focus: tag, Physical: "K", Required: key.ModShortcut},
				}
				for _, typ := range types {
					filters = append(filters, transfer.TargetFilter{Target: tag, Type: typ})
				}
				for {
					ev, ok := gtx.Event(filters...)
					if !ok {
						break
					}
					switch ev := ev.(type) {
					case key.Event:
						if ev.Name == "V" && ev.State == key.Press {
							gtx.Execute(clipboard.ReadCmd{Tag: tag, Types: types})
						}
					case transfer.DataEvent:
						r := ev.Open()
						b, err := io.ReadAll(r)
						r.Close()
						if err != nil {
							t.Fatal(err)
						}
						pasted, contents = append(pasted, ev), append(contents, string(b))
					}
				}
				gtx.Execute(op.InvalidateCmd{})
				e.Frame(gtx.Ops)
				if done() {
					return
				}
				if time.Now().After(end) {
					t.Fatalf("no %s", what)
				}
			}
		}
	}
	wait := func(n int) func() bool {
		return func() bool { n--; return n < 0 }
	}
	frames("window", wait(3))
	defer w.Perform(system.ActionClose)
	area, canvas := view.Call("querySelector", "textarea"), view.Call("querySelector", "canvas")

	// send dispatches an event, and tells whether the page took it.
	send := func(target js.Value, class, typ string, init map[string]any) bool {
		init["bubbles"], init["cancelable"] = true, true
		return !target.Call("dispatchEvent", js.Global().Get(class).New(typ, init)).Bool()
	}
	press := func(name, code string) bool {
		init := map[string]any{"key": name, "code": code}
		if key.ModShortcut == key.ModCommand {
			init["metaKey"] = true
		} else {
			init["ctrlKey"] = true
		}
		return send(area, "KeyboardEvent", "keydown", init)
	}
	transferOf := func(text string, names ...string) js.Value {
		data := js.Global().Get("DataTransfer").New()
		if text != "" {
			data.Call("setData", "text/plain", text)
		}
		for _, name := range names {
			file := js.Global().Get("File").New([]any{"in " + name}, name, map[string]any{"type": "text/plain"})
			data.Get("items").Call("add", file)
		}
		return data
	}
	paste := func(data js.Value) {
		t.Helper()
		// Firefox makes no ClipboardEvent with data given to it.
		e := js.Global().Get("Event").New("paste", map[string]any{"bubbles": true, "cancelable": true})
		e.Set("clipboardData", data)
		if area.Call("dispatchEvent", e).Bool() {
			t.Error("the browser pastes too")
		}
	}
	// one waits for one answer, and that no other follows.
	one := func(what, typ string) string {
		t.Helper()
		frames(what, func() bool { return len(pasted) > 0 })
		frames("frames", wait(5))
		if len(pasted) != 1 || pasted[0].Type != typ {
			t.Fatalf("%s: %d answers, the first of type %q", what, len(pasted), pasted[0].Type)
		}
		content := contents[0]
		pasted, contents = nil, nil
		return content
	}
	check := func(what string, paths []string, names ...string) {
		t.Helper()
		if len(paths) != len(names) {
			t.Fatalf("%s: %q", what, paths)
		}
		for i, path := range paths {
			b, err := os.ReadFile(path)
			if err != nil || filepath.Base(path) != names[i] || string(b) != "in "+names[i] {
				t.Errorf("%s: %s holds %q, %v", what, path, b, err)
			}
			os.RemoveAll(filepath.Dir(path))
		}
	}

	if press("м", "KeyV") {
		t.Error("the paste key was kept from the browser, which then pastes nothing")
	}
	paste(transferOf("привет"))
	if got := one("text pasted in the Russian layout", clipboard.TypeText); got != "привет" {
		t.Errorf("pasted %q", got)
	}
	paste(transferOf("menu"))
	if got := one("text pasted from a menu", clipboard.TypeText); got != "menu" {
		t.Errorf("pasted %q", got)
	}
	press("v", "KeyV")
	paste(transferOf("", "a b.txt", "ф.txt"))
	var paths []string
	for _, line := range strings.Fields(one("files pasted", clipboard.TypeURIList)) {
		u, err := url.Parse(line)
		if err != nil {
			t.Fatal(err)
		}
		paths = append(paths, u.Path)
	}
	check("pasted", paths, "a b.txt", "ф.txt")

	if !press("л", "KeyK") {
		t.Error("the browser is given a key of the window")
	}
	if press("r", "KeyR") {
		t.Error("the browser is not given its own key")
	}

	rect := canvas.Call("getBoundingClientRect")
	drag := map[string]any{
		"dataTransfer": transferOf("", "drop.txt"),
		"clientX":      rect.Get("left").Float() + 20, "clientY": rect.Get("top").Float() + 20,
	}
	if !send(canvas, "DragEvent", "dragover", drag) || !send(canvas, "DragEvent", "drop", drag) {
		t.Error("the browser takes the files dropped on the window")
	}
	frames("drop", func() bool { return len(drops) > 0 && drops[len(drops)-1].Kind == app.Drop })
	if drops[0].Kind != app.DropEnter || len(drops[0].Types) != 1 {
		t.Errorf("a drag began with %+v", drops[0])
	}
	check("dropped", drops[len(drops)-1].Paths, "drop.txt")
	if !send(doc.Get("body"), "DragEvent", "drop", map[string]any{"dataTransfer": transferOf("", "out.txt")}) {
		t.Error("a file dropped beside the windows leaves the page")
	}
}
