// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Exercise the existing conversion path without opening an account. No
// server-side draft or notification changes accompany this migration.
func TestGroupMigrationDialogs(t *testing.T) {
	for _, services := range []bool{true, false} {
		t.Run(fmt.Sprintf("serviceMessages=%v", services), func(t *testing.T) {
			ctx := t.Context()
			before := &tg.Chat{ID: 33, Title: "Workshop", Creator: true, ParticipantsCount: 6}
			old := *before
			old.Deactivated = true
			next := &tg.Channel{ID: 44, AccessHash: 77, Title: before.Title, Creator: true, Megagroup: true}
			old.SetMigratedTo(&tg.InputChannel{ChannelID: next.ID, AccessHash: next.AccessHash})
			a, b := basicChat(old.ID), superChat(next.ID)
			p, q := chatPeer(a), chatPeer(b)
			now := int(time.Now().Unix())
			hello := &tg.Message{ID: 2, PeerID: q, Date: now, Message: "after"}
			var calls int
			s, broadcast := managedStore(t, &tg.Channel{ID: 50, AccessHash: 60, Broadcast: true, Creator: true}, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
				switch r := in.(type) {
				case *tg.MessagesMigrateChatRequest:
					calls++
					if r.ChatID != old.ID {
						return fmt.Errorf("wrong target %d", r.ChatID)
					}
					updates := &tg.Updates{Chats: []tg.ChatClass{&old, next}}
					if services {
						// The service messages alone must suffice.
						updates.Chats = []tg.ChatClass{next}
						updates.Updates = []tg.UpdateClass{
							&tg.UpdateNewMessage{Message: &tg.MessageService{ID: 3, PeerID: p, Date: now - 1, Out: true, Action: &tg.MessageActionChatMigrateTo{ChannelID: next.ID}}},
							&tg.UpdateNewChannelMessage{Message: &tg.MessageService{ID: 1, PeerID: q, Date: now - 1, Out: true, Action: &tg.MessageActionChannelMigrateFrom{ChatID: old.ID, Title: old.Title}}},
						}
					}
					out.(*tg.UpdatesBox).Updates = updates
				case *tg.MessagesGetDialogFiltersRequest:
					*out.(*tg.MessagesDialogFilters) = tg.MessagesDialogFilters{}
				case *tg.MessagesGetPinnedDialogsRequest:
					*out.(*tg.MessagesPeerDialogs) = tg.MessagesPeerDialogs{}
				case *tg.MessagesGetDialogsRequest:
					page := &tg.MessagesDialogs{}
					if r.FolderID == 0 {
						page.Dialogs = []tg.DialogClass{&tg.Dialog{Peer: q, TopMessage: hello.ID}}
						page.Chats = []tg.ChatClass{next}
						page.Messages = []tg.MessageClass{hello}
					}
					out.(*tg.MessagesDialogsBox).Dialogs = page
				default:
					return fmt.Errorf("unexpected %T", in)
				}
				return nil
			})
			s.rememberPeers(nil, []tg.ChatClass{before})
			s.history.histories[a] = &model.History{}
			s.chats = []model.Chat{{ID: a, Kind: model.KindGroup, Title: before.Title, Muted: true, Draft: &model.Draft{Text: "unsent", ReplyTo: 2, Date: time.Unix(int64(now-2), 0)}}}
			if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateNewMessage{Message: &tg.Message{ID: 2, PeerID: p, Date: now - 3, Message: "before", Out: true}}}); err != nil {
				t.Fatal(err)
			}
			var notices []model.MessageNotice
			s.SetNotices(func(n model.MessageNotice) { notices = append(notices, n) })
			check := func() {
				t.Helper()
				if err := s.persistDialogs(ctx); err != nil {
					t.Fatal(err)
				}
				kept, err := cachedDialogs(ctx, s.Cache())
				if err != nil {
					t.Fatal(err)
				}
				for _, list := range [][]model.Chat{kept, s.Chats()} {
					if !slices.Equal(chatIDs(list), []int64{b}) || !list[0].Muted || list[0].Draft == nil || list[0].Draft.Text != "unsent" || list[0].Draft.ReplyTo != 0 {
						t.Fatalf("migration lost dialog state: %+v", list)
					}
				}
			}
			g, err := s.PrepareDiscussion(ctx, broadcast, discussionGroup(before))
			if err != nil || calls != 1 || g.Chat.ID != b || g.Basic {
				t.Fatalf("migration result=%+v calls=%d err=%v", g, calls, err)
			}
			check()
			if len(notices) != 0 {
				t.Fatal("notified about a migration")
			}
			if err := s.Handle(ctx, &tg.UpdateShort{Update: &tg.UpdateNewChannelMessage{Message: hello}}); err != nil {
				t.Fatal(err)
			}
			check()
			if len(notices) != 1 || notices[0].Chat.ID != b || !notices[0].Chat.Muted {
				t.Fatal("wrong notice", notices)
			}
			for id, want := range map[int64]string{a: "before", b: "after"} {
				msgs, err := s.Cache().Around(ctx, id, 0, 20)
				if err != nil || !slices.ContainsFunc(msgs, func(m model.Message) bool { return m.Key.MessageID == 2 && m.Text == want }) {
					t.Fatal(id, err, msgs)
				}
			}
			if !slices.ContainsFunc(s.History(a).Messages, func(m model.Message) bool { return m.Text == "before" }) {
				t.Fatal("lost open history")
			}
			if err := s.loadDialogs(ctx, s.history.api, 1); err != nil {
				t.Fatal(err)
			}
			check()
			s.setDraft(b, nil)
			s.setMuted(b, tg.PeerNotifySettings{})
			if err := s.loadDialogs(ctx, s.history.api, 1); err != nil {
				t.Fatal(err)
			}
			if c := s.Chats()[0]; c.Draft != nil || c.Muted {
				t.Fatal("restored a cleared draft or mute", c)
			}
			if to, err := s.MigrateGroup(ctx, a); to != b || err != nil || calls != 1 {
				t.Fatal("repeated migration", to, err, calls)
			}
		})
	}
}

func TestGroupMigrationConflict(t *testing.T) {
	s := testStore(t)
	a, b := basicChat(33), superChat(44)
	s.chats = []model.Chat{{ID: a, Kind: model.KindGroup, Draft: &model.Draft{Text: "before"}}, {ID: b, Kind: model.KindGroup, Draft: &model.Draft{Text: "new"}}}
	old := &tg.Chat{ID: 33, Title: "Workshop", Creator: true}
	old.SetMigratedTo(&tg.InputChannel{ChannelID: 44, AccessHash: 77})
	s.rememberPeers(nil, []tg.ChatClass{old})
	if rows := s.Chats(); len(rows) != 1 || rows[0].ID != b || rows[0].Draft.Text != "new" {
		t.Fatal(rows)
	}
	if s.managePeer(b).Hash != 77 || s.CanManage(a) {
		t.Fatal("lost the migration reference")
	}
}

func TestGroupMigrationRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history")
	ctx := t.Context()
	open := func() *Store {
		s := New(nil)
		if err := s.Configure(ctx, "a", path, nil); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	a, b := basicChat(33), superChat(44)
	s.chats = []model.Chat{{ID: a, Kind: model.KindGroup, Muted: true, Draft: &model.Draft{Text: "before", ReplyTo: 21, Entities: []model.Entity{{Length: 6}}}}}
	s.moveGroup(groupMove{a, 44, 77, "club"})
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s = open()
	defer s.Close()
	if s.MigratedGroup(a) != b || s.managePeer(b).Hash != 77 {
		t.Fatal("missing cached migration")
	}
	page := newList(1)
	page.add(&tg.MessagesDialogs{Dialogs: []tg.DialogClass{&tg.Dialog{Peer: chatPeer(a)}, &tg.Dialog{Peer: chatPeer(b)}}})
	rows, entries := s.withKept(page, false, true)
	if _, old := entries[a]; old || len(rows) != 1 || rows[0].ID != b || !rows[0].Muted || rows[0].Draft == nil || rows[0].Draft.ReplyTo != 0 || len(rows[0].Draft.Entities) != 1 {
		t.Fatal("late old dialog", rows)
	}
	page = newList(1)
	d := &tg.Dialog{Peer: chatPeer(b), Draft: &tg.DraftMessage{Message: "server", Date: 100}}
	d.NotifySettings.SetMuteUntil(0)
	page.add(&tg.MessagesDialogs{Dialogs: []tg.DialogClass{d}})
	rows, _ = s.withKept(page, false, true)
	if len(rows) != 1 || rows[0].Muted || rows[0].Draft == nil || rows[0].Draft.Text != "server" {
		t.Fatal("server settings lost", rows)
	}
}
