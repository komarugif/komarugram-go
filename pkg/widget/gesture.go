// SPDX-License-Identifier: Unlicense OR MIT

package widget

import (
	"math"
	"strings"
)

// Who gets a press over a widget, the widget or its bubble: the fifth copy of
// widget-sandbox's gesture-policy.ts, beside GesturePolicy.swift,
// GesturePolicy.kt and gesture_policy.cpp, held to their fixture
// (gesture-policy.json; docs/sdk-v1.md §5.5 there). Taps and double taps over
// the widget are always the widget's, and a vertical drag always the chat's:
// the list scrolls over every widget. For the rest the widget claims a press
// per element with CSS touch-action, which the renderer reads at pointerdown
// on the target and its ancestors: auto leaves it to the bubble (a hold opens
// the message menu, a horizontal swipe is reply or back), pan-y gives the
// widget horizontal drags, none gives it horizontal drags and holds. The
// first move past the slop locks the axis for the whole press. The leading
// EdgeStrip of the widget takes no claim: the system's back gesture starts
// there.

// Claim is what the widget takes of a press beyond its taps and double
// taps.
type Claim struct {
	// X is horizontal drags: no swipe to reply, no back.
	X bool
	// Hold is holds, and a right click of a mouse: no message menu; the
	// widget gets contextmenu.
	Hold bool
}

// PointerKind is what presses: a mouse has no holds, swipes or edge strip.
type PointerKind uint8

const (
	Touch PointerKind = iota
	Pen
	Mouse
)

// Owner is who has a press.
type Owner uint8

const (
	Pending Owner = iota
	OwnedByWidget
	OwnedByBubble
)

// Gesture is what a press is so far.
type Gesture uint8

const (
	Press Gesture = iota
	Tap
	DoubleTap
	Hold
	DragX
	DragY
	// MenuClick is the secondary button of a mouse.
	MenuClick
)

// BubbleAction is what the bubble does with a press it takes.
type BubbleAction uint8

const (
	NoBubbleAction BubbleAction = iota
	Menu
	Swipe
	Scroll
	Back
)

// GestureEvent is the event the widget's renderer delivers after the press's
// own when the widget wins a double tap or a hold.
type GestureEvent uint8

const (
	NoGestureEvent GestureEvent = iota
	DblClick
	ContextMenu
)

// Verdict is the arbiter's word on a press.
type Verdict struct {
	Owner   Owner
	Gesture Gesture
	// Cancel is set once, when the bubble takes a press the widget has had
	// since its pointerdown: the widget gets pointercancel and nothing more
	// of the pointer.
	Cancel bool
	// Action is what the bubble does, when it owns the press.
	Action BubbleAction
	// Event is set once, when the widget wins a double tap or a hold.
	Event GestureEvent
	// Edge is a press that started in the leading edge strip.
	Edge bool
}

// The constants of the policy: movement in CSS px, time in ms.
const (
	// TouchSlop is the movement from the pointerdown below which a press is
	// still a tap or a hold.
	TouchSlop = 10
	// HoldTime within the slop is a hold.
	HoldTime = 500
	// DoubleTapTime: a second tap whose pointerdown comes at most this long
	// after the first one's pointerup is a double tap...
	DoubleTapTime = 300
	// ...when it lands at most DoubleTapSlop from the first one's pointerdown.
	DoubleTapSlop = 40
	// EdgeStrip is where presses from the leading edge take no claim.
	EdgeStrip = 20
)

var (
	pointerNames = [...]string{"touch", "pen", "mouse"}
	ownerNames   = [...]string{"pending", "widget", "bubble"}
	gestureNames = [...]string{"press", "tap", "double-tap", "hold", "drag-x", "drag-y", "menu-click"}
	actionNames  = [...]string{"", "menu", "swipe", "scroll", "back"}
	eventNames   = [...]string{"", "dblclick", "contextmenu"}
)

func (k PointerKind) String() string  { return pointerNames[k] }
func (o Owner) String() string        { return ownerNames[o] }
func (g Gesture) String() string      { return gestureNames[g] }
func (a BubbleAction) String() string { return actionNames[a] }
func (e GestureEvent) String() string { return eventNames[e] }

// isWord is a regular expression's \w without the u flag: every other byte,
// one of UTF-8 included, is a boundary.
func isWord(c byte) bool { return isAlpha(c) || isDigit(c) || c == '_' }

// hasHorizontalPan is /\bpan-(x|left|right)\b/.test(ta).
func hasHorizontalPan(ta string) bool {
	for i := strings.Index(ta, "pan-"); i >= 0; {
		if i == 0 || !isWord(ta[i-1]) {
			rest := ta[i+4:]
			for _, w := range []string{"x", "left", "right"} {
				if strings.HasPrefix(rest, w) && (len(rest) == len(w) || !isWord(rest[len(w)])) {
					return true
				}
			}
		}
		next := strings.Index(ta[i+1:], "pan-")
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return false
}

// ClaimOf is the claim of a press from the computed touch-action of its
// target and of each ancestor up to the widget's <html>, target first, and
// whether the widget prevented pointerdown on the target before. none
// anywhere claims horizontal drags and holds; a value without a horizontal
// pan claims X; auto and manipulation claim nothing, and neither does a
// value with a horizontal pan. A prevented pointerdown claims X, never
// holds. Values are trimmed of ASCII white space and lowercased A–Z only.
func ClaimOf(touchActions []string, prevented bool) Claim {
	x := prevented
	for _, raw := range touchActions {
		ta := asciiLower(strings.Trim(raw, " \t\n\v\f\r"))
		switch ta {
		case "", "auto", "manipulation":
			continue
		case "none":
			return Claim{X: true, Hold: true}
		}
		if !hasHorizontalPan(ta) {
			x = true
		}
	}
	return Claim{X: x}
}

// GestureArbiter follows one pointer's presses over one widget, in order.
// x is measured from the widget's leading edge (the left one in a
// left-to-right interface; pass width − x in a right-to-left one), y from its
// top, in CSS px; t is in ms on one clock. A call with t past the hold's
// deadline decides the hold first, so a late Tick changes nothing. For one
// goroutine.
type GestureArbiter struct {
	press   *press
	lastTap *tap
}

type press struct {
	t0, x0, y0   float64
	claim        Claim
	pointer      PointerKind
	edge, second bool
	// locked is the first move past the slop made: the axis is decided.
	locked  bool
	owner   Owner
	gesture Gesture
	action  BubbleAction
}

type tap struct{ t, x, y float64 }

// Down is a primary pointerdown; button 2 of a mouse is the secondary
// click. A press still open is replaced.
func (a *GestureArbiter) Down(t, x, y float64, claim Claim, pointer PointerKind, button int) Verdict {
	edge := pointer != Mouse && x < EdgeStrip
	last := a.lastTap
	a.lastTap = nil
	second := last != nil && t-last.t <= DoubleTapTime && math.Hypot(x-last.x, y-last.y) <= DoubleTapSlop
	if edge {
		claim = Claim{}
	}
	a.press = &press{t0: t, x0: x, y0: y, claim: claim, pointer: pointer, edge: edge, second: second}
	p := a.press
	if pointer == Mouse && button == 2 {
		if p.claim.Hold {
			return decide(p, OwnedByWidget, MenuClick, NoBubbleAction, ContextMenu)
		}
		return decide(p, OwnedByBubble, MenuClick, Menu, NoGestureEvent)
	}
	return verdictOf(p)
}

// Move is a move of the press's pointer; false when no press is open.
func (a *GestureArbiter) Move(t, x, y float64) (Verdict, bool) {
	p := a.press
	if p == nil {
		return Verdict{}, false
	}
	if v, ok := holdFirst(p, t); ok {
		return v, true
	}
	dx, dy := x-p.x0, y-p.y0
	if p.locked || math.Hypot(dx, dy) <= TouchSlop {
		return verdictOf(p), true
	}
	p.locked = true
	horizontal := math.Abs(dx) > math.Abs(dy)
	// A hold the widget won still has its axis decided by the first move
	// past the slop: a vertical one is the chat's.
	if p.owner == OwnedByWidget && p.gesture == Hold {
		if horizontal {
			return verdictOf(p), true
		}
		return decide(p, OwnedByBubble, DragY, Scroll, NoGestureEvent), true
	}
	if p.owner != Pending {
		return verdictOf(p), true
	}
	g := DragY
	if horizontal {
		g = DragX
	}
	// A mouse drag never pans the chat; a touch drag is the widget's only
	// when it is horizontal and claimed.
	if p.pointer == Mouse || horizontal && p.claim.X {
		return decide(p, OwnedByWidget, g, NoBubbleAction, NoGestureEvent), true
	}
	action := Scroll
	if horizontal {
		action = Swipe
		if p.edge {
			action = Back
		}
	}
	return decide(p, OwnedByBubble, g, action, NoGestureEvent), true
}

// Tick is the hold's timer, called at HoldDeadline; false when no press is
// open.
func (a *GestureArbiter) Tick(t float64) (Verdict, bool) {
	if a.press == nil {
		return Verdict{}, false
	}
	if v, ok := holdFirst(a.press, t); ok {
		return v, true
	}
	return verdictOf(a.press), true
}

// Up is the pointerup: a press still undecided is a tap, or the second of a
// double tap. False when no press is open.
func (a *GestureArbiter) Up(t, x, y float64) (Verdict, bool) {
	if a.press == nil {
		return Verdict{}, false
	}
	v, _ := a.Move(t, x, y)
	p := a.press
	a.press = nil
	if p.owner != Pending {
		if v.Cancel || v.Event != NoGestureEvent {
			return v, true
		}
		return verdictOf(p), true
	}
	// A double tap over the widget is the widget's on every element.
	if p.second {
		return decide(p, OwnedByWidget, DoubleTap, NoBubbleAction, DblClick), true
	}
	a.lastTap = &tap{t, p.x0, p.y0}
	return decide(p, OwnedByWidget, Tap, NoBubbleAction, NoGestureEvent), true
}

// Cancel is the platform cancelling the press: it is over, and no double
// tap continues it.
func (a *GestureArbiter) Cancel() {
	a.press = nil
	a.lastTap = nil
}

// HoldDeadline is when Tick may make the open press a hold.
func (a *GestureArbiter) HoldDeadline() (float64, bool) {
	if p := a.press; p != nil && p.owner == Pending && p.pointer != Mouse {
		return p.t0 + HoldTime, true
	}
	return 0, false
}

func holdFirst(p *press, t float64) (Verdict, bool) {
	if p.owner != Pending || p.pointer == Mouse || t-p.t0 < HoldTime {
		return Verdict{}, false
	}
	if p.claim.Hold {
		return decide(p, OwnedByWidget, Hold, NoBubbleAction, ContextMenu), true
	}
	return decide(p, OwnedByBubble, Hold, Menu, NoGestureEvent), true
}

func decide(p *press, owner Owner, g Gesture, action BubbleAction, event GestureEvent) Verdict {
	p.owner, p.gesture, p.action = owner, g, action
	v := verdictOf(p)
	v.Cancel = owner == OwnedByBubble
	v.Event = event
	return v
}

func verdictOf(p *press) Verdict {
	return Verdict{Owner: p.owner, Gesture: p.gesture, Action: p.action, Edge: p.edge}
}
