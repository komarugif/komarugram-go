// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"strings"
	"testing"

	"gioui.org/io/key"

	"komarugram/internal/messenger/model"
)

// composerLines is a text of n lines, each short enough for a phone's field.
func composerLines(n int) string {
	lines := make([]string, n)
	for i := range lines {
		lines[i] = fmt.Sprintf("Строка %d", i+1)
	}
	return strings.Join(lines, "\n")
}

// settle draws frames until the bar has its height.
func (h *composerHarness) settle() {
	framesOf(h, int(heightDuration.Seconds()*60)+4)
}

// The bar grows by a line with each line of the text, up to a limit, over
// which the text scrolls; what is over it moves with it, and the history
// stays at its end. The text sent, the bar is as it was.
func TestComposerGrowsWithItsText(t *testing.T) {
	for _, classic := range []bool{false, true} {
		for _, size := range []image.Point{{X: 680, Y: 720}, {X: 360, Y: 780}} {
			t.Run(fmt.Sprintf("classic=%v/%d", classic, size.X), func(t *testing.T) {
				h := newComposerHarness(t)
				h.p.classic = func() bool { return classic }
				h.size, h.chat = size, 2
				h.settle()
				c := h.p.composer
				one, top := c.bar.value, c.top
				if one != 56 {
					t.Fatalf("a bar of one line is %d high", one)
				}
				heights := []int{one}
				for n := 2; n <= 16; n++ {
					fillField(&c.draft(2).editor, composerLines(n))
					h.settle()
					heights = append(heights, c.bar.value)
					if got := top - c.top; got != c.bar.value-one {
						t.Fatalf("%d lines: the bar grew by %d and its top moved by %d", n, c.bar.value-one, got)
					}
					if h.p.list.Position.BeforeEnd {
						t.Fatalf("%d lines: the history left its end", n)
					}
				}
				pitch := heights[1] - heights[0]
				if pitch <= 0 {
					t.Fatalf("the second line did not make the bar higher: %v", heights)
				}
				limit := heights[len(heights)-1]
				for i, height := range heights {
					if want := min(one+i*pitch, limit); height != want {
						t.Fatalf("%d lines are %d high, want %d: %v", i+1, height, want, heights)
					}
				}
				if lines := (limit-one)/pitch + 1; size.X < 480 && lines != composerFieldLines || lines < 4 || lines > 12 {
					t.Fatalf("the bar stops at %d lines: %v", lines, heights)
				}
				c.draft(2).editor.SetText("")
				h.settle()
				if c.bar.value != one || c.top != top {
					t.Fatalf("emptied, the bar is %d high at %d, was %d at %d", c.bar.value, c.top, one, top)
				}
			})
		}
	}
}

// The height is animated as the reply strip's is, a line typed at a time, and
// at once with the animations off; a chat opens at the height of its draft.
func TestComposerGrowthIsAnimated(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.settle()
	one := c.bar.value
	h.router.Queue(key.EditEvent{Text: strings.Repeat("слово ", 16)})
	h.frame()
	framesOf(h, 5)
	if c.bar.target <= one || c.bar.value <= one || c.bar.value >= c.bar.target {
		t.Fatalf("on its way the bar is %d high, from %d to %d", c.bar.value, one, c.bar.target)
	}
	h.settle()
	two := c.bar.value
	if two != c.bar.target {
		t.Fatalf("the bar stopped at %d of %d", two, c.bar.target)
	}

	h.chat = 2
	h.frame()
	if c.bar.value != one {
		t.Fatalf("another chat opened with a bar %d high", c.bar.value)
	}
	h.chat = 1
	h.frame()
	if c.bar.value != two {
		t.Fatalf("a chat with a draft of two lines opened with a bar %d high, not %d", c.bar.value, two)
	}

	h.still = true
	c.draft(1).editor.SetText("")
	h.frame()
	if c.bar.value != one {
		t.Fatalf("with animations off the bar is %d high, not %d", c.bar.value, one)
	}
}

// The picker open over the bar moves with it, and never lies over it.
func TestPickerMovesWithTheGrowingComposer(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.chat = 2
	h.settle()
	c.pickerOpen = true
	h.settle()
	d := c.draft(2)
	m := h.p.messages[len(h.p.messages)-1]
	for _, change := range []func(){
		func() { fillField(&d.editor, composerLines(4)) },
		func() { d.reply = &m },
		func() { d.editor.SetText("") },
	} {
		change()
		for i := range 30 {
			h.frame()
			// 8 at rest; the strip learns its height a frame late.
			if gap := c.top - c.pickerMenu.bounds.Max.Y; gap < 2 || gap > 14 {
				t.Fatalf("frame %d: the picker ends %d over the composer, not about 8", i, gap)
			}
		}
	}
}

// A page with little room, as over a phone's keyboard, keeps some of its
// history over a long text and the strip of a reply.
func TestComposerLeavesRoomForHistory(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.size, h.chat = image.Pt(360, 260), 2
	h.settle()
	m := h.p.messages[len(h.p.messages)-1]
	d := c.draft(2)
	d.reply = &m
	fillField(&d.editor, composerLines(20))
	h.settle()
	if c.top < 48 || c.bar.value <= 56 {
		t.Fatalf("the bar is %d high and leaves %d of the history", c.bar.value, c.top)
	}
}

// The bar is measured before the field is laid out: both must wrap the text
// alike, whatever is in it and beside it.
func TestComposerMeasuresAsItsFieldLaysOut(t *testing.T) {
	h := newComposerHarness(t)
	c := h.p.composer
	h.still = true
	long := strings.Repeat("Встречаемся в субботу у фонтана, ", 4)
	for _, text := range []string{"", "a", "a\n", "🙂", "a\n🙂\n", long, long + "\n\n", "שלום " + long, strings.Repeat("ш", 90), "a" + strings.Repeat(" ", 200)} {
		for width := 330; width < 700; width += 23 {
			for _, edit := range []bool{false, true} {
				h.size.X = width
				d := c.draft(1)
				d.editing = nil
				if edit {
					d.editing = &model.Message{Text: text}
				}
				fillField(&d.editor, text)
				h.frame()
				h.frame()
				if c.bar.target >= 56+5*24 {
					continue // It may scroll.
				}
				bottom := 0
				for _, r := range d.editor.Regions(0, d.editor.Len(), nil) {
					bottom = max(bottom, r.Bounds.Max.Y)
				}
				if room := c.bar.value - c.bar.margin; bottom > room {
					t.Fatalf("%q at %d, edited %v: the text ends at %d of a field %d high", text, width, edit, bottom, room)
				}
				if f := c.bar.text; f.one+f.grow != c.bar.value-c.bar.margin {
					t.Fatalf("%q at %d: measured %d and %d in a bar of %d", text, width, f.one, f.grow, c.bar.value)
				}
				if y := d.editor.CaretCoords().Y; int(y) > c.bar.value-c.bar.margin {
					t.Fatalf("%q at %d, edited %v: the caret is at %v of a field %d high", text, width, edit, y, c.bar.value-c.bar.margin)
				}
			}
		}
	}
}
