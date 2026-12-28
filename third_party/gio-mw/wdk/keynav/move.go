// SPDX-License-Identifier: Unlicense OR MIT

package keynav

import (
	"image"
	"slices"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
)

// scrollStep is how far a list is scrolled in a frame while an arrow looks
// for the next element past what does not take the focus.
const scrollStep = 48

// advance makes the pending move, from at, nil for a cursor that is nowhere
// yet, and returns where the keyboard is then. k is the Keys whose cursor
// moves, nil when the focus itself does. What waits for a list to be laid
// out further on stays pending.
func (n *Nav) advance(gtx layout.Context, at *item, k *Keys) *item {
	p := &n.pending
	from := at
	switch p.move {
	case PageUp, PageDown:
		p.steps = max(1, n.page(at, k)-1)
		if p.move == PageUp {
			p.move = Up
		} else {
			p.move = Down
		}
	}
	if p.move == First || p.move == Last {
		last := p.move == Last
		if l := n.scrolled(at, k); l != nil && (last && !l.scroller.AtEnd() || !last && !l.scroller.AtStart()) {
			l.scroller.Jump(last)
			if k == nil {
				n.pending = pendingMove{}
				n.park(gtx, l, last)
			}
			gtx.Execute(op.InvalidateCmd{})
			return at
		}
	}
	for p.move != None && p.steps > 0 {
		to, scroll := n.next(at, p.move, k)
		if to != nil {
			at = to
			p.steps--
			continue
		}
		if scroll == nil {
			break
		}
		if at != from {
			// What was reached comes into view first, and the list with it.
			n.put(gtx, at, k)
			return at
		}
		// The rows past are laid out as the list scrolls to them, but the
		// one with the focus must stay: Gio takes the focus from what is
		// not laid out.
		step := gtx.Dp(scrollStep)
		if room := n.room(at, scroll, p.move); step > room {
			step = room
		}
		if step <= 0 {
			break
		}
		if p.move == Up {
			step = -step
		}
		scroll.scroller.ScrollPixels(step)
		gtx.Execute(op.InvalidateCmd{})
		return at
	}
	n.pending = pendingMove{}
	switch {
	case at == nil || at == from:
	default:
		n.put(gtx, at, k)
	}
	return at
}

// scrolled is the vertical list at is in, or else the elements of k.
func (n *Nav) scrolled(at *item, k *Keys) *list {
	if at != nil {
		return vertical(at.list)
	}
	for i := range n.items {
		if eligible(&n.items[i], k, nil) {
			return vertical(n.items[i].list)
		}
	}
	return nil
}

// put moves the cursor of k, or the focus, to it.
func (n *Nav) put(gtx layout.Context, it *item, k *Keys) {
	if k == nil {
		pending := n.pending
		n.focus(gtx, it)
		n.pending = pending
		return
	}
	k.cursor = it.click
	n.reveal(it)
	gtx.Execute(op.InvalidateCmd{})
}

// next is the element move goes to from at, nil for none; scroll is then the
// list to scroll for there to be one.
func (n *Nav) next(at *item, move Move, k *Keys) (to *item, scroll *list) {
	if at == nil {
		if move == Up || move == Previous || move == Last {
			if k != nil && !k.menu {
				return nil, nil
			}
			return n.firstIn(nil, k, nil, true), nil
		}
		return n.firstIn(nil, k, nil, false), nil
	}
	switch move {
	case Next, Previous:
		return n.beside(at, k, move == Next), nil
	case First, Last:
		return n.firstIn(vertical(at.list), k, at.over, move == Last), nil
	}
	cur, ok := n.probe.item(n, at)
	if !ok {
		return nil, nil
	}
	axis := layout.Vertical
	if move == Left || move == Right {
		axis = layout.Horizontal
	}
	// The nearest in the same list, then in the one that is in, and so on
	// to all of the window.
	for l := at.list; ; l = l.parent {
		if to = n.nearest(at, cur, move, l, k); to != nil {
			return to, nil
		}
		if l == nil {
			break
		}
		if l.axis == axis && (move == Down && !l.scroller.AtEnd() || move == Up && !l.scroller.AtStart()) {
			return nil, l
		}
	}
	if k == nil {
		return nil, nil
	}
	if k.menu {
		// Round the ends of a menu.
		switch move {
		case Down:
			to = n.firstIn(nil, k, nil, false)
		case Up:
			to = n.firstIn(nil, k, nil, true)
		}
		if to != nil && to.tag == at.tag {
			to = nil
		}
		return to, nil
	}
	return nil, nil
}

func vertical(l *list) *list {
	for ; l != nil && l.axis != layout.Vertical; l = l.parent {
	}
	return l
}

// eligible reports whether the keyboard may come to it: any element of the
// dialog over for the focus, those of k for its cursor.
func eligible(it *item, k *Keys, over event.Tag) bool {
	if k != nil {
		return it.keys == k && it.click != nil
	}
	return it.over == over && it.size.X > 0 && it.size.Y > 0
}

// beside is the element laid out after at in k, or in its dialog, or before
// it, coming round at the ends.
func (n *Nav) beside(at *item, k *Keys, forward bool) *item {
	var all []*item
	index := 0
	for _, it := range n.ordered() {
		if eligible(it, k, at.over) {
			if it.tag == at.tag {
				index = len(all)
			}
			all = append(all, it)
		}
	}
	if len(all) == 0 {
		return nil
	}
	if forward {
		return all[(index+1)%len(all)]
	}
	return all[(index+len(all)-1)%len(all)]
}

// firstIn is the first element in l that is in view, or the last; nil is all
// of k, or of the window.
func (n *Nav) firstIn(l *list, k *Keys, over event.Tag, last bool) *item {
	all := n.ordered()
	for i, it := range all {
		if last {
			it = all[len(all)-1-i]
		}
		if eligible(it, k, over) && it.within(l) && n.inView(it, nil) {
			return it
		}
	}
	return nil
}

// inView reports whether the middle of it shows in the lists it is in, up to
// the list until.
func (n *Nav) inView(it *item, until *list) bool {
	r, ok := n.probe.item(n, it)
	if !ok {
		return false
	}
	middle := r.Min.Add(r.Size().Div(2))
	for l := it.list; l != nil && l != until; l = l.parent {
		if v, ok := n.probe.list(n, l); !ok || !middle.In(v) {
			return false
		}
	}
	return true
}

// nearest is the element of l closest to cur, where at is, in the direction
// of move.
func (n *Nav) nearest(at *item, cur image.Rectangle, move Move, l *list, k *Keys) *item {
	type place struct {
		it *item
		r  image.Rectangle
	}
	along := func(r image.Rectangle) (lo, hi, clo, chi int) {
		switch move {
		case Down:
			return r.Min.Y, r.Max.Y, r.Min.X, r.Max.X
		case Up:
			return -r.Max.Y, -r.Min.Y, r.Min.X, r.Max.X
		case Right:
			return r.Min.X, r.Max.X, r.Min.Y, r.Max.Y
		}
		return -r.Max.X, -r.Min.X, r.Min.Y, r.Max.Y
	}
	lo, hi, clo, chi := along(cur)
	var found []place
	for i := range n.items {
		it := &n.items[i]
		if it.tag == at.tag || !eligible(it, k, at.over) || !it.within(l) {
			continue
		}
		r, ok := n.probe.item(n, it)
		if !ok || r.In(cur) {
			continue
		}
		ilo, _, iclo, ichi := along(r)
		if ilo < (lo+hi)/2 || ilo <= lo {
			continue
		}
		if (move == Left || move == Right) && (ichi <= clo || iclo >= chi) {
			continue // Not beside it.
		}
		// A list's elements past its edges are there to be scrolled to from
		// inside it, not to be found from elsewhere.
		if !n.inView(it, l) {
			continue
		}
		found = append(found, place{it, r})
	}
	if len(found) == 0 {
		return nil
	}
	// The line that is nearest, and in it what is most across from cur.
	first := found[0]
	for _, f := range found[1:] {
		if edge(along(f.r)) < edge(along(first.r)) {
			first = f
		}
	}
	flo, fhi, _, _ := along(first.r)
	best, bestGap, bestOff := first.it, int(1e9), int(1e9)
	for _, f := range found {
		a, _, c0, c1 := along(f.r)
		if a > (flo+fhi)/2 {
			continue
		}
		gap := max(0, c0-chi, clo-c1)
		off := abs((c0 + c1) - (clo + chi))
		if move == Left || move == Right {
			gap = a // In a line the nearest is the next.
		}
		if gap < bestGap || gap == bestGap && off < bestOff {
			best, bestGap, bestOff = f.it, gap, off
		}
	}
	return best
}

func edge(lo, _, _, _ int) int { return lo }

func abs(v int) int { return max(v, -v) }

// page is how many elements of the list at is in are in view.
func (n *Nav) page(at *item, k *Keys) int {
	if at == nil {
		return 0
	}
	l, count := vertical(at.list), 0
	for i := range n.items {
		if it := &n.items[i]; eligible(it, k, at.over) && it.list == at.list && it.within(l) && n.inView(it, nil) {
			count++
		}
	}
	return count
}

// room is how far l may scroll for move with at still in view.
func (n *Nav) room(at *item, l *list, move Move) int {
	r, ok := n.probe.item(n, at)
	v, ok2 := n.probe.list(n, l)
	if !ok || !ok2 {
		return 0
	}
	if move == Up {
		return v.Max.Y - r.Max.Y
	}
	return r.Min.Y - v.Min.Y
}

// reveal scrolls the lists it is in for it to be in view.
func (n *Nav) reveal(it *item) {
	r, ok := n.probe.item(n, it)
	if !ok {
		return
	}
	for l := it.list; l != nil; l = l.parent {
		v, ok := n.probe.list(n, l)
		if !ok {
			return
		}
		min, max, vmin, vmax := r.Min.Y, r.Max.Y, v.Min.Y, v.Max.Y
		if l.axis == layout.Horizontal {
			min, max, vmin, vmax = r.Min.X, r.Max.X, v.Min.X, v.Max.X
		}
		by := 0
		switch {
		case min < vmin || max-min > vmax-vmin:
			by = min - vmin
		case max > vmax:
			by = max - vmax
		}
		if by == 0 {
			continue
		}
		l.scroller.ScrollPixels(by)
		if l.axis == layout.Horizontal {
			r = r.Sub(image.Pt(by, 0))
		} else {
			r = r.Sub(image.Pt(0, by))
		}
	}
}

// probe tells where in the window the elements of a frame are. Only a router
// knows that, and the window's is out of reach: this one reads the same
// operations, when a key asks for it, and answers by delivering a scroll to
// each element, whose position is told in the coordinates of every area it
// goes through.
type probe struct {
	call   op.CallOp
	stale  bool
	ops    op.Ops
	router input.Router
	items  map[event.Tag]image.Rectangle
	lists  map[event.Tag]image.Rectangle
	order  []*item
}

func (p *probe) item(n *Nav, it *item) (image.Rectangle, bool) {
	p.read(n)
	r, ok := p.items[it.tag]
	return r, ok
}

func (p *probe) list(n *Nav, l *list) (image.Rectangle, bool) {
	p.read(n)
	r, ok := p.lists[l.tag]
	return r, ok
}

func (p *probe) read(n *Nav) {
	if !p.stale {
		return
	}
	p.stale = false
	p.items, p.lists = map[event.Tag]image.Rectangle{}, map[event.Tag]image.Rectangle{}
	p.router = input.Router{}
	source := p.router.Source()
	// The element itself takes all of the scroll across, which numbers it.
	scrolls := func(tag event.Tag) pointer.Filter {
		return pointer.Filter{Target: tag, Kinds: pointer.Scroll, ScrollX: pointer.ScrollRange{Max: 1 << 20}, ScrollY: pointer.ScrollRange{Max: 1}}
	}
	sizes := map[event.Tag]image.Point{}
	lists := map[event.Tag]image.Point{}
	// deepest is how many areas a scroll goes through at most: each takes
	// one pixel of it and leaves the rest.
	deepest := 2
	for i := range n.items {
		it := &n.items[i]
		sizes[it.tag] = it.size
		depth := 2
		for l := it.list; l != nil; l = l.parent {
			lists[l.tag] = l.size
			depth++
		}
		deepest = max(deepest, depth)
	}
	for tag := range sizes {
		drain(source, key.FocusFilter{Target: tag}, scrolls(tag))
	}
	for tag := range lists {
		drain(source, scrolls(tag))
	}
	p.ops.Reset()
	p.call.Add(&p.ops)
	p.router.Frame(&p.ops)
	// Round all that can have the focus, once: an element not drawn after
	// all is not among them. No event is read before the end: a router puts
	// commands off once one was.
	for i := range len(sizes) {
		p.router.MoveFocus(key.FocusForward)
		p.router.ScrollFocus(image.Pt(i+1, deepest))
	}
	order := map[event.Tag]int{}
	take := func(into map[event.Tag]image.Rectangle, tag event.Tag, size image.Point) {
		for {
			e, ok := source.Event(scrolls(tag))
			if !ok {
				return
			}
			if e, ok := e.(pointer.Event); ok && e.Kind == pointer.Scroll {
				min := f32.Pt(-e.Position.X, -e.Position.Y).Round()
				into[tag] = image.Rectangle{Min: min, Max: min.Add(size)}
				if i := int(e.Scroll.X); i > 0 && order[tag] == 0 {
					order[tag] = i
				}
			}
		}
	}
	for tag, size := range sizes {
		take(p.items, tag, size)
	}
	for tag, size := range lists {
		take(p.lists, tag, size)
	}
	p.router = input.Router{}
	p.ops.Reset()
	p.order = p.order[:0]
	for i := range n.items {
		if order[n.items[i].tag] > 0 {
			p.order = append(p.order, &n.items[i])
		}
	}
	slices.SortStableFunc(p.order, func(a, b *item) int { return order[a.tag] - order[b.tag] })
}

// ordered is what the frame laid out in the order it was drawn, which is
// Tab's: a list lays out its elements from its end too.
func (n *Nav) ordered() []*item {
	n.probe.read(n)
	return n.probe.order
}

func drain(source input.Source, filters ...event.Filter) {
	for {
		if _, ok := source.Event(filters...); !ok {
			return
		}
	}
}
