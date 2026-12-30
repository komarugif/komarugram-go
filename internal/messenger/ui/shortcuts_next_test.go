// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/shortcuts"
)

// The settings keep keys and modifiers by names and bits of their own, which are
// Gio's.
func TestShortcutKeysAreGios(t *testing.T) {
	for own, gio := range map[shortcuts.Key]key.Name{
		shortcuts.LeftArrow: key.NameLeftArrow, shortcuts.RightArrow: key.NameRightArrow, shortcuts.UpArrow: key.NameUpArrow,
		shortcuts.DownArrow: key.NameDownArrow, shortcuts.Return: key.NameReturn, shortcuts.Enter: key.NameEnter,
		shortcuts.Escape: key.NameEscape, shortcuts.Home: key.NameHome, shortcuts.End: key.NameEnd,
		shortcuts.DeleteBackward: key.NameDeleteBackward, shortcuts.DeleteForward: key.NameDeleteForward,
		shortcuts.PageUp: key.NamePageUp, shortcuts.PageDown: key.NamePageDown, shortcuts.Tab: key.NameTab, shortcuts.Space: key.NameSpace,
		"F1": key.NameF1,
	} {
		if string(own) != string(gio) {
			t.Errorf("%q is %q to Gio", own, gio)
		}
	}
	for own, gio := range map[shortcuts.Modifiers]key.Modifiers{
		shortcuts.ModCtrl: key.ModCtrl, shortcuts.ModCommand: key.ModCommand, shortcuts.ModShift: key.ModShift, shortcuts.ModAlt: key.ModAlt, shortcuts.ModSuper: key.ModSuper,
	} {
		if uint32(own) != uint32(gio) {
			t.Errorf("%b is %b to Gio", own, gio)
		}
	}
	if uint32(shortcuts.Primary) != uint32(key.ModShortcut) {
		t.Error("the system's modifier is not Gio's")
	}
}

func TestPhysicalBindingSurvivesLayoutAndRemap(t *testing.T) {
	var r input.Router
	b := shortcuts.Bindings{"app.settings": {{Key: "Q", Modifiers: shortcuts.ModCtrl | shortcuts.ModAlt}}}
	commands := shortcuts.Select("app.settings")
	poll := func() (string, bool) {
		g := layout.Context{Ops: new(op.Ops), Source: r.Source(), Constraints: layout.Exact(image.Pt(100, 100))}
		id, e, ok := nextShortcut(g, nil, b, commands)
		r.Frame(g.Ops)
		return id, ok && e.State == key.Press
	}
	poll()
	for _, name := range []key.Name{"Q", "Й", "'"} {
		r.Queue(key.Event{Name: name, Physical: "Q", Modifiers: key.ModCtrl | key.ModAlt, State: key.Press})
		id, ok := poll()
		if !ok || id != "app.settings" {
			t.Fatalf("layout %s lost binding", name)
		}
	}
	r.Queue(key.Event{Name: "Q", Physical: "A", Modifiers: key.ModCtrl | key.ModAlt, State: key.Press})
	if _, ok := poll(); ok {
		t.Fatal("logical symbol matched wrong physical key")
	}
	r.Queue(key.Event{Name: ",", Physical: ",", Modifiers: key.ModCtrl, State: key.Press})
	if _, ok := poll(); ok {
		t.Fatal("old default survived remap")
	}
	b["app.settings"] = nil
	r.Queue(key.Event{Name: "Q", Physical: "Q", Modifiers: key.ModCtrl | key.ModAlt, State: key.Press})
	if _, ok := poll(); ok {
		t.Fatal("disabled binding fired")
	}
}

func TestCommandRouterLeavesFocusEventsForEditor(t *testing.T) {
	var r input.Router
	var target byte
	g := layout.Context{Ops: new(op.Ops), Source: r.Source(), Constraints: layout.Exact(image.Pt(100, 100))}
	g.Event(key.FocusFilter{Target: &target})
	event.Op(g.Ops, &target)
	r.Frame(g.Ops)
	r.Source().Execute(key.FocusCmd{Tag: &target})
	g.Ops = new(op.Ops)
	if _, _, ok := nextShortcut(g, &target, nil, shortcuts.Select("composer.paste")); ok {
		t.Fatal("command route consumed an editor focus event")
	}
	ev, ok := g.Event(key.FocusFilter{Target: &target})
	focus, isFocus := ev.(key.FocusEvent)
	if !ok || !isFocus || !focus.Focus {
		t.Fatal("editor lost focus notification", ev)
	}
}
