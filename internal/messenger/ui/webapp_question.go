// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"io"
	"time"

	"gio-mw/defaults"
	"gio-mw/exp/appearance"
	"gio-mw/token"

	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/miniapps"
)

// What a Mini App asks of the user is asked under its page, where the page
// lies in the client's window (webapp_window.go), and in a window of its own
// elsewhere, as a login is: the browser covers the client's.

// clipboardWait is how long the system may take to give the clipboard. An
// empty one may tell nothing.
const clipboardWait = time.Second

// appQuestion draws one question, and answers it once.
type appQuestion struct {
	q *miniapps.Question
	l localization.Catalog
	// title, text and detail are what is asked; buttons answer it, the one
	// at no refusing where the question is the client's own.
	title, text, detail string
	buttons             []miniapps.PopupButton
	clicks              []surface
	no                  int
	// reading is until when the clipboard agreed to is waited for.
	reading  time.Time
	answered bool
}

func newAppQuestion(q *miniapps.Question, l localization.Catalog, phone string) *appQuestion {
	d := &appQuestion{q: q, l: l, no: -1}
	own := func(title, text, yes string) {
		d.title, d.text = l.T(title), l.T(text)
		d.no = 0
		d.buttons = []miniapps.PopupButton{{Type: "cancel"}, {Type: "default", Text: l.T(yes)}}
	}
	switch q.Kind {
	case miniapps.AskPopup:
		d.title, d.text, d.buttons = q.Title, q.Text, q.Buttons
	case miniapps.AskWrite:
		own("miniapp.write_title", "miniapp.write", "miniapp.write_allow")
	case miniapps.AskPhone:
		own("miniapp.phone_title", "miniapp.phone", "miniapp.phone_share")
		d.detail = phone
	case miniapps.AskClipboard:
		own("miniapp.clipboard_title", "miniapp.clipboard", "miniapp.write_allow")
	}
	d.clicks = make([]surface, len(d.buttons))
	return d
}

// caption is the text of button i.
func (d *appQuestion) caption(i int) string {
	switch b := d.buttons[i]; b.Type {
	case "ok":
		return "OK"
	case "close":
		return d.l.T("window.close")
	case "cancel":
		return d.l.T("history.cancel")
	default:
		return b.Text
	}
}

func (d *appQuestion) reply(r miniapps.Reply) {
	d.answered = true
	d.q.Reply(r)
}

// refuse closes the question with no answer.
func (d *appQuestion) refuse() {
	if !d.answered {
		d.reply(miniapps.Reply{No: true})
	}
}

// Update takes what the user did, and drops a question of an app that is gone.
func (d *appQuestion) Update(gtx layout.Context) {
	if d.answered {
		return
	}
	select {
	case <-d.q.Done():
		d.refuse()
		return
	default:
	}
	if !d.reading.IsZero() {
		d.read(gtx)
		return
	}
	for i := range d.clicks {
		if !d.clicks[i].Clicked(gtx) {
			continue
		}
		switch {
		case i == d.no:
			d.refuse()
		case d.q.Kind == miniapps.AskClipboard:
			d.reading = gtx.Now.Add(clipboardWait)
			gtx.Execute(clipboard.ReadCmd{Tag: d, Types: []string{clipboard.TypeText}})
			gtx.Execute(op.InvalidateCmd{At: d.reading})
		default:
			d.reply(miniapps.Reply{Button: d.buttons[i].ID})
		}
		return
	}
}

// read answers with the clipboard's text once the system gives it.
func (d *appQuestion) read(gtx layout.Context) {
	for {
		ev, ok := gtx.Event(transfer.TargetFilter{Target: d, Type: clipboard.TypeText})
		if !ok {
			break
		}
		if e, ok := ev.(transfer.DataEvent); ok {
			r := e.Open()
			text, err := io.ReadAll(r)
			r.Close()
			if err == nil {
				d.reply(miniapps.Reply{Text: string(text)})
				return
			}
		}
	}
	if !gtx.Now.Before(d.reading) {
		d.reply(miniapps.Reply{})
	}
}

func (d *appQuestion) Layout(gtx layout.Context) layout.Dimensions {
	sc := scheme(gtx)
	var rows []layout.FlexChild
	add := func(text string, style token.Typestyle, color token.MatColor, lines int) {
		if text == "" {
			return
		}
		if len(rows) > 0 {
			rows = append(rows, vspace(4))
		}
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, style, color, lines)
		}))
	}
	if d.q.Shown == nil {
		// Under the page the app's name is over it.
		add(d.q.App, token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
	}
	add(d.title, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
	add(d.text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
	add(d.detail, token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
	rows = append(rows, vspace(8), layout.Rigid(d.layoutButtons))
	macro := op.Record(gtx.Ops)
	dims := layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	call := macro.Stop()
	defer clip.Rect{Max: dims.Size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, d)
	call.Add(gtx.Ops)
	return dims
}

// layoutButtons draws the buttons at the end of a row, or under each other
// where their texts are too long for one.
func (d *appQuestion) layoutButtons(gtx layout.Context) layout.Dimensions {
	if !d.reading.IsZero() {
		gtx = gtx.Disabled()
	}
	calls := make([]op.CallOp, len(d.buttons))
	sizes := make([]image.Point, len(d.buttons))
	var row, column image.Point
	for i, b := range d.buttons {
		macro := op.Record(gtx.Ops)
		in := gtx
		in.Constraints.Min = image.Point{}
		if b.Type == "destructive" {
			sizes[i] = textButtonColor(in, &d.clicks[i], d.caption(i), scheme(gtx).Error.Color).Size
		} else {
			sizes[i] = textButton(in, &d.clicks[i], d.caption(i)).Size
		}
		calls[i] = macro.Stop()
		row = image.Pt(row.X+sizes[i].X, max(row.Y, sizes[i].Y))
		column = image.Pt(max(column.X, sizes[i].X), column.Y+sizes[i].Y)
	}
	width := gtx.Constraints.Max.X
	stacked := row.X > width
	at := image.Pt(max(width-row.X, 0), 0)
	for i, call := range calls {
		if stacked {
			at.X = max(width-sizes[i].X, 0)
		}
		offset(gtx, at, func(gtx layout.Context) layout.Dimensions {
			call.Add(gtx.Ops)
			return layout.Dimensions{Size: sizes[i]}
		})
		if stacked {
			at.Y += sizes[i].Y
		} else {
			at.X += sizes[i].X
		}
	}
	if stacked {
		return layout.Dimensions{Size: image.Pt(width, column.Y)}
	}
	return layout.Dimensions{Size: image.Pt(width, row.Y)}
}

// questionWindow is a question in a window of its own, over the browser the
// app is in.
type questionWindow struct {
	w   *appwindow.Window
	app *App
	d   *appQuestion

	theme      *token.Theme
	themeFonts uint64
	dark       bool
}

const questionWidth, questionInset = unit.Dp(420), unit.Dp(24)

func (x *questionWindow) Theme(gtx layout.Context) *token.Theme {
	mode := x.app.themeMode()
	dark := mode == themeDark || mode == themeAuto && x.w.Appearance.Scheme() == appearance.Dark
	if v := defaults.FontsVersion(); x.theme == nil || v != x.themeFonts || dark != x.dark {
		x.themeFonts, x.dark = v, dark
		x.theme = defaults.NewTheme(gtx, appColors{}.scheme(dark))
	}
	x.w.SetFrameDark(dark)
	x.w.SetFrameColor(x.theme.Scheme.Surface.Color.AsNRGBA())
	return x.theme
}

func (x *questionWindow) Update(gtx layout.Context) {
	x.d.Update(gtx)
	if x.d.answered {
		x.w.Perform(system.ActionClose)
	}
}

func (x *questionWindow) Layout(gtx layout.Context) {
	paint.Fill(gtx.Ops, scheme(gtx).Surface.Color.AsNRGBA())
	layout.UniformInset(questionInset).Layout(gtx, x.d.Layout)
}

// askForApp asks the user what an app asks of them.
func (a *App) askForApp(gtx layout.Context, q *miniapps.Question) {
	w := a.mini
	phone := ""
	if w.me != nil {
		phone = contactPhone(w.me().Phone)
	}
	d := newAppQuestion(q, a.catalog(), phone)
	if q.Shown != nil {
		for _, x := range w.windows {
			if x.page == q.Shown {
				x.question = d
				a.window.Invalidate()
				return
			}
		}
		d.refuse()
		return
	}
	if a.openWindow == nil {
		d.refuse()
		return
	}
	macro := op.Record(gtx.Ops)
	in := gtx.Disabled()
	in.Constraints = layout.Constraints{Max: image.Pt(gtx.Dp(questionWidth)-2*gtx.Dp(questionInset), gtx.Dp(4096))}
	dims := d.Layout(in)
	macro.Stop() // measured, not drawn
	height := unit.Dp(float32(dims.Size.Y)/gtx.Metric.PxPerDp) + 2*questionInset
	var win *appwindow.Window
	var stop func() bool
	a.openWindow(appwindow.Spec{
		Options: appwindow.Options{Title: q.App, Width: questionWidth, Height: height, TopMost: true, QuitOnEscape: true, Locale: a.Locale()},
		Build: func(built *appwindow.Window) appwindow.Content {
			win = built
			stop = q.WhenDone(win.Invalidate)
			return &questionWindow{w: win, app: a, d: d}
		},
		Closed: func() {
			if stop != nil {
				stop()
			}
			d.refuse()
		},
	})
}
