// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/security"
)

// followed is an account two clients share: one has it, and the other reads
// what that one keeps.
type followed struct {
	t         *testing.T
	owner     *Store
	window    *Store
	path, dir string
	date      int
}

func newFollowed(t *testing.T, p *security.Manager) *followed {
	t.Helper()
	root := t.TempDir()
	f := &followed{t: t, path: filepath.Join(root, "h"), dir: filepath.Join(root, "media"), date: int(time.Now().Unix())}
	f.owner = New(nil)
	f.owner.SetMediaDir(f.dir)
	if err := f.owner.Configure(t.Context(), "a", f.path, p); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.owner.Close() })
	f.owner.KeepOften(true)
	f.owner.rememberPeers([]tg.UserClass{&tg.User{ID: 5, FirstName: "Anna", AccessHash: 1}, &tg.User{ID: 6, FirstName: "Boris", AccessHash: 1}}, nil)
	f.owner.publish(func() {
		f.owner.chats = []model.Chat{{ID: 5, Kind: model.KindUser, Title: "Anna"}, {ID: 6, Kind: model.KindUser, Title: "Boris"}}
	})
	return f
}

// follow starts the window's store on what there is by now.
func (f *followed) follow(p *security.Manager) *Follower {
	f.t.Helper()
	f.window = New(nil)
	f.window.SetMediaDir(f.dir)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.window.Follow(ctx, "a", f.path, p)
	}()
	f.t.Cleanup(func() {
		cancel()
		<-done
		if err := f.window.Close(); err != nil {
			f.t.Error(err)
		}
	})
	f.wait("a store that follows", f.window.Following)
	return f.window.Follower()
}

func (f *followed) wait(what string, ok func() bool) {
	f.t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(5 * time.Millisecond) {
		if time.Now().After(end) {
			f.t.Fatal("no ", what)
		}
	}
}

func (f *followed) update(updates ...tg.UpdateClass) {
	f.t.Helper()
	if err := f.owner.Handle(f.t.Context(), &tg.Updates{Updates: updates}); err != nil {
		f.t.Fatal(err)
	}
}

func (f *followed) message(chat int64, id int, text string) *tg.Message {
	f.date++
	return &tg.Message{ID: id, PeerID: &tg.PeerUser{UserID: chat}, FromID: &tg.PeerUser{UserID: chat}, Message: text, Date: f.date}
}

func (f *followed) come(chat int64, id int, text string) {
	f.t.Helper()
	f.update(&tg.UpdateNewMessage{Message: f.message(chat, id, text)})
}

func texts(h model.History) string {
	var out []string
	for _, m := range h.Messages {
		out = append(out, m.Text)
	}
	return strings.Join(out, " ")
}

// What the other client is told shows here: messages come, change and go, the
// list follows, and nothing of it is written from here.
func TestFollowsAnotherClient(t *testing.T) {
	f := newFollowed(t, nil)
	f.come(5, 1, "one")
	f.come(5, 2, "two")
	w := f.follow(nil)
	view := new(int)
	w.WatchChat(view, 5)
	shows := func(want string) {
		t.Helper()
		// A window asks for the chat it shows on each frame.
		f.wait("history "+want+", but "+texts(w.History(5)), func() bool { w.OpenChat(5); return texts(w.History(5)) == want })
	}
	shows("one two")

	f.come(5, 3, "three")
	shows("one two three")
	edited := f.message(5, 2, "TWO")
	edited.EditDate = f.date
	f.update(&tg.UpdateEditMessage{Message: edited})
	shows("one TWO three")
	f.update(&tg.UpdateDeleteMessages{Messages: []int{1}})
	shows("TWO three")

	dialog := func(chat int64) model.Chat {
		chats := w.FolderDialogs()
		i := slices.IndexFunc(chats, func(c model.Chat) bool { return c.ID == chat })
		if i < 0 {
			return model.Chat{}
		}
		return chats[i]
	}
	f.come(6, 4, "hello")
	f.wait("chat in the list", func() bool { return dialog(6).Last.Text == "hello" && dialog(6).Unread == 1 })
	f.owner.MarkRead(6, 4, true)
	f.wait("read chat", func() bool { return dialog(6).Unread == 0 })

	// One not on screen is read when it is opened.
	w.OpenChat(6)
	f.wait("other history", func() bool { return texts(w.History(6)) == "hello" })
	f.come(6, 5, "again")
	f.wait("other history as it is now", func() bool { w.OpenChat(6); return texts(w.History(6)) == "hello again" })

	// The place in a chat is the window's own.
	w.SaveView(model.Viewport{AccountID: "a", ChatID: 5, AnchorMessageID: 2}, nil)
	var kept model.Viewport
	if found, err := f.owner.Cache().Get(t.Context(), "viewport/5", &kept); err != nil || found {
		t.Errorf("the window wrote where it is: %v, %v", found, err)
	}
	if err := f.window.Cache().Put(t.Context(), "key", 1); !noRoom(err) {
		t.Errorf("a write through the window's cache: %v", err)
	}
}

// The end of a chat shows what came last, though the other client did not read
// what is between.
func TestFollowsOverAGap(t *testing.T) {
	f := newFollowed(t, nil)
	f.come(5, 1, "one")
	w := f.follow(nil)
	w.WatchChat(new(int), 5)
	f.wait("history", func() bool { w.OpenChat(5); return texts(w.History(5)) == "one" })
	f.owner.endLive(0)
	f.come(5, 50, "fifty")
	f.wait("end of the chat", func() bool { w.OpenChat(5); return strings.HasSuffix(texts(w.History(5)), "fifty") })
}

// Messages that come are told of, but for those the other client has read.
func TestFollowerTellsOfMessages(t *testing.T) {
	f := newFollowed(t, nil)
	f.come(5, 1, "before")
	f.follow(nil)
	told := make(chan string, 10)
	f.window.SetNotices(func(n model.MessageNotice) { told <- n.Chat.Title + ": " + n.Message.Text })
	f.come(5, 2, "seen there")
	f.owner.MarkRead(5, 2, true)
	f.come(6, 3, "news")
	select {
	case got := <-told:
		if got != "Boris: news" {
			t.Errorf("told of %q", got)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("told of nothing")
	}
	select {
	case got := <-told:
		t.Errorf("told of %q as well", got)
	case <-time.After(500 * time.Millisecond):
	}
}

// Media the other client downloads show here, small and large, encrypted or
// not, and those it does not have are told as missing.
func TestFollowsMedia(t *testing.T) {
	for _, protected := range []bool{false, true} {
		t.Run(fmt.Sprint("protected ", protected), func(t *testing.T) {
			var p *security.Manager
			if protected {
				var err error
				if p, err = security.OpenPath(filepath.Join(t.TempDir(), "security.json"), nil); err != nil {
					t.Fatal(err)
				}
				if err = p.Enable(t.Context(), "x"); err != nil {
					t.Fatal(err)
				}
			}
			f := newFollowed(t, p)
			w := f.follow(p)
			large := bytes.Repeat([]byte("0123456789abcdef"), 3*historycache.MediaChunk/16)
			for id, data := range map[string][]byte{"photo/1/small": []byte("small"), "photo/2/large": large} {
				m := model.Message{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: id, Size: int64(len(data))}}
				if _, err := w.Media(t.Context(), m); !errors.Is(err, model.ErrElsewhere) {
					t.Fatalf("%s before it came: %v", id, err)
				}
				if _, err := w.Media(model.AutomaticDownload(t.Context()), m); !errors.Is(err, model.ErrNotAutomatic) {
					t.Fatalf("%s before it came, asked for by nobody: %v", id, err)
				}
				asked := w.AutoRevision()
				if err := f.owner.Cache().SaveMedia(t.Context(), id, data); err != nil {
					t.Fatal(err)
				}
				f.wait(id, func() bool { b, err := w.Media(t.Context(), m); return err == nil && bytes.Equal(b, data) })
				f.wait("offer to ask for media again", func() bool { return w.AutoRevision() != asked })
				if err := f.window.Cache().SaveMedia(t.Context(), id, []byte("other")); !noRoom(err) {
					t.Errorf("written from the window: %v", err)
				}
			}
			// What the window read stays for the other client.
			if b, err := f.owner.Cache().Media(t.Context(), "photo/2/large"); err != nil || !bytes.Equal(b, large) {
				t.Errorf("the other client's media after: %d bytes, %v", len(b), err)
			}
		})
	}
}

// changing are the starts of the names of methods that change something. A
// Follower has none: the interface would offer it.
var changing = []string{"Send", "Set", "Delete", "Edit", "Mark", "Read", "Save", "Forward", "Toggle", "Vote", "Pin", "Join", "Leave", "Block", "Queue", "Cancel", "Download", "Remove", "Clear", "Archive", "Reorder", "Refresh", "Reconnect", "Close", "Configure", "Cache", "Store"}

func TestFollowerChangesNothing(t *testing.T) {
	typ := reflect.TypeFor[*Follower]()
	for i := range typ.NumMethod() {
		name := typ.Method(i).Name
		if name == "SaveView" || name == "SendPermissions" {
			// Neither writes: see them.
			continue
		}
		if slices.ContainsFunc(changing, func(start string) bool {
			rest, ok := strings.CutPrefix(name, start)
			return ok && (rest == "" || rest[0] >= 'A' && rest[0] <= 'Z')
		}) {
			t.Errorf("Follower.%s", name)
		}
	}
}
