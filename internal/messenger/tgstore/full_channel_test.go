// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// countFull is a store of a group whose full info answer gives, called with
// the number of the request.
func countFull(t *testing.T, answer func(n int32) error) (*Store, int64, *atomic.Int32) {
	t.Helper()
	asked := new(atomic.Int32)
	ch := &tg.Channel{ID: 20, Creator: true, Megagroup: true, Title: "A", AccessHash: 50}
	s, id := managedStore(t, ch, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.ChannelsGetFullChannelRequest); !ok {
			return tgerr.New(400, "NOT_FAKED")
		}
		if err := answer(asked.Add(1)); err != nil {
			return err
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{
			FullChat: &tg.ChannelFull{ID: 20, AvailableReactions: &tg.ChatReactionsAll{}},
			Chats:    []tg.ChatClass{ch},
		}
		return nil
	})
	s.reactions.mu.Lock()
	s.reactions.allLoaded = true
	s.reactions.mu.Unlock()
	return s, id, asked
}

func TestFullChannelShared(t *testing.T) {
	answer := make(chan struct{})
	s, id, asked := countFull(t, func(int32) error { <-answer; return nil })
	ctx := t.Context()
	// Who asked first leaves; the others get the answer all the same.
	gone, leave := context.WithCancel(ctx)
	left := make(chan error)
	go func() { left <- s.RefreshSendPermissions(gone, id) }()
	for asked.Load() == 0 {
		time.Sleep(time.Millisecond)
	}
	leave()
	if err := <-left; err == nil {
		t.Fatal("the answer came before it was given")
	}
	var wg sync.WaitGroup
	wg.Go(func() {
		if err := s.RefreshSendPermissions(ctx, id); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		if _, err := s.ChatAppearance(ctx, id); err != nil {
			t.Error(err)
		}
	})
	wg.Go(func() {
		if _, err := s.ChatTranslationHidden(ctx, id); err != nil {
			t.Error(err)
		}
	})
	close(answer)
	wg.Wait()
	if _, _, ok := s.ChatReactions(id); !ok {
		t.Error("the reactions were not kept from the answer")
	}
	if _, err := s.ChannelManage(ctx, id); err != nil {
		t.Error(err)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("%d requests for one chat opened", n)
	}
	// A change makes the next one ask, and so does a decision.
	s.bumpManagement(id)
	if _, err := s.ChannelManage(ctx, id); err != nil || asked.Load() != 2 {
		t.Fatal("not asked again after a change", err, asked.Load())
	}
	if err := s.refreshPermissions(ctx, id, true); err != nil || asked.Load() != 3 {
		t.Fatal("decided by an old answer", err, asked.Load())
	}
}

func TestFullChannelFlood(t *testing.T) {
	s, id, asked := countFull(t, func(int32) error { return tgerr.New(420, "FLOOD_WAIT_40") })
	for range 3 {
		err := s.RefreshSendPermissions(t.Context(), id)
		if wait, ok := tgerr.AsFloodWait(err); !ok || wait < 30*time.Second || wait > 40*time.Second {
			t.Fatal("the wait was not told:", err)
		}
	}
	// The menu of a message asks for the reactions on every frame.
	for range 20 {
		s.ChatReactions(id)
		time.Sleep(time.Millisecond)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("%d requests while Telegram told to wait", n)
	}
}

func TestReactionsNotAskedEachFrame(t *testing.T) {
	s, id, asked := countFull(t, func(int32) error { return tgerr.New(500, "INTERNAL") })
	for range 50 {
		s.ChatReactions(id)
		time.Sleep(time.Millisecond)
	}
	if n := asked.Load(); n != 1 {
		t.Fatalf("%d requests of a menu after a failure", n)
	}
}

func TestFullChannelShortFlood(t *testing.T) {
	if testing.Short() {
		t.Skip("waits a second out")
	}
	s, id, asked := countFull(t, func(n int32) error {
		if n == 1 {
			return tgerr.New(420, "FLOOD_WAIT_1")
		}
		return nil
	})
	if _, err := s.ChannelManage(t.Context(), id); err != nil || asked.Load() != 2 {
		t.Fatal(err, asked.Load())
	}
}

func TestUpdateChannelAsksForShown(t *testing.T) {
	old := refreshDelay
	refreshDelay = 20 * time.Millisecond
	t.Cleanup(func() { refreshDelay = old })
	s, id, asked := countFull(t, func(int32) error { return nil })
	updates := &tg.Updates{}
	for range 5 {
		updates.Updates = append(updates.Updates, &tg.UpdateChannel{ChannelID: 20})
	}
	tell := func() {
		t.Helper()
		if err := s.Handle(t.Context(), updates); err != nil {
			t.Fatal(err)
		}
		time.Sleep(10 * refreshDelay)
	}
	rev := s.ManageRevision(id)
	tell()
	if n := asked.Load(); n != 0 {
		t.Fatalf("%d requests for a chat not shown", n)
	}
	if s.ManageRevision(id) == rev {
		t.Fatal("the change was not told to the management page")
	}
	s.WatchChat(t, id)
	tell()
	if n := asked.Load(); n != 1 {
		t.Fatalf("%d requests for the chat shown", n)
	}
}

// Every reader of the full info shares its requests: see fullChannel.
func TestFullChannelAskedInOnePlace(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range files {
		if name == "full_channel.go" || strings.HasSuffix(name, "_test.go") {
			continue
		}
		data, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), ".ChannelsGetFullChannel(") {
			t.Errorf("%s asks for a full channel past fullChannel", name)
		}
	}
}
