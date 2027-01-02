// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"gioui.org/gpu/headless"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// queueStub is a store's queue as a test has it.
type queueStub struct {
	mu        sync.Mutex
	works     []model.QueueWork
	cancelled []model.QueueKind
}

func (q *queueStub) QueuedWork() []model.QueueWork {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.works)
}

func (q *queueStub) CancelQueued(kind model.QueueKind) (left int) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cancelled = append(q.cancelled, kind)
	q.works = slices.DeleteFunc(q.works, func(w model.QueueWork) bool {
		if w.Kind == kind {
			left = w.Left
		}
		return w.Kind == kind
	})
	return left
}

func (q *queueStub) calledOff() []model.QueueKind {
	q.mu.Lock()
	defer q.mu.Unlock()
	return slices.Clone(q.cancelled)
}

func (q *queueStub) set(works ...model.QueueWork) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.works = works
}

// The panel tells of what is left, makes way for the chats selected, and calls
// off the queue whose button is pressed.
func TestQueuePanel(t *testing.T) {
	c := newChatActions(t)
	list := c.app.chats
	q := new(queueStub)
	list.queue.source = q
	// One alone is done before it is read of.
	q.set(model.QueueWork{Kind: model.QueuePins, Left: 1, Total: 1})
	c.frame()
	if list.queue.on {
		t.Fatal("a single pin is told of")
	}
	q.set(model.QueueWork{Kind: model.QueueForwards, Left: 12, Total: 20, Takes: 24 * time.Second},
		model.QueueWork{Kind: model.QueuePins, Left: 17, Total: 20, Until: c.gtx.Now.Add(14*time.Minute + 30*time.Second)})
	c.frame()
	for _, text := range []string{"Пересылка: 8 из 20", "Ещё примерно 24 секунды", "Закрепление: 3 из 20", "Ждём Telegram ещё 15 минут"} {
		if !c.has(text) {
			t.Fatalf("the panel does not tell %q", text)
		}
	}
	selectChatRow(t, c.router, c.frame, "Анна Смирнова", key.ModShortcut)
	c.frame()
	if c.has("Закрепление: 3 из 20") || !c.has("Удалить выбранные") {
		t.Fatal("the panel is over the actions of the chats selected")
	}
	c.router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	c.frame()
	c.frame()
	c.click("Отменить закрепление", pointer.ButtonPrimary)
	c.wait("the rest to be called off", func() bool { return !c.has("Закрепление: 3 из 20") })
	if got := q.calledOff(); !slices.Equal(got, []model.QueueKind{model.QueuePins}) || !c.has("Пересылка: 8 из 20") {
		t.Fatal("called off", got)
	}
	if c.app.selected != 2 {
		t.Fatal("the click opened a chat under the panel", c.app.selected)
	}
	q.set()
	c.frame()
	if list.queue.on || list.queue.height(*c.gtx, false) != 0 {
		t.Fatal("the panel stays with nothing to tell")
	}
}

// How many were called off is told. Not looked for in the window, whose toast
// the demo's failures share.
func TestQueueCancelledIsTold(t *testing.T) {
	q := queuePanel{cancelled: make(chan int, 2)}
	var told toast
	l := localization.For("ru")
	q.cancelled <- 0
	if q.sync(&told, l); told.Text() != "" {
		t.Fatal("nothing called off is told of:", told.Text())
	}
	q.cancelled <- 17
	if q.sync(&told, l); told.Text() != "Отменено. Не выполнено: 17" {
		t.Fatal("told", told.Text())
	}
}

func TestWaitTick(t *testing.T) {
	for wait, want := range map[time.Duration]time.Duration{
		30 * time.Second:               time.Second,
		14*time.Minute + 5*time.Second: 5 * time.Second,
		15 * time.Minute:               time.Second,
		500 * time.Millisecond:         500 * time.Millisecond,
	} {
		if got := waitTick(wait); got != want {
			t.Errorf("of %v: %v, want %v", wait, got, want)
		}
	}
}

// TestRenderQueuePanel saves the panel in the widths of the list, the pointer
// on its button: FOLDER_MENU_PNG_DIR.
func TestRenderQueuePanel(t *testing.T) {
	dir := os.Getenv("FOLDER_MENU_PNG_DIR")
	if dir == "" {
		t.Skip("set FOLDER_MENU_PNG_DIR")
	}
	for _, tc := range []struct {
		name, lang string
		size       image.Point
		width      int
		dark       bool
	}{
		{"desktop", "ru", image.Pt(1060, 800), 360, false},
		{"dark", "ru", image.Pt(960, 800), 320, true},
		{"phone", "en", image.Pt(360, 780), 360, false},
		{"avatars", "ru", image.Pt(900, 800), 80, true},
	} {
		renderingRun(t, tc.name, "FOLDER_MENU_PNG_DIR", func(t *testing.T) {
			h := newColumnHarnessLanguage(t, tc.size, tc.lang)
			h.a.listRequest = unit.Dp(tc.width)
			h.dark = tc.dark
			if tc.name != "phone" {
				h.a.open(chatPick{ID: 5})
			}
			q := new(queueStub)
			h.a.chats.queue.source = q
			h.frames(4)
			wait := model.QueueWork{Kind: model.QueuePins, Left: 17, Total: 20, Until: h.now.Add(15 * time.Minute)}
			q.set(wait)
			h.frames(40)
			win, err := headless.NewWindow(h.size.X, h.size.Y)
			if err != nil {
				t.Fatal(err)
			}
			defer win.Release()
			save := func(name string) {
				saveInfoFrame(t, win, &h.ops, h.size, filepath.Join(dir, "queue-"+tc.name+name+".png"))
			}
			l := h.a.catalog()
			if tc.name == "avatars" {
				save("")
				h.click(l.Format("queue.pins", map[string]string{"done": "3", "total": "20"})+". "+l.Format("queue.waiting", map[string]string{"time": "15 минут"}), 0)
				h.frames(24)
				if !h.a.chats.queue.menu.open {
					t.Fatal("the panel's menu did not open")
				}
				save("-menu")
				return
			}
			hoverLabel(t, &h.router, l.T("queue.cancel_pins"))
			h.frames(16)
			save("")
			q.set(model.QueueWork{Kind: model.QueueForwards, Left: 12, Total: 20, Takes: 24 * time.Second}, wait)
			h.frames(24)
			save("-both")
		})
	}
}
