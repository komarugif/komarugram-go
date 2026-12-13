// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"math"
	"slices"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
)

// reorderRows is the drag that puts rows of one height in another order,
// by handles beside them, as the settings' menus and the account's
// playlist have it: the row taken follows the pointer, the others slide
// into their new places, and the row let go settles into its own. Rows
// are told apart by IDs.
type reorderRows struct {
	// tag takes the presses on the handles.
	tag       byte
	dragging  string
	droppedID string // Last released handle, including a press and release in one frame.
	pointer   pointer.ID
	// order is the order while a row is taken, which a drop keeps.
	order []string
	// top is where the rows start, as the last frame drew them.
	top          int
	grabY, dragY float32
	positions    map[string]*menuRowMotion
}

// update takes the drag over the rows of ids, height px high each. It
// reports the order a row was let go in, ids moved, when one was.
func (r *reorderRows) update(gtx layout.Context, ids []string, height int) ([]string, bool) {
	if r.dragging != "" && !slices.Contains(ids, r.dragging) {
		r.cancel()
	}
	var dropped []string
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &r.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		h := float32(height)
		localY := e.Position.Y - float32(r.top)
		index := int(localY / h)
		switch e.Kind {
		case pointer.Press:
			if (e.Source != pointer.Mouse || e.Buttons == pointer.ButtonPrimary) && index >= 0 && index < len(ids) {
				// Rows may still be settling after the previous drop. Hit the
				// visible row rather than interpreting its old slot as another item.
				distance := float32(math.MaxFloat32)
				for i, id := range ids {
					if row := r.positions[id]; row != nil {
						d := float32(math.Abs(float64(localY - row.value - h/2)))
						if d < distance {
							index = i
							distance = d
						}
					}
				}
				r.dragging = ids[index]
				r.pointer = e.PointerID
				r.order = slices.Clone(ids)
				r.dragY = float32(index) * h
				if row := r.positions[r.dragging]; row != nil {
					r.dragY = row.value
				}
				r.grabY = localY - r.dragY
				gtx.Execute(pointer.GrabCmd{Tag: &r.tag, ID: e.PointerID})
			}
		case pointer.Drag:
			if r.dragging != "" && e.PointerID == r.pointer {
				r.dragY = max(0, min(localY-r.grabY, float32(len(r.order)-1)*h))
				r.order = moveMenuItem(r.order, r.dragging, int((r.dragY+h/2)/h))
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Release:
			if r.dragging != "" && e.PointerID == r.pointer {
				r.droppedID = r.dragging
				dropped = r.order
				r.cancel()
				gtx.Execute(op.InvalidateCmd{})
			}
		case pointer.Cancel:
			r.cancel()
		}
	}
	return dropped, dropped != nil
}

// cancel lets the row taken go where it was.
func (r *reorderRows) cancel() {
	r.dragging = ""
	r.order = nil
}

// shown is ids in the order they are drawn: the drag's while a row is
// taken.
func (r *reorderRows) shown(ids []string) []string {
	if r.dragging != "" {
		return r.order
	}
	return ids
}

// drawOrder is shown with the row taken last, to be drawn over the others.
func (r *reorderRows) drawOrder(shown []string) []string {
	if r.dragging == "" {
		return shown
	}
	out := slices.DeleteFunc(slices.Clone(shown), func(id string) bool { return id == r.dragging })
	return append(out, r.dragging)
}

// rowY is where the row of id, at place i of shown, is drawn, from where
// the rows start, height px high each.
func (r *reorderRows) rowY(gtx layout.Context, id string, i, height int) int {
	if r.positions == nil {
		r.positions = map[string]*menuRowMotion{}
	}
	motion := r.positions[id]
	if motion == nil {
		motion = new(menuRowMotion)
		r.positions[id] = motion
	}
	target := float32(i * height)
	if r.dragging == id {
		target = r.dragY
	}
	return int(math.Round(float64(motion.Position(gtx, target, r.dragging == id))))
}

// handle lays out where a press takes a row: rect, in the rows'
// coordinates, whose start is top in the frame's.
func (r *reorderRows) handle(gtx layout.Context, rect image.Rectangle) {
	defer clip.Rect(rect).Push(gtx.Ops).Pop()
	pointer.CursorGrab.Add(gtx.Ops)
	event.Op(gtx.Ops, &r.tag)
}

// chipDrag reorders active username chips across the lines of a profile.
// A press released on the same chip without dragging toggles that link.
type chipDrag struct {
	// tag takes the presses on the chips.
	tag      byte
	pressed  string
	pointer  pointer.ID
	press    image.Point
	moved    bool
	dragging string
	// order is the order of the chips while one is taken, which a drop
	// keeps.
	order []string
	// places are the slots before a chip was lifted. Reflowing the preview
	// must not move the targets under a stationary pointer.
	places map[string]image.Rectangle
	// hits follow the painted chips, bottom to top, including while settling.
	hits []chipHit
}

type chipHit struct {
	name string
	rect image.Rectangle
}

// update reports a tap or the order committed by a drop. Only the leading
// active chips can be reordered.
func (r *chipDrag) update(gtx layout.Context, ids []string, active int) (string, []string) {
	var tap string
	var dropped []string
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &r.tag, Kinds: pointer.Press | pointer.Drag | pointer.Release | pointer.Cancel})
		if !ok {
			break
		}
		e := ev.(pointer.Event)
		pos := e.Position.Round()
		switch e.Kind {
		case pointer.Press:
			if r.pressed != "" || (e.Source == pointer.Mouse && e.Buttons != pointer.ButtonPrimary) {
				continue
			}
			r.pressed = r.hitAt(pos)
			r.pointer, r.press = e.PointerID, pos
			if active > 1 && slices.Contains(ids[:active], r.pressed) {
				gtx.Execute(pointer.GrabCmd{Tag: &r.tag, ID: e.PointerID})
			}
		case pointer.Drag, pointer.Release:
			if r.pressed == "" || e.PointerID != r.pointer {
				continue
			}
			d := pos.Sub(r.press)
			slop := gtx.Dp(4)
			r.moved = r.moved || d.X*d.X+d.Y*d.Y > slop*slop
			if r.moved && active > 1 && slices.Contains(ids[:active], r.pressed) {
				if r.dragging == "" {
					r.dragging, r.order = r.pressed, ids
				}
				// Crossing a gap or leaving the list keeps the last preview.
				if target := r.chipAt(pos, ids[:active]); target != "" {
					r.order = moveMenuItem(ids, r.pressed, slices.Index(ids, target))
				}
			}
			if e.Kind == pointer.Release {
				if r.dragging != "" {
					dropped = r.order
				} else if !r.moved && r.hitAt(pos) == r.pressed {
					tap = r.pressed
				}
				r.cancel()
			}
			gtx.Execute(op.InvalidateCmd{})
		case pointer.Cancel:
			r.cancel()
		}
	}
	return tap, dropped
}

// cancel lets the chip taken go where it was.
func (r *chipDrag) cancel() {
	r.pressed, r.dragging, r.order, r.moved = "", "", nil, false
}

// shown is ids in the order they are drawn: the drag's while a chip is
// taken.
func (r *chipDrag) shown(ids []string) []string {
	if r.dragging != "" {
		return r.order
	}
	return ids
}

// beginDraw refreshes hit areas every frame and keeps drop targets
// stationary for the duration of a drag.
func (r *chipDrag) beginDraw() {
	r.hits = r.hits[:0]
	if r.dragging != "" {
		return
	}
	if r.places == nil {
		r.places = make(map[string]image.Rectangle)
	} else {
		clear(r.places)
	}
}

// place remembers rect as where the chip named id was drawn.
func (r *chipDrag) place(id string, rect image.Rectangle) {
	r.places[id] = rect
}

// area lays out where a press takes the chip drawn at rect, grab telling
// whether it may be dragged away.
func (r *chipDrag) area(gtx layout.Context, name string, rect image.Rectangle, grab bool) {
	r.hits = append(r.hits, chipHit{name, rect})
	defer clip.Rect(rect).Push(gtx.Ops).Pop()
	if grab {
		pointer.CursorGrab.Add(gtx.Ops)
	} else {
		pointer.CursorPointer.Add(gtx.Ops)
	}
	event.Op(gtx.Ops, &r.tag)
}

func (r *chipDrag) hitAt(pos image.Point) string {
	for _, hit := range slices.Backward(r.hits) {
		if pos.In(hit.rect) {
			return hit.name
		}
	}
	return ""
}

// chipAt is the chip drawn around pos, of ids, or "".
func (r *chipDrag) chipAt(pos image.Point, ids []string) string {
	for _, id := range ids {
		if p, ok := r.places[id]; ok && pos.In(p) {
			return id
		}
	}
	return ""
}
