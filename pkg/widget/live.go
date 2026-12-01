// SPDX-License-Identifier: Unlicense OR MIT

package widget

// What a client's live widget needs of a Host beyond what the harness
// records: its renderer's answers to input and frames handed back, the
// frames the script asks for answered, the widget told it is seen or not,
// and what it asks the client to do as calls rather than a record that
// grows for as long as it lives.

// Hooks are what a Host tells its client, on the engine's goroutine; any of
// them may be nil. They must not block: what takes long goes elsewhere.
type Hooks struct {
	// Rendered is the renderer having been sent something: the document may
	// have changed, for the client to paint it again.
	Rendered func()
	// Frame is the script asking for an animation frame (requestAnimationFrame,
	// a Web Animation): the client answers it with AnswerFrame at its next
	// display frame while the widget is seen.
	Frame func()
	// Action is a link, a haptic or ready, after the SDK's checks. What
	// leaves the bubble is still the client's to decide.
	Action func(Action)
	// CopyText is copyText's text, after the SDK's checks.
	CopyText func(text string)
	// Storage is an area of the message's Web Storage the widget changed:
	// its whole content, within the quota.
	Storage func(area string, values map[string]string)
	// Changed is the height, the resize anchor or the widget's death changed:
	// State tells them.
	Changed func()
}

// State is what a client shows of a widget.
type State struct {
	// Height is the widget's as its renderer last told it, within the
	// bubble's 50–600; 0 before.
	Height float64
	// Anchor is the edge that stays put when the height changes: "top"
	// until the widget says "bottom".
	Anchor string
	Loaded bool
	// Died is why the widget stopped, "" while it runs.
	Died string
}

// leanRecorded is how much of each list a Host with hooks keeps: a client
// keeps what it needs from the hooks, and a widget lives for as long as it
// is seen.
const leanRecorded = 32

// SetHooks has h call k, and record no more than a few of each list. Before
// Start.
func (h *Host) SetHooks(k Hooks) {
	h.hooks = k
	h.lean = true
}

// State is what h's widget shows now.
func (h *Host) State() State {
	h.mu.Lock()
	defer h.mu.Unlock()
	anchor := h.anchor
	if anchor == "" {
		anchor = "top"
	}
	return State{Height: h.rec.Height, Anchor: anchor, Loaded: h.rec.Loaded, Died: h.rec.Died}
}

// Deliver hands h what its renderer answered input or a display frame given
// it outside a message of h's (litehtml's Pointer, Hover, Tick): the
// widget's events, its sizes, its presses. They are acted on as the answers
// to h's own messages are, on the engine's goroutine.
func (h *Host) Deliver(out []string) {
	if len(out) == 0 {
		return
	}
	e := h.engine
	e.post(func() { h.handle(e, out, 0) })
}

// AnswerFrame answers the animation frame the script asked for, at the
// widget's time now. An engine of a widget off screen keeps it for when the
// widget is seen again.
func (h *Host) AnswerFrame() {
	e := h.engine
	e.Frame(e.now())
}

// SetVisible tells the widget whether it is on screen: off it, it gets no
// frames, its timers fire at most once a second, and it may not open links.
func (h *Host) SetVisible(v bool) { h.engine.SetVisible(v) }

// Now is the widget's time, in ms: what its frames and the renderer's
// animations are timed by.
func (h *Host) Now() float64 { return h.engine.now() }

// keep is appendBounded at the host's bound, and nothing of the lists a
// lean host leaves to its hooks.
func keep[T any](h *Host, list []T, x T, bulky bool) []T {
	if !h.lean {
		return appendBounded(list, x)
	}
	if bulky || len(list) >= leanRecorded {
		return list
	}
	return append(list, x)
}
