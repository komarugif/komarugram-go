// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// queueRow is the height of a row of queuePanel, in dp.
const queueRow = 52

// queuePanel tells at the bottom of the list of chats how far went what the
// store does one after another, as messages sent to several chats, for how
// long Telegram has it wait, and calls the rest off. It is where the bar of
// the chats selected is, which takes its place while there are any.
type queuePanel struct {
	source     model.WorkQueue
	invalidate func()
	// works are those shown, the last ones on the way out.
	works    []model.QueueWork
	on       bool
	bar      wdk.FloatTween
	progress float32

	rings   [model.QueueKinds]downloadRing
	cancels [model.QueueKinds]surface
	tips    tooltips
	// more is the panel of a column too narrow for the rows, which opens menu.
	more   surface
	menu   manageMenu
	menuAt image.Point
	// cancelled brings how many were called off.
	cancelled chan int
}

// queueTexts are the words of a kind: how far it got, and what calls it off.
func queueTexts(kind model.QueueKind) (title, cancel string) {
	switch kind {
	case model.QueuePins:
		return "queue.pins", "queue.cancel_pins"
	case model.QueueUnpins:
		return "queue.unpins", "queue.cancel_unpins"
	}
	return "queue.forwards", "queue.cancel_forwards"
}

func queueIcon(kind model.QueueKind) wdk.IconWidget {
	if kind == model.QueueForwards {
		return iconForward
	}
	return iconPinMenu
}

// waitTick is when what waitText says of a wait changes: a wait of minutes
// needs no frame every second.
func waitTick(wait time.Duration) time.Duration {
	if wait <= time.Minute {
		return max(min(wait, time.Second), time.Second/60)
	}
	return max(wait%time.Minute, time.Second)
}

// sync takes what is left. Of one alone there is nothing to tell, unless it
// waits for Telegram.
func (q *queuePanel) sync(toast *toast, l localization.Catalog) {
	select {
	case n := <-q.cancelled:
		if n > 0 {
			toast.Show(l.Format("queue.cancelled", map[string]string{"count": strconv.Itoa(n)}))
		}
	default:
	}
	if q.source == nil {
		return
	}
	var works []model.QueueWork
	for _, w := range q.source.QueuedWork() {
		if w.Total > 1 || !w.Until.IsZero() {
			works = append(works, w)
		}
	}
	if q.on = len(works) > 0; q.on {
		q.works = works
	} else {
		q.menu.open = false
	}
}

// update takes the clicks; true keeps them from the list under an open menu.
func (q *queuePanel) update(gtx layout.Context, l localization.Catalog) bool {
	if q.menu.open {
		q.menu.update(gtx)
		return true
	}
	for _, w := range q.works {
		if q.cancels[w.Kind].Clicked(gtx) && q.on {
			q.cancel(w.Kind)
		}
	}
	if q.more.Clicked(gtx) && q.on {
		var items []manageAction
		for _, w := range q.works {
			_, cancel := queueTexts(w.Kind)
			items = append(items, manageAction{iconClear, l.T(cancel), func() { q.cancel(w.Kind) }})
		}
		q.menu.show(items...)
		q.menu.at = q.menuAt
	}
	return false
}

// cancel calls off what is left of kind, off the frame: it writes to the disk.
func (q *queuePanel) cancel(kind model.QueueKind) {
	if q.cancelled == nil {
		q.cancelled = make(chan int, int(model.QueueKinds))
	}
	source, results, invalidate := q.source, q.cancelled, q.invalidate
	tell := func(n int) {
		select {
		case results <- n:
		default:
		}
		if invalidate != nil {
			invalidate()
		}
	}
	go func() {
		defer crash.Recover("cancel a queue", func(*crash.Panic) { tell(0) })
		tell(source.CancelQueued(kind))
	}()
}

// plate is how high the panel is without what is around it.
func (q *queuePanel) plate(gtx layout.Context) int {
	rows := len(q.works)
	if queueCompact(gtx) {
		rows = 1
	}
	return gtx.Dp(queueRow) * rows
}

func queueWidth(gtx layout.Context) int {
	return min(gtx.Dp(368), max(0, gtx.Constraints.Max.X-gtx.Dp(16)))
}

func queueCompact(gtx layout.Context) bool { return queueWidth(gtx) < gtx.Dp(148) }

// height is the room the panel takes at the list's end; aside has it make way.
func (q *queuePanel) height(gtx layout.Context, aside bool) int {
	q.bar.Duration = token.DurationShort4
	q.progress = q.bar.AnimateFor(gtx, wdk.AnimationSelection, boolFloat(q.on && !aside))
	if aside {
		q.menu.open = false
	}
	if q.progress == 0 {
		if !q.on {
			q.works = nil
		}
		return 0
	}
	return int(float32(q.plate(gtx)+gtx.Dp(24))*q.progress + .5)
}

func (q *queuePanel) layout(gtx layout.Context, animate bool, l localization.Catalog) {
	if q.progress == 0 || len(q.works) == 0 {
		return
	}
	size := gtx.Constraints.Max
	plate := image.Pt(queueWidth(gtx), q.plate(gtx))
	at := image.Pt((size.X-plate.X)/2, size.Y-int(float32(plate.Y+gtx.Dp(12))*q.progress+.5))
	q.menuAt = image.Pt(at.X, at.Y-gtx.Dp(6))
	if !q.on {
		gtx = gtx.Disabled()
	}
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	defer paint.PushOpacity(gtx.Ops, q.progress).Pop()
	sc := scheme(gtx)
	radius := gtx.Dp(queueRow) / 2
	shape := image.Rectangle{Min: at, Max: at.Add(plate)}
	drawShadow(gtx, shape, radius, composerShadowStyle)
	hit := clip.UniformRRect(shape, radius).Push(gtx.Ops)
	area := q.tips.begin(gtx)
	stack := op.Offset(at).Push(gtx.Ops)
	fillRounded(gtx, sc.SurfaceContainerHigh, plate, radius)
	if queueCompact(gtx) {
		q.layoutCompact(gtx, plate, animate, l)
	} else {
		for i, w := range q.works {
			offset(gtx, image.Pt(0, i*gtx.Dp(queueRow)), func(gtx layout.Context) layout.Dimensions {
				q.layoutRow(gtx, w, plate.X, animate, l)
				return layout.Dimensions{}
			})
		}
	}
	stack.Pop()
	area.Pop()
	hit.Pop()
	q.tips.layout(gtx)
}

func (q *queuePanel) ring(gtx layout.Context, w model.QueueWork, side int, animate bool) {
	done := float32(w.Total-w.Left) / float32(max(w.Total, 1))
	q.rings[w.Kind].layout(gtx, side, true, done, queueIcon(w.Kind), scheme(gtx).Primary.Color, animate)
}

// queueStatus is how far w got, and what is left of it in time.
func queueStatus(gtx layout.Context, w model.QueueWork, l localization.Catalog) (title, status string) {
	key, _ := queueTexts(w.Kind)
	title = l.Format(key, map[string]string{"done": strconv.Itoa(w.Total - w.Left), "total": strconv.Itoa(w.Total)})
	if wait := w.Until.Sub(gtx.Now); !w.Until.IsZero() && wait > 0 {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(waitTick(wait))})
		return title, l.Format("queue.waiting", map[string]string{"time": waitText(wait, l)})
	}
	return title, l.Format("queue.takes", map[string]string{"time": waitText(w.Takes, l)})
}

// layoutRow draws the row of w: its ring, what it is, and the button that
// calls it off.
func (q *queuePanel) layoutRow(gtx layout.Context, w model.QueueWork, width int, animate bool, l localization.Catalog) {
	sc := scheme(gtx)
	height, side, pad := gtx.Dp(queueRow), gtx.Dp(40), gtx.Dp(6)
	offset(gtx, image.Pt(pad, pad), func(gtx layout.Context) layout.Dimensions {
		q.ring(gtx, w, side, animate)
		return layout.Dimensions{}
	})
	title, status := queueStatus(gtx, w, l)
	x := pad + side + gtx.Dp(8)
	text := gtx
	text.Constraints = layout.Constraints{Max: image.Pt(max(width-x-side-2*pad, 0), height)}
	offset(text, image.Pt(x, gtx.Dp(8)), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, title, token.TypestyleLabelLargeEmphasized, sc.Surface.OnColor, 1)
	})
	offset(text, image.Pt(x, gtx.Dp(28)), func(gtx layout.Context) layout.Dimensions {
		return label(gtx, status, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
	})
	_, cancel := queueTexts(w.Kind)
	style := surfaceStyle{radius: side / 2, content: sc.Surface.OnColor, button: l.T(cancel), tips: &q.tips}
	offset(gtx, image.Pt(width-pad-side, pad), func(gtx layout.Context) layout.Dimensions {
		return q.cancels[w.Kind].Layout(gtx, image.Pt(side, side), style, func(gtx layout.Context) layout.Dimensions {
			return walletCardIconLayout(gtx, iconClear, sc.Surface.OnColor, side, gtx.Dp(22))
		})
	})
}

// layoutCompact draws the panel of the column of avatars alone: the ring of
// the first, a click on which asks what to call off.
func (q *queuePanel) layoutCompact(gtx layout.Context, plate image.Point, animate bool, l localization.Catalog) {
	w := q.works[0]
	title, status := queueStatus(gtx, w, l)
	style := surfaceStyle{radius: plate.Y / 2, content: scheme(gtx).Primary.Color, button: title + ". " + status, tips: &q.tips}
	q.more.Layout(gtx, plate, style, func(gtx layout.Context) layout.Dimensions {
		side := gtx.Dp(40)
		return offset(gtx, image.Pt((plate.X-side)/2, (plate.Y-side)/2), func(gtx layout.Context) layout.Dimensions {
			q.ring(gtx, w, side, animate)
			return layout.Dimensions{Size: plate}
		})
	})
}

func (q *queuePanel) layoutMenu(gtx layout.Context, origin image.Point) {
	q.menuAt = origin.Add(q.menuAt)
	if q.menu.open {
		q.menu.layout(gtx)
	}
}
