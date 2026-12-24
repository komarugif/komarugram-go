// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/color"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"gioui.org/app"
	"gioui.org/io/clipboard"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/system"
	"gioui.org/io/transfer"
	"gioui.org/layout"
	"gioui.org/unit"

	"komarugram/internal/messenger/miniapps"
)

// fakePage is the page of a Mini App over the window.
type fakePage struct {
	bounds     image.Rectangle
	visible    bool
	loading    bool
	done       chan struct{}
	background color.NRGBA
}

func (p *fakePage) SetBounds(r image.Rectangle) { p.bounds = r }
func (p *fakePage) SetCorner(int)               {}
func (p *fakePage) SetBackground(c color.NRGBA) { p.background = c }
func (p *fakePage) SetVisible(on bool)          { p.visible = on }
func (p *fakePage) Ready() bool                 { return !p.loading }
func (p *fakePage) Done() <-chan struct{}       { return p.done }

// fakeOver is the content over the window an app is shown in.
type fakeOver struct {
	away, closed bool
	size         image.Point
}

func (o *fakeOver) Away() bool                { return o.away }
func (o *fakeOver) Corner() unit.Dp           { return 0 }
func (o *fakeOver) SetFrameColor(color.NRGBA) {}
func (o *fakeOver) Option(opts ...app.Option) {
	var cnf app.Config
	for _, opt := range opts {
		opt(unit.Metric{PxPerDp: 1, PxPerSp: 1}, &cnf)
	}
	o.size = cnf.Size
}
func (o *fakeOver) Perform(a system.Action) {
	switch {
	case a&system.ActionClose != 0:
		o.closed = true
	case a&system.ActionMinimize != 0:
		o.away = true
	case a&system.ActionRaise != 0:
		o.away = false
	}
}

const appTitle = 56 // the bar over a content, in dp: appwindow's

// addApp shows an app over h's window, as takeMiniApps does.
func addApp(h *columnHarness, title string, buttons miniapps.Buttons, colors miniapps.Colors, back bool) (*miniAppWindow, *fakePage, *fakeOver) {
	page, over := &fakePage{done: make(chan struct{})}, &fakeOver{}
	x := &miniAppWindow{w: over, app: h.a, page: miniapps.ShownForTest(title, page, buttons, colors, back)}
	h.a.mini.windows = append(h.a.mini.windows, x)
	h.over = func(gtx layout.Context) bool { return layoutApp(gtx, x) }
	return x, page, over
}

// layoutApp draws x over the window as appwindow's layer does, and reports
// whether it is there.
func layoutApp(gtx layout.Context, x *miniAppWindow) bool {
	size := gtx.Constraints.Max
	// As there, told only when it is another one.
	placed := func(at image.Rectangle) {
		if at != x.at {
			x.Placed(at)
		}
	}
	if x.w.Away() {
		placed(image.Rectangle{})
		return false
	}
	x.Update(gtx)
	fillRect(gtx, scheme(gtx).Surface.Color, size)
	title := gtx.Dp(appTitle)
	bar := gtx
	bar.Constraints = layout.Exact(image.Pt(size.X, title))
	x.LayoutTitle(bar, func() { x.w.Perform(system.ActionClose) })
	offset(gtx, image.Pt(0, title), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size.Sub(image.Pt(0, title)))
		x.Layout(gtx)
		return layout.Dimensions{Size: gtx.Constraints.Max}
	})
	placed(image.Rectangle{Min: image.Pt(0, title), Max: size})
	return true
}

func TestMiniAppWindow(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	x, page, over := addApp(h, "Погода", mainButton(miniapps.Button{Visible: true, Active: true, Text: "Готово"}), miniapps.Colors{}, false)
	draw := func() { h.frames(2) }
	press := func(label string) {
		t.Helper()
		pos := center(semanticsOf(&h.router).node(t, label).Desc.Bounds)
		h.router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos},
		)
		draw()
	}
	draw()
	l := h.a.catalog()
	if want := image.Rect(0, appTitle, phoneSize.X, phoneSize.Y-64); page.bounds != want || !page.visible {
		t.Fatalf("the page is at %v (visible %v), want %v, over the main button", page.bounds, page.visible, want)
	}

	// The page is over all Gio draws, so what is told takes its place.
	h.a.appToast(h.a.history, "Вход выполнен")
	draw()
	if page.bounds.Max.Y >= phoneSize.Y-64 {
		t.Errorf("the page, at %v, covers the note", page.bounds)
	}
	x.note = ""
	var opened string
	x.ask("https://example.com/", func(link string) { opened = link })
	draw()
	press(l.T("history.link"))
	if opened != "https://example.com/" || x.link != "" {
		t.Errorf("opened %q, still asks about %q", opened, x.link)
	}

	press(l.T("miniapp.minimize"))
	if !over.away || page.visible {
		t.Fatalf("put away %v, the page visible %v", over.away, page.visible)
	}
	// The bar under the chats brings it back.
	press("Погода")
	if over.away || !page.visible {
		t.Fatalf("put away %v, the page visible %v", over.away, page.visible)
	}
	press(l.T("window.close"))
	if !over.closed {
		t.Error("the cross does not close the app")
	}
}

// The app's own step back comes before the window's, once it asks for one.
func TestMiniAppBack(t *testing.T) {
	for _, back := range []bool{true, false} {
		h := newColumnHarness(t, phoneSize)
		x, _, _ := addApp(h, "Погода", miniapps.Buttons{}, miniapps.Colors{}, back)
		left := false
		h.over = func(gtx layout.Context) bool {
			layoutApp(gtx, x)
			for {
				// The window's own, as appwindow has it after the content.
				ev, ok := gtx.Event(key.Filter{Name: key.NameEscape})
				if !ok {
					return true
				}
				if e, ok := ev.(key.Event); ok && e.State == key.Press {
					left = true
				}
			}
		}
		h.frames(2)
		h.escape()
		if left == back {
			t.Errorf("the app asks for Back: %v, and it is left for the window: %v", back, left)
		}
	}
}

func mainButton(b miniapps.Button) miniapps.Buttons { return miniapps.Buttons{Main: b} }

// askedBy has the app ask q of the user.
func askedBy(q *miniapps.Question) func(*miniAppWindow, *fakePage, *fakeOver) {
	return func(x *miniAppWindow, _ *fakePage, _ *fakeOver) {
		q.Shown = x.page
		x.question = newAppQuestion(q, x.app.catalog(), "+7 900 123-45-67")
	}
}

// What the app asks is asked under its page, which gives it the place, and is
// answered by the button pressed; Back refuses it before the app hears of it.
func TestMiniAppQuestion(t *testing.T) {
	h := newColumnHarness(t, phoneSize)
	x, page, _ := addApp(h, "Погода", miniapps.Buttons{}, miniapps.Colors{}, true)
	replies := make(chan miniapps.Reply, 1)
	reply := func() miniapps.Reply {
		t.Helper()
		select {
		case r := <-replies:
			return r
		case <-time.After(3 * time.Second):
			t.Fatal("the question is not answered")
			return miniapps.Reply{}
		}
	}
	ask := func(q *miniapps.Question) {
		q = miniapps.QuestionForTest(q, func(r miniapps.Reply) { replies <- r })
		askedBy(q)(x, nil, nil)
		h.frames(2)
		if page.bounds.Max.Y >= phoneSize.Y {
			t.Errorf("the page, at %v, covers the question", page.bounds)
		}
	}
	press := func(label string) {
		t.Helper()
		pos := center(semanticsOf(&h.router).node(t, label).Desc.Bounds)
		h.router.Queue(
			pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos},
		)
		h.frames(2)
	}
	h.frames(2)
	l := h.a.catalog()

	popup := func() *miniapps.Question {
		return &miniapps.Question{Kind: miniapps.AskPopup, Text: "Pay?", Buttons: []miniapps.PopupButton{{ID: "pay", Type: "default", Text: "Yes"}, {ID: "no", Type: "cancel"}}}
	}
	ask(popup())
	press("Yes")
	if r := reply(); r.No || r.Button != "pay" {
		t.Errorf("answered %+v", r)
	}
	if page.bounds.Max.Y != phoneSize.Y {
		t.Errorf("the page, at %v, does not take its place back", page.bounds)
	}
	// A popup's own Cancel is one of its buttons, and has an id.
	ask(popup())
	press(l.T("history.cancel"))
	if r := reply(); r.No || r.Button != "no" {
		t.Errorf("answered %+v", r)
	}
	ask(popup())
	h.escape()
	if r := reply(); !r.No {
		t.Errorf("closed, it is answered %+v", r)
	}
	// The client's own Cancel gives the app nothing.
	ask(&miniapps.Question{Kind: miniapps.AskPhone})
	press(l.T("history.cancel"))
	if r := reply(); !r.No {
		t.Errorf("refused, it is answered %+v", r)
	}
	ask(&miniapps.Question{Kind: miniapps.AskClipboard})
	press(l.T("miniapp.write_allow"))
	if len(replies) > 0 {
		t.Error("answered before the clipboard is read")
	}
	h.router.Queue(transfer.DataEvent{Type: clipboard.TypeText, Open: func() io.ReadCloser { return io.NopCloser(strings.NewReader("copied")) }})
	h.frames(2)
	if r := reply(); r.No || r.Text != "copied" {
		t.Errorf("answered %+v", r)
	}
}

func TestHexColor(t *testing.T) {
	if c, ok := hexColor("#1e88e5"); !ok || c.AsNRGBA() != (color.NRGBA{R: 0x1e, G: 0x88, B: 0xe5, A: 0xff}) {
		t.Errorf("read %v, %v", c, ok)
	}
	for _, s := range []string{"", "#fff", "1e88e5", "#1e88e5ff", "#+e88e5", "#zzzzzz"} {
		if _, ok := hexColor(s); ok {
			t.Errorf("%q is read as a color", s)
		}
	}
}

// TestRenderMiniApp saves a Mini App in the client's window with
// MINIAPP_PNG_DIR: loading, with its buttons, with what is told and asked
// under the page, and put away; the pointer over the buttons.
func TestRenderMiniApp(t *testing.T) {
	dir := os.Getenv("MINIAPP_PNG_DIR")
	if dir == "" {
		t.Skip("MINIAPP_PNG_DIR is not set")
	}
	for _, c := range []struct {
		name  string
		dark  bool
		size  image.Point
		hover string
		main  miniapps.Button
		// second is the secondary button.
		second miniapps.Button
		colors miniapps.Colors
		set    func(x *miniAppWindow, page *fakePage, over *fakeOver)
	}{
		{name: "loading", size: phoneSize, set: func(_ *miniAppWindow, p *fakePage, _ *fakeOver) { p.loading = true }},
		{name: "buttons", size: phoneSize, hover: "Свернуть", main: miniapps.Button{Visible: true, Active: true, Text: "Показать прогноз"}},
		{name: "buttons-dark", dark: true, size: phoneSize, hover: "Показать прогноз", main: miniapps.Button{Visible: true, Active: true, Text: "Показать прогноз", Color: "#2e7d32", TextColor: "#ffffff"}},
		{name: "inactive", size: phoneSize, main: miniapps.Button{Visible: true, Progress: true, Text: "Показать прогноз"}},
		{name: "link", size: phoneSize, hover: "Отмена", set: func(x *miniAppWindow, _ *fakePage, _ *fakeOver) {
			x.ask("https://example.com/a/rather/long/address?of=a&page=1", func(string) {})
		}},
		{name: "two-buttons", size: phoneSize, hover: "Отменить", main: miniapps.Button{Visible: true, Active: true, Text: "Показать прогноз"},
			second: miniapps.Button{Visible: true, Active: true, Text: "Отменить", Color: "#e0e0e0", TextColor: "#c62828"}},
		{name: "two-buttons-over-dark", dark: true, size: phoneSize, hover: "Показать прогноз", main: miniapps.Button{Visible: true, Active: true, Text: "Показать прогноз"},
			second: miniapps.Button{Visible: true, Active: true, Text: "Отменить", Position: "top"}, colors: miniapps.Colors{Bottom: "#37474f"}},
		{name: "colors", size: phoneSize, hover: "Закрыть", main: miniapps.Button{Visible: true, Active: true, Text: "Готово"},
			colors: miniapps.Colors{Header: "#2e7d32", Background: "#1b5e20", Bottom: "#2e7d32"},
			set:    func(_ *miniAppWindow, p *fakePage, _ *fakeOver) { p.loading = true }},
		{name: "colors-light-on-dark", dark: true, size: phoneSize, hover: "Свернуть", colors: miniapps.Colors{Header: "#fff59d"}},
		{name: "popup", size: phoneSize, hover: "Не сейчас", set: askedBy(&miniapps.Question{Kind: miniapps.AskPopup, Title: "Оплата", Text: "Списать 10 ⭐ за прогноз на неделю?",
			Buttons: []miniapps.PopupButton{{ID: "never", Type: "destructive", Text: "Никогда"}, {Type: "default", Text: "Не сейчас"}, {Type: "ok"}}})},
		{name: "popup-long-dark", dark: true, size: phoneSize, hover: "Удалить все сохранённые города", set: askedBy(&miniapps.Question{Kind: miniapps.AskPopup, Text: "Что сделать с городами, которые вы сохранили раньше?",
			Buttons: []miniapps.PopupButton{{Type: "destructive", Text: "Удалить все сохранённые города"}, {Type: "default", Text: "Оставить и больше не спрашивать"}, {Type: "cancel"}}})},
		{name: "phone", size: phoneSize, hover: "Отправить", set: askedBy(&miniapps.Question{Kind: miniapps.AskPhone})},
		{name: "write-dark", dark: true, size: phoneSize, hover: "Отмена", set: askedBy(&miniapps.Question{Kind: miniapps.AskWrite})},
		{name: "clipboard", size: phoneSize, hover: "Разрешить", set: askedBy(&miniapps.Question{Kind: miniapps.AskClipboard})},
		{name: "note-dark", dark: true, size: phoneSize, set: func(x *miniAppWindow, _ *fakePage, _ *fakeOver) { x.tell("Вход на example.com выполнен") }},
		{name: "away", size: phoneSize, hover: "Погода", set: func(_ *miniAppWindow, _ *fakePage, o *fakeOver) { o.away = true }},
		{name: "away-dark", dark: true, size: image.Pt(1280, 800), hover: "Закрыть", set: func(_ *miniAppWindow, _ *fakePage, o *fakeOver) { o.away = true }},
	} {
		renderingRun(t, c.name, "MINIAPP_PNG_DIR", func(t *testing.T) {
			h := newColumnHarness(t, c.size)
			h.dark = c.dark
			x, page, over := addApp(h, "Погода", miniapps.Buttons{Main: c.main, Secondary: c.second}, c.colors, true)
			if c.set != nil {
				c.set(x, page, over)
			}
			h.over = func(gtx layout.Context) bool {
				covers := layoutApp(gtx, x)
				if page.visible && !page.loading {
					// Where the page lies.
					offset(gtx, page.bounds.Min, func(gtx layout.Context) layout.Dimensions {
						fillRect(gtx, scheme(gtx).TertiaryContainer.Color, page.bounds.Size())
						return layout.Dimensions{}
					})
				}
				return covers
			}
			h.frames(2)
			if c.hover != "" {
				hoverLabel(t, &h.router, c.hover)
			}
			h.frames(30)
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, "miniapp-"+c.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()
			if err := png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
		})
	}
}
