// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"komarugram/internal/messenger/model"
)

// The demo on a disconnected device still has the page previously opened.
type offlineJournal struct{ model.AdminLogStore }

func (s offlineJournal) AdminLog(ctx context.Context, q model.AdminQuery) ([]model.AdminEvent, error) {
	if !q.Disk {
		return nil, errors.New("offline")
	}
	return s.AdminLogStore.AdminLog(ctx, q)
}

func TestJournalAdmin(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 800))
	page := h.chatEvents(3)
	v := &h.a.history.journal
	if !v.remote || !h.shows("Telegram") || !h.shows("На устройстве") {
		t.Fatal("missing Telegram tab")
	}
	i := slices.IndexFunc(page.messages, isAlbum)
	if i < 0 {
		t.Fatal("missing album")
	}
	if slices.Contains(page.menuActions(page.messages[i]), actionJournalShow) {
		t.Fatal("jump to deleted message")
	}
	page.openPhoto(page.messages[i].Attachments[0])
	waitFor(t, "album in viewer", h.frame, func() bool { return h.a.viewer.open })
	h.escape()
	waitFor(t, "close viewer", h.frame, func() bool { return !h.a.viewer.open })
	if !v.open() {
		t.Fatal("closed journal with viewer")
	}
	h.tap("На устройстве")
	waitFor(t, "device journal", h.frame, func() bool { return !v.remote && len(page.messages) > 0 && page.messages[0].Journal.Admin == nil })
}

func TestRenderJournal(t *testing.T) { rendering(t, journalRender) }

func journalRender(t *testing.T) {
	dir := os.Getenv("JOURNAL_PNG_DIR")
	if dir == "" {
		t.Skip("set JOURNAL_PNG_DIR")
	}
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	for _, screen := range []struct {
		name string
		size image.Point
		dark bool
	}{{"light", image.Pt(1000, 800), false}, {"dark", image.Pt(1000, 800), true}, {"phone", phoneSize, false}} {
		h := newColumnHarness(t, screen.size)
		h.dark = screen.dark
		shoot := func(name string) {
			t.Helper()
			h.frames(20)
			img, err := renderSnapshot(&h.ops, h.size)
			if err != nil {
				t.Fatal(err)
			}
			f, err := os.Create(filepath.Join(dir, "journal-"+name+"-"+screen.name+".png"))
			if err != nil {
				t.Fatal(err)
			}
			if err = png.Encode(f, img); err != nil {
				t.Fatal(err)
			}
			if err = f.Close(); err != nil {
				t.Fatal(err)
			}
		}
		h.accountEvents()
		shoot("all")
		j := h.a.journal
		hoverLabel(t, &h.router, "Анна Смирнова")
		shoot("all-hover")
		hoverLabel(t, &h.router, "Упоминания")
		shoot("all-hover-chip")
		h.tap("В сети")
		h.tap("Упоминания")
		waitFor(t, "two filters", h.frame, func() bool { return j.result == nil })
		shoot("all-filtered")
		j.events, j.rows = nil, nil
		shoot("all-empty")
		h.chatEvents(2)
		shoot("chat-person")
		h.chatEvents(7)
		shoot("chat-group")
		h.chatEvents(3)
		v := &h.a.history.journal
		settle := func() { waitFor(t, "journal page", h.frame, func() bool { return !v.source.History(0).LoadingOlder }) }
		settle()
		shoot("admin")
		h.tap("На устройстве")
		settle()
		shoot("admin-local")
		h.tap("Telegram")
		settle()
		h.tap("Закреплённые")
		settle()
		shoot("admin-empty")
		h.tap("Закреплённые")
		settle()
		v.admin = offlineJournal{v.admin}
		v.reset(h.a.history)
		settle()
		shoot("admin-offline")
		// From up in a long journal: the buttons to its ends.
		h.chatEvents(2)
		v.source.store = longJournal{v.source.store}
		v.clearPage()
		v.reset(h.a.history)
		waitFor(t, "a long journal", h.frame, func() bool { return len(v.page.messages) >= model.JournalPageSize })
		v.page.list.Position.First, v.page.list.Position.Offset, v.page.list.Position.BeforeEnd = 40, 0, true
		shoot("ends")
	}
}

type adminPages struct {
	model.AdminLogStore
	calls []model.AdminQuery
}

func (p *adminPages) AdminLog(_ context.Context, q model.AdminQuery) ([]model.AdminEvent, error) {
	p.calls = append(p.calls, q)
	if !q.Disk {
		return nil, nil
	}
	return []model.AdminEvent{{ID: 7, ChatID: 1, Kind: model.AdminJoin, Action: "join"}}, nil
}

func TestJournalAdminFallback(t *testing.T) {
	server := new(adminPages)
	h := &journalHistory{changed: func() {}}
	h.clear()
	h.oldest = 10
	h.events = []model.JournalEvent{{ID: 10}}
	h.ids[10] = journalBase
	h.high = journalBase + 32
	h.loadAdmin(context.Background(), func() {}, adminRequest{asked: h.asked, store: server, query: model.AdminQuery{ChatID: 1, MaxID: 10}, older: true})
	if len(server.calls) != 2 || server.calls[0].Disk || !server.calls[1].Disk || h.oldest != 7 || len(h.h.Messages) != 2 || h.h.Messages[1].Key.MessageID != journalBase {
		t.Fatalf("calls %+v, oldest %d", server.calls, h.oldest)
	}
}

func TestJournalAdminFilters(t *testing.T) {
	f := filtersFor("delete", "edit", "pin", "join", "leave", "ban", "promote", "settings", "invite", "call", "topic")
	f.selected[0], f.selected[6], f.selected[10] = true, true, true
	if !slices.Equal(f.adminKinds(), []model.AdminKind{model.AdminDelete, model.AdminPromote, model.AdminTopic}) {
		t.Fatal(f.adminKinds())
	}
}

func TestJournalAdminPaging(t *testing.T) {
	h := &journalHistory{admin: new(adminPages), visible: func() bool { return false }}
	h.clear()
	if h.load(false) || h.load(true) {
		t.Fatal("request while hidden")
	}
	r := adminRequest{asked: h.asked, initial: true}
	h.acceptAdmin(r, []model.AdminEvent{{ID: 1}}, true, false, nil)
	first := h.ids[1]
	h.acceptAdmin(r, []model.AdminEvent{{ID: 10}}, false, false, nil)
	tail := h.ids[10]
	r.older, r.initial = true, false
	h.acceptAdmin(r, []model.AdminEvent{{ID: 9}, {ID: 8}}, false, false, nil)
	if h.ids[1] != first || h.ids[10] != tail || h.ids[8] >= tail || h.ids[9] >= tail || h.oldest != 8 {
		t.Fatal("backfill moved existing rows or created a flight", h.ids)
	}
	h.acceptAdmin(r, nil, false, true, context.DeadlineExceeded)
	if h.h.HasOlder || h.h.Err != nil || len(h.h.Messages) != 4 || !h.takeOffline() || h.takeOffline() {
		t.Fatal("failed page looped, hid the history or missed the offline notice")
	}
}
