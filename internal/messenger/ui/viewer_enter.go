// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"time"

	"gioui.org/io/key"
	"gioui.org/layout"
)

// enterHeldFor is within what time of the viewer's opening the first repeat
// of an Enter held since then comes: longer than systems wait with it.
const enterHeldFor = time.Second

// viewerEnter has Enter send the result of an inline bot the viewer shows,
// as its button does, a video message of the strip too. It is sent once
// Enter is let go, after one press made in the viewer: the Enter that opened
// the viewer, held down, repeats and sends nothing.
type viewerEnter struct {
	// presses counts the presses since Enter was last let go.
	presses int
	// opened is when an Enter opened the viewer, until that is let go; zero
	// when something else did.
	opened time.Time
}

// events takes Enter while the viewer itself has the keyboard: on a button
// Tab came to, it is that one's.
func (h *viewerEnter) events(gtx layout.Context, v *mediaViewer) {
	g := v.inline
	if g == nil {
		return
	}
	if g.entered {
		g.entered = false
		h.opened = gtx.Now
	}
	released := false
	for {
		ev, ok := gtx.Event(key.Filter{Focus: &v.keys, Name: key.NameReturn}, key.Filter{Focus: &v.keys, Name: key.NameEnter})
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok {
			continue
		}
		if e.State == key.Release {
			released = true
			continue
		}
		h.presses++
		if released || h.presses == 1 && !h.opened.IsZero() && gtx.Now.Sub(h.opened) < enterHeldFor {
			// It is still held: X11 repeats a key as let go and pressed
			// again at once.
			h.presses++
		}
		released = false
	}
	if !released {
		return
	}
	once := h.presses == 1
	*h = viewerEnter{}
	if once && v.blocksInput() && !v.more.open && !v.controls.speedOpen {
		v.inlineButton.Click()
	}
}
