// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

func init() {
	keys["<f3>"] = tcell.NewEventKey(tcell.KeyF3, 0, 0)
	keys["<ctrl+t>"] = tcell.NewEventKey(tcell.KeyCtrlT, 't', tcell.ModCtrl)
}

// secretDemo is the demo with secret chats on a clock of the test's, which writes
// down what is asked of them.
type secretDemo struct {
	*mockstore.Secrets
	mu    sync.Mutex
	clock time.Time
	ops   []secretchat.Operation
	// outside are the calls of the ordinary store with a secret chat.
	outside []string
}

func newSecretDemo() *secretDemo {
	s := &secretDemo{clock: testNow}
	s.Secrets = mockstore.WithSecrets(mockstore.New(testNow, 0), s.now)
	return s
}

func (s *secretDemo) now() time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.clock
}

func (s *secretDemo) pass(d time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.clock = s.clock.Add(d)
}

func (s *secretDemo) SecretMessages(ctx context.Context, id int64, op secretchat.Operation) ([]secretchat.Message, error) {
	if op.Kind != secretchat.History {
		s.mu.Lock()
		s.ops = append(s.ops, op)
		s.mu.Unlock()
	}
	return s.Secrets.SecretMessages(ctx, id, op)
}

func (s *secretDemo) asked(kind secretchat.OperationKind) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	for _, op := range s.ops {
		if op.Kind == kind {
			n++
		}
	}
	return n
}

func (s *secretDemo) note(what string, chat int64) {
	if model.IsSecretDialog(chat) {
		s.outside = append(s.outside, what)
	}
}

func (s *secretDemo) OpenChat(chat int64) { s.note("OpenChat", chat); s.Secrets.OpenChat(chat) }
func (s *secretDemo) History(chat int64) model.History {
	s.note("History", chat)
	return s.Secrets.History(chat)
}
func (s *secretDemo) WatchChat(viewer any, chat int64) { s.note("WatchChat", chat) }
func (s *secretDemo) Send(ctx context.Context, chat int64, m model.OutgoingMessage) error {
	s.note("Send", chat)
	return s.Secrets.Send(ctx, chat, m)
}

// restHarness is a harness that waits for all that is done aside.
type restHarness struct{ *harness }

// secretHarness is the client on s, with what came aside done before each look.
func secretHarness(t *testing.T, s *secretDemo, change func(*Options)) restHarness {
	h := newHarness(t, s, func(o *Options) {
		o.Now = s.now
		if change != nil {
			change(o)
		}
	})
	p := restHarness{h}
	p.rest()
	return p
}

// rest draws until nothing more comes.
func (p restHarness) rest() string {
	p.t.Helper()
	for range 200 {
		p.draw()
		select {
		case f := <-p.done:
			f()
			continue
		case f := <-p.synced:
			f()
			continue
		case <-time.After(30 * time.Millisecond):
		}
		if !p.a.secrets.asking {
			return p.draw()
		}
	}
	p.t.Fatal("it never rests")
	return ""
}

// until rests until done reports true: a picture takes its time to be drawn.
func (p restHarness) until(done func() bool) {
	p.t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !done() && time.Now().Before(deadline); {
		p.rest()
	}
}

// openSecret opens the secret chat id of the demo.
func (p restHarness) openSecret(id int) string {
	p.t.Helper()
	for _, c := range p.a.secrets.rows {
		if c.ID == model.SecretDialogID(id) {
			p.a.openChat(c)
			p.a.setFocus()
			return p.rest()
		}
	}
	p.t.Fatalf("no secret chat %d", id)
	return ""
}

// A secret chat is in the list with its lock, opens as another does, and what is
// written there goes by it alone.
func TestSecretChat(t *testing.T) {
	s := newSecretDemo()
	h := secretHarness(t, s, nil)
	h.want(h.draw(), "🔒 Анна Смирнова", "🔒 Екатерина", "Приглашение в секретный чат")
	screen := h.openSecret(mockstore.DemoSecret)
	h.want(screen, "Здесь нас никто не прочитает", "замок зелёный", "Код от домофона", "◷ 60:00", "10 секунд")
	if s.asked(secretchat.MarkRead) != 1 {
		t.Errorf("told of reading %d times", s.asked(secretchat.MarkRead))
	}
	h.press("Привет", enter)
	h.until(func() bool { return s.asked(secretchat.SendText) > 0 })
	h.want(h.rest(), "Привет")
	if s.asked(secretchat.SendText) != 1 {
		t.Error("the message was not sent")
	}
	if len(s.outside) > 0 {
		t.Errorf("the ordinary store was told of a secret chat: %v", s.outside)
	}
	// What was begun there stays for the next time.
	h.press("потом")
	h.a.openChat(s.Chats()[0])
	h.rest()
	if len(h.a.views) != 1 || h.a.composers[model.SecretDialogID(mockstore.DemoSecret)] != nil {
		t.Error("something of the secret chat was kept")
	}
	h.want(h.openSecret(mockstore.DemoSecret), "> потом")
}

// ghostDemo tells nothing of what is read.
type ghostDemo struct {
	*secretDemo
	model.GhostStore
}

func (*ghostDemo) SetGhost(model.Ghost)                  {}
func (*ghostDemo) SetOnline(bool)                        {}
func (*ghostDemo) SendAction(int64, model.ChatAction)    {}
func (*ghostDemo) MarkRead(int64, model.MessageID, bool) {}
func (*ghostDemo) Ghost() model.Ghost                    { return model.Ghost{} }

// With Ghost Mode nothing is told of what is read, until it is asked for, and a
// message with a timer stays covered.
func TestSecretReadingInGhost(t *testing.T) {
	s := &ghostDemo{secretDemo: newSecretDemo()}
	h := secretHarness(t, s.secretDemo, func(o *Options) {
		o.Open = func(id string, _ func()) (*Session, error) { return &Session{ID: id, Store: s}, nil }
	})
	screen := h.openSecret(mockstore.DemoSecret)
	h.wantNot(screen, "домофона")
	h.want(screen, "Отметьте сообщение прочитанным")
	if s.asked(secretchat.MarkRead) != 0 {
		t.Fatal("told of reading in Ghost Mode")
	}
	h.press("<f3>", enter)
	h.until(func() bool { return strings.Contains(h.draw(), "домофона") })
	h.want(h.draw(), "домофона")
}

// A message goes as its time is out, without the store telling so.
func TestSecretMessageExpires(t *testing.T) {
	s := newSecretDemo()
	h := secretHarness(t, s, nil)
	h.want(h.openSecret(mockstore.DemoSecret), "домофона")
	s.pass(59 * time.Minute)
	h.want(h.draw(), "домофона", "◷ 1:00")
	s.pass(time.Minute)
	h.wantNot(h.draw(), "домофона")
}

// A picture with a timer is never drawn in the history, nor opened before the
// other side can be told, and closes as its time is out.
func TestSecretTimedPicture(t *testing.T) {
	s := newSecretDemo()
	h := secretHarness(t, s, func(o *Options) {
		g := o.Preferences.Global().Terminal
		g.PicturesInHistory = true
		o.Preferences.SetTerminal(g)
	})
	h.openSecret(mockstore.DemoSecret)
	timed := func() bool {
		for key := range h.a.pictures.kept {
			if key.media == "secret/demo/0" {
				return true
			}
		}
		return false
	}
	h.press(ctrlP)
	if h.rest(); timed() {
		t.Fatal("the picture was drawn without being opened")
	}
	h.press(up, up)
	if m, _ := h.a.chat.part(h.a.chat.selected); !isTimed(m) {
		t.Fatalf("chosen %+v", m)
	}
	h.press(ctrlP)
	if h.rest(); timed() || s.asked(secretchat.OpenContent) != 0 {
		t.Fatal("uncovering spoilers opened it")
	}
	h.press(enter)
	h.until(func() bool { return h.a.shown != nil })
	if h.a.shown == nil || s.asked(secretchat.OpenContent) != 1 {
		t.Fatalf("not opened: %v, told %d times", h.a.shown, s.asked(secretchat.OpenContent))
	}
	h.want(h.draw(), "◷ 0:10")
	h.press(right)
	h.want(h.draw(), "◷ 0:10")
	s.pass(10 * time.Second)
	h.rest()
	if h.a.shown != nil || timed() {
		t.Error("it is there after its time")
	}
}

// Leaving the chat lets go of its pictures and closes the viewer.
func TestSecretPicturesGo(t *testing.T) {
	s := newSecretDemo()
	closed := make(chan struct{}, 8)
	h := secretHarness(t, s, func(o *Options) {
		g := o.Preferences.Global().Terminal
		g.PicturesInHistory = true
		o.Preferences.SetTerminal(g)
		o.CloseViews = func() { closed <- struct{}{} }
	})
	h.openSecret(mockstore.DemoSecret)
	h.until(func() bool { return len(h.a.pictures.kept) > 0 })
	private := func() (n int) {
		for _, one := range h.a.pictures.kept {
			if one.private {
				n++
			}
		}
		return n
	}
	if private() == 0 {
		t.Fatal("no picture of the chat shows")
	}
	h.a.openChat(s.Chats()[0])
	h.rest()
	if private() != 0 {
		t.Error("its pictures are kept")
	}
	select {
	case <-closed:
	default:
		t.Error("the viewer stays open")
	}
}

// The menu of a secret chat: its key, its timer, an invitation, and the end.
func TestSecretMenu(t *testing.T) {
	s := newSecretDemo()
	h := secretHarness(t, s, nil)
	h.openSecret(mockstore.DemoSecret)
	h.want(h.press("<f3>"), "Сверить ключ", "Таймер самоуничтожения: Без таймера", "Закрыть секретный чат")
	screen := h.press(enter)
	h.want(screen, "Ключ шифрования", "▀▀▀▀", "0B 30 55 7A")
	h.press(escape, "<f3>", down, enter, right, right, enter)
	h.want(h.rest(), "Таймер · 2 секунды")

	screen = h.openSecret(mockstore.DemoSecretInvitation)
	h.want(screen, "Принять приглашение", "Отклонить")
	h.press(enter)
	h.rest()
	if p := h.a.chat.private; p.state.State != secretchat.Established || !h.a.composerShown() {
		t.Errorf("accepted, it is %v", p.state.State)
	}
	h.want(h.openSecret(mockstore.DemoSecretClosed), "Закрываю, всё уже обсудили", "Чат закрыт")
	h.press("<f3>", enter)
	h.want(h.draw(), "Удалить закрытый чат")
	h.press(up, enter)
	h.rest()
	if h.a.chat != nil || slices.ContainsFunc(h.a.secrets.rows, func(c model.Chat) bool { return c.ID == model.SecretDialogID(mockstore.DemoSecretClosed) }) {
		t.Error("the chat is there after it was deleted")
	}
}

// One is begun from the chat with the other one, who has one already to go to.
func TestStartSecretChat(t *testing.T) {
	s := newSecretDemo()
	h := secretHarness(t, s, nil)
	h.open("Мама")
	h.rest()
	h.press("<f3>")
	h.want(h.draw(), "Начать секретный чат")
	h.press(enter)
	h.want(h.draw(), "только на этом устройстве")
	h.press(enter)
	screen := h.rest()
	if h.a.chat.private == nil {
		t.Fatalf("no secret chat was opened:\n%s", screen)
	}
	h.want(screen, "Ожидаем согласия")
	h.a.openChat(s.Chats()[slices.IndexFunc(s.Chats(), func(c model.Chat) bool { return c.ID == 2 })])
	h.a.setFocus()
	h.rest()
	h.press("<f3>", enter)
	h.want(h.draw(), "Выберите чат", "Начать новый чат")
	h.press(enter)
	if h.rest(); h.a.chat.private == nil || h.a.chat.chat.ID != model.SecretDialogID(mockstore.DemoSecret) {
		t.Error("the chat there was is not open")
	}
}

// Nothing of secret chats is offered where nothing may be sent.
func TestNoSecretsReadOnly(t *testing.T) {
	h := secretHarness(t, newSecretDemo(), func(o *Options) { o.ReadOnly = true })
	h.wantNot(h.draw(), "🔒")
	h.open("Мама")
	if got := h.a.chatActions(h.a.catalog()); len(got) != 0 {
		t.Errorf("offered %d actions", len(got))
	}
}

// timedStore has a message with a picture to be seen once.
type timedStore struct {
	*mockstore.Store
	ttl            int
	opened, closed int
	until          time.Time
}

func (s *timedStore) History(chat int64) model.History {
	h := s.Store.History(chat)
	h.Messages = slices.Clone(h.Messages[max(len(h.Messages)-3, 0):])
	last := h.Messages[len(h.Messages)-1].Key
	last.MessageID++
	h.Messages = append(h.Messages, model.Message{Key: last, Kind: model.MessagePhoto, Date: testNow, MediaTTL: s.ttl,
		Media: &model.MessageMedia{ID: "demo/photo", MIMEType: "image/jpeg", Width: 800, Height: 600}})
	return h
}

func (s *timedStore) OpenTimedMedia(model.Message) (time.Time, bool) {
	s.opened++
	return s.until, true
}
func (s *timedStore) CloseTimedMedia(model.MessageKey) { s.closed++ }
func (s *timedStore) MediaDeadline(model.MessageKey) (time.Time, bool) {
	return s.until, s.opened > 0
}

// A picture of an ordinary chat that is seen once is told of as it is seen, and as
// it closes.
func TestSeenOnce(t *testing.T) {
	s := &timedStore{Store: mockstore.New(testNow, 0), ttl: model.ViewOnce}
	h := restHarness{newHarness(t, s, func(o *Options) {
		g := o.Preferences.Global().Terminal
		g.PicturesInHistory = true
		o.Preferences.SetTerminal(g)
	})}
	h.want(h.open("Мама"), "◷")
	h.rest()
	if s.opened != 0 {
		t.Fatal("seen without being opened")
	}
	h.press(up, enter)
	h.until(func() bool { return s.opened > 0 })
	if h.a.shown == nil || s.opened != 1 || s.closed != 0 {
		t.Fatalf("shown %v, opened %d times, closed %d", h.a.shown != nil, s.opened, s.closed)
	}
	h.press(escape)
	if h.rest(); s.opened != 1 || s.closed != 1 {
		t.Errorf("opened %d times, closed %d", s.opened, s.closed)
	}
	if strings.Contains(h.draw(), "▌▌▌") {
		t.Error("it stays on the screen")
	}
}
