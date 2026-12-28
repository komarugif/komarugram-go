// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// searchStore answers searches as it is told to, and has a history of a
// hundred messages of which those about a message revealed load.
type searchStore struct {
	*pagedStore
	asked    []model.SearchQuery
	answer   model.SearchResults
	more     int
	offline  bool
	revealed model.MessageID
	loading  bool
}

func newSearchStore() *searchStore {
	return &searchStore{pagedStore: &pagedStore{Store: mockstore.New(testNow, 0), first: 71, last: 100}}
}

func (s *searchStore) Search(q model.SearchQuery) {
	if n := len(s.asked); n == 0 || s.asked[n-1] != q {
		s.asked = append(s.asked, q)
	}
}

func (s *searchStore) SearchMore() { s.more++ }

func (s *searchStore) SearchResults() model.SearchResults {
	q := s.asked[len(s.asked)-1]
	switch {
	case q.Text == "":
		return model.SearchResults{Query: q}
	case q.Global && s.offline:
		return model.SearchResults{Query: q, Err: model.ErrSearchOffline}
	}
	r := s.answer
	r.Query = q
	return r
}

func (s *searchStore) Reveal(_ int64, id model.MessageID) {
	s.revealed, s.loading = id, true
	s.first, s.last = int(id)-5, int(id)+15
	s.view = model.Viewport{AnchorMessageID: id}
}

func (s *searchStore) History(chat int64) model.History {
	if s.loading {
		return model.History{LoadingOlder: true}
	}
	return s.pagedStore.History(chat)
}

func (s *searchStore) chat(title string) model.Chat {
	chats := s.Store.Chats()
	return chats[slices.IndexFunc(chats, func(c model.Chat) bool { return c.Title == title })]
}

func (s *searchStore) find(title string, ids ...int) {
	c := s.chat(title)
	for _, id := range ids {
		s.answer.Messages = append(s.answer.Messages, model.FoundMessage{Chat: c, Message: s.message(c.ID, id)})
	}
}

// Two slashes search all of Telegram: the chats, a public one among them, and
// the messages, each of which opens its chat at it.
func TestSearchEverywhere(t *testing.T) {
	store := newSearchStore()
	store.answer.Chats = []model.Chat{store.chat("Мама"), {ID: 777, Kind: model.KindChannel, Title: "Публичный номер", Members: 1200}}
	store.find("Команда разработки", 40, 30)
	h := newHarness(t, store, nil)
	h.want(h.press("/"), "ещё раз / — поиск во всём Telegram")
	h.want(h.press("/"), " // ", "Введите запрос")
	screen := h.press("номер")
	h.want(screen, "// номер", "Мама", "Публичный номер", "подписчик", "Команда разработки", "Ольга: номер 40.", "Ольга: номер 30.")
	if last := store.asked[len(store.asked)-1]; last != (model.SearchQuery{Text: "номер", Global: true}) {
		t.Errorf("asked for %+v", last)
	}
	// Two messages of one chat are two lines.
	h.press(down, down, down)
	if h.a.list.message != 30 {
		t.Fatalf("message %d is chosen", h.a.list.message)
	}
	h.press(enter)
	if store.revealed != 30 || !h.a.inChat || h.a.chat.chat.Title != "Команда разработки" {
		t.Fatalf("revealed %d in %q", store.revealed, h.a.chat.chat.Title)
	}
	h.want(h.draw(), "Загрузка")
	store.loading = false
	h.want(h.draw(), "номер 30.", "номер 28.")
	h.chosen(30)
	if store.read < 30 || store.read == 100 {
		t.Errorf("read up to %d", store.read)
	}

	// The next one of the same chat, which is loaded, is gone to as it is.
	store.revealed = 0
	h.press(escape, escape)
	h.want(h.draw(), "// номер")
	h.press(up, enter)
	h.chosen(40)
	if store.revealed != 0 {
		t.Error("the history was dropped for a message it has")
	}
	// The end of the search shows the folder, and stops what was looked for.
	h.press(escape, escape, escape)
	h.want(h.draw(), "Все чаты")
	if last := store.asked[len(store.asked)-1]; last.Text != "" || h.a.list.global.on {
		t.Errorf("still looks for %+v", last)
	}
	// What was opened is offered as the next search begins.
	screen = h.press("/", "/")
	h.want(screen, "Команда разработки")
	h.wantNot(screen, "Анна Смирнова")
}

// One slash looks among the chats of the list alone, and is come back to.
func TestSearchInTheListAsksNothing(t *testing.T) {
	store := newSearchStore()
	h := newHarness(t, store, nil)
	h.want(h.press("/", "мама"), "Мама")
	h.want(h.press("/"), "/ мама/")
	h.press(escape)
	if len(store.asked) != 0 {
		t.Errorf("asked for %v", store.asked)
	}
	// The key of "/" in the Russian layout; Backspace goes back to one.
	h.want(h.press(".", "."), " // ")
	screen := h.press(backspace, "мам")
	h.want(screen, " / мам", "Мама")
	h.wantNot(screen, "//")
}

// Without a connection what is saved is searched, which is told, and Ctrl+R
// asks Telegram again.
func TestSearchWithoutAConnection(t *testing.T) {
	store := newSearchStore()
	store.offline = true
	store.find("Мама", 90)
	h := newHarness(t, store, nil)
	h.want(h.press("/", "/", "номер"), "номер 90.", "Нет связи")
	store.offline = false
	screen := h.press(ctrlR)
	h.want(screen, "номер 90.")
	h.wantNot(screen, "Нет связи")
	if last := store.asked[len(store.asked)-1]; !last.Global || last.Text != "номер" {
		t.Errorf("asked for %+v", last)
	}

	store.answer = model.SearchResults{Err: errors.New("FLOOD_WAIT")}
	h.want(h.press("а"), "Не удалось выполнить поиск", "FLOOD_WAIT")
	store.answer = model.SearchResults{Loading: true}
	h.want(h.press("а"), "Загрузка")
	store.answer = model.SearchResults{}
	h.want(h.press("а"), "не найдено")
}

// The pages after the first are asked for as the end comes near.
func TestSearchLoadsMore(t *testing.T) {
	store := newSearchStore()
	for id := 90; id > 40; id-- {
		store.find("Мама", id)
	}
	store.answer.More = true
	h := newHarness(t, store, nil)
	h.press("/", "/", "номер")
	if store.more != 0 {
		t.Error("the next page is asked for at the start")
	}
	for range 50 {
		h.press(down)
	}
	if store.more == 0 {
		t.Error("no more is asked for at the end")
	}
}

// A message that is no more opens its chat where the store says.
func TestFoundMessageThatIsGone(t *testing.T) {
	store := newSearchStore()
	store.find("Мама", 100)
	store.answer.Messages[0].Message.Key.MessageID = 1000
	h := newHarness(t, store, nil)
	h.press("/", "/", "номер", enter)
	store.loading = false
	store.first, store.last = 71, 100
	h.want(h.draw(), "номер 100.")
	if v := h.a.chat; v.target != 0 || !v.restored || v.selected != 0 {
		t.Errorf("still waits for %d, message %d is chosen", v.target, v.selected)
	}
}

func TestMouseOpensFoundMessages(t *testing.T) {
	store := newSearchStore()
	store.find("Мама", 50, 45)
	h := newHarness(t, store, nil)
	h.press("/", "/", "номер")
	h.clickOn("номер 45.")
	store.loading = false
	h.draw()
	h.chosen(45)
}

// The words looked for are in sight, whatever comes before them.
func TestAbout(t *testing.T) {
	long := strings.Repeat("слово ", 20) + "Ёлка и шары " + strings.Repeat("ещё ", 20)
	for _, c := range []struct {
		text, query string
		w           int
		want        string
	}{
		{"коротко", "нет", 20, "коротко"},
		{"раз ёлка", "елка", 20, "раз ёлка"},
		{long, "елка", 20, "…Ёлка и шары"},
		{long, "шары елка", 20, "…"},
		{long, "нет", 20, "слово слово"},
		{strings.Repeat("а", 50) + "б", "б", 20, "…ааааа"},
		{long, "", 20, "слово"},
		{long, "елка", -3, "…Ёлка"},
	} {
		if got := about(c.text, c.query, c.w); !strings.HasPrefix(got, c.want) {
			t.Errorf("%q in %.30q: %.40q, want %q", c.query, c.text, got, c.want)
		}
	}
	if got := about(long, "елка", 20); !strings.Contains(strings.Split(got, " и ")[0], "Ёлка") {
		t.Errorf("not in sight: %q", got)
	}
}
