// SPDX-License-Identifier: Unlicense OR MIT

package keynav

import (
	"image"
	"testing"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/unit"
	"gioui.org/widget"
)

// window is a window of 200 by 200 whose content a test draws.
type window struct {
	t       *testing.T
	nav     Nav
	router  input.Router
	ops     op.Ops
	content func(gtx layout.Context)
}

func (w *window) frame() {
	w.ops.Reset()
	gtx := layout.Context{Ops: &w.ops, Source: w.router.Source(), Constraints: layout.Exact(image.Pt(200, 200)),
		Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
	Layout(gtx, &w.nav, w.content)
	w.router.Frame(&w.ops)
	w.router.WakeupTime() // asked after each frame, as the window does
}

func (w *window) frames(n int) {
	for range n {
		w.frame()
	}
}

// key presses a key and lets it go, and draws what it does.
func (w *window) key(name key.Name) {
	w.router.Queue(key.Event{Name: name, State: key.Press})
	w.frame()
	w.router.Queue(key.Event{Name: name, State: key.Release})
	w.frames(3)
}

// tab does what a window does on Tab that nobody took.
func (w *window) tab(dir key.FocusDirection) {
	mods := key.Modifiers(0)
	if dir == key.FocusBackward {
		mods = key.ModShift
	}
	w.router.Queue(input.SystemEvent{Event: key.Event{Name: key.NameTab, Modifiers: mods, State: key.Press}})
	if _, handled := w.router.WakeupTime(); !handled {
		w.router.MoveFocus(dir)
		w.router.RevealFocus(image.Rect(0, 0, 200, 200))
	}
	w.frames(3)
}

func (w *window) focused(tag event.Tag) bool { return w.router.Source().Focused(tag) }

func (w *window) wants(what string, tag event.Tag) {
	w.t.Helper()
	if !w.focused(tag) {
		w.t.Fatalf("%s: the focus is elsewhere", what)
	}
}

func button(gtx layout.Context, c *widget.Clickable, r image.Rectangle) bool {
	defer op.Offset(r.Min).Push(gtx.Ops).Pop()
	on := Add(gtx, c, r.Size(), false)
	c.Layout(gtx, func(layout.Context) layout.Dimensions { return layout.Dimensions{Size: r.Size()} })
	return on
}

// The arrows go over the rows of a list, which scrolls for them, past an
// element that takes no focus, and Enter clicks the row.
func TestArrowsOverAList(t *testing.T) {
	const rows, heading = 30, 12
	var clicks [rows]widget.Clickable
	list := layout.List{Axis: layout.Vertical}
	clicked := -1
	w := &window{t: t}
	w.content = func(gtx layout.Context) {
		for i := range clicks {
			if clicks[i].Clicked(gtx) {
				clicked = i
			}
		}
		PlainList(gtx, &list, rows, func(gtx layout.Context, i int) layout.Dimensions {
			if i == heading {
				return layout.Dimensions{Size: image.Pt(200, 90)}
			}
			button(gtx, &clicks[i], image.Rect(0, 0, 200, 30))
			return layout.Dimensions{Size: image.Pt(200, 30)}
		})
	}
	w.frames(2)
	w.key(key.NameDownArrow)
	w.wants("the first arrow", &clicks[0])
	for i := 1; i < rows; i++ {
		w.key(key.NameDownArrow)
		if i == heading {
			w.wants("the heading", &clicks[heading+1])
			i++
			continue
		}
		w.wants("down", &clicks[i])
		if at := list.Position; at.First > i || at.First+at.Count <= i {
			t.Fatalf("row %d has the focus, and the list shows %d from %d", i, at.Count, at.First)
		}
	}
	w.key(key.NameDownArrow)
	w.wants("down at the end", &clicks[rows-1])
	w.key(key.NameReturn)
	if clicked != rows-1 {
		t.Fatalf("Enter clicked %d", clicked)
	}
	w.key(key.NameUpArrow)
	w.wants("up", &clicks[rows-2])
	w.key(key.NameHome)
	w.wants("Home", &clicks[0])
	// Keys faster than frames, as of a key held down: none is lost.
	for range 3 {
		w.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press})
		w.frame()
	}
	w.router.Queue(key.Event{Name: key.NameDownArrow, State: key.Press}, key.Event{Name: key.NameDownArrow, State: key.Press})
	w.frames(4)
	w.wants("five times down", &clicks[5])
	w.key(key.NameHome)
	w.key(key.NamePageDown)
	if w.focused(&clicks[0]) || w.focused(&clicks[1]) || w.focused(&clicks[2]) {
		t.Fatal("PageDown went no further than a few rows")
	}
	w.key(key.NameEnd)
	w.wants("End", &clicks[rows-1])
	for i := rows - 2; i >= 0; i-- {
		w.key(key.NameUpArrow)
		if i == heading {
			i--
		}
		w.wants("up", &clicks[i])
	}
	// Escape and the pointer let go of the focus.
	w.key(key.NameEscape)
	if !w.focused(nil) {
		t.Fatal("Escape kept the focus")
	}
	w.key(key.NameDownArrow)
	w.router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(100, 100)})
	w.frames(2)
	if !w.focused(nil) {
		t.Fatal("a press of the pointer kept the focus")
	}
}

// Tab leaves a list of one stop, and comes to the row of what is open.
func TestOneStop(t *testing.T) {
	var before, after widget.Clickable
	var clicks [30]widget.Clickable
	list := layout.List{Axis: layout.Vertical}
	w := &window{t: t}
	w.content = func(gtx layout.Context) {
		button(gtx, &before, image.Rect(0, 0, 200, 20))
		in := gtx
		in.Constraints = layout.Exact(image.Pt(200, 150))
		stack := op.Offset(image.Pt(0, 20)).Push(gtx.Ops)
		List(in, &list, layout.Vertical, plainScroller{&list, len(clicks)}, true, func(gtx layout.Context) layout.Dimensions {
			return list.Layout(gtx, len(clicks), func(gtx layout.Context, i int) layout.Dimensions {
				Add(gtx, &clicks[i], image.Pt(200, 30), i == 2)
				return clicks[i].Layout(gtx, func(layout.Context) layout.Dimensions { return layout.Dimensions{Size: image.Pt(200, 30)} })
			})
		})
		stack.Pop()
		button(gtx, &after, image.Rect(0, 170, 200, 200))
	}
	w.frames(2)
	w.tab(key.FocusForward)
	w.wants("Tab", &before)
	w.tab(key.FocusForward)
	w.wants("Tab into the list", &clicks[2])
	w.key(key.NameDownArrow)
	w.wants("down", &clicks[3])
	w.tab(key.FocusForward)
	w.wants("Tab out of the list", &after)
	w.tab(key.FocusBackward)
	w.wants("Shift+Tab into the list", &clicks[2])
	w.tab(key.FocusBackward)
	w.wants("Shift+Tab out of the list", &before)
}

// Left and right go along a row of tabs, down to what is under it.
func TestSideways(t *testing.T) {
	var tabs [3]widget.Clickable
	var under, inner widget.Clickable
	w := &window{t: t}
	w.content = func(gtx layout.Context) {
		for i := range tabs {
			button(gtx, &tabs[i], image.Rect(60*i, 0, 60*i+50, 30))
		}
		button(gtx, &under, image.Rect(0, 40, 200, 80))
		button(gtx, &inner, image.Rect(10, 55, 30, 75))
	}
	w.frames(2)
	w.router.Source().Execute(key.FocusCmd{Tag: &tabs[0]})
	w.frames(2)
	w.key(key.NameRightArrow)
	w.wants("right", &tabs[1])
	w.key(key.NameRightArrow)
	w.key(key.NameRightArrow)
	w.wants("right at the end", &tabs[2])
	w.key(key.NameDownArrow)
	w.wants("down", &under)
	w.key(key.NameUpArrow)
	w.wants("up", &tabs[1])
}

// The arrows move a cursor over what a field finds, which keeps the
// keyboard: typing goes on, and Enter opens the row under the cursor.
func TestKeysOfAField(t *testing.T) {
	var clicks [20]widget.Clickable
	var field widget.Editor
	field.SingleLine, field.Submit = true, true
	list := layout.List{Axis: layout.Vertical}
	var keys Keys
	clicked, first, marked := -1, false, -1
	w := &window{t: t}
	w.content = func(gtx layout.Context) {
		submitted := false
		for {
			ev, ok := field.Update(gtx)
			if !ok {
				break
			}
			_, enter := ev.(widget.SubmitEvent)
			submitted = submitted || enter
		}
		first = keys.Entered(submitted) || first
		for i := range clicks {
			if clicks[i].Clicked(gtx) {
				clicked = i
			}
		}
		event.Op(gtx.Ops, &field)
		marked = -1
		keys.Field(gtx, &field, func(gtx layout.Context) layout.Dimensions {
			return PlainList(gtx, &list, len(clicks), func(gtx layout.Context, i int) layout.Dimensions {
				if button(gtx, &clicks[i], image.Rect(0, 0, 200, 40)) {
					marked = i
				}
				return layout.Dimensions{Size: image.Pt(200, 40)}
			})
		})
	}
	w.frames(2)
	w.router.Source().Execute(key.FocusCmd{Tag: &field})
	w.frames(2)
	w.key(key.NameReturn)
	if !first || clicked != -1 {
		t.Fatal("Enter with no cursor was not the field's")
	}
	for range 10 {
		w.key(key.NameDownArrow)
	}
	w.wants("the arrows", &field)
	if marked != 9 {
		t.Fatalf("ten times down marks row %d", marked)
	}
	if at := list.Position; at.First+at.Count <= 9 {
		t.Fatal("the row under the cursor is out of view")
	}
	w.key(key.NameReturn)
	if clicked != 9 {
		t.Fatalf("Enter opened %d", clicked)
	}
	w.router.Queue(key.EditEvent{Text: "a"})
	w.frames(3)
	if field.Text() != "a" || marked != -1 {
		t.Fatalf("typed %q with row %d marked", field.Text(), marked)
	}
}

// An open menu has the keyboard: the arrows and Tab go round its items,
// Enter clicks one, and an item that opens a menu beside takes the cursor
// there and back.
func TestKeysOfAMenu(t *testing.T) {
	var under, a, b, c, d widget.Clickable
	var menu, beside Keys
	open, nested := false, false
	var clicked *widget.Clickable
	menu.Nested = func(k *widget.Clickable) bool { return k == &b }
	beside.Back = func() bool { was := nested; nested = false; return was }
	w := &window{t: t}
	w.content = func(gtx layout.Context) {
		for _, k := range []*widget.Clickable{&a, &b, &c, &d} {
			if k.Clicked(gtx) {
				clicked = k
				nested = nested || k == &b
			}
		}
		button(gtx, &under, image.Rect(0, 100, 200, 130))
		if !open {
			return
		}
		menu.Menu(gtx, nil, func(gtx layout.Context) layout.Dimensions {
			button(gtx, &a, image.Rect(0, 0, 90, 30))
			button(gtx, &b, image.Rect(0, 30, 90, 60))
			return layout.Dimensions{}
		})
		if nested {
			beside.Menu(gtx, &menu, func(gtx layout.Context) layout.Dimensions {
				button(gtx, &c, image.Rect(100, 0, 190, 30))
				button(gtx, &d, image.Rect(100, 30, 190, 60))
				return layout.Dimensions{}
			})
		}
	}
	w.frames(2)
	open = true
	w.frames(3)
	w.wants("an open menu", &menu)
	w.key(key.NameReturn)
	if clicked != nil {
		t.Fatal("Enter clicked an item no key chose")
	}
	w.key(key.NameDownArrow)
	if !menu.On(&a) {
		t.Fatal("down did not come to the first item")
	}
	w.key(key.NameUpArrow)
	if !menu.On(&b) {
		t.Fatal("up did not come round to the last item")
	}
	w.tab(key.FocusForward)
	w.wants("Tab in a menu", &menu)
	if !menu.On(&a) {
		t.Fatal("Tab did not come round to the first item")
	}
	w.key(key.NameSpace)
	if clicked != &a {
		t.Fatal("Space did not click the item")
	}
	w.key(key.NameDownArrow)
	w.key(key.NameRightArrow)
	w.frames(2)
	if !nested || !beside.On(&c) {
		t.Fatal("right did not open the menu beside at its first item")
	}
	w.key(key.NameDownArrow)
	w.key(key.NameReturn)
	if clicked != &d {
		t.Fatal("Enter did not click the item of the menu beside")
	}
	w.key(key.NameLeftArrow)
	if nested || !menu.On(&b) {
		t.Fatal("left did not go back to the item of the menu")
	}
}

// What holds the keyboard for a menu takes no presses: those beside the menu
// are for what lies there, as the area that closes the menu.
func TestKeysOfAMenuPassPresses(t *testing.T) {
	var around byte
	var item widget.Clickable
	var menu Keys
	pressed, open := 0, false
	w := &window{t: t}
	w.content = func(gtx layout.Context) {
		for {
			if _, ok := gtx.Event(pointer.Filter{Target: &around, Kinds: pointer.Press}); !ok {
				break
			}
			pressed++
		}
		area := clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops)
		event.Op(gtx.Ops, &around)
		area.Pop()
		if !open {
			return
		}
		defer op.Offset(image.Pt(20, 20)).Push(gtx.Ops).Pop()
		gtx.Constraints = layout.Exact(image.Pt(90, 60))
		menu.Menu(gtx, nil, func(gtx layout.Context) layout.Dimensions {
			button(gtx, &item, image.Rect(0, 0, 90, 30))
			return layout.Dimensions{Size: gtx.Constraints.Max}
		})
	}
	w.frames(2)
	open = true
	w.frames(3)
	w.wants("an open menu", &menu)
	for i, at := range []f32.Point{{X: 150, Y: 150}, {X: 5, Y: 5}} {
		w.router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		w.frame()
		if pressed != i+1 {
			t.Fatalf("a press at %v did not come to what lies beside the menu", at)
		}
	}
}

// Enter in a dialog is a click on its main button, unless it was held since
// before the dialog, and what Tab comes to has its own.
func TestDialogEnter(t *testing.T) {
	var cancel, confirm, beside widget.Clickable
	var holder struct{ _ byte }
	var canceled, confirmed int
	enabled := true
	w := &window{t: t}
	w.content = func(gtx layout.Context) {
		if cancel.Clicked(gtx) {
			canceled++
		}
		if confirm.Clicked(gtx) {
			confirmed++
		}
		drain(gtx.Source, key.FocusFilter{Target: &holder})
		event.Op(gtx.Ops, &holder)
		button(gtx, &beside, image.Rect(0, 0, 200, 30))
		Dialog{Holder: &holder, Main: []*widget.Clickable{&confirm}}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			button(gtx, &cancel, image.Rect(0, 100, 90, 130))
			buttons := gtx
			if !enabled {
				buttons = gtx.Disabled()
			}
			button(buttons, &confirm, image.Rect(100, 100, 190, 130))
			return layout.Dimensions{}
		})
	}
	w.frame()
	w.router.Source().Execute(key.FocusCmd{Tag: &holder})
	w.frames(2)
	// Enter held down since it opened the dialog.
	for range 5 {
		w.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
		w.frame()
	}
	w.router.Queue(key.Event{Name: key.NameReturn, State: key.Release})
	w.frames(3)
	if confirmed != 0 {
		t.Fatal("Enter held since before the dialog confirmed it")
	}
	w.key(key.NameReturn)
	if confirmed != 1 || canceled != 0 {
		t.Fatalf("Enter confirmed %d times, canceled %d", confirmed, canceled)
	}
	enabled = false
	w.key(key.NameReturn)
	if confirmed != 1 {
		t.Fatal("Enter clicked a button that is disabled")
	}
	enabled = true
	w.frame()
	w.tab(key.FocusForward)
	w.wants("Tab", &cancel)
	w.key(key.NameReturn)
	if canceled != 1 || confirmed != 1 {
		t.Fatalf("Enter on Cancel canceled %d times, confirmed %d", canceled, confirmed)
	}
	w.tab(key.FocusForward)
	w.wants("Tab", &confirm)
	w.tab(key.FocusForward)
	w.wants("Tab round the dialog", &cancel)
	w.tab(key.FocusBackward)
	w.wants("Shift+Tab round the dialog", &confirm)
	w.key(key.NameLeftArrow)
	w.wants("left", &cancel)
	w.key(key.NameUpArrow)
	w.wants("up in the dialog", &cancel)
}
