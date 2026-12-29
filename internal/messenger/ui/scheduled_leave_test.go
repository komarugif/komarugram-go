// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"slices"
	"testing"

	"gioui.org/layout"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// eraseScheduled deletes the first n messages of the queue the way the user
// does, and draws the first frame without them.
func eraseScheduled(t *testing.T, h *composerHarness, v *scheduledView, n int) {
	t.Helper()
	left := len(v.items) - n
	v.ask(layout.Context{Now: h.now}, actionDelete, v.page.messages[:n])
	h.frame()
	v.action.confirm.click.Click()
	waitFor(t, "deletion", func() { h.frame() }, func() bool { return len(v.items) == left })
}

// A scheduled message the user deletes leaves the page with the effect of a
// deletion, the last one too, and the others keep their rows. One sent only
// goes.
func TestScheduledDeletionLeaves(t *testing.T) {
	h := newComposerHarness(t)
	h.animate = true
	v := scheduledHarness(t, h, "queue")
	p := v.page
	h.still = false
	p.deleteEffect = func() preferences.DeleteEffect { return preferences.DeleteFade }
	for range 60 {
		h.frame()
	}
	kept := p.messages[1].Key.MessageID
	eraseScheduled(t, h, v, 1)
	if len(p.leavings) != 1 || len(p.leavings[0].rows) != 1 || p.moves == nil {
		t.Fatalf("leaving %+v, want the message deleted", p.leavings)
	}
	if p.messages[0].Key.MessageID != kept {
		t.Fatal("the message after it got another row")
	}
	gone := func() bool { return len(p.leavings) == 0 && p.moves == nil }
	waitFor(t, "the end of the effect", func() { h.frame() }, gone)

	v.ask(layout.Context{Now: h.now}, actionSendNow, p.messages[:1])
	h.frame()
	v.action.confirm.click.Click()
	waitFor(t, "sending", func() { h.frame() }, func() bool { return len(v.items) == 2 })
	if len(p.leavings) != 0 {
		t.Fatal("a message sent left as one deleted")
	}

	eraseScheduled(t, h, v, 2)
	if len(p.leavings) != 1 || len(p.leavings[0].rows) != 2 || p.overlayTold != "" {
		t.Fatalf("the last messages went at once: %+v, %q", p.leavings, p.overlayTold)
	}
	waitFor(t, "the end of the last effect", func() { h.frame() }, gone)
	h.frame()
	if p.overlayTold != "schedule.empty" {
		t.Fatal("the page does not tell it is empty")
	}
}

func TestScheduledRowIDs(t *testing.T) {
	v := new(scheduledView)
	set := func(ids ...model.ScheduledID) []model.MessageID {
		t.Helper()
		v.items = nil
		for _, id := range ids {
			v.items = append(v.items, model.ScheduledMessage{ID: id})
		}
		v.publish(0)
		var rows []model.MessageID
		for _, m := range v.history.h.Messages {
			rows = append(rows, m.Key.MessageID)
		}
		for i, id := range rows {
			if id >= 0 || i > 0 && id <= rows[i-1] {
				t.Fatalf("rows out of order: %v", rows)
			}
		}
		return rows
	}
	first := set(1, 2, 3)
	if got := set(4, 1, 5, 6, 3, 7); got[1] != first[0] || got[4] != first[2] {
		t.Fatalf("rows moved: %v, had %v", got, first)
	}
	v.erase(true, 5)
	row := v.rows[5]
	set(4, 1, 6, 3, 7)
	if !v.history.MessageErased(model.MessageKey{MessageID: row}) || v.erased[5] {
		t.Fatal("the deletion is not told")
	}
	set(3, 1, 4)
	ids := []model.ScheduledID{1, 2}
	for i := range 40 {
		// Always between the same two, until there is no room.
		ids = slices.Insert(ids, 1, model.ScheduledID(10+i))
		set(ids...)
	}
}

// TestRenderScheduledLeaves saves frames of scheduled messages deleted:
//
//	EFFECTS_PNG_DIR=/tmp/effects go test ./internal/messenger/ui -run RenderScheduledLeaves
func TestRenderScheduledLeaves(t *testing.T) { rendering(t, scheduledLeavesRender) }

func scheduledLeavesRender(t *testing.T) {
	dir := os.Getenv("EFFECTS_PNG_DIR")
	if dir == "" {
		t.Skip("set EFFECTS_PNG_DIR to a directory")
	}
	for _, look := range []struct {
		name string
		n    int
	}{{"one", 1}, {"all", 4}} {
		h := newComposerHarness(t)
		h.animate, h.fx = true, new(effects)
		v := scheduledHarness(t, h, "queue")
		h.still = false
		for range 60 {
			h.frame()
		}
		s := &effectsShots{t: t, size: h.size, dir: dir}
		take := func() *image.RGBA {
			img, err := renderSnapshot(h.frame(), h.size)
			if err != nil {
				t.Skip("no GPU:", err)
			}
			return img
		}
		frames := []*image.RGBA{take()}
		eraseScheduled(t, h, v, look.n)
		waitFor(t, "dust", func() { h.frame() }, func() bool {
			return len(v.page.leavings) == 0 || v.page.leavings[0].dust != nil || !v.page.leavings[0].dissolves
		})
		for range 8 {
			frames = append(frames, take())
			for range 14 {
				h.frame()
			}
		}
		if len(v.page.leavings) != 0 {
			t.Errorf("%s: still leaving", look.name)
		}
		s.save("leave-scheduled-"+look.name, strip(frames, image.Rectangle{Max: h.size}.Intersect(image.Rect(200, 330, h.size.X, h.size.Y))))
	}
}
