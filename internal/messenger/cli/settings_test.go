// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"
	"github.com/rivo/tview"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/proxy"
	"komarugram/internal/messenger/security"
)

// settings is the client on the demo's store, with its settings open.
type settings struct {
	*harness
	store *mockstore.Store
}

func newSettings(t *testing.T, change func(*Options)) settings {
	t.Helper()
	s := settings{store: mockstore.New(testNow, 0)}
	s.harness = newHarness(t, s.store, func(o *Options) {
		o.Proxies = proxy.NewStore("", nil)
		if change != nil {
			change(o)
		}
	})
	s.press("s")
	return s
}

// until does what work done aside brings, until what holds.
func (s settings) until(what string, holds func() bool) string {
	s.t.Helper()
	for deadline := time.After(10 * time.Second); !holds(); {
		select {
		case f := <-s.done:
			f()
			s.draw()
		case <-deadline:
			s.t.Fatalf("never: %s\n%s", what, s.draw())
		}
	}
	return s.draw()
}

func (s settings) shows(text string) string {
	s.t.Helper()
	return s.until(text, func() bool { return strings.Contains(s.draw(), text) })
}

// to moves to the row with text, as the keys do.
func (s settings) to(text string) settings {
	s.t.Helper()
	m := s.a.settings
	on := func() bool {
		i := m.current()
		return i >= 0 && strings.Contains(m.rows[i].text+": "+m.rows[i].value, text)
	}
	for _, way := range []string{down, up} {
		for range len(m.of) + 1 {
			if on() {
				return s
			}
			s.press(way)
		}
	}
	s.t.Fatalf("no row %q\n%s", text, s.draw())
	return s
}

// enter opens or does the rows with texts, one after another.
func (s settings) enter(texts ...string) string {
	s.t.Helper()
	for _, text := range texts {
		s.to(text).press(enter)
	}
	return s.draw()
}

func TestSettingsChange(t *testing.T) {
	s := newSettings(t, nil)
	prefs := s.a.Preferences
	s.want(s.draw(), "Настройки", "Язык: Русский", "Клиент в терминале")
	s.want(s.to("Язык").press(right), "Language: English", "Notifications and Sounds")
	s.want(s.press(left), "Язык: Русский")
	s.want(s.enter("Настройки чатов", "Секунды"), "Настройки › Настройки чатов", "[x] Секунды")
	if !prefs.Global().Look.Seconds {
		t.Error("the seconds were not turned on")
	}
	// Back is where it was left.
	s.want(s.press(escape), "Клиент в терминале")
	if i := s.a.settings.current(); s.a.settings.rows[i].text != "Настройки чатов" {
		t.Errorf("back at %q", s.a.settings.rows[i].text)
	}
	s.enter("Видимость", "Режим призрака", "Прочтение сообщений", "Отправка: ")
	if g := prefs.Global().Ghost; !g.On || !g.KeepRead || !g.SendLater {
		t.Errorf("Ghost Mode %+v", g)
	}
	s.want(s.press(escape, escape), "Анна Смирнова")
	s.want(s.press("s"), "Клиент в терминале")
}

// The rows of every page have texts of the catalog, and are drawn in any size.
func TestSettingsPagesAreWorded(t *testing.T) {
	if testing.Short() {
		t.Skip("goes through every page")
	}
	key := regexp.MustCompile(`(^|[ :])[a-z][a-z_]*\.[a-z][a-z_.]*($|[ :])`)
	s := newSettings(t, nil)
	m, pages := s.a.settings, 0
	var visit func(path string)
	visit = func(path string) {
		pages++
		for waiting := true; waiting; {
			select {
			case f := <-s.done:
				f()
			case <-time.After(5 * time.Millisecond):
				waiting = false
			}
		}
		s.draw()
		for _, r := range m.rows {
			text := r.text + ": " + r.value
			if key.MatchString(text) && !strings.Contains(text, "example.com") && !strings.Contains(text, "fragment.com") {
				t.Errorf("%s: %q", path, text)
			}
		}
		s.screen.SetSize(minWidth, minHeight)
		s.draw()
		s.screen.SetSize(100, 30)
		s.draw()
		depth := len(m.pages)
		for i := 0; i < len(m.rows) && depth < 5; i++ {
			r := m.rows[i]
			if !r.opens {
				continue
			}
			m.done(r.act(1))
			if len(m.pages) > depth {
				visit(path + "/" + r.text)
			}
			m.asking = nil
			for len(m.pages) > depth {
				m.back()
			}
			s.draw()
			if m.top().filtered {
				// One chat is as another.
				break
			}
		}
	}
	visit("")
	if pages < 40 {
		t.Errorf("%d pages were seen", pages)
	}
}

func TestSettingsOfAnotherClient(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Видимость")
	if err := s.a.Preferences.PinVisibility("1", true); err != nil {
		t.Fatal(err)
	}
	if !s.a.changed.Load() {
		t.Error("the store will not be told")
	}
	s.want(s.draw(), "[x] Закрепить настройки")
}

func TestPrivacyRuleIsSaved(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Приватность")
	s.shows("Номер телефона: Никто")
	s.enter("Номер телефона")
	s.shows("Кто видит мой номер телефона?")
	s.wantNot(s.draw(), "Сохранить")
	s.want(s.enter("Мои контакты"), "(•) Мои контакты", "Не сохранено")
	s.enter("Никогда не разрешать")
	s.want(s.press("мам"), "[ ] Мама")
	s.wantNot(s.draw(), "Анна Смирнова")
	s.want(s.press(enter), "[x] Мама")
	s.want(s.press(escape), "Никогда не разрешать: 1")
	s.enter("Сохранить")
	s.shows("Номер телефона: Мои контакты (−1)")
	rule, err := s.store.ReadPrivacySummary(t.Context(), model.PrivacyPhone)
	if err != nil || rule.Audience != model.PrivacyContacts || len(rule.Deny) != 1 {
		t.Errorf("%+v, %v", rule, err)
	}
	// Left without saving, a rule stays.
	s.enter("Номер телефона")
	s.shows("Кто видит мой номер телефона?")
	s.enter("Все")
	s.press(escape)
	if rule, _ = s.store.ReadPrivacySummary(t.Context(), model.PrivacyPhone); rule.Audience != model.PrivacyContacts {
		t.Errorf("%+v was saved", rule)
	}
}

func TestBlocksAUser(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Приватность", "Заблокированные", "Заблокировать пользователя")
	id := s.a.dialogs()[slices.IndexFunc(s.a.dialogs(), func(c model.Chat) bool { return c.Title == "Мама" })].ID
	s.press("мама", enter)
	// Cancel comes first.
	s.press(enter)
	if s.store.Blocked(id) {
		t.Fatal("blocked without a word")
	}
	s.press(enter)
	s.enter("Заблокировать")
	s.until("she is blocked", func() bool { return s.store.Blocked(id) })
	s.shows("Мама: номер неизвестен")
	s.enter("Мама", "Разблокировать")
	s.until("she is not", func() bool { return !s.store.Blocked(id) })
}

func TestFoldersAreMadeAndMoved(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Папки чатов", "Создать папку")
	s.want(s.enter("Создать"), "от 1 до 12 символов")
	s.enter("Название папки")
	s.want(s.press("Слишком длинное", enter), "от 1 до 12 символов")
	s.press(ctrlU, "Семья", enter)
	s.want(s.enter("Создать"), "хотя бы один чат")
	s.enter("Включить чаты")
	s.press("мама", enter, escape)
	s.enter("Создать")
	s.shows("Рекомендованные")
	titles := func() (out []string) {
		for _, f := range s.store.Folders()[1:] {
			out = append(out, f.Title)
		}
		return out
	}
	if got := titles(); !slices.Equal(got, []string{"Личные", "Группы", "Каналы", "Боты", "Семья"}) {
		t.Fatalf("folders %q", got)
	}
	s.to("Семья")
	// Faster than Telegram takes it.
	s.press(left, left)
	s.until("it moved twice", func() bool { return titles()[2] == "Семья" })
	if i := s.a.settings.current(); s.a.settings.rows[i].text != "Семья" {
		t.Errorf("%q is chosen, not what was moved", s.a.settings.rows[i].text)
	}
	f := s.store.Folders()[3]
	if len(f.Included) != 1 || f.FolderTypes != (model.FolderTypes{}) {
		t.Errorf("%+v", f)
	}
}

func TestStorageIsCleared(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Данные и память", "Использование памяти")
	s.shows("Фотографии: ")
	size := func(k model.StorageCategory) int64 {
		return s.store.Storage(context.Background(), "1").Accounts[0].Categories[k].Bytes
	}
	s.want(s.enter("Видео: "), "[x] Видео")
	s.enter("Очистить кеш")
	s.shows("Сообщения останутся")
	// Nothing goes until it is confirmed.
	if size(model.StorageVideos) == 0 {
		t.Fatal("cleared without a word")
	}
	s.enter("Очистить: ")
	s.until("the page is back", func() bool {
		return s.a.settings.top().title(s.a.catalog()) == "Использование памяти"
	})
	if size(model.StorageVideos) != 0 || size(model.StoragePhotos) == 0 {
		t.Errorf("%d of videos and %d of photos are left", size(model.StorageVideos), size(model.StoragePhotos))
	}
}

// How long media stay removes some at once: the arrows do not go through the
// ages, one is picked of a list.
func TestMediaAgesArePicked(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Данные и память", "Использование памяти")
	s.shows("Личные чаты: Никогда")
	s.to("Личные чаты").press(left)
	rules := func() int { return s.a.Preferences.Global().MediaRules.Private }
	if rules() != 0 {
		t.Fatal("an arrow changed the age")
	}
	s.want(s.press(enter), "(•) Никогда")
	s.enter("1 неделя")
	if rules() != 7 {
		t.Errorf("%d days", rules())
	}
	s.shows("Личные чаты: 1 неделя")
}

func TestProxies(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Прокси", "Добавить прокси")
	s.want(s.press("socks5://one.example", enter), "Неверный адрес")
	s.press(":1080", enter)
	s.shows("(•) one.example:1080")
	s.enter("Без прокси")
	if s.a.Proxies.ActiveID() != proxy.DirectID {
		t.Error("it is still in use")
	}
	s.enter("Удалить прокси", "one.example", "Удалить")
	if n := len(s.a.Proxies.List()); n != 0 {
		t.Errorf("%d proxies are left", n)
	}
}

func TestFilterPatterns(t *testing.T) {
	s := newSettings(t, nil)
	s.enter("Видимость", "Фильтры сообщений", "Добавить")
	s.want(s.press("(реклама", enter), "Ошибка в выражении")
	s.press(")", enter)
	patterns := func() int { return len(s.a.Preferences.Global().Filters.Patterns) }
	if patterns() != 1 {
		t.Fatalf("%d patterns", patterns())
	}
	s.enter("(реклама)", "Наоборот")
	if !s.a.Preferences.Global().Filters.Patterns[0].Reversed {
		t.Error("it is not reversed")
	}
	s.enter("Удалить фильтр")
	s.want(s.draw(), "Фильтров пока нет")
}

// The words under the last row and over the first are reached too.
func TestSettingsScrollToTheWords(t *testing.T) {
	s := newSettings(t, nil)
	s.screen.SetSize(60, 14)
	s.enter("Настройки чатов", "Перевести на", "Английский")
	s.press(escape)
	s.enter("Приватность")
	s.to("Сайты без подтверждения")
	s.want(s.draw(), "Mini Apps")
	for range 40 {
		s.press(up)
	}
	s.want(s.draw(), "Конфиденциальность")
}

func TestSettingsLeaveWithTheAccount(t *testing.T) {
	asked := make(chan struct{})
	s := newSettings(t, func(o *Options) {
		o.Open = func(id string, _ func()) (*Session, error) {
			return &Session{ID: id, Store: mockstore.New(testNow, 0), Asked: asked}, nil
		}
	})
	s.enter("Папки чатов", "Личные")
	close(asked)
	s.until("the account is given up", func() bool { return s.a.openErr != nil })
	out := s.draw()
	s.want(out, "Клиент в терминале", "Видимость")
	// Those of an account have none to be of.
	s.wantNot(out, "Папки чатов", "Устройства")
	s.enter("Приватность")
}

func TestProtectionIsSwitched(t *testing.T) {
	m, err := security.OpenPath(filepath.Join(t.TempDir(), "security.json"), openTPM{})
	if err != nil {
		t.Fatal(err)
	}
	m.SetMigration(func() error { return nil })
	m.SetUnmigration(func() error { return nil })
	s := newSettings(t, func(o *Options) { o.Protection = m })
	s.enter("Приватность", "Защита локальных данных", "Включить защиту")
	s.press("correct horse", enter)
	s.want(s.press("correct house", enter), "Пароли не совпадают")
	s.wantNot(s.draw(), "house")
	s.press(ctrlU, "correct horse", enter)
	// The client is not left while it rewrites them.
	s.a.stop()
	if s.a.quit {
		t.Error("the client was left")
	}
	s.shows("Расшифровать")
	if !m.State().Enabled {
		t.Fatal("it is off")
	}
	s.enter("Расшифровать локальные данные")
	s.press("wrong", enter)
	s.shows("Не удалось выполнить операцию")
	s.enter("Расшифровать локальные данные")
	s.press("correct horse", enter)
	s.shows("Включить защиту")
	if m.State().Enabled {
		t.Error("it is on")
	}
}

func TestMouseInTheSettings(t *testing.T) {
	s := newSettings(t, nil)
	s.clickOn("Видимость")
	s.want(s.clickOn("Режим призрака"), "[x] Режим призрака")
	// Two quick clicks are two.
	x, y := s.find("Режим призрака")
	s.act(x, y, tcell.ButtonPrimary, tview.MouseLeftDown, tview.MouseLeftUp, tview.MouseLeftDoubleClick)
	s.want(s.draw(), "[ ] Режим призрака")
	s.clickOn("Скрывает то, что отмечено") // Words do nothing.
	s.want(s.clickOn("Настройки › "), "Клиент в терминале")
	s.clickOn("Клиент в терминале")
	s.clickOn("Мышь")
	if !s.a.Preferences.Global().Terminal.NoMouse {
		t.Error("the mouse was not turned off")
	}
	s.press(escape, escape, "a")
	s.clickOn("Second")
	s.until("the other account is open", func() bool { return s.a.session != nil && s.a.session.ID == "2" })
}

// channelStore keeps Local Premium's lists in a channel, once there is one.
type channelStore struct {
	*mockstore.Store
	bound   []int64
	missing bool
	err     error
}

func (s *channelStore) FindStorageChannel(context.Context) (model.StorageFound, error) {
	return model.StorageFound{Candidates: []model.StorageChannel{{ID: 7, Title: "Мой архив"}}}, nil
}

func (s *channelStore) BindStorageChannel(_ context.Context, id int64) (model.StorageFound, error) {
	if s.err != nil {
		return model.StorageFound{}, s.err
	}
	s.bound = append(s.bound, id)
	return model.StorageFound{Bound: true, Title: "Мой архив"}, nil
}
func (s *channelStore) SendAllGIFs(context.Context) error                                { return nil }
func (s *channelStore) RememberStorage(model.StorageBinding, func(model.StorageBinding)) {}
func (s *channelStore) StoragePassState() model.StoragePass                              { return model.StoragePass{} }
func (s *channelStore) StorageMissing() bool {
	missing := s.missing
	s.missing = false
	return missing
}

// Local Premium's sync is on with a channel alone: refused one, or told that
// it is gone, it is off again.
func TestSyncNeedsAChannel(t *testing.T) {
	store := &channelStore{Store: mockstore.New(testNow, 0)}
	s := newSettings(t, func(o *Options) {
		o.Open = func(id string, _ func()) (*Session, error) { return &Session{ID: id, Store: store}, nil }
	})
	sync := func() bool { return s.a.localPremium().Sync }
	s.enter("Telegram Premium", "Хранить GIF", "Синхронизировать")
	// The store has none yet, and says so while one is being chosen.
	store.missing = true
	s.shows("Мой архив")
	if !sync() {
		t.Error("it is off before a channel is chosen")
	}
	s.press(escape)
	if sync() {
		t.Error("it is on without a channel")
	}
	s.enter("Синхронизировать")
	s.shows("Мой архив")
	store.err = errNoPassword
	s.enter("Мой архив")
	s.shows("Не удалось настроить канал")
	store.err = nil
	s.enter("Мой архив")
	s.until("the channel is bound", func() bool { return len(store.bound) == 1 && len(s.a.settings.pages) == 2 })
	if !sync() || store.bound[0] != 7 {
		t.Errorf("sync %v, bound %v", sync(), store.bound)
	}
	store.missing = true
	s.draw()
	s.until("it is off", func() bool { return !sync() })
}
