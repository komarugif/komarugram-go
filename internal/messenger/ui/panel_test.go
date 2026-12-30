// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gio-mw/wdk"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/preferences"
)

// panelWindow is a window with the panel of commands to be opened over it.
type panelWindow struct {
	*settingsWindow
	theme preferences.Theme
}

func newPanelWindow(t *testing.T, theme preferences.Theme, size image.Point) panelWindow {
	w := panelWindow{newSettingsWindow(t, "ru", theme, size), theme}
	w.a.section = section{kind: sectionAll}
	w.draw(3)
	return w
}

// draw draws frames some time apart, for what moves to come to rest.
func (w panelWindow) draw(n int) {
	w.t.Helper()
	for range n {
		time.Sleep(20 * time.Millisecond)
		settleBubble()
		w.router.Frame(w.frame().Ops)
	}
}

// frame lays the window out in its theme.
func (w panelWindow) frame() layout.Context {
	gtx := layout.Context{Ops: new(op.Ops), Source: w.router.Source(), Now: time.Now(), Constraints: layout.Exact(w.size), Metric: unit.Metric{PxPerDp: 1.25, PxPerSp: 1.25}, Values: map[string]any{}}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, appColors{w.a.accent(), false}.scheme(w.theme == preferences.ThemeDark)))
	w.a.Update(gtx)
	w.a.Layout(gtx)
	return gtx
}

func (w panelWindow) press(name key.Name) {
	w.t.Helper()
	w.router.Queue(key.Event{Name: name, Physical: name, State: key.Press}, key.Event{Name: name, Physical: name, State: key.Release})
	w.draw(3)
}

// write opens the panel, if need be, and has text in its field.
func (w panelWindow) write(text string) []string {
	w.t.Helper()
	if !w.a.panel.modal.Shown() {
		w.press(key.NameF1)
	}
	w.a.panel.field.SetText("")
	w.draw(1)
	w.router.Queue(key.EditEvent{Text: text})
	w.draw(3)
	for len(w.a.panel.unread) > 0 {
		w.draw(1)
	}
	return w.offered()
}

func (w panelWindow) offered() (out []string) {
	for _, o := range w.a.panel.offers {
		out = append(out, o.text)
	}
	return out
}

func newPanelTest(t *testing.T) panelWindow {
	return newPanelWindow(t, preferences.ThemeLight, image.Pt(1100, 800))
}

// F1 opens the panel with the keyboard in its field, and it finds what the
// client does, the folders and the accounts.
func TestPanelCommands(t *testing.T) {
	w := newPanelTest(t)
	w.press(key.NameF1)
	got := w.offered()
	for _, want := range []string{"Глобальный поиск", "Настройки", "Справка", "Выход", "Избранное", "Личные", "Режим призрака", "Видимость"} {
		if !slices.Contains(got, want) {
			t.Errorf("no %q in %q", want, got)
		}
	}
	if slices.Contains(got, "Вести журнал") {
		t.Error("with nothing written it lists every setting")
	}
	if w.press(key.NameF1); w.a.panel.modal.Shown() && !w.a.panel.modal.closing {
		t.Error("F1 does not close it")
	}
	w.draw(20)
	w.write("избран")
	if w.press(key.NameReturn); w.a.section.kind != sectionSaved {
		t.Errorf("section %+v", w.a.section)
	}
	w.draw(20)
	w.write("справка")
	if w.press(key.NameReturn); w.a.section.kind != sectionSettings || w.a.settings.section != settingsShortcuts {
		t.Errorf("section %+v, of the settings %v", w.a.section, w.a.settings.section)
	}
	w.draw(20)
	if got := w.write("нет такого"); len(got) != 0 {
		t.Errorf("found %q", got)
	}
	w.press(key.NameReturn)
	if w.press(key.NameEscape); w.a.section.kind != sectionSettings {
		t.Error("Escape went to what is under it")
	}
	w.draw(20)
	if w.a.panel.modal.Shown() {
		t.Error("Escape does not close it")
	}
}

// A switch, a box and a choice are changed in the panel, by the page's own
// widgets, and it stays open.
func TestPanelChangesSettings(t *testing.T) {
	w := newPanelTest(t)
	prefs := w.a.preferences
	if got := w.write("секунды"); len(got) != 1 || w.a.panel.offers[0].class != semantic.Switch {
		t.Fatalf("found %q", got)
	}
	w.press(key.NameReturn)
	if !prefs.Global().Look.Seconds || !w.a.panel.offers[0].selected || w.a.panel.modal.closing {
		t.Errorf("seconds %v, told %v", prefs.Global().Look.Seconds, w.a.panel.offers[0].selected)
	}
	if w.press(key.NameReturn); prefs.Global().Look.Seconds {
		t.Error("it is not turned back")
	}
	// The group tells boxes of the same words apart, and is searched too.
	if got := w.write("призрак набор текста"); len(got) != 1 || !strings.HasSuffix(w.a.panel.offers[0].where, "Режим призрака") {
		t.Errorf("found %q", got)
	}
	w.write("тёмная тема")
	w.a.panel.choose(slices.IndexFunc(w.a.panel.offers, func(o offer) bool { return o.class == semantic.RadioButton }))
	if w.press(key.NameReturn); prefs.Global().Theme != preferences.ThemeDark {
		t.Errorf("theme %v", prefs.Global().Theme)
	}
	// In another language it is read anew.
	w.write("english")
	w.press(key.NameReturn)
	if got := w.write("message seconds"); len(got) != 1 {
		t.Errorf("in %s: %q", prefs.Global().Language, got)
	}
}

// What is not changed by a click is gone to: its section opens scrolled to it.
func TestPanelGoesToARow(t *testing.T) {
	w := newPanelTest(t)
	w.write("интенсивность теней")
	w.press(key.NameReturn)
	w.draw(10)
	p := w.a.settings
	if w.a.section.kind != sectionSettings || p.section != settingsAppearance || p.reveal != nil {
		t.Fatalf("section %v, still looked for %v", p.section, p.reveal)
	}
	at := p.lit.bounds.Min.Y - p.list.Position.Offset
	if p.lit.since.IsZero() || at < 0 || at > w.size.Y*3/4 {
		t.Errorf("at %d of %d", at, w.size.Y)
	}
	// The page has it where it was read to be.
	found := false
	for _, n := range semanticsOf(&w.router).labeled("Интенсивность теней: 75%") {
		found = found || max(n.Desc.Bounds.Min.Y-at, at-n.Desc.Bounds.Min.Y) < 80
	}
	if !found {
		t.Errorf("it is not at %d", at)
	}
}

// Everything on the pages is in the panel once, under a name, and reading them
// leaves the page shown as it was.
func TestPanelReadsTheSettings(t *testing.T) {
	w := newPanelTest(t)
	w.a.section = section{kind: sectionSettings}
	w.a.settings.show(settingsVisibility)
	w.draw(2)
	w.a.settings.list.Position.Offset = 300
	w.draw(1)
	w.write("а")
	p := w.a.settings
	if p.section != settingsVisibility || p.list.Position.Offset != 300 || p.layingOut {
		t.Errorf("the page is at %v, %+v", p.section, p.list.Position)
	}
	total := 0
	for s, rows := range w.a.panel.read {
		ids := map[string]bool{}
		for _, r := range rows {
			o := w.a.settingOffer(r, settingsTitles(localization.For("ru")), localization.For("ru"))
			if ids[o.id()] {
				t.Errorf("section %v has two of %q", s, o.id())
			}
			ids[o.id()] = true
			if strings.TrimSpace(r.text) == "" || r.bounds.Empty() || strings.ContainsRune(o.id(), 0) {
				t.Errorf("section %v: %+v", s, r)
			}
		}
		total += len(rows)
	}
	if total < 150 {
		t.Errorf("%d rows", total)
	}
}

// TestRenderPanel saves the panel over the chats, with PANEL_PNG_DIR set.
func TestRenderPanel(t *testing.T) {
	dir := os.Getenv("PANEL_PNG_DIR")
	if dir == "" {
		t.Skip("PANEL_PNG_DIR is not set")
	}
	rendering(t, func(t *testing.T) {
		wide, narrow := image.Pt(1250, 900), image.Pt(450, 900)
		for _, c := range []struct {
			name, query string
			theme       preferences.Theme
			size        image.Point
			hover       string
		}{
			{"commands", "", preferences.ThemeLight, wide, ""},
			{"commands-dark", "", preferences.ThemeDark, wide, "Справка"},
			{"settings", "призрак", preferences.ThemeLight, wide, "Набор текста"},
			{"settings-dark", "сообщен", preferences.ThemeDark, wide, ""},
			{"choice", "тема", preferences.ThemeLight, wide, "Тёмная"},
			{"nothing", "нет такого", preferences.ThemeLight, wide, ""},
			{"narrow", "стикер", preferences.ThemeLight, narrow, ""},
		} {
			w := newPanelWindow(t, c.theme, c.size)
			if c.query == "" {
				w.press(key.NameF1)
			} else {
				w.write(c.query)
			}
			w.draw(30)
			if c.hover != "" {
				w.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(semanticsOf(&w.router).control(t, w.classOf(c.hover), c.hover).Desc.Bounds)})
				w.draw(15)
			}
			w.save(filepath.Join(dir, "panel-"+c.name+".png"))
			w.close()
		}
		w := newPanelWindow(t, preferences.ThemeLight, wide)
		w.write("интенсивность теней")
		w.press(key.NameReturn)
		w.draw(14)
		w.save(filepath.Join(dir, "panel-gone-to.png"))
		w.close()
	})
}

func (w panelWindow) classOf(text string) semantic.ClassOp {
	for _, o := range w.a.panel.offers {
		if o.text == text && o.class != semantic.Unknown {
			return o.class
		}
	}
	return semantic.Button
}

func (w panelWindow) save(path string) {
	w.t.Helper()
	win, err := headless.NewWindow(w.size.X, w.size.Y)
	if err != nil {
		w.t.Fatal(err)
	}
	defer win.Release()
	if err := win.Frame(w.frame().Ops); err != nil {
		w.t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: w.size})
	if err := win.Screenshot(img); err != nil {
		w.t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		w.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		w.t.Fatal(err)
	}
}

// A section that panics as it is read closes the panel, and the window draws on
// where it was.
func TestPanelRecovers(t *testing.T) {
	w := newPanelTest(t)
	notify := w.a.settings.notifyView.get
	w.a.settings.notifyView.get = func() preferences.Notify { panic("broken") }
	w.router.Queue(key.Event{Name: key.NameF1, Physical: key.NameF1, State: key.Press})
	failed := false
	for range 20 {
		func() {
			defer func() {
				if recover() != nil {
					failed = true
					if !w.a.RecoverFrame() {
						t.Error("the window is given up")
					}
				}
			}()
			w.draw(1)
		}()
	}
	if !failed || w.a.panel.modal.Shown() || w.a.section.kind != sectionAll {
		t.Errorf("failed %v, the panel is open %v, section %+v", failed, w.a.panel.modal.Shown(), w.a.section)
	}
	w.a.settings.notifyView.get = notify
	if got := w.write("разрешить звук"); len(got) != 1 {
		t.Errorf("after it: %q", got)
	}
}

// F2 opens and closes the picker of the field shown, and so does the panel;
// without a field it does nothing.
func TestPickerByKey(t *testing.T) {
	w := newPanelTest(t)
	c := w.a.history.composer
	w.press(key.NameF2)
	if c.pickerOpen || slices.Contains(w.write("пикер"), "Эмодзи, стикеры и GIF") {
		t.Error("the picker opens without a chat")
	}
	w.press(key.NameEscape)
	w.a.selected = 2
	w.draw(20)
	if w.press(key.NameF2); !c.pickerOpen {
		t.Fatal("F2 does not open it")
	}
	w.draw(10)
	w.router.Queue(key.EditEvent{Text: "кот"})
	if w.draw(3); c.search.Text() != "кот" {
		t.Errorf("the search has %q", c.search.Text())
	}
	if w.press(key.NameF2); c.pickerOpen {
		t.Error("F2 does not close it")
	}
	w.draw(20)
	w.write("пикер")
	if w.press(key.NameReturn); !c.pickerOpen {
		t.Error("the panel does not open it")
	}
	w.draw(20)
	w.press(key.NameEscape)
	w.a.section = section{kind: sectionSettings}
	w.draw(3)
	if w.press(key.NameF2); c.pickerOpen {
		t.Error("it opens under the settings")
	}
}
