// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

func (h *harness) act(x, y int, buttons tcell.ButtonMask, actions ...tview.MouseAction) string {
	for _, action := range actions {
		h.a.view.MouseHandler()(action, tcell.NewEventMouse(x, y, buttons, 0), func(tview.Primitive) {})
		h.draw()
	}
	return h.draw()
}

func (h *harness) click(x, y int) string {
	return h.act(x, y, tcell.ButtonPrimary, tview.MouseLeftDown, tview.MouseLeftUp, tview.MouseLeftClick)
}

// find is where text is on the screen.
func (h *harness) find(text string) (x, y int) {
	h.t.Helper()
	for y, row := range strings.Split(h.draw(), "\n") {
		if before, _, ok := strings.Cut(row, text); ok {
			return terminal.Width(before), y
		}
	}
	h.t.Fatalf("no %q in\n%s", text, h.draw())
	return 0, 0
}

func (h *harness) clickOn(text string) string {
	h.t.Helper()
	x, y := h.find(text)
	return h.click(x+1, y)
}

func (h *harness) wheel(x, y, notches int) string {
	action := tview.MouseScrollDown
	if notches < 0 {
		action, notches = tview.MouseScrollUp, -notches
	}
	for range notches {
		h.act(x, y, 0, action)
	}
	return h.draw()
}

func TestMouseInTheList(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 40), nil)
	// Both rows of a chat are the chat.
	h.clickOn("До встречи в субботу!")
	if h.a.chat == nil || h.a.chat.chat.Title != "Анна Смирнова" || !h.a.inChat {
		t.Fatal("a click on a chat's last message did not open it")
	}
	h.clickOn("Команда разработки")
	if h.a.chat.chat.Title != "Команда разработки" {
		t.Errorf("opened %q", h.a.chat.chat.Title)
	}
	// The wheel scrolls the list, whichever chat is chosen, until a key.
	h.want(h.press(escape), "Избранное")
	screen := h.wheel(5, 10, 8)
	h.wantNot(screen, "Избранное")
	if h.a.list.selected != h.a.chat.chat.ID {
		t.Error("the wheel changed the choice")
	}
	h.want(h.wheel(5, 10, -40), "Избранное")
	h.wheel(5, 10, 8)
	h.want(h.press(down), "Клуб Go")

	screen = h.clickOn("Личные")
	h.want(screen, "Анна Смирнова")
	h.wantNot(screen, "Клуб Go")
	h.press("/", "мам")
	h.clickOn("Мама")
	if h.a.chat.chat.Title != "Мама" {
		t.Errorf("a click in a search opened %q", h.a.chat.chat.Title)
	}
}

func TestMouseInTheHistory(t *testing.T) {
	store := &pagedStore{Store: mockstore.New(testNow, 0), first: 71, last: 100}
	h := newHarness(t, store, nil)
	h.open("Мама")
	h.press(escape)
	screen := h.wheel(60, 10, -3)
	h.wantNot(screen, "номер 100.")
	if h.a.inChat {
		t.Error("the wheel took the keys to the chat")
	}
	h.clickOn("номер 80.")
	if h.a.chat.selected != 80 || !h.a.inChat {
		t.Errorf("chose %d", h.a.chat.selected)
	}
	h.clickOn("номер 80.")
	if h.a.chat.selected != 0 {
		t.Errorf("a second click left %d chosen", h.a.chat.selected)
	}
	h.wheel(60, 10, -70)
	if store.first != 1 {
		t.Errorf("loaded from %d by the wheel", store.first)
	}
	h.want(h.clickOn("ниже есть ещё"), "номер 100.")
}

func TestMouseOpensMedia(t *testing.T) {
	h := newHarness(t, newPhotoStore(t, 3, 3), nil)
	h.open("Мама")
	h.clickOn("снимок B")
	if h.a.shown != nil || h.a.chat.selected != 2 {
		t.Fatalf("a click on words chose %d", h.a.chat.selected)
	}
	x, y := h.find("снимок B")
	h.click(x+2, y-1)
	h.settle()
	h.want(h.draw(), "снимок B", "Esc закрыть")
	// Its halves step, and beside it is the way out.
	left, top, w, height := h.a.picture.frame.GetRect()
	h.click(left+w-3, top+height/2)
	if got := h.a.shown.message().Key.MessageID; got != 3 {
		t.Errorf("the right half went to %d", got)
	}
	h.settle()
	h.draw()
	left, top, _, height = h.a.picture.frame.GetRect()
	h.click(left+3, top+height/2)
	h.wheel(left+3, top+2, -1)
	h.settle()
	h.draw()
	if got := h.a.shown.message().Key.MessageID; got != 1 {
		t.Errorf("a click and the wheel went to %d", got)
	}
	h.click(5, 10)
	if h.a.shown != nil {
		t.Error("a click beside the picture did not close it")
	}
}

func TestMouseUncoversSpoilers(t *testing.T) {
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: "это тайна здесь", Entities: []model.Entity{{Kind: "spoiler", Offset: 4, Length: 5}}},
	}}
	h := newHarness(t, store, nil)
	h.open("Мама")
	h.wantNot(h.clickOn("здесь"), "тайна")
	h.want(h.clickOn("░░░"), "это тайна здесь")
}

func TestMouseInTheField(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.open("Мама")
	h.press("раз два три", escape)
	x, y := h.find("два")
	h.click(x, y)
	h.want(h.press("и "), "раз и два три")
	// Pressed, and let go of beside the field: what is between is replaced.
	h.act(x, y, tcell.ButtonPrimary, tview.MouseLeftDown)
	h.act(x+30, y, tcell.ButtonPrimary, tview.MouseMove)
	h.act(99, 3, 0, tview.MouseLeftUp)
	h.press("всё")
	if got := h.a.composer().GetText(); got != "раз и всё" && got != "раз всё" {
		t.Errorf("replaced to %q", got)
	}
	if h.a.dragged != nil || h.a.chat.selected != 0 {
		t.Error("the button is still held")
	}
}

func TestMouseInTheSettings(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.press("s")
	h.want(h.clickOn("Режим призрака"), "[x] Режим призрака")
	// Two quick clicks are two.
	x, y := h.find("Режим призрака")
	h.act(x, y, tcell.ButtonPrimary, tview.MouseLeftDown, tview.MouseLeftUp, tview.MouseLeftDoubleClick)
	h.want(h.draw(), "[ ] Режим призрака")
	h.clickOn("Видимость") // A title does nothing.
	h.clickOn("Мышь")
	if !h.a.Preferences.Global().Terminal.NoMouse {
		t.Error("the mouse was not turned off")
	}
	h.press(escape, "a")
	h.clickOn("Second")
	h.settle()
	if h.a.session.ID != "2" {
		t.Errorf("account %s", h.a.session.ID)
	}
}

// In a narrow terminal the chat's name leads back to the list, and what is out
// of sight takes no clicks.
func TestMouseInANarrowTerminal(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.screen.SetSize(50, 20)
	h.draw()
	h.clickOn("Анна Смирнова")
	h.want(h.draw(), "> Сообщение")
	h.click(5, 8)
	if h.a.chat.chat.Title != "Анна Смирнова" || !h.a.inChat {
		t.Error("a click on the history went to the list under it")
	}
	h.want(h.clickOn("Анна Смирнова"), "Избранное")
}

// mouseScreen tells what is asked of the mouse.
type mouseScreen struct {
	tcell.SimulationScreen
	flags chan tcell.MouseFlags
}

func (s mouseScreen) EnableMouse(flags ...tcell.MouseFlags) { s.flags <- flags[0] }
func (s mouseScreen) DisableMouse()                         { s.flags <- 0 }

// The mouse is asked for by the settings, and without the moves of a pointer
// that holds nothing. The clicks come through tview's own loop.
func TestMouseIsAskedFor(t *testing.T) {
	inner := mouseScreen{tcell.NewSimulationScreen(""), make(chan tcell.MouseFlags, 8)}
	if err := inner.Init(); err != nil {
		t.Fatal(err)
	}
	for len(inner.flags) > 0 {
		<-inner.flags
	}
	inner.SetSize(100, 30)
	a := New(Options{Preferences: preferences.Memory(), Accounts: []Account{{ID: "1"}}, Now: func() time.Time { return testNow },
		Open: func(id string, _ func()) (*Session, error) {
			return &Session{ID: id, Store: mockstore.New(testNow, 0)}, nil
		}}, "1")
	ctx, cancel := context.WithCancel(context.Background())
	ended := make(chan error, 1)
	go func() { ended <- a.Run(ctx, terminal.OnScreen(inner, a.Focused)) }()
	if got := <-inner.flags; got != tcell.MouseButtonEvents|tcell.MouseDragEvents {
		t.Errorf("asked for %b", got)
	}
	ask := func(f func() bool) bool {
		answer := make(chan bool, 1)
		a.app.QueueUpdate(func() { answer <- f() })
		return <-answer
	}
	wait := func(what string, f func() bool) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); !ask(f); time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("never: %s", what)
			}
		}
	}
	wait("the list is drawn", func() bool { return len(a.list.chats) > 0 && a.list.rows > 0 })
	inner.InjectMouse(5, 4, tcell.ButtonPrimary, 0)
	inner.InjectMouse(5, 4, tcell.ButtonNone, 0)
	wait("a click opens a chat", func() bool { return a.chat != nil })
	a.Preferences.SetTerminal(preferences.Terminal{NoMouse: true})
	a.later(a.setFocus)
	if got := <-inner.flags; got != 0 {
		t.Errorf("turned off, %b is asked for", got)
	}
	cancel()
	if err := <-ended; err != nil {
		t.Error(err)
	}
}
