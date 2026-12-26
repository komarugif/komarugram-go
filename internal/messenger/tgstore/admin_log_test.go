// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestAdminLogDeletedStaysOutOfHistory(t *testing.T) {
	for _, on := range []bool{true, false} {
		ctx := context.Background()
		s := testStore(t)
		s.SetJournal(on, 30)
		chat := peerID(&tg.PeerChannel{ChannelID: 22})
		c := s.history
		c.mu.Lock()
		c.peers[chat] = peerRecord{ID: 22, Kind: "channel", Rights: peerRights{Admin: true}}
		c.histories[chat] = &model.History{}
		c.deleted[model.MessageKey{AccountID: "a", ChatID: chat, MessageID: 5}] = true
		calls := 0
		c.api = tg.NewClient(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
			req := in.(*tg.ChannelsGetAdminLogRequest)
			calls++
			if calls == 1 && (!req.EventsFilter.Delete || req.Limit != 100) {
				t.Fatal(req)
			}
			if calls == 2 && (req.MaxID != 102 || req.Limit != 1) {
				t.Fatal(req)
			}
			m := &tg.Message{ID: 5, Message: "gone", FromID: &tg.PeerUser{UserID: 8}, Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 3, FileReference: []byte{byte(calls)}, Sizes: []tg.PhotoSizeClass{&tg.PhotoSize{Type: "x", W: 90, H: 90, Size: 100}}}}}
			*out.(*tg.ChannelsAdminLogResults) = tg.ChannelsAdminLogResults{Users: []tg.UserClass{&tg.User{ID: 8, FirstName: "Ann"}}, Events: []tg.ChannelAdminLogEvent{{ID: 101, Date: int(time.Now().Unix()), UserID: 8, Action: &tg.ChannelAdminLogEventActionDeleteMessage{Message: m}}}}
			return nil
		}))
		c.mu.Unlock()
		q := model.AdminQuery{ChatID: chat, Kinds: []model.AdminKind{model.AdminDelete}}
		log, err := s.AdminLog(ctx, q)
		if err != nil || len(log) != 1 || log[0].Before == nil || log[0].Before.Text != "gone" || log[0].Before.SenderName != "Ann" {
			t.Fatal(log, err)
		}
		if err = s.refreshReference(ctx, *log[0].Before); err != nil || calls != 2 {
			t.Fatal(err, calls)
		}
		if len(s.History(chat).Messages) != 0 {
			t.Fatal("deleted message returned to History")
		}
		if around, err := s.Cache().Around(ctx, chat, 5, 10); err != nil || len(around) != 0 {
			t.Fatal(around, err)
		}
		disk, err := s.Cache().AdminLog(ctx, q)
		if err != nil || on != (len(disk) == 1) {
			t.Fatal(on, len(disk), err)
		}
	}
}

func TestAdminLogRights(t *testing.T) {
	s := New(nil)
	p := peerRecord{Kind: "channel", Rights: peerRights{Admin: true}}
	for i := range 5 {
		s.history.peers[1] = p
		if s.AdminLogAvailable(1) != (i == 0) {
			t.Fatal(i)
		}
		p.Rights.Admin = i != 0
		p.Rights.Left = i == 1
		p.Rights.Monoforum = i == 2
		if i == 3 {
			p.Kind = "chat"
		}
	}
}
