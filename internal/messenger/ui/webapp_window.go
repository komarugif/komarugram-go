// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"

	"gioui.org/app"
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
	appWidth      = unit.Dp(420)
	appHeight     = unit.Dp(720)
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
	Option(...app.Option)
}

// miniAppWindow shows one app around its page.
type miniAppWindow struct {
	w    overWindow
	app  *App
	page *miniapps.Shown

	backButton, minimize, leave, main, secondary surface
	// note is told under the page until noteEnd, which the frame that first
	// shows it sets.
	note    string
	noteEnd time.Time
	// link is one the app wants opened, asked about under the page, and
	// openLink opens it.
	link                 string
	openLink             func(string)
	linkCancel, linkOpen surface
	// question is what the app asks of the user, under the page too.
	question *appQuestion
	// full is whether the app has the whole screen, and background the color
	// its page was given.
	full       bool
	background color.NRGBA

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
			Options: appwindow.Options{Title: page.Title, Width: appWidth, Height: appHeight, PutAway: true, Locale: a.Locale()},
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
	header := theme.Scheme.Surface.Color
	if c, ok := hexColor(x.page.Colors().Header); ok {
		header = c
	}
	x.w.SetFrameColor(header.AsNRGBA())
	return theme
}

func (x *miniAppWindow) Update(gtx layout.Context) {
	select {
	case <-x.page.View.Done():
		x.w.Perform(system.ActionClose)
		return
	default:
	}
	if d := x.question; d != nil {
		d.Update(gtx)
		if d.answered {
			x.question = nil
		}
	}
	if x.question != nil || x.page.Back() {
		// The question, and then the app's own step back, come before the
		// window's.
		for {
			ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
			if !ok {
				break
			}
			if e, ok := ev.(key.Event); !ok || e.State != key.Press {
				continue
			}
			if x.question != nil {
				x.question.refuse()
				x.question = nil
			} else {
				x.page.PressBack()
			}
		}
	}
	buttons := x.page.Buttons()
	if x.main.Clicked(gtx) && buttons.Main.Active {
		x.page.PressMain()
	}
	if x.secondary.Clicked(gtx) && buttons.Secondary.Active {
		x.page.PressSecondary()
	}
	if full := x.page.Fullscreen(); full != x.full {
		// A card larger than any window takes all of it.
		x.full = full
		size := app.Size(appWidth, appHeight)
		if full {
			size = app.Size(1<<14, 1<<14)
		}
		x.w.Option(size)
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
	fill, ink := scheme(gtx).Surface.Color, scheme(gtx).Surface.OnColor
	if c, ok := hexColor(x.page.Colors().Header); ok {
		fill, ink = c, inkOn(c)
	}
	fillRect(gtx, fill, gtx.Constraints.Max)
	layout.Inset{Left: 4, Right: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				if !back {
					return layout.Dimensions{Size: image.Pt(gtx.Dp(16), 0)}
				}
				return navigationButtonColor(gtx, &x.backButton, iconBack, l.T("settings.back"), ink)
			}),
			layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min = image.Pt(gtx.Constraints.Max.X, 0)
				return label(gtx, x.page.Title, token.TypestyleTitleMedium, ink, 1)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButtonColor(gtx, &x.minimize, iconExpandMore, l.T("miniapp.minimize"), ink)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return navigationButtonColor(gtx, &x.leave, iconClose, l.T("window.close"), ink)
			}),
		)
	})
}

func (x *miniAppWindow) Layout(gtx layout.Context) {
	size := gtx.Constraints.Max
	bottom := size.Y
	bottom = x.layoutButtons(gtx, bottom)
	bottom = x.layoutLink(gtx, bottom)
	if d := x.question; d != nil {
		bottom = x.layoutPanel(gtx, bottom, scheme(gtx).SurfaceContainerHigh, d.Layout)
	}
	bottom = x.layoutNote(gtx, bottom)
	x.body = image.Rect(0, 0, size.X, bottom)
	background := scheme(gtx).Surface.Color
	if c, ok := hexColor(x.page.Colors().Background); ok {
		background = c
	}
	if c := background.AsNRGBA(); c != x.background {
		x.background = c
		x.page.View.SetBackground(c)
	}
	fillRect(gtx, background, x.body.Max)
	if !x.page.View.Ready() {
		at := gtx
		at.Constraints = layout.Exact(x.body.Max)
		layout.Center.Layout(at, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, x.app.catalog().T("forum.loading"), token.TypestyleBodyMedium, inkOn(background), 1)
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

// layoutButtons draws the app's buttons over bottom, the secondary one beside
// the main one or over or under it, and returns where they begin.
func (x *miniAppWindow) layoutButtons(gtx layout.Context, bottom int) int {
	b := x.page.Buttons()
	type entry struct {
		click *surface
		b     miniapps.Button
	}
	var shown []entry
	if b.Main.Visible {
		shown = append(shown, entry{&x.main, b.Main})
	}
	if b.Secondary.Visible {
		second := entry{&x.secondary, b.Secondary}
		if at := b.Secondary.Position; at == "right" || at == "bottom" {
			shown = append(shown, second)
		} else {
			shown = append([]entry{second}, shown...)
		}
	}
	if len(shown) == 0 {
		return bottom
	}
	column := len(shown) > 1 && (b.Secondary.Position == "top" || b.Secondary.Position == "bottom")
	width := gtx.Constraints.Max.X
	height := gtx.Dp(mainButtonBar)
	inset, gap := gtx.Dp(16), gtx.Dp(8)
	size := image.Pt(max(width-2*inset, 0), gtx.Dp(40))
	step := image.Pt(0, size.Y+gap)
	if column {
		height += step.Y
	} else if n := len(shown); n > 1 {
		size.X = max(size.X-gap*(n-1), 0) / n
		step = image.Pt(size.X+gap, 0)
	}
	top := max(bottom-height, 0)
	offset(gtx, image.Pt(0, top), func(gtx layout.Context) layout.Dimensions {
		if c, ok := hexColor(x.page.Colors().Bottom); ok {
			fillRect(gtx, c, image.Pt(width, bottom-top))
		}
		at := image.Pt(inset, gtx.Dp(12))
		for _, e := range shown {
			offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints = layout.Exact(size)
				return layoutAppButton(gtx, e.click, e.b)
			})
			at = at.Add(step)
		}
		return layout.Dimensions{Size: image.Pt(width, bottom-top)}
	})
	return top
}

// layoutAppButton draws one of the app's buttons, in the colors it asks for.
func layoutAppButton(gtx layout.Context, click *surface, b miniapps.Button) layout.Dimensions {
	colors := scheme(gtx).Primary
	if c, ok := hexColor(b.Color); ok {
		colors.Color = c
	}
	if c, ok := hexColor(b.TextColor); ok {
		colors.OnColor = c
	}
	if !b.Active || b.Progress {
		gtx = gtx.Disabled()
		// The app's colors may not be told apart once they are faint.
		on := scheme(gtx).Surface.OnColor
		colors.Color, colors.OnColor = on.SetOpacity(token.OpacityLevel4), on.SetOpacity(0.38)
	}
	text := b.Text
	if b.Progress {
		text += " …"
	}
	return captionButton(gtx, click, text, 0, colors, func(gtx layout.Context) layout.Dimensions {
		return label(gtx, text, token.TypestyleLabelLarge, colors.OnColor, 1)
	})
}

// inkOn is black or white, whichever is read on c.
func inkOn(c token.MatColor) token.MatColor {
	if n := c.AsNRGBA(); 299*int(n.R)+587*int(n.G)+114*int(n.B) > 150_000 {
		return token.NewMatColorFromHexRGB(0x1b1b1f)
	}
	return token.NewMatColorFromHexRGB(0xffffff)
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

// fillScreen hides the system's bars while the app shown has the whole screen.
func (a *App) fillScreen() {
	w := a.mini
	front := w.front()
	if full := front != nil && front.page.Fullscreen(); full != w.full {
		w.full = full
		mode := app.Windowed
		if full {
			mode = app.Fullscreen
		}
		a.window.Option(mode.Option())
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
