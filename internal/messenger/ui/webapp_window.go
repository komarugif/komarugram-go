// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"

	"gioui.org/io/key"
	"gioui.org/io/system"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
)

// On Android a Mini App has no window of a browser's: its page lies in the
// client's own window, over what Gio draws. It is shown there as a content
// over the main one (appwindow.Host.Overlay), which draws the title and the
// app's buttons around the page. Nothing Gio draws covers the page, so it is
// hidden whenever something else is over the window: a login to confirm, or
// the main window itself, while the app is put away. A bar under the main
// window brings it back.

const (
	awayBarHeight = unit.Dp(48)
	mainButtonBar = unit.Dp(64)
	// noteTime is how long what became of a login is told under the page.
	noteTime = 5 * time.Second
)

// overWindow is what an app asks of the content over the window it is: an
// *appwindow.Window.
type overWindow interface {
	Perform(system.Action)
	Away() bool
	Corner() unit.Dp
	SetFrameColor(color.NRGBA)
}

// miniAppWindow shows one app around its page.
type miniAppWindow struct {
	w    overWindow
	app  *App
	page *miniapps.Shown

	backButton, minimize, leave, main surface
	// note is told under the page until noteEnd, which the frame that first
	// shows it sets.
	note    string
	noteEnd time.Time
	// link is one the app wants opened, asked about under the page, and
	// openLink opens it.
	link                 string
	openLink             func(string)
	linkCancel, linkOpen surface

	// body is the page's place in the content, and at the content's in the
	// window; rect and visible are what the page was told.
	body, at, rect image.Rectangle
	visible        bool
	// radius is of the card the content is in, in pixels, and corner what
	// the page was told of it: 0 while something is drawn under it.
	radius, corner int
}

// awayApp is the bar that stands for an app put away.
type awayApp struct {
	open, close surface
}

// takeMiniApps opens a window for each app the runner started since the last
// frame.
func (a *App) takeMiniApps() {
	w := a.mini
	w.mu.Lock()
	shown := w.shown
	w.shown = nil
	w.mu.Unlock()
	for _, page := range shown {
		if a.openWindow == nil {
			page.Close()
			continue
		}
		var x *miniAppWindow
		a.openWindow(appwindow.Spec{
			Options: appwindow.Options{Title: page.Title, Width: 420, Height: 720, PutAway: true, Locale: a.Locale()},
			Build: func(win *appwindow.Window) appwindow.Content {
				x = &miniAppWindow{w: win, app: a, page: page}
				w.windows = append(w.windows, x)
				return x
			},
			Closed: func() {
				page.Close()
				w.forget(x)
			},
		})
	}
}

func (w *webApps) forget(x *miniAppWindow) {
	for i, other := range w.windows {
		if other == x {
			w.windows = append(w.windows[:i:i], w.windows[i+1:]...)
			return
		}
	}
}

// front is the app shown over the window, nil when there is none.
func (w *webApps) front() *miniAppWindow {
	for i := len(w.windows) - 1; i >= 0; i-- {
		if !w.windows[i].w.Away() {
			return w.windows[i]
		}
	}
	return nil
}

// putAway puts every app away, for the main window to be seen, and returns
// the one that was shown.
func (w *webApps) putAway() *miniAppWindow {
	front := w.front()
	for _, x := range w.windows {
		x.w.Perform(system.ActionMinimize)
	}
	return front
}

// Theme is the main window's: the app was told its colors.
func (x *miniAppWindow) Theme(gtx layout.Context) *token.Theme {
	theme := x.app.Theme(gtx)
	x.w.SetFrameColor(theme.Scheme.Surface.Color.AsNRGBA())
	return theme
}

func (x *miniAppWindow) Update(gtx layout.Context) {
	select {
	case <-x.page.View.Done():
		x.w.Perform(system.ActionClose)
		return
	default:
	}
	if x.page.Back() {
		// The app's own step back comes before the window's.
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); ok && e.State == key.Press {
				x.page.PressBack()
			}
		}
	}
	if x.main.Clicked(gtx) && x.page.Main().Active {
		x.page.PressMain()
	}
	x.page.SetTheme(webAppTheme(gtx))
}

// LayoutTitle draws the bar over the page: the app's back button, its name,
// and the buttons that put it away and close it.
func (x *miniAppWindow) LayoutTitle(gtx layout.Context, closeWindow func()) {
	l := x.app.catalog()
	if x.leave.Clicked(gtx) {
		closeWindow()
	}
	if x.minimize.Clicked(gtx) {
		x.w.Perform(system.ActionMinimize)
	}
	if x.backButton.Clicked(gtx) {
		x.page.PressBack()
	}
	back := x.page.Back()
	layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !back {
					return layout.Dimensions{Size: image.Pt(gtx.Dp(16), 0)}
				}
				return navigationButton(gtx, &x.backButton, iconBack, l.T("settings.back"))
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return label(gtx, x.page.Title, token.TypestyleTitleMedium, scheme(gtx).Surface.OnColor, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, &x.minimize, iconExpandMore, l.T("miniapp.minimize"))
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButton(gtx, &x.leave, iconClose, l.T("window.close"))
			}),
		)
	})
}

func (x *miniAppWindow) Layout(gtx layout.Context) {
	size := gtx.Constraints.Max
	bottom := size.Y
	if main := x.page.Main(); main.Visible {
		bottom = max(bottom-gtx.Dp(mainButtonBar), 0)
		offset(gtx, image.Pt(0, bottom), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(size.X, size.Y-bottom))
			return x.layoutMain(gtx, main)
		})
	}
	bottom = x.layoutNote(gtx, x.layoutLink(gtx, bottom))
	x.body = image.Rect(0, 0, size.X, bottom)
	if !x.page.View.Ready() {
		at := gtx
		at.Constraints = layout.Exact(x.body.Max)
		layout.Center.Layout(at, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, x.app.catalog().T("forum.loading"), token.TypestyleBodyMedium, scheme(gtx).SurfaceVariant.OnColor, 1)
		})
	}
	x.page.SetHeight(int(float32(bottom) / gtx.Metric.PxPerDp))
	// Placed comes only when the content moves, not when what is around the
	// page takes more of it.
	x.radius = gtx.Dp(x.w.Corner())
	x.place()
}

// ask asks the user under the page whether to open link.
func (x *miniAppWindow) ask(link string, open func(string)) {
	x.link, x.openLink = link, open
	x.app.window.Invalidate()
}

// layoutLink draws the question about a link over bottom, and returns where
// it begins.
func (x *miniAppWindow) layoutLink(gtx layout.Context, bottom int) int {
	if x.link == "" {
		return bottom
	}
	if x.linkOpen.Clicked(gtx) {
		x.openLink(x.link)
		x.link = ""
		return bottom
	}
	if x.linkCancel.Clicked(gtx) {
		x.link = ""
		return bottom
	}
	l := x.app.catalog()
	sc := scheme(gtx)
	return x.layoutPanel(gtx, bottom, sc.SurfaceContainerHigh, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("history.external"), token.TypestyleTitleSmall, sc.Surface.OnColor, 2)
			}),
			vspace(4),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, x.link, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 4)
			}),
			vspace(8),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = gtx.Constraints.Max.X
				return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &x.linkCancel, l.T("history.cancel"))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &x.linkOpen, l.T("history.link"))
					}),
				)
			}),
		)
	})
}

// layoutPanel draws w on color across the content, ending at bottom, and
// returns where it begins.
func (x *miniAppWindow) layoutPanel(gtx layout.Context, bottom int, color token.MatColor, w layout.Widget) int {
	macro := op.Record(gtx.Ops)
	in := gtx
	in.Constraints = layout.Constraints{Max: image.Pt(gtx.Constraints.Max.X, bottom)}
	dims := layout.UniformInset(16).Layout(in, w)
	call := macro.Stop()
	top := max(bottom-dims.Size.Y, 0)
	offset(gtx, image.Pt(0, top), func(gtx layout.Context) layout.Dimensions {
		fillRect(gtx, color, image.Pt(gtx.Constraints.Max.X, bottom-top))
		call.Add(gtx.Ops)
		return dims
	})
	return top
}

// layoutNote draws the note over bottom, and returns where it begins.
func (x *miniAppWindow) layoutNote(gtx layout.Context, bottom int) int {
	if x.note == "" {
		return bottom
	}
	if x.noteEnd.IsZero() {
		x.noteEnd = gtx.Now.Add(noteTime)
	}
	if !gtx.Now.Before(x.noteEnd) {
		x.note = ""
		return bottom
	}
	gtx.Execute(op.InvalidateCmd{At: x.noteEnd})
	sc := scheme(gtx)
	return x.layoutPanel(gtx, bottom, sc.InverseSurface.Color, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, x.note, token.TypestyleBodyMedium, sc.InverseSurface.OnColor, 4)
	})
}

// tell shows text under the page for a few seconds.
func (x *miniAppWindow) tell(text string) {
	x.note, x.noteEnd = text, time.Time{}
	x.app.window.Invalidate()
}

// layoutMain draws the app's main button, in the colors it asks for.
func (x *miniAppWindow) layoutMain(gtx layout.Context, b miniapps.MainButton) layout.Dimensions {
	colors := scheme(gtx).Primary
	if c, ok := hexColor(b.Color); ok {
		colors.Color = c
	}
	if c, ok := hexColor(b.TextColor); ok {
		colors.OnColor = c
	}
	if !b.Active {
		gtx = gtx.Disabled()
		// The app's colors may not be told apart once they are faint.
		on := scheme(gtx).Surface.OnColor
		colors.Color, colors.OnColor = on.SetOpacity(token.OpacityLevel4), on.SetOpacity(0.38)
	}
	text := b.Text
	if b.Progress {
		text += " …"
	}
	return layout.Inset{Top: 12, Bottom: 12, Left: 16, Right: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return captionButton(gtx, &x.main, text, 0, colors, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleLabelLarge, colors.OnColor, 1)
		})
	})
}

// hexColor reads "#rrggbb".
func hexColor(s string) (token.MatColor, bool) {
	digits, ok := strings.CutPrefix(s, "#")
	n, err := strconv.ParseUint(digits, 16, 32)
	if !ok || err != nil || len(digits) != 6 {
		return token.MatColor{}, false
	}
	return token.NewMatColorFromHexRGB(uint32(n)), true
}

// Placed takes the place of the content in the window, empty while it is out
// of sight, and puts the page there.
func (x *miniAppWindow) Placed(at image.Rectangle) {
	x.at = at
	x.place()
}

func (x *miniAppWindow) place() {
	rect := x.body.Add(x.at.Min).Intersect(x.at)
	if !rect.Empty() && rect != x.rect {
		x.rect = rect
		x.page.View.SetBounds(rect)
	}
	corner := 0
	if rect.Max.Y == x.at.Max.Y {
		corner = x.radius
	}
	if !rect.Empty() && corner != x.corner {
		x.corner = corner
		x.page.View.SetCorner(corner)
	}
	if visible := !rect.Empty(); visible != x.visible {
		x.visible = visible
		x.page.View.SetVisible(visible)
	}
}

// layoutAwayApp draws the bar of an app put away along the bottom of the
// window, and leaves gtx the rest.
func (a *App) layoutAwayApp(gtx *layout.Context) {
	if a.mini == nil || len(a.mini.windows) == 0 {
		return
	}
	w := a.mini
	if a.dataLocked() || a.windowLocked != nil && a.windowLocked.Load() {
		// What an app shows is as private as the chats.
		w.putAway()
		return
	}
	if w.front() != nil {
		// The bar would show around a card, and a window laid out anew
		// under it.
		return
	}
	x := w.windows[len(w.windows)-1]
	if w.away.close.Clicked(*gtx) {
		x.w.Perform(system.ActionClose)
	}
	if w.away.open.Clicked(*gtx) {
		x.w.Perform(system.ActionRaise)
	}
	size := gtx.Constraints.Max
	height := min(gtx.Dp(awayBarHeight), size.Y)
	bar := *gtx
	bar.Constraints = layout.Exact(image.Pt(size.X, height))
	offset(bar, image.Pt(0, size.Y-height), func(gtx layout.Context) layout.Dimensions {
		return w.away.Layout(gtx, x.page.Title, a.catalog())
	})
	gtx.Constraints = layout.Exact(image.Pt(size.X, size.Y-height))
}

func (b *awayApp) Layout(gtx layout.Context, title string, l localization.Catalog) layout.Dimensions {
	size := gtx.Constraints.Max
	sc := scheme(gtx)
	content := sc.SecondaryContainer.OnColor
	fillRect(gtx, sc.SecondaryContainer.Color, size)
	side := gtx.Dp(48)
	open := image.Pt(max(size.X-side, 0), size.Y)
	in := gtx
	in.Constraints = layout.Exact(open)
	b.open.Layout(in, open, surfaceStyle{background: content.SetOpacity(0), content: content, button: title}, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(open)
		return layout.Inset{Left: 16, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					px := gtx.Dp(24)
					return exact(gtx, image.Pt(px, px), func(gtx layout.Context) layout.Dimensions { return iconBots(gtx, content) })
				}),
				layout.Rigid(layout.Spacer{Width: 12}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
					return label(gtx, title, token.TypestyleLabelLarge, content, 1)
				}),
			)
		})
	})
	offset(gtx, image.Pt(open.X, 0), func(gtx layout.Context) layout.Dimensions {
		return navigationButtonColor(gtx, &b.close, iconClose, l.T("window.close"), content)
	})
	return layout.Dimensions{Size: size}
}
