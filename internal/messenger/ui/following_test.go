// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"gio-mw/wdk"

	"gioui.org/app"
	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/messenger/tgstore"
	"komarugram/internal/motion"
)

// followingWindow is a window that follows another client: the demo's chats
// are what that one keeps.
type followingWindow struct {
	t      *testing.T
	a      *App
	router input.Router
	ops    op.Ops
	now    time.Time
	cache  *historycache.Cache
	asked  int
}

// keepDemo keeps the demo's chats in cache, as a client of account would.
func keepDemo(t *testing.T, cache *historycache.Cache, account string) *mockstore.Store {
	t.Helper()
	demo := mockstore.New(time.Now(), 0)
	type peer struct {
		ID         int64
		Kind, Name string
		Rights     struct{ Known bool }
	}
	tops, peers := map[int64]int{}, map[int64]peer{}
	for _, chat := range demo.FolderDialogs() {
		kind := map[model.ChatKind]string{model.KindGroup: "channel", model.KindChannel: "channel"}[chat.Kind]
		if kind == "" {
			kind = "user"
		}
		peers[chat.ID] = peer{ID: chat.ID, Kind: kind, Name: chat.Title, Rights: struct{ Known bool }{true}}
		msgs := slices.Clone(demo.History(chat.ID).Messages)
		if len(msgs) == 0 {
			continue
		}
		for i := range msgs {
			msgs[i].Key.AccountID, msgs[i].Key.ChatID = account, chat.ID
			tops[chat.ID] = max(tops[chat.ID], int(msgs[i].Key.MessageID))
		}
		if err := cache.SaveMessages(t.Context(), msgs); err != nil {
			t.Fatal(err)
		}
		if _, err := cache.AddSpan(t.Context(), chat.ID, int(msgs[0].Key.MessageID), tops[chat.ID]); err != nil {
			t.Fatal(err)
		}
	}
	if err := cache.PutAll(t.Context(), map[string]any{"dialogs": demo.FolderDialogs(), "tops": tops, historycache.PeersKey: peers, "kept-at": 1}); err != nil {
		t.Fatal(err)
	}
	return demo
}

func newFollowingWindow(t *testing.T) *followingWindow {
	t.Helper()
	path := filepath.Join(t.TempDir(), "history.db")
	cache, err := historycache.Open(path, "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cache.Close() })
	demo := keepDemo(t, cache, "a")

	store := tgstore.New(nil)
	store.Remember(demo.Me())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); store.Follow(ctx, "a", path, nil) }()
	t.Cleanup(func() { cancel(); <-done; store.Close() })
	for end := time.Now().Add(10 * time.Second); !store.Following(); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("nothing to follow")
		}
	}
	h := &followingWindow{t: t, now: time.Now(), cache: cache}
	w := &appwindow.Window{Window: new(app.Window), Motion: motion.Unwatched()}
	t.Cleanup(w.Motion.Close)
	h.a = New(w, store.Follower(), Services{Preferences: preferences.Memory(), Accounts: &lentAccounts{}, AccountID: "1",
		Following: true, LentOut: func() bool { return false }, TakeBack: func() { h.asked++ }})
	t.Cleanup(h.a.Close)
	return h
}

func (h *followingWindow) frame(gtx layout.Context) {
	gtx.Source = h.router.Source()
	h.a.window.Motion.Frame(gtx)
	h.a.Update(gtx)
	h.a.Layout(gtx)
	h.router.Frame(gtx.Ops)
}

// settle draws until what moves and what loads has come to rest.
func (h *followingWindow) settle() semanticTree {
	for range 25 {
		h.ops.Reset()
		h.now = h.now.Add(50 * time.Millisecond)
		gtx := layout.Context{Ops: &h.ops, Now: h.now, Constraints: layout.Exact(image.Pt(1100, 900)), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, appColors{}.scheme(false)))
		h.frame(gtx)
		time.Sleep(2 * time.Millisecond)
	}
	return semanticsOf(&h.router)
}

func (h *followingWindow) press(buttons pointer.Buttons, at f32.Point) semanticTree {
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: buttons, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	return h.settle()
}

// offers are the controls that can be used, by what they are called.
func offers(tree semanticTree) []string {
	var out []string
	tree.walk(func(n input.SemanticNode, _ int) {
		if n.Desc.Class == semantic.Button && !n.Desc.Disabled && n.Desc.Label+n.Desc.Description != "" {
			out = append(out, strings.TrimSpace(n.Desc.Label+" "+n.Desc.Description))
		}
	})
	return out
}

// A window that follows another client shows the account, and offers nothing
// that would change it.
func TestFollowingOffersNoChange(t *testing.T) {
	skipFrames(t)
	h := newFollowingWindow(t)
	l := h.a.catalog()
	var changes []string
	for _, k := range []string{"message.reply", "message.edit", "message.delete", "message.forward", "message.pin", "message.react", "chat.mute", "chat.unmute",
		"chat_row.pin", "chat_row.archive", "chat_row.read", "chat_row.delete", "composer.send", "composer.attach", "composer.voice", "composer.emoji", "composer.mute"} {
		if text := l.T(k); text != k {
			changes = append(changes, text)
		}
	}
	if len(changes) < 5 {
		t.Fatalf("the texts of what changes an account are called otherwise now: %q", changes)
	}
	check := func(where string, tree semanticTree) {
		t.Helper()
		for _, offer := range offers(tree) {
			if slices.Contains(changes, offer) {
				t.Errorf("%s offers %q", where, offer)
			}
		}
	}
	tree := h.settle()
	check("the list", tree)
	check("the menu of a chat", h.press(pointer.ButtonSecondary, center(tree.control(t, semantic.Button, "Мама").Desc.Bounds)))
	h.press(pointer.ButtonPrimary, f32.Pt(1090, 890))

	for _, chat := range []int64{2, 5} {
		h.a.OpenChat(chat)
		tree = h.settle()
		check("a chat", tree)
		history := h.a.store.(model.ConversationStore).History(chat).Messages
		if len(history) == 0 || len(tree.controls(semantic.Editor, "")) != 0 {
			t.Fatalf("chat %d: %d messages, %d fields", chat, len(history), len(tree.controls(semantic.Editor, "")))
		}
		// The middle of the history is a message, whatever it is.
		check("the menu of a message", h.press(pointer.ButtonSecondary, f32.Pt(520, 700)))
		h.press(pointer.ButtonPrimary, f32.Pt(1090, 890))
	}

	// A message the other client is told of comes to the chat that is open.
	last := h.a.store.(model.ConversationStore).History(5).Messages
	id := last[len(last)-1].Key.MessageID + 1
	if err := h.cache.SaveMessages(t.Context(), []model.Message{{Key: model.MessageKey{AccountID: "a", ChatID: 5, MessageID: id}, Text: "только что", Date: h.now}}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.cache.AddSpan(t.Context(), 5, int(id)-1, int(id)); err != nil {
		t.Fatal(err)
	}
	h.a.store.(model.HistoryEnds).RevealLast(5)
	for end := time.Now().Add(10 * time.Second); len(h.settle().labeled("только что")) == 0; {
		if time.Now().After(end) {
			t.Fatal("the message that came does not show")
		}
	}

	clickLabel(t, &h.router, l.T("lent.take_back"), 0)
	h.settle()
	clickLabel(t, &h.router, l.T("lent.title")+". "+l.T("lent.taking_back"), 0)
	h.settle()
	if h.asked != 1 {
		t.Errorf("asked for the account %d times", h.asked)
	}
}

// TestRenderFollowing draws a window that follows another client, and saves
// the screenshots, for looking at them:
//
//	SESSION_PNG_DIR=/tmp/session go test ./internal/messenger/ui -run RenderFollowing
func TestRenderFollowing(t *testing.T) {
	dir := os.Getenv("SESSION_PNG_DIR")
	if dir == "" {
		t.Skip("set SESSION_PNG_DIR to a directory")
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	h := newFollowingWindow(t)
	h.a.OpenChat(5)
	h.settle()
	for _, name := range []string{"", "-hover", "-asked"} {
		switch name {
		case "-hover":
			hoverLabel(t, &h.router, h.a.catalog().T("lent.title")+". "+h.a.catalog().T("lent.take_back"))
		case "-asked":
			clickLabel(t, &h.router, h.a.catalog().T("lent.take_back"), 0)
		}
		renderFrames(t, image.Pt(1100, 800), filepath.Join(dir, "following"+name+".png"), h.frame)
	}
}
