// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"gio-mw/wdk/keynav"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/event"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/widget"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// keyWindow is the client's window on the demo's store, with the keyboard as
// the window gives it: keys go to what is drawn, and Tab nobody took moves
// the focus.
type keyWindow struct {
	*walletApp
	router input.Router
	nav    keynav.Nav
	// only, when set, is drawn in place of the client.
	only func(gtx layout.Context)
}

func newKeyWindow(t *testing.T, sec section) *keyWindow {
	w := &keyWindow{walletApp: newWalletApp(t, image.Pt(1100, 900))}
	w.app.openSection(w.context(), sec)
	w.frames(40)
	return w
}

func (w *keyWindow) frame() {
	gtx := w.context()
	gtx.Source = w.router.Source()
	w.app.window.Motion.Frame(gtx)
	keynav.Layout(gtx, &w.nav, func(gtx layout.Context) {
		if w.only != nil {
			w.only(gtx)
			return
		}
		w.app.Update(gtx)
		w.app.Layout(gtx)
	})
	w.router.Frame(gtx.Ops)
	w.router.WakeupTime() // asked after each frame, as the window does
}

// newPickerWindow is a window of draw alone.
func newPickerWindow(t *testing.T, draw func(gtx layout.Context)) *keyWindow {
	return &keyWindow{walletApp: newWalletApp(t, image.Pt(900, 700)), only: draw}
}

// write types text into what has the keyboard.
func (w *keyWindow) write(text string) {
	w.router.Queue(key.EditEvent{Text: text})
	w.frames(4)
}

func (w *keyWindow) frames(n int) {
	for range n {
		w.frame()
	}
}

// press presses a key and lets it go, and draws what it does.
func (w *keyWindow) press(name key.Name) {
	w.router.Queue(key.Event{Name: name, State: key.Press})
	w.frame()
	w.router.Queue(key.Event{Name: name, State: key.Release})
	w.frames(4)
}

func (w *keyWindow) tab(dir key.FocusDirection) {
	mods := key.Modifiers(0)
	if dir == key.FocusBackward {
		mods = key.ModShift
	}
	w.router.Queue(input.SystemEvent{Event: key.Event{Name: key.NameTab, Modifiers: mods, State: key.Press}})
	if _, taken := w.router.WakeupTime(); !taken {
		w.router.MoveFocus(dir)
		w.router.RevealFocus(image.Rectangle{Max: w.size})
	}
	w.frames(4)
}

func (w *keyWindow) focus(tag event.Tag) {
	w.router.Source().Execute(key.FocusCmd{Tag: tag})
	w.frames(3)
}

func (w *keyWindow) focused(tag event.Tag) bool { return w.router.Source().Focused(tag) }

// until draws frames until done.
func (w *keyWindow) until(what string, done func() bool) {
	w.t.Helper()
	waitFor(w.t, what, w.frame, done)
}

// click clicks what is at.
func (w *keyWindow) click(at f32.Point) {
	w.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
	w.frame()
	w.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	w.frames(30)
}

// rightClick opens the menu of what is at.
func (w *keyWindow) rightClick(at f32.Point) {
	w.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at})
	w.frame()
	w.router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	w.frames(30)
}

// focusedRow is the chat of the list whose row has the focus, 0 for none.
func (w *keyWindow) focusedRow() int64 {
	for _, id := range w.app.chats.shown {
		if w.focused(&w.app.chats.row(id).click) {
			return id
		}
	}
	return 0
}

// rowBounds is where the row of a chat is: its story and its header have the
// same name.
func (w *keyWindow) rowBounds(id int64) image.Rectangle {
	w.t.Helper()
	for _, n := range semanticsOf(&w.router).controls(semantic.Button, w.app.catalog().ChatTitle(chatOf(w.t, w.app, id))) {
		if b := n.Desc.Bounds; b.Dy() == 80 && b.Dx() > 200 {
			return b
		}
	}
	w.t.Fatalf("no row of chat %d", id)
	return image.Rectangle{}
}

// where tells what has the focus, for a failure.
func (w *keyWindow) where() string {
	states := map[input.SemanticID]input.SemanticState{}
	w.router.SemanticStates(states)
	found := "nothing named"
	semanticsOf(&w.router).walk(func(n input.SemanticNode, _ int) {
		if states[n.ID].Focused {
			found = fmt.Sprintf("%v %q at %v", n.Desc.Class, n.Desc.Label, n.Desc.Bounds)
		}
	})
	return found
}

// Tab leaves the message field, and comes to the list of chats at the chat
// that is open; the arrows go over the rows, which stay in view, and Enter
// opens one, whose message field has the keyboard then. Escape gives it back
// from wherever Tab went.
func TestKeyboardChatList(t *testing.T) {
	w := newKeyWindow(t, folderSection(0, false))
	a := w.app
	w.press(key.NameDownArrow)
	if got := w.focusedRow(); got != a.chats.shown[0] {
		t.Fatalf("with nothing focused, down came to %s", w.where())
	}
	w.press(key.NameEscape)
	first := a.chats.shown[1]
	a.open(chatPick{ID: first})
	field := func(id int64) event.Tag { return &a.history.composer.draft(id).editor }
	w.until("the message field to take the keyboard", func() bool { return w.focused(field(first)) })

	for range 40 {
		w.tab(key.FocusForward)
		if w.focused(nil) {
			t.Fatal("Tab lost the focus")
		}
		if w.focusedRow() != 0 {
			break
		}
	}
	if got := w.focusedRow(); got != first {
		t.Fatalf("Tab came to the row of %d, and chat %d is open", got, first)
	}
	order := []int64{first}
	for range 25 {
		w.press(key.NameDownArrow)
		id := w.focusedRow()
		if id == 0 {
			t.Fatal("down left the list")
		}
		if id == order[len(order)-1] {
			break // The last chat.
		}
		order = append(order, id)
		// In view: the row is within the window.
		b := w.rowBounds(id)
		if b.Min.Y < 0 || b.Max.Y > w.size.Y {
			t.Fatalf("the row of %d has the focus at %v", id, b)
		}
	}
	if len(order) < 8 {
		t.Fatalf("down went over %d rows", len(order))
	}
	w.press(key.NameUpArrow)
	target := w.focusedRow()
	if target != order[len(order)-2] {
		t.Fatalf("up came to %d, want %d", target, order[len(order)-2])
	}
	// On to a chat one can write in.
	for chatOf(t, a, target).Kind != model.KindUser {
		w.press(key.NameUpArrow)
		target = w.focusedRow()
	}
	w.press(key.NameReturn)
	w.until("Enter to open the chat", func() bool { return a.selected == target })
	w.until("the opened chat's field to take the keyboard", func() bool { return w.focused(field(target)) })

	w.tab(key.FocusForward)
	if w.focused(field(target)) || w.focused(nil) {
		t.Fatal("Tab stayed in the message field")
	}
	w.press(key.NameEscape)
	w.until("Escape to give the field the keyboard back", func() bool { return w.focused(field(target)) })
}

func chatOf(t *testing.T, a *App, id int64) model.Chat {
	t.Helper()
	c, ok := chatByID(a.folderDialogs(), id)
	if !ok {
		t.Fatalf("no chat %d", id)
	}
	return c
}

// The arrows go over what the search found while its field has the keyboard,
// and Enter opens the row chosen, or the first.
func TestKeyboardSearchResults(t *testing.T) {
	for _, down := range []int{0, 2} {
		w := newKeyWindow(t, section{kind: sectionSearch})
		a := w.app
		w.focus(&a.chats.search.field)
		w.router.Queue(key.EditEvent{Text: "а"})
		var chats []int64
		w.until("the search to find chats", func() bool {
			chats = chats[:0]
			for _, it := range a.chats.items {
				if it.chat != nil {
					chats = append(chats, it.chat.ID)
				}
			}
			return len(chats) > 3
		})
		for range down {
			w.press(key.NameDownArrow)
		}
		if !w.focused(&a.chats.search.field) {
			t.Fatal("the arrows took the keyboard from the search")
		}
		want := chats[max(down-1, 0)]
		if down > 0 && !a.chats.keys.On(&a.chats.row(want).click) {
			t.Fatalf("%d times down is not on result %d", down, down)
		}
		w.press(key.NameReturn)
		w.until("Enter to open the result", func() bool { return a.selected == want })
	}
}

// The menu of a chat takes the keyboard: the arrows go over its items and
// into the menu of folders beside it and back, Escape closes it, and Enter
// does what the item says.
func TestKeyboardChatMenu(t *testing.T) {
	w := newKeyWindow(t, folderSection(0, false))
	a := w.app
	m := &a.chats.menu
	id := a.chats.shown[2]
	at := center(w.rowBounds(id))
	w.rightClick(at)
	if !m.open {
		t.Fatal("the menu did not open")
	}
	on := func() chatRowAction {
		for _, a := range m.shown {
			if m.menu.keys.On(&m.items[a].click) {
				return a
			}
		}
		return -1
	}
	for i, want := range m.shown {
		w.press(key.NameDownArrow)
		if on() != want {
			t.Fatalf("%d times down is on item %d, want %d", i+1, on(), want)
		}
	}
	w.press(key.NameDownArrow)
	if on() != m.shown[0] {
		t.Fatal("down did not come round")
	}
	if m.nested {
		for on() != chatRowAddFolder {
			w.press(key.NameDownArrow)
		}
		w.press(key.NameRightArrow)
		w.frames(20)
		if !m.nest.open {
			t.Fatal("right did not open the folders")
		}
		w.press(key.NameDownArrow)
		w.press(key.NameLeftArrow)
		if m.nest.open || !m.open {
			t.Fatal("left did not close the folders alone")
		}
	}
	w.press(key.NameEscape)
	if m.open {
		t.Fatal("Escape left the menu open")
	}
	w.frames(20)

	w.rightClick(at)
	for on() != chatRowDelete && on() != chatRowLeave {
		w.press(key.NameDownArrow)
	}
	w.press(key.NameReturn)
	w.until("the dialog that asks to delete the chat", func() bool { return a.removal.modal.Entered() })
}

// Escape, and a press beside them, close the menus that take the keyboard,
// and what had it has it again.
func TestKeyboardMenuCloses(t *testing.T) {
	w := newKeyWindow(t, folderSection(0, false))
	a := w.app
	id := a.chats.shown[2]
	a.open(chatPick{ID: id})
	c := a.history.composer
	field := &c.draft(id).editor
	w.until("the message field to take the keyboard", func() bool { return w.focused(field) })
	message, beside := f32.Pt(800, 600), f32.Pt(520, 700)
	click := func(c *widget.Clickable) func() {
		return func() { c.Click(); w.frames(30) }
	}
	ways := map[string]func(){
		"Escape":            func() { w.press(key.NameEscape) },
		"a press beside it": func() { w.click(beside) },
	}
	for name, menu := range map[string]struct {
		open  func()
		shown *bool
	}{
		"more":    {click(&a.sidebar.more.click), &a.sidebar.moreOpen},
		"message": {func() { w.rightClick(message) }, &a.history.messageMenu.open},
		"header":  {click(&a.history.chatMenu.more.click), &a.history.chatMenu.open},
		"attach":  {click(&c.attach.click), &c.attachOpen},
	} {
		for way, closes := range ways {
			menu.open()
			if !*menu.shown {
				t.Fatalf("%s: the menu did not open", name)
			}
			if w.focused(field) {
				t.Fatalf("%s: the message field kept the keyboard", name)
			}
			closes()
			if *menu.shown {
				t.Errorf("%s: %s left the menu open", name, way)
				w.press(key.NameEscape)
			}
			w.until(name+": the message field to take the keyboard back", func() bool { return w.focused(field) })
		}
	}
}

// Enter in a dialog clicks its main button, but not the Enter that is held
// since it opened the dialog; on another button it is that one's. Tab stays
// in the dialog.
func TestKeyboardDialog(t *testing.T) {
	w := newKeyWindow(t, section{kind: sectionSettings})
	w.app.settings.show(settingsNetwork)
	w.frames(20)
	n, told := &w.app.settings.network, &w.app.settings.toast
	n.dialog.Open()
	w.until("the dialog", n.dialog.Entered)
	in := []*widget.Clickable{&n.cancel.click, &n.confirm.click}
	for i := range 6 {
		w.tab(key.FocusForward)
		if !w.focused(in[i%2]) {
			t.Fatalf("Tab %d left the buttons of the dialog for %s", i+1, w.where())
		}
	}
	w.press(key.NameLeftArrow)
	if !w.focused(in[0]) {
		t.Fatal("left did not come to Cancel")
	}
	confirmed := func() bool { return told.text == w.app.catalog().T("network.done") }
	w.press(key.NameReturn)
	w.until("Enter on Cancel to close the dialog", func() bool { return !n.dialog.Shown() })
	if confirmed() {
		t.Fatal("Enter on Cancel confirmed the dialog")
	}

	n.dialog.Open()
	w.until("the dialog again", n.dialog.Entered)
	for range 4 { // held down
		w.router.Queue(key.Event{Name: key.NameReturn, State: key.Press})
		w.frame()
	}
	w.router.Queue(key.Event{Name: key.NameReturn, State: key.Release})
	w.frames(4)
	if !n.dialog.Shown() || n.dialog.closing {
		t.Fatal("Enter held since before the dialog closed it")
	}
	w.press(key.NameReturn)
	w.until("Enter to confirm the dialog", confirmed)
}

// The pickers of a country and of chats: the arrows choose under the search,
// Enter takes what they chose, and what several are picked for is confirmed
// by Enter in an empty search.
func TestKeyboardPickers(t *testing.T) {
	skipFrames(t)
	l := localization.For("en")
	c := newCountryPicker()
	picked := ""
	w := newPickerWindow(t, func(gtx layout.Context) {
		if iso, ok := c.Layout(gtx, l); ok {
			picked = iso
		}
	})
	c.Open(w.context())
	w.frames(60)
	w.write("ger")
	w.press(key.NameDownArrow)
	w.press(key.NameDownArrow)
	if len(c.shown) < 2 || !c.keys.On(&c.rows[c.shown[1].iso].click) {
		t.Fatalf("two times down is not on the second of %d countries", len(c.shown))
	}
	want := c.shown[1].iso
	w.press(key.NameReturn)
	w.until("Enter to pick the country", func() bool { return picked == want })

	f := &folderSettings{}
	f.peers.reset()
	f.peers.selection = map[int64]bool{}
	for i := range int64(40) {
		f.peers.chats = append(f.peers.chats, model.Chat{ID: i + 1, Kind: model.KindUser, Title: "Friend " + string(rune('A'+i%26)) + string(rune('a'+i/26))})
	}
	f.peers.modal.field = &f.peers.search
	w = newPickerWindow(t, func(gtx layout.Context) {
		if f.peers.modal.Shown() {
			f.layoutPeers(gtx, l)
		}
	})
	f.peers.modal.Open()
	w.frames(60)
	for range 20 {
		w.press(key.NameDownArrow)
	}
	if at := f.peers.list.Position; at.First > 19 || at.First+at.Count <= 19 {
		t.Fatalf("the row chosen is out of view: %d rows from %d", at.Count, at.First)
	}
	w.press(key.NameReturn)
	w.write("Friend Bb")
	w.press(key.NameReturn)
	w.frames(3)
	if len(f.peers.selection) != 2 || !f.peers.selection[20] || !f.peers.selection[28] {
		t.Fatalf("picked %v", f.peers.selection)
	}
	if f.peers.search.Text() != "" {
		t.Fatal("the search kept the name of a chat picked")
	}
	w.press(key.NameReturn)
	w.until("Enter to confirm the chats", func() bool { return !f.peers.modal.Shown() })
	if got := len(f.working.Excluded); got != 2 {
		t.Fatalf("%d chats confirmed", got)
	}
}

// The arrows go over the settings from nothing, with no click before, and
// Enter opens a section and Space switches a switch.
func TestKeyboardSettings(t *testing.T) {
	w := newKeyWindow(t, section{kind: sectionSettings})
	p := w.app.settings
	w.press(key.NameDownArrow)
	if w.focused(nil) {
		t.Fatal("down did not start in the settings")
	}
	row := p.items[settingsNotify]
	for range 40 {
		if w.focused(&row.click) {
			break
		}
		w.press(key.NameDownArrow)
	}
	if !w.focused(&row.click) {
		t.Fatal("down never came to a section's row")
	}
	w.press(key.NameReturn)
	w.until("Enter to open the section", func() bool { return p.section == settingsNotify })
}

// TestRenderKeyboard draws where the keyboard is, in both themes, and saves
// it for looking at:
//
//	KEYBOARD_PNG_DIR=/some/dir go test ./internal/messenger/ui -run RenderKeyboard
func TestRenderKeyboard(t *testing.T) { rendering(t, keyboardRender) }

func keyboardRender(t *testing.T) {
	dir := os.Getenv("KEYBOARD_PNG_DIR")
	if dir == "" {
		t.Skip("set KEYBOARD_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, theme := range map[string]preferences.Theme{"light": preferences.ThemeLight, "dark": preferences.ThemeDark} {
		suffix := "-" + name + ".png"
		w := newKeyWindow(t, folderSection(0, false))
		a := w.app
		if err := w.prefs.SetTheme(theme); err != nil {
			t.Fatal(err)
		}
		save := func(name string) { w.save(filepath.Join(dir, "keyboard-"+name+suffix)) }
		id := a.chats.shown[1]
		a.open(chatPick{ID: id})
		w.frames(60)
		w.focus(&a.chats.row(a.chats.shown[3]).click)
		save("chat-row")
		w.focus(&a.chats.row(id).click)
		save("chat-row-open")
		for _, name := range []string{"sidebar", "head"} {
			dir := key.FocusBackward
			if name == "head" {
				dir = key.FocusForward
			}
			w.focus(&a.chats.row(id).click)
			w.tab(dir)
			save(name)
		}
		a.open(chatPick{ID: 2})
		w.frames(60)
		c := a.history.composer
		m := &c.sendMenu
		w.until("the message field", func() bool { return w.focused(&c.draft(2).editor) })
		w.write("later")
		m.show(w.gtx(), c.targetFor(a.history, true, true))
		w.frames(30)
		w.press(key.NameDownArrow)
		save("send-menu")
		w.press(key.NameReturn)
		w.until("the calendar", func() bool { return m.dialog.modal.Entered() })
		w.focus(&m.dialog.calendar.days[27].click)
		save("calendar")
		w.press(key.NameEscape)
		w.frames(30)
		gifs, err := c.source.(model.ComposerStore).Picker(context.Background(), model.PickerRequest{Tab: model.PickerGIF})
		if err != nil {
			t.Fatal(err)
		}
		c.tab = model.PickerGIF
		c.captionGIF(a.history, gifs.Items[0])
		w.until("the box", func() bool { return c.files.modal.Entered() })
		w.focus(&c.files.emoji.toggle.click)
		w.press(key.NameReturn)
		w.until("the picker", func() bool { return c.files.emoji.drawn && c.files.emoji.picker.pageLoaded })
		w.frames(30)
		w.tab(key.FocusForward)
		w.press(key.NameDownArrow)
		save("caption-emoji")
		c.files.close()
		w.frames(30)
		w.rightClick(center(w.rowBounds(id)))
		w.press(key.NameDownArrow)
		w.press(key.NameDownArrow)
		save("menu")
		w.press(key.NameEscape)
		w.frames(30)
		a.openSection(w.context(), section{kind: sectionSearch})
		w.frames(20)
		w.focus(&a.chats.search.field)
		w.router.Queue(key.EditEvent{Text: "а"})
		w.until("the search", func() bool { return len(a.chats.items) > 3 })
		w.frames(30)
		w.press(key.NameDownArrow)
		w.press(key.NameDownArrow)
		save("search")
		a.openSection(w.context(), section{kind: sectionSettings})
		w.frames(20)
		w.press(key.NameDownArrow)
		w.press(key.NameDownArrow)
		save("settings")
		a.settings.show(settingsVisibility)
		w.frames(30)
		w.press(key.NameDownArrow)
		for i := range 14 {
			w.press(key.NameDownArrow)
			if i == 4 || i == 8 || i == 13 {
				save("controls-" + string(rune('a'+i)))
			}
		}
		a.settings.show(settingsNetwork)
		w.frames(30)
		a.settings.network.dialog.Open()
		w.until("the dialog", a.settings.network.dialog.Entered)
		w.tab(key.FocusForward)
		save("dialog")
	}
}

// save draws the window on a GPU, as it is, and saves it to path, a PNG.
func (w *keyWindow) save(path string) {
	w.t.Helper()
	w.frames(30)
	win, err := headless.NewWindow(w.size.X, w.size.Y)
	if err != nil {
		w.t.Fatal(err)
	}
	defer win.Release()
	w.frame()
	if err := win.Frame(&w.ops); err != nil {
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
