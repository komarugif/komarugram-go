// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"komarugram/internal/messenger/account"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/terminal"
)

var testNow = time.Date(2026, 12, 27, 15, 0, 0, 0, time.Local)

// harness is the client on a store, without a terminal.
type harness struct {
	t    *testing.T
	a    *App
	w, h int
}

func newHarness(t *testing.T, store Store, change func(*Options)) *harness {
	t.Helper()
	o := Options{
		Preferences: preferences.Memory(),
		Accounts:    []Account{{ID: "1", Name: "First"}, {ID: "2", Name: "Second"}},
		Open: func(id string, _ func()) (*Session, error) {
			return &Session{ID: id, Store: store}, nil
		},
		Viewable: func(m model.Message) bool { return m.Kind == model.MessagePhoto },
		Now:      func() time.Time { return testNow },
	}
	if change != nil {
		change(&o)
	}
	h := &harness{t: t, a: New(o, "1"), w: 100, h: 30}
	h.settle()
	return h
}

// settle does the next thing work done aside brought.
func (h *harness) settle() {
	h.t.Helper()
	select {
	case f := <-h.a.posts:
		f()
	case <-time.After(10 * time.Second):
		h.t.Fatal("nothing came back")
	}
}

func (h *harness) screen() string { return h.a.Frame(h.w, h.h).String() }

// press takes keys as a terminal sends them, drawing a frame after each.
func (h *harness) press(input ...string) string {
	for _, in := range input {
		var d terminal.Decoder
		for _, k := range append(d.Feed([]byte(in)), d.Flush()...) {
			h.a.Key(k)
			h.screen()
		}
	}
	return h.screen()
}

const (
	up, down, enter, escape = "\x1b[A", "\x1b[B", "\r", "\x1b"
	pageUp, pageDown        = "\x1b[5~", "\x1b[6~"
)

func (h *harness) want(screen string, texts ...string) {
	h.t.Helper()
	for _, text := range texts {
		if !strings.Contains(screen, text) {
			h.t.Errorf("no %q in\n%s", text, screen)
		}
	}
}

func (h *harness) wantNot(screen string, texts ...string) {
	h.t.Helper()
	for _, text := range texts {
		if strings.Contains(screen, text) {
			h.t.Errorf("%q in\n%s", text, screen)
		}
	}
}

func TestListFindsAndOpensChats(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.want(h.screen(), "Анна Смирнова", "До встречи в субботу!", "Команда разработки")
	// The next folder has the private chats alone.
	screen := h.press("\t")
	h.want(screen, "Анна Смирнова")
	h.wantNot(screen, "Команда разработки")
	h.press("\x1b[Z")
	// A search is typed, not taken for commands: "q" is not to quit.
	screen = h.press("/", "мама")
	h.want(screen, "Мама", "Позвони, как освободишься")
	h.wantNot(screen, "Анна Смирнова")
	h.press("q")
	if h.a.quit {
		t.Fatal("a letter of the search quit the client")
	}
	screen = h.press("\x7f", enter)
	if !h.a.inChat || h.a.chat.chat.Title != "Мама" {
		t.Fatalf("Enter did not open the chat found:\n%s", screen)
	}
	h.press(escape, escape)
	h.want(h.screen(), "Анна Смирнова")
	// The key of "q" in the Russian layout.
	if h.press("й"); !h.a.quit {
		t.Error("q did not quit")
	}
}

func (h *harness) open(title string) string {
	h.t.Helper()
	h.press("/", title, enter)
	if h.a.chat == nil {
		h.t.Fatalf("no chat %q", title)
	}
	return h.screen()
}

func TestSendsWhatIsWritten(t *testing.T) {
	store := mockstore.New(testNow, 0)
	h := newHarness(t, store, nil)
	h.open("Мама")
	// A paste of lines is written, not sent line by line.
	screen := h.press("\x1b[200~раз\rдва\x1b[201~", "\x1b\r", "три")
	h.want(screen, "> раз", "  два", "  три")
	h.press(enter)
	h.settle()
	messages := store.History(5).Messages
	if got := messages[len(messages)-1]; got.Text != "раз\nдва\nтри" || !got.Outgoing {
		t.Fatalf("sent %+v", got)
	}
	h.want(h.screen(), "три", "> Сообщение…")
	// Nothing written, nothing sent.
	h.press("  ", enter)
	if n := len(store.History(5).Messages); n != len(messages) {
		t.Errorf("%d messages, want %d", n, len(messages))
	}
	// What was begun in a chat waits there.
	h.press("\x15", "черновик", escape)
	h.open("Анна")
	h.wantNot(h.screen(), "черновик")
	h.press(escape, escape)
	h.open("Мама")
	h.want(h.screen(), "> черновик")
}

// failingStore refuses what is sent.
type failingStore struct{ *mockstore.Store }

func (failingStore) Send(context.Context, int64, model.OutgoingMessage) error {
	return errors.New("FLOOD_WAIT")
}

func TestTextComesBackWhenItIsNotSent(t *testing.T) {
	h := newHarness(t, failingStore{mockstore.New(testNow, 0)}, nil)
	h.open("Мама")
	h.press("важное", enter)
	h.settle()
	h.want(h.screen(), "FLOOD_WAIT", "> важное")
}

func TestReadOnlySendsNothing(t *testing.T) {
	store := &pagedStore{Store: mockstore.New(testNow, 0)}
	h := newHarness(t, store, func(o *Options) { o.ReadOnly = true })
	screen := h.open("Мама")
	h.want(screen, "только чтение", "Режим только для чтения")
	h.press("привет", enter)
	if h.a.editor().text != "" || len(h.a.posts) != 0 {
		t.Error("something was written in read-only mode")
	}
	if store.read != 0 || store.typed != 0 {
		t.Errorf("read up to %d, typed %d times", store.read, store.typed)
	}
}

// pagedStore has a history of a hundred messages, of which it tells the
// pages asked for, as Telegram's store does.
type pagedStore struct {
	*mockstore.Store
	first, last  int // The loaded ones, first 0 for all of the demo's.
	older, newer int
	view         model.Viewport
	read         model.MessageID
	typed        int
}

func (s *pagedStore) message(chat int64, i int) model.Message {
	m := model.Message{Key: model.MessageKey{ChatID: chat, MessageID: model.MessageID(i)}, SenderID: 7, SenderName: "Ольга", Text: fmt.Sprintf("номер %d.", i), Date: testNow.Add(time.Duration(i-100) * time.Minute)}
	if i == 60 {
		m.Text = strings.Repeat("длинное ", 400)
	}
	return m
}

func (s *pagedStore) History(chat int64) model.History {
	if s.first == 0 {
		return s.Store.History(chat)
	}
	h := model.History{HasOlder: s.first > 1, HasNewer: s.last < 100}
	for i := s.first; i <= s.last; i++ {
		h.Messages = append(h.Messages, s.message(chat, i))
	}
	return h
}
func (s *pagedStore) Viewport(int64) (model.Viewport, bool) {
	return s.view, s.view.AnchorMessageID != 0
}
func (s *pagedStore) LoadOlder(int64)                    { s.older++; s.first = max(s.first-20, 1) }
func (s *pagedStore) LoadNewer(int64)                    { s.newer++; s.last = min(s.last+20, 100) }
func (s *pagedStore) SetGhost(model.Ghost)               {}
func (s *pagedStore) Ghost() model.Ghost                 { return model.Ghost{} }
func (s *pagedStore) SetOnline(bool)                     {}
func (s *pagedStore) SendAction(int64, model.ChatAction) { s.typed++ }
func (s *pagedStore) MarkRead(_ int64, id model.MessageID, _ bool) {
	s.read = max(s.read, id)
}

func TestOlderMessagesLoadAsTheHistoryIsScrolled(t *testing.T) {
	store := &pagedStore{Store: mockstore.New(testNow, 0), first: 71, last: 100}
	h := newHarness(t, store, nil)
	screen := h.open("Мама")
	h.want(screen, "номер 100.")
	if store.older != 0 {
		t.Fatal("older messages were asked for at the end of the history")
	}
	if store.read != 100 {
		t.Errorf("read up to %d, want 100", store.read)
	}
	for range 40 {
		before := h.screen()
		screen = h.press(pageUp)
		// The page overlaps the one before by a row, whatever loaded.
		if row := strings.Split(before, "\n")[2]; strings.Contains(row, "номер") && !strings.Contains(screen, strings.TrimSpace(strings.Split(row, "│")[1])) {
			t.Fatalf("a page up lost %q:\n%s", row, screen)
		}
	}
	h.want(screen, "номер 1.", "ниже есть ещё сообщения")
	if store.first != 1 {
		t.Errorf("loaded from %d", store.first)
	}
	for range 40 {
		screen = h.press(pageDown)
	}
	h.want(screen, "номер 100.")
	h.wantNot(screen, "ниже есть ещё сообщения")
}

// A chat with unread messages opens at the first of them, and the ones
// after it load as they are read.
func TestOpensAtTheFirstUnread(t *testing.T) {
	store := &pagedStore{Store: mockstore.New(testNow, 0), first: 11, last: 50, view: model.Viewport{AnchorMessageID: 21}}
	h := newHarness(t, store, nil)
	screen := h.open("Мама")
	h.want(screen, "номер 21.")
	h.wantNot(screen, "номер 20.", "номер 50.")
	if store.read < 21 || store.read >= 50 {
		t.Errorf("read up to %d", store.read)
	}
	// Out of sight nothing is read.
	h.press("\x1b[O")
	was := store.read
	h.press(pageDown)
	if store.read != was {
		t.Errorf("read up to %d without the keyboard, was %d", store.read, was)
	}
	h.press("\x1b[I")
	if store.read == was {
		t.Error("nothing was read with the keyboard back")
	}
	for range 40 {
		screen = h.press(pageDown)
	}
	h.want(screen, "номер 100.")
	if store.read != 100 {
		t.Errorf("read up to %d, want 100", store.read)
	}
}

// Each message can be chosen, a long one is read whole on the way, and the
// chosen one is always on the screen.
func TestChoosesMessages(t *testing.T) {
	store := &pagedStore{Store: mockstore.New(testNow, 0), first: 41, last: 100}
	h := newHarness(t, store, nil)
	h.open("Мама")
	seen := map[model.MessageID]bool{}
	for range 200 {
		h.press(up)
		id := h.a.chat.selected
		seen[id] = true
		if !strings.Contains(h.screen(), "▌") {
			t.Fatalf("message %d is chosen out of sight:\n%s", id, h.screen())
		}
	}
	for i := 41; i <= 100; i++ {
		if !seen[model.MessageID(i)] {
			t.Errorf("message %d was passed over", i)
		}
	}
	for range 300 {
		h.press(down)
	}
	if h.a.chat.selected != 0 || !h.a.chat.following {
		t.Errorf("down past the last message: chosen %d, at the end %v", h.a.chat.selected, h.a.chat.following)
	}
}

// oneStore has a history of the messages given.
type oneStore struct {
	*mockstore.Store
	messages []model.Message
}

func (s *oneStore) History(int64) model.History { return model.History{Messages: s.messages} }

func TestMessagesAreSafeToShow(t *testing.T) {
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, SenderName: "Зло\x1b[2J", Text: "до\x1b]0;x\x07после",
			Reactions: []model.Reaction{{Emoji: "\x1b[31m", Count: 1}}},
		{Key: model.MessageKey{MessageID: 2}, Date: testNow, Text: "👋 тайна здесь",
			Entities: []model.Entity{{Kind: "spoiler", Offset: 3, Length: 5}, {Kind: "url", Offset: 9, Length: 5, URL: "https://example.org/"}}},
	}}
	h := newHarness(t, store, nil)
	screen := h.open("Мама")
	if strings.ContainsAny(screen, "\x1b\x07") {
		t.Errorf("control characters reached the screen: %q", screen)
	}
	h.want(screen, "до]0;xпосле", "👋 ░░░░░ здесь (https://example.org/)")
	h.wantNot(screen, "тайна")
	h.want(h.press(up, "\x10"), "👋 тайна здесь")
}

func TestViewerOpensTheChosenPhoto(t *testing.T) {
	var opened []model.MessageID
	var failure error
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Kind: model.MessagePhoto, Media: &model.MessageMedia{}},
		{Key: model.MessageKey{MessageID: 2}, Date: testNow, Kind: model.MessagePhoto, Media: &model.MessageMedia{}},
		{Key: model.MessageKey{MessageID: 3}, Date: testNow, Text: "текст"},
	}}
	h := newHarness(t, store, func(o *Options) {
		o.View = func(_ Store, m model.Message, known []model.Message) error {
			if len(known) != 3 {
				t.Errorf("%d messages known", len(known))
			}
			opened = append(opened, m.Key.MessageID)
			return failure
		}
	})
	h.open("Мама")
	h.press("\x0f")        // The last photo there is.
	h.press(up, "\x0f")    // The text has none.
	h.press(up, up, enter) // The first photo.
	if fmt.Sprint(opened) != "[2 1]" {
		t.Errorf("opened %v", opened)
	}
	failure = ErrNoDisplay
	h.want(h.press(enter), "Нет графического окружения")
}

func TestSettingsChange(t *testing.T) {
	busy := false
	h := newHarness(t, mockstore.New(testNow, 0), func(o *Options) { o.SettingsBusy = func() bool { return busy } })
	prefs := h.a.Preferences
	h.want(h.press("s"), "Язык: Русский", "[ ] Режим призрака")
	h.want(h.press("\x1b[C"), "Language: English", "[ ] Ghost Mode")
	h.want(h.press(down, down, " "), "[x] ")
	if !prefs.Global().Look.Seconds {
		t.Error("the seconds were not turned on")
	}
	h.press(down, enter, down, enter)
	if g := prefs.Global().Ghost; !g.On || !g.KeepRead {
		t.Errorf("Ghost Mode %+v", g)
	}
	// Another client that runs would write its own over the change.
	busy = true
	h.want(h.press(enter), "KomaruGram runs in a window")
	if !prefs.Global().Ghost.KeepRead {
		t.Error("a setting changed while another client runs")
	}
	h.want(h.press(escape), "Анна Смирнова")
}

// brokenStore is an account that is not connected.
type brokenStore struct {
	*mockstore.Store
	err        error
	reconnects int
}

func (s *brokenStore) ConnectionFailed() error { return s.err }
func (s *brokenStore) Reconnect()              { s.reconnects++; s.err = nil }

func TestTellsWhyAnAccountIsNotConnected(t *testing.T) {
	store := &brokenStore{Store: mockstore.New(testNow, 0), err: fmt.Errorf("run: %w", account.ErrInUse)}
	h := newHarness(t, store, nil)
	h.want(h.screen(), "Аккаунт не подключён", "уже подключён", "Ctrl+R")
	h.wantNot(h.press("\x12"), "Аккаунт не подключён")
	if store.reconnects != 1 {
		t.Errorf("connected again %d times", store.reconnects)
	}
}

func TestSwitchesAccounts(t *testing.T) {
	var log []string
	h := newHarness(t, nil, func(o *Options) {
		o.Open = func(id string, _ func()) (*Session, error) {
			log = append(log, "open "+id)
			return &Session{ID: id, Store: mockstore.New(testNow, 0), Close: func() { log = append(log, "close "+id) }}, nil
		}
	})
	h.open("Мама")
	h.press(escape)
	h.want(h.press("a"), "[x] First", "[ ] Second")
	h.press(down, enter)
	// Chosen while the other one opens, an account waits for its turn.
	h.press("a", up, enter)
	h.settle()
	h.want(h.press("a"), "[ ] First", "[x] Second")
	if h.a.chat != nil {
		t.Error("the chat of the account before is open")
	}
	h.a.close()
	// The one before lets its key go first: two connections end a session.
	if got := strings.Join(log, ", "); got != "open 1, close 1, open 2, close 2" {
		t.Errorf("accounts: %s", got)
	}
}

// Every size draws, a terminal of a few cells too, in every section.
func TestDrawsInAnySize(t *testing.T) {
	h := newHarness(t, mockstore.New(testNow, 0), nil)
	h.open("Анна")
	h.press("слово 日本語 👋")
	for _, keys := range []string{"", escape, "s", escape + "a", escape + "?"} {
		h.press(keys)
		for w := 1; w < 120; w += 7 {
			for _, height := range []int{1, 7, 8, 9, 24} {
				f := h.a.Frame(w, height)
				for y := range height {
					if got := terminal.Width(f.Row(y)); got > w {
						t.Fatalf("%q at %d×%d: row %d is %d wide", keys, w, height, y, got)
					}
				}
				if f.Cursor && (f.CursorX >= w || f.CursorY >= height) {
					t.Fatalf("%q at %d×%d: the cursor is at %d,%d", keys, w, height, f.CursorX, f.CursorY)
				}
			}
		}
	}
}
