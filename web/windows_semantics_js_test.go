// SPDX-License-Identifier: Unlicense OR MIT

package web

import (
	"image"
	"syscall/js"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/io/semantic"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/widget"
)

// Run in test.html. A reader turns its support on, finds a button of the
// canvas in the page, with its state, and presses it.
func TestPageSemantics(t *testing.T) {
	doc := js.Global().Get("document")
	if !doc.Truthy() {
		t.Skip("needs the browser test page")
	}
	root := doc.Call("getElementById", "giowindow")
	toggle := doc.Call("querySelector", ".gio-reader")
	w := new(app.Window)
	defer w.Perform(system.ActionClose)
	var button widget.Clickable
	muted := false
	ops := new(op.Ops)
	find := func(selector string) js.Value { return root.Call("querySelector", ".gio-semantics "+selector) }
	// until draws frames until done.
	until := func(what string, done func() bool) {
		t.Helper()
		for end := time.Now().Add(10 * time.Second); !done(); {
			if time.Now().After(end) {
				t.Fatalf("no %s", what)
			}
			e, ok := w.Event().(app.FrameEvent)
			if !ok {
				continue
			}
			gtx := app.NewContext(ops, e)
			event.Op(gtx.Ops, w)
			for button.Clicked(gtx) {
				muted = !muted
			}
			gtx.Constraints = layout.Exact(image.Pt(100, 40))
			button.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				semantic.Switch.Add(gtx.Ops)
				semantic.LabelOp("Mute").Add(gtx.Ops)
				semantic.SelectedOp(muted).Add(gtx.Ops)
				return layout.Dimensions{Size: gtx.Constraints.Max}
			})
			gtx.Execute(op.InvalidateCmd{})
			e.Frame(gtx.Ops)
		}
	}
	until("canvas", func() bool { return root.Call("querySelector", "canvas").Truthy() })
	if find("*").Truthy() {
		t.Fatal("elements for a reader nobody asked for")
	}
	toggle.Call("click")
	off := false
	defer func() {
		if !off {
			toggle.Call("click")
		}
		js.Global().Get("localStorage").Call("removeItem", "komarugram-reader")
	}()
	until("switch", func() bool { return find("[role=switch]").Truthy() })
	el := find("[role=switch]")
	if name := el.Get("textContent").String(); name != "Mute" {
		t.Errorf("the switch is called %q", name)
	}
	if on := el.Call("getAttribute", "aria-checked").String(); on != "false" {
		t.Errorf("the switch is on: %s", on)
	}
	if el.Get("offsetWidth").Int() == 0 {
		t.Error("the switch has no place")
	}
	el.Call("click")
	until("switch turned on", func() bool { return el.Call("getAttribute", "aria-checked").String() == "true" })
	if !muted || !el.Get("isConnected").Bool() {
		t.Error("the switch was not pressed, or is another element")
	}
	toggle.Call("click")
	off = true
	if find("*").Truthy() {
		t.Error("the elements stay when support is off")
	}
}
