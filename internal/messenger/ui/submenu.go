// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/f32"
	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/messenger/model"
)

const (
	// submenuGap is between a menu and its submenu.
	submenuGap = 4
	// submenuAim is how long the pointer may stand still over another row on
	// its way to the submenu, as Telegram Desktop's kSubmenuAimDelay.
	submenuAim = 300 * time.Millisecond
	// submenuRows is how many rows there must be room for: with less the
	// owner does without a submenu.
	submenuRows = 3
)

// submenu is a menu beside a row of another, as Telegram Desktop's
// (PopupMenu): it opens as the pointer comes over the row, or on its click,
// and goes when the pointer comes over another row. On its way to the submenu
// the pointer may cross other rows: inside the triangle between where it left
// the row and the submenu's near edge it is taken as still aiming there.
//
// The owner has the menu and its rows, which it numbers. In a frame it calls
// submenuSide to know whether there is room, follow before it takes the clicks
// of its rows, layout after its own menu, and track last. Without room it opens
// something else on a click.
type submenu struct {
	menu contextMenu
	open bool
	row  int
	list scroll.List
	rect image.Rectangle
	left bool
	// moves takes where the pointer is, at, and since when; panel, the
	// presses on the submenu.
	moves, panel byte
	at, apex     f32.Point
	moved        time.Time
	aiming       bool
	// dismissed is the row whose submenu was closed by the keyboard, which
	// the pointer resting on it does not open again.
	dismissed    int
	hasDismissed bool
	// holder has the keyboard while the menu it is of is open. opened is
	// where the pointer was when a click, or a key, opened the submenu: it
	// says nothing until it moves from there.
	holder event.Tag
	opened f32.Point
	still  bool
}

// submenuSide is the side of parent where a submenu of width has room in the
// window of viewport: the right one, or else the left. ok is false for none, or
// for a window too low for it.
func submenuSide(gtx layout.Context, parent image.Rectangle, width int, viewport image.Point) (left, ok bool) {
	margin, gap := gtx.Dp(8), gtx.Dp(submenuGap)
	if viewport.Y < 2*margin+2*gtx.Dp(menuPadding)+submenuRows*gtx.Dp(menuItemHeight) {
		return false, false
	}
	if parent.Max.X+gap+width <= viewport.X-margin {
		return false, true
	}
	return true, parent.Min.X-gap-width >= margin
}

// show opens the submenu of row, at once in place of another's.
func (s *submenu) show(row int) {
	s.hasDismissed = false
	if s.open && s.row == row {
		return
	}
	s.menu = contextMenu{}
	s.list = scroll.List{List: layout.List{Axis: layout.Vertical}}
	s.open, s.row, s.aiming = true, row, false
	s.opened, s.still = s.at, true
}

// dismiss closes the submenu alone, for Escape, and reports whether it was
// open.
func (s *submenu) dismiss() bool {
	if !s.open {
		return false
	}
	s.open, s.dismissed, s.hasDismissed = false, s.row, true
	return true
}

// follow opens and closes the submenu for the row of the menu the pointer is
// over: rowAt is the row at a point of the window, -1 for none, where the
// submenu stays as it is; has tells the rows with one. Where the pointer is
// decides, not the rows' hover, which is of the frame before.
func (s *submenu) follow(gtx layout.Context, rowAt func(image.Point) int, has func(row int) bool) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &s.moves, Kinds: pointer.Move | pointer.Drag | pointer.Enter | pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && e.Position != s.at {
			s.at, s.moved = e.Position, gtx.Now
		}
	}
	if s.still = s.still && s.at == s.opened; s.still && s.open {
		return
	}
	hovered := rowAt(s.at.Round())
	if hovered < 0 || s.open && s.at.Round().In(s.rect) {
		return
	}
	if s.hasDismissed {
		if hovered == s.dismissed {
			return
		}
		s.hasDismissed = false
	}
	if s.open && hovered == s.row {
		s.apex, s.aiming = s.at, true
		return
	}
	if s.open && s.aiming && s.toward() {
		if until := s.moved.Add(submenuAim); gtx.Now.Before(until) {
			gtx.Execute(op.InvalidateCmd{At: until})
			return
		}
	}
	if has(hovered) {
		s.show(hovered)
	} else {
		s.open = false
	}
}

// toward reports whether the pointer is on its way to the submenu.
func (s *submenu) toward() bool {
	near := float32(s.rect.Min.X)
	if s.left {
		near = float32(s.rect.Max.X)
	}
	return inTriangle(s.at, s.apex, f32.Pt(near, float32(s.rect.Min.Y)), f32.Pt(near, float32(s.rect.Max.Y)))
}

func inTriangle(p, a, b, c f32.Point) bool {
	side := func(a, b f32.Point) float32 { return (b.X-a.X)*(p.Y-a.Y) - (b.Y-a.Y)*(p.X-a.X) }
	ab, bc, ca := side(a, b), side(b, c), side(c, a)
	return ab >= 0 && bc >= 0 && ca >= 0 || ab <= 0 && bc <= 0 && ca <= 0
}

// layout draws the submenu over the window of gtx while it is open, and the
// menu it is of, or as it closes: beside parent, its first row at top, where
// the row it is of is. More rows than fit scroll.
func (s *submenu) layout(gtx layout.Context, open bool, parent image.Rectangle, top, rows int, bd *blurBackdrop, row layout.ListElement) {
	viewport := gtx.Constraints.Max
	margin, padding, height := gtx.Dp(8), gtx.Dp(menuPadding), gtx.Dp(menuItemHeight)
	size := image.Pt(gtx.Dp(menuWidth), min(2*padding+rows*height, viewport.Y-2*margin))
	left, ok := submenuSide(gtx, parent, size.X, viewport)
	s.left = left
	x := parent.Max.X + gtx.Dp(submenuGap)
	corner := menuFromTopLeft
	if left {
		x, corner = parent.Min.X-gtx.Dp(submenuGap)-size.X, menuFromTopRight
	}
	y := max(margin, min(top-padding, viewport.Y-margin-size.Y))
	s.rect = image.Rectangle{Min: image.Pt(x, y), Max: image.Pt(x, y).Add(size)}
	radius := gtx.Dp(12)
	s.menu.holder, s.menu.keys.Back = s.holder, s.dismiss
	s.menu.LayoutItems(gtx, open && s.open && ok, s.rect, corner, radius, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, bd, size, s.menu.bounds.Min, scheme(gtx).SurfaceContainerHigh, radius)
		// The submenu takes its own clicks from what is under it.
		event.Op(gtx.Ops, &s.panel)
		return inRect(gtx, image.Rect(0, padding, size.X, size.Y-padding), func(gtx layout.Context) layout.Dimensions {
			return s.list.Layout(gtx, rows, func(gtx layout.Context, i int) layout.Dimensions {
				gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, height))
				return row(gtx, i)
			})
		})
	})
}

// track takes where the pointer is over the window of gtx while open, and
// leaves it to what is under. It goes over both menus.
func (s *submenu) track(gtx layout.Context, open bool) {
	if !open {
		return
	}
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &s.moves)
}

// submenuArrow is the mark at the end of a row that has a submenu.
func submenuArrow(gtx layout.Context, col token.MatColor) layout.Dimensions {
	px := gtx.Dp(20)
	return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconChevron(gtx, col) })
}

// menuCheckRow is a row of a submenu, which checked marks at its end when
// checkable; one not enabled is pale and takes no clicks. folder is whose
// title it is, nil for other words.
func menuCheckRow(gtx layout.Context, s *surface, icon wdk.IconWidget, title string, folder *model.Folder, checkable, checked, enabled bool) layout.Dimensions {
	sc := scheme(gtx)
	row := gtx.Constraints.Max
	iconCol, textCol := sc.SurfaceVariant.OnColor, sc.Surface.OnColor
	if !enabled {
		gtx = gtx.Disabled()
		iconCol, textCol = iconCol.SetOpacity(token.OpacityLevel8), textCol.SetOpacity(token.OpacityLevel8)
	}
	style := surfaceStyle{background: textCol.SetOpacity(0), content: textCol, button: title}
	if checkable {
		style.role, style.checkable, style.selected = semantic.CheckBox, true, checked
	}
	return s.Layout(gtx, row, style, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.Y = row.Y
			mark := func(icon wdk.IconWidget, col token.MatColor) layout.FlexChild {
				return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					px := gtx.Dp(20)
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return icon(gtx, col) })
				})
			}
			children := []layout.FlexChild{
				mark(icon, iconCol),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.W.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						gtx.Constraints.Min = image.Point{}
						return folderTitleLabel(gtx, title, folder, token.TypestyleBodyMedium, textCol)
					})
				}),
			}
			if checkable && checked {
				col := sc.Primary.Color
				if !enabled {
					col = iconCol
				}
				children = append(children, mark(iconCheck, col))
			}
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx, children...)
		})
	})
}
