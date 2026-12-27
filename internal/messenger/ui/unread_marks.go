// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// The unread mentions and reactions of a chat: the badge of its row in the
// list, and the buttons over its history that go from one to the next, as
// Telegram Desktop's (Ui::PaintBadges, HistoryView::CornerButtons).

// markBadge is the side of a badge, a counter's height.
const markBadge = 18

// markHidden reports whether the frame hides the marks of kind.
func markHidden(gtx layout.Context, kind model.UnreadMark) bool {
	hide := calmMentions
	if kind == model.UnreadReactions {
		hide = calmReactions
	}
	return calmOf(gtx)&hide != 0
}

// shownMark is the mark a row shows, of those it has: a mention before a
// reaction, never both, as Telegram Desktop's list; ok is false for none.
func shownMark(gtx layout.Context, marks func(model.UnreadMark) int) (kind model.UnreadMark, ok bool) {
	for kind := range model.UnreadMarks {
		if marks(kind) > 0 && !markHidden(gtx, kind) {
			return kind, true
		}
	}
	return 0, false
}

// drawMarkBadge draws the badge of kind, whose right edge is at right.X, and
// returns its width.
func drawMarkBadge(gtx layout.Context, right image.Point, kind model.UnreadMark, muted bool) int {
	sc := scheme(gtx)
	d := gtx.Dp(markBadge)
	background, content := sc.Primary.Color, sc.Primary.OnColor
	if kind == model.UnreadReactions {
		background, content = sc.Error.Color, sc.Error.OnColor
	}
	if muted {
		background, content = sc.Outline, sc.Surface.Color
	}
	offset(gtx, image.Pt(right.X-d, right.Y), func(gtx layout.Context) layout.Dimensions {
		fillRounded(gtx, background, image.Pt(d, d), d/2)
		gtx.Constraints = layout.Exact(image.Pt(d, d))
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			if kind == model.UnreadReactions {
				px := gtx.Dp(12)
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconHeart(gtx, content) })
			}
			return label(gtx, "@", token.TypestyleLabelSmallEmphasized, content, 1)
		})
	})
	return d
}

// chatMarkMuted reports whether the badge of kind is one of a muted chat: a
// mention stands out in it all the same, but not in the archive.
func chatMarkMuted(c model.Chat, kind model.UnreadMark) bool {
	return c.Archived || c.Muted && kind == model.UnreadReactions
}

// markButtons are the buttons that go to the unread mentions and reactions of
// the open chat, and the menu that reads all of a kind.
type markButtons struct {
	chat    int64
	buttons [model.UnreadMarks]surface
	// at is the message each went to last.
	at      [model.UnreadMarks]model.MessageID
	presses [model.UnreadMarks]menuPress
	tags    [model.UnreadMarks]byte
	// seen, shown, count and lift bring the buttons, their counts and take
	// them away: lift is how far each is over where the lowest begins.
	seen  inSight
	shown [model.UnreadMarks]wdk.FloatTween
	count [model.UnreadMarks]rollingCount
	lift  [model.UnreadMarks]wdk.FloatTween

	menu    contextMenu
	open    bool
	kind    model.UnreadMark
	from    image.Point
	item    surface
	dismiss byte
	failed  chan error
}

func markLabel(kind model.UnreadMark, l localization.Catalog) string {
	if kind == model.UnreadReactions {
		return l.T("marks.to_reaction")
	}
	return l.T("marks.to_mention")
}

func markIcon(kind model.UnreadMark) wdk.IconWidget {
	if kind == model.UnreadReactions {
		return iconHeart
	}
	return iconMention
}

// iconMention is the at sign of what goes to the mentions and reads them. It is
// text, scaled to the box as the icons beside it are, and takes no more room.
var iconMention wdk.IconWidget = func(gtx layout.Context, color token.MatColor) layout.Dimensions {
	size := gtx.Constraints.Max
	macro := op.Record(gtx.Ops)
	natural := gtx
	natural.Constraints = layout.Constraints{Max: size.Mul(4)}
	dims := label(natural, "@", token.TypestyleTitleLarge, color, 1)
	call := macro.Stop()
	scale := float32(min(size.X, size.Y)) / float32(gtx.Dp(jumpIconSize))
	at := layout.FPt(size).Sub(layout.FPt(dims.Size).Mul(scale)).Mul(.5)
	defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale)).Offset(at)).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
	return layout.Dimensions{Size: size}
}

// marked is what the open chat has of kind.
func (p *chatPage) marked(kind model.UnreadMark) (int, []model.MessageID) {
	m, ok := p.source.(model.UnreadMarker)
	if !ok {
		return 0, nil
	}
	return m.Marked(p.chat, kind)
}

// goToMark shows the oldest message of kind that is unread; clicked again
// while it stays so, as when nobody is told what is read, the one after the
// last it went to.
func (p *chatPage) goToMark(kind model.UnreadMark) {
	_, ids := p.marked(kind)
	if len(ids) == 0 {
		return
	}
	at := &p.marks.at[kind]
	next := ids[0]
	if i := slices.Index(ids, *at); i >= 0 {
		if len(ids) == 1 {
			// Gone to already, and not read by it: a voice message is
			// read as it is listened to, or by this second click.
			p.source.(model.UnreadMarker).SeeMarked(p.chat, kind, ids)
		}
		next = ids[(i+1)%len(ids)]
	}
	*at = next
	p.jumpTo(next)
}

// updateMarks forgets where the buttons went in another chat, tells what the
// history shows of the marked messages, and reads all of a kind when asked.
func (p *chatPage) updateMarks(gtx layout.Context, l localization.Catalog) {
	b := &p.marks
	if b.chat != p.chat {
		b.chat, b.open, b.seen = p.chat, false, inSight{}
		b.at = [model.UnreadMarks]model.MessageID{}
	}
	select {
	case err := <-b.failed:
		b.failed = nil
		if err != nil {
			p.toast.Show(l.T("marks.read_failed") + ": " + mediaErrorText(err))
		}
	default:
	}
	marker, ok := p.source.(model.UnreadMarker)
	if !ok || !p.restored || p.heights == nil {
		return
	}
	for kind := range model.UnreadMarks {
		_, ids := marker.Marked(p.chat, kind)
		if len(ids) == 0 {
			continue
		}
		if seen := p.seenMarks(gtx, kind, ids); len(seen) > 0 {
			marker.SeeMarked(p.chat, kind, seen)
		}
	}
}

// seenMarks are the messages of ids the history shows enough of: the middle
// of one that mentions the account, and the bottom, where its reactions are,
// of one reacted to. A voice or a video message is seen when it plays.
func (p *chatPage) seenMarks(gtx layout.Context, kind model.UnreadMark, ids []model.MessageID) []model.MessageID {
	pos, above := p.list.Position, len(p.above)
	top := -pos.Offset - int(p.heights.Prefix(pos.First))
	if !pos.BeforeEnd {
		top = -max(0, int(p.heights.Total())-p.viewHeight)
	}
	var seen []model.MessageID
	for row := pos.First; row < pos.First+pos.Count; row++ {
		i := row - above
		if i < 0 || i >= len(p.messages) {
			continue
		}
		from, to := top+int(p.heights.Prefix(row)), top+int(p.heights.Prefix(row+1))
		at := (from + to) / 2
		if kind == model.UnreadReactions {
			at = max(from, to-gtx.Dp(20))
		}
		if at < 0 || at > p.viewHeight {
			continue
		}
		see := func(m model.Message) {
			if slices.Contains(ids, m.Key.MessageID) && !(kind == model.UnreadMentions && m.MediaUnread && listenable(m)) {
				seen = append(seen, m.Key.MessageID)
			}
		}
		see(p.messages[i])
		for _, part := range p.messages[i].Attachments {
			if part.Key != p.messages[i].Key {
				see(part)
			}
		}
	}
	return seen
}

// layoutMarkButtons draws the buttons to the unread mentions and reactions one
// over another, up from at, the place of the lowest, step apart. They come and
// go as WebK's do: a button fades in on its way up to its place, and those
// over it make room.
func (p *chatPage) layoutMarkButtons(gtx layout.Context, base, at image.Point, btn, step int, l localization.Catalog) (top int) {
	b := &p.marks
	snap := !b.seen.next(gtx)
	for kind := range model.UnreadMarks {
		count, ids := p.marked(kind)
		on := len(ids) > 0 && !markHidden(gtx, kind)
		if on && b.buttons[kind].Clicked(gtx) {
			p.goToMark(kind)
		}
		shown, lift := &b.shown[kind], &b.lift[kind]
		if snap {
			*shown, *lift = wdk.FloatTween{}, wdk.FloatTween{}
		}
		opacity := shown.AnimateFor(gtx, wdk.AnimationCounter, boolFloat(on))
		if opacity <= 0 && !on {
			*lift = wdk.FloatTween{}
			continue
		}
		place := float32(base.Y - at.Y)
		if opacity <= 0 {
			// It rises from under its place.
			*lift = wdk.FloatTween{}
			lift.AnimateFor(gtx, wdk.AnimationCounter, place-float32(step)/2)
		}
		if !on {
			place -= float32(step) / 2
			count = b.count[kind].count
		}
		y := base.Y - int(lift.AnimateFor(gtx, wdk.AnimationCounter, place)+.5)
		bgtx := gtx
		if !on {
			bgtx = gtx.Disabled()
		}
		func() {
			if opacity < 1 {
				defer paint.PushOpacity(gtx.Ops, opacity).Pop()
			}
			p.layoutMarkButton(bgtx, image.Pt(at.X, y), btn, kind, count, snap || !on || opacity <= 0, l)
		}()
		if on {
			at.Y -= step
		}
	}
	return at.Y
}

// layoutMarkButton draws the button of kind, side btn, with its count over its
// top edge.
func (p *chatPage) layoutMarkButton(gtx layout.Context, at image.Point, btn int, kind model.UnreadMark, count int, snap bool, l localization.Catalog) {
	b := &p.marks
	if _, ok := b.presses[kind].Update(gtx, &b.tags[kind]); ok {
		b.open, b.kind, b.from = true, kind, at
		b.menu = contextMenu{}
	}
	sc := scheme(gtx)
	offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
		size := image.Pt(btn, btn)
		style := surfaceStyle{radius: btn / 2, background: sc.SurfaceContainerHigh, content: sc.SurfaceVariant.OnColor, button: markLabel(kind, l)}
		dims := b.buttons[kind].Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
			px := gtx.Dp(jumpIconSize)
			return offset(gtx, image.Pt((btn-px)/2, (btn-px)/2), func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
					return markIcon(kind)(gtx, sc.SurfaceVariant.OnColor)
				})
			})
		})
		macro := op.Record(gtx.Ops)
		badge := b.count[kind].layout(gtx, count, snap, sc.Primary.Color, sc.Primary.OnColor)
		call := macro.Stop()
		offset(gtx, image.Pt((btn-badge.X)/2, -badge.Y/2), func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return layout.Dimensions{Size: badge}
		})
		pass := pointer.PassOp{}.Push(gtx.Ops)
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &b.tags[kind])
		area.Pop()
		pass.Pop()
		return dims
	})
}

// layoutMarkMenu draws the menu a right click on a button opens, which reads
// all of its kind.
func (p *chatPage) layoutMarkMenu(gtx layout.Context, l localization.Catalog) {
	b := &p.marks
	for b.open {
		ev, ok := gtx.Event(pointer.Filter{Target: &b.dismiss, Kinds: pointer.Press}, key.Filter{Name: key.NameEscape})
		if !ok {
			break
		}
		if e, isKey := ev.(key.Event); !isKey || e.State == key.Press {
			b.open = false
		}
	}
	if b.open && b.item.Clicked(gtx) {
		b.open = false
		p.readMarks(b.kind)
	}
	size := gtx.Constraints.Max
	if b.open {
		area := clip.Rect{Max: size}.Push(gtx.Ops)
		event.Op(gtx.Ops, &b.dismiss)
		area.Pop()
	} else {
		defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	}
	text := l.T("marks.read_mentions")
	if b.kind == model.UnreadReactions {
		text = l.T("marks.read_reactions")
	}
	width := min(gtx.Dp(menuWidth), max(0, size.X-2*gtx.Dp(8)))
	rect, corner := b.menu.Place(gtx, b.from, size, image.Pt(width, 2*gtx.Dp(menuPadding)+gtx.Dp(menuItemHeight)))
	radius := gtx.Dp(12)
	b.menu.Layout(gtx, b.open, rect, corner, radius, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		size := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, p.menuBackdrop(), size, b.menu.bounds.Min, sc.SurfaceContainerHigh, radius)
		event.Op(gtx.Ops, &b.menu)
		row := image.Rect(0, gtx.Dp(menuPadding), size.X, gtx.Dp(menuPadding)+gtx.Dp(menuItemHeight))
		inRect(gtx, row, func(gtx layout.Context) layout.Dimensions {
			style := surfaceStyle{background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: text}
			return b.item.Layout(gtx, gtx.Constraints.Max, style, func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							px := gtx.Dp(20)
							return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions {
								return iconRead(gtx, sc.SurfaceVariant.OnColor)
							})
						}),
						layout.Rigid(layout.Spacer{Width: 12}.Layout),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min = image.Point{}
								return label(gtx, text, token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
							})
						}),
					)
				})
			})
		})
		return layout.Dimensions{Size: size}
	})
}

// readMarks marks all of kind in the open chat read.
func (p *chatPage) readMarks(kind model.UnreadMark) {
	b := &p.marks
	marker, ok := p.source.(model.UnreadMarker)
	if !ok || b.failed != nil {
		return
	}
	failed, chat, invalidate := make(chan error, 1), p.chat, p.invalidate
	b.failed = failed
	go func() {
		defer invalidate()
		defer crash.Recover("read marks", func(e *crash.Panic) { failed <- e })
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		failed <- marker.ReadMarked(ctx, chat, kind)
	}()
}
