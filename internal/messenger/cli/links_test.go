// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// linkTo is a link behind a part of text.
func linkTo(text, part, url string) model.Entity {
	e := entity("url", text, part)
	e.URL = url
	return e
}

// A link is its words, which stand out and open by the terminal; where it leads
// is told of the message chosen, unless the words tell it.
func TestLinks(t *testing.T) {
	const address = "https://secret.example/a?b=1"
	text := "Начало " + strings.Repeat("очень длинного ", 6) + "текста, а потом большая ссылка в две строки и https://go.dev да ещё одна"
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: text, Entities: []model.Entity{
			linkTo(text, "большая ссылка в две строки", address), linkTo(text, "https://go.dev", "https://go.dev"), linkTo(text, "ещё одна", "https://two.example/")}},
		{Key: model.MessageKey{MessageID: 2}, Date: testNow, Text: "только https://go.dev", Entities: []model.Entity{linkTo("только https://go.dev", "https://go.dev", "")}},
	}}
	h := newHarness(t, store, nil)
	h.wantNot(h.open("Мама"), "secret", "(http")
	// Every word of each link is in its style, and nothing else is.
	styled := map[string]string{}
	for _, row := range h.a.chat.rows[0] {
		for _, s := range row {
			if _, _, attrs := s.style.Decompose(); attrs&tcell.AttrUnderline != 0 {
				key := "other"
				switch s.style {
				case linkAt{url: address}.style():
					key = address
				case linkAt{url: "https://go.dev"}.style():
					key = "go"
				}
				styled[key] = strings.TrimSpace(styled[key] + " " + s.text)
			}
		}
	}
	if styled[address] != "большая ссылка в две строки" || styled["go"] != "https://go.dev" || styled["other"] != "ещё одна" {
		t.Errorf("the links are %q", styled)
	}
	h.want(h.press(up), "Enter откроет: https://go.dev")
	// The links are gone through as the parts of an album are, from the last
	// one coming from below, and only the one chosen tells where it leads.
	screen := h.press(up)
	h.want(screen, "Enter откроет: https://two.example/")
	h.wantNot(screen, "secret")
	h.want(h.press(left), "Enter откроет: https://go.dev")
	h.want(h.press(left), "Enter откроет: "+address)
	h.want(h.press(left, right), "Enter откроет: https://go.dev")
	chosen := ""
	for _, row := range h.a.chat.rows[0] {
		for _, s := range row {
			if _, _, attrs := s.style.Decompose(); attrs&tcell.AttrReverse != 0 {
				chosen += s.text
			}
		}
	}
	if chosen != "https://go.dev" {
		t.Errorf("%q is marked as chosen", chosen)
	}
	h.want(h.press(escape), "Enter отправить")
	// Enter sends what is written, whatever is chosen.
	h.press(up, "ф")
	h.want(h.draw(), "Ссылка: https://go.dev")
}

// linkStore leads links of Telegram's somewhere.
type linkStore struct {
	*oneStore
	chat     model.Chat
	invite   model.ChatInvite
	err      error
	joined   string
	revealed model.MessageID
}

func (s *linkStore) ResolveUsername(_ context.Context, name string) (model.Chat, error) {
	return s.chat, s.err
}
func (s *linkStore) ChannelByID(context.Context, int64) (model.Chat, error) { return s.chat, s.err }
func (s *linkStore) UserByID(context.Context, int64) (model.Chat, error)    { return s.chat, s.err }
func (s *linkStore) CheckInvite(context.Context, string) (model.ChatInvite, error) {
	return s.invite, s.err
}
func (s *linkStore) JoinInvite(_ context.Context, hash string) (model.Chat, error) {
	s.joined = hash
	return s.chat, s.err
}
func (s *linkStore) Reveal(_ int64, id model.MessageID) { s.revealed = id }

// linked is a chat with one message, which is a link to url, and what opened.
type linkHarness struct {
	*harness
	store           *linkStore
	outside, inside []string
}

func newLinkHarness(t *testing.T, url string, browser bool) *linkHarness {
	h := &linkHarness{store: &linkStore{oneStore: &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{
		{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: "вот ссылка", Entities: []model.Entity{linkTo("вот ссылка", "ссылка", url)}},
	}}}}
	h.harness = newHarness(t, h.store, func(o *Options) {
		o.OpenURL = func(target string) error { h.outside = append(h.outside, target); return nil }
		o.Open = func(id string, _ func()) (*Session, error) {
			return &Session{ID: id, Store: h.store, SiteBrowser: func() bool { return browser },
				OpenSite: func(link string) { h.inside = append(h.inside, link) }}, nil
		}
	})
	h.open("Мама")
	return h
}

func (h *linkHarness) opened(outside, inside []string) {
	h.t.Helper()
	if !slices.Equal(h.outside, outside) || !slices.Equal(h.inside, inside) {
		h.t.Errorf("opened %q in the user's browser and %q in the other", h.outside, h.inside)
	}
}

// About a site the user is asked, who sees the address, and can have the site
// open in the browser of the Mini Apps from then on.
func TestLinkIsAskedAbout(t *testing.T) {
	const address = "https://secret.example/long/way?to=it"
	h := newLinkHarness(t, address, true)
	screen := h.press(up, enter)
	h.want(screen, "Открыть во внешнем браузере?", address, "[ ] Открывать в браузере Mini Apps", "Открыть ссылку", "Отмена")
	h.wantNot(h.press(escape), "внешнем браузере")
	h.press(enter, down, enter) // Cancel.
	h.opened(nil, nil)
	h.press(enter, enter)
	h.settle()
	h.opened([]string{address}, nil)

	h.want(h.press(enter, up, " "), "[x] Открывать в браузере Mini Apps")
	h.press(down, enter)
	h.opened([]string{address}, []string{address})
	if sites := h.a.Preferences.Global().TrustedSites; !slices.Contains(sites, "secret.example") {
		t.Errorf("the sites trusted are %q", sites)
	}
	// It is no more asked about.
	h.wantNot(h.press(enter), "внешнем браузере")
	h.opened([]string{address}, []string{address, address})
}

// Without a browser for the Mini Apps a site trusted is asked about too, and
// so is a page that is not encrypted, which it does not open.
func TestTrustedSiteWithoutItsBrowser(t *testing.T) {
	h := newLinkHarness(t, "https://"+preferences.DefaultTrustedSite+"/a", false)
	screen := h.press(up, enter)
	h.want(screen, "внешнем браузере")
	h.wantNot(screen, "Mini Apps")
	h = newLinkHarness(t, "http://"+preferences.DefaultTrustedSite+"/a", true)
	h.want(h.press(up, enter), "внешнем браузере")
	h.opened(nil, nil)
}

func TestLinksThatDoNotOpen(t *testing.T) {
	for _, url := range []string{"javascript:alert(1)", "file:///etc/passwd", "https://user:secret@example.org/"} {
		h := newLinkHarness(t, url, true)
		h.want(h.press(up, enter), "не открыть")
		h.opened(nil, nil)
	}
	h := newLinkHarness(t, "https://example.org", true)
	h.a.OpenURL = func(string) error { return ErrNoDisplay }
	h.press(up, enter, enter)
	h.settle()
	h.want(h.draw(), "ссылку открыть негде")
}

// A link of Telegram's opens its chat here, at the message it names.
func TestTelegramLinks(t *testing.T) {
	h := newLinkHarness(t, "https://t.me/golang/77", true)
	chats := h.store.Store.Chats()
	h.store.chat = chats[slices.IndexFunc(chats, func(c model.Chat) bool { return c.Title == "Команда разработки" })]
	h.press(up, enter)
	h.settle()
	h.draw()
	if h.a.chat.chat.Title != "Команда разработки" || h.store.revealed != 77 {
		t.Errorf("opened %q at %d", h.a.chat.chat.Title, h.store.revealed)
	}
	h.opened(nil, nil)

	h = newLinkHarness(t, "tg://resolve?domain=nobody", true)
	h.store.err = model.ErrLinkNotFound
	h.press(up, enter)
	h.settle()
	h.want(h.draw(), "@nobody не найден")

	// What this client does not show is left to a browser.
	h = newLinkHarness(t, "https://t.me/addstickers/cats", true)
	h.want(h.press(up, enter), "внешнем браузере", "https://t.me/addstickers/cats")
}

// An invite is joined only once the user says so.
func TestInviteIsAskedAbout(t *testing.T) {
	h := newLinkHarness(t, "https://t.me/+abcdef", true)
	h.store.invite = model.ChatInvite{Title: "Тайный клуб", Members: 12}
	h.store.chat = h.store.Store.Chats()[0]
	h.press(up, enter)
	h.settle()
	h.want(h.draw(), "Тайный клуб", "12 участников", "Вступить в группу")
	h.press(escape)
	if h.store.joined != "" {
		t.Fatal("joined without a word")
	}
	h.press(enter)
	h.settle()
	h.draw()
	h.press(enter)
	h.settle()
	h.draw()
	if h.store.joined != "abcdef" || h.a.chat.chat.ID != h.store.chat.ID {
		t.Errorf("joined %q, opened %q", h.store.joined, h.a.chat.chat.Title)
	}
}

func TestMouseOpensLinks(t *testing.T) {
	h := newLinkHarness(t, "https://example.org/", true)
	h.want(h.clickOn("ссылка"), "внешнем браузере")
	h.want(h.clickOn("[ ] Открывать"), "[x] Открывать")
	h.clickOn("[x] Открывать")
	h.clickOn("Открыть ссылку")
	h.settle()
	h.opened([]string{"https://example.org/"}, nil)
	h.clickOn("ссылка")
	h.wantNot(h.click(60, 3), "внешнем браузере")
	// The words beside it choose the message.
	h.press(escape)
	h.clickOn("вот")
	h.chosen(1)
	if h.a.dialog != nil {
		t.Error("the words beside the link opened it")
	}
}

// The media of a message is before its links, and comes first however the
// message is come to; a file, which does not open here, leaves them to be.
func TestLinksAfterMedia(t *testing.T) {
	store := newPhotoStore(t, 1, 1)
	store.messages[0].Text = "снимок отсюда"
	store.messages[0].Entities = []model.Entity{linkTo("снимок отсюда", "отсюда", "https://example.org/")}
	h := newHarness(t, store, nil)
	h.open("Мама")
	h.want(h.press(up), "← → вложение, ссылка")
	h.want(h.press(right), "Enter откроет: https://example.org/")
	h.want(h.press(enter), "внешнем браузере")
	h.press(escape, left, enter)
	if h.a.shown == nil {
		t.Error("Enter did not open the photo")
	}
	h.press(escape)
	store.messages[0].Kind = model.MessageFile
	h.press(escape)
	h.want(h.press(up), "Enter откроет: https://example.org/")
}

// Of a long message the link chosen is scrolled to.
func TestLinkOutOfSight(t *testing.T) {
	text := "первая " + strings.Repeat("слово ", 600) + "вторая"
	store := &oneStore{Store: mockstore.New(testNow, 0), messages: []model.Message{{Key: model.MessageKey{MessageID: 1}, Date: testNow, Text: text,
		Entities: []model.Entity{linkTo(text, "первая", "https://one.example/"), linkTo(text, "вторая", "https://two.example/")}}}}
	h := newHarness(t, store, nil)
	h.want(h.open("Мама"), "вторая")
	screen := h.press(up, left)
	h.want(screen, "первая", "https://one.example/")
	h.wantNot(screen, "вторая")
	h.want(h.press(right), "вторая")
}

// Only an address a terminal is safe to be given goes to it.
func TestLinkStyle(t *testing.T) {
	bare := linkAt{}.style()
	for url, want := range map[string]bool{
		"https://example.org/": true, "tg://resolve?domain=go": true, "mailto:a@example.org": true,
		"javascript:alert(1)": false, "file:///etc/passwd": false, "example.org": true, "#part": false,
		"https://example.org/\x1b]0;x\x07": false,
	} {
		if got := (linkAt{url: url}).style() != bare; got != want {
			t.Errorf("%q is given to the terminal: %v", url, got)
		}
	}
	for url, want := range map[string]string{"https://пример.рф/ж ж": "https://xn--e1afmkfd.xn--p1ai/%D0%B6%20%D0%B6", "example.org/a": "https://example.org/a"} {
		if (linkAt{url: url}).style() != link.Underline(true).Url(want) {
			t.Errorf("%q is not given as %q", url, want)
		}
	}
}

// The field has no cursor while the dialog has the keys, however often it is
// opened, and has it back after.
func TestDialogHidesTheCursor(t *testing.T) {
	h := newLinkHarness(t, "https://example.org/", true)
	cursor := func(want bool) {
		t.Helper()
		h.draw()
		if _, _, shown := h.screen.GetCursor(); shown != want {
			t.Errorf("the cursor shows: %v", shown)
		}
	}
	h.press(up)
	for range 3 {
		cursor(true)
		h.press(enter)
		cursor(false)
		h.press(up, " ")
		cursor(false)
		h.press(escape)
	}
	h.press(enter, enter)
	h.settle()
	cursor(true)
	h.press(enter)
	cursor(false)
}
