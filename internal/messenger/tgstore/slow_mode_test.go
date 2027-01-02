// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

func TestSlowModePermissions(t *testing.T) {
	ch := &tg.Channel{ID: 91, Megagroup: true, SlowmodeEnabled: true, Forum: true}
	next := time.Now().Unix() + 55
	full := &tg.ChannelFull{ID: 91, SlowmodeSeconds: 60, SlowmodeNextSendDate: int(next)}
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.ChannelsGetFullChannelRequest); !ok {
			t.Fatalf("unexpected %T", in)
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{Chats: []tg.ChatClass{ch}, FullChat: full}
		return nil
	})
	s.history.serverOffset = func() time.Duration { return 15 * time.Second }
	topic := int64(threadBase - 19)
	s.history.threads = map[int64]*thread{topic: {group: id, top: 19, topic: true}}
	refresh := func() {
		if err := s.RefreshSendPermissions(t.Context(), topic); err != nil {
			t.Fatal(err)
		}
	}
	refresh()
	for _, chat := range []int64{id, topic} {
		p := s.SendPermissions(chat)
		if !p.Allows(model.SendText) || p.SlowModeSeconds != 60 || p.SlowModeUntil.Unix() != next-15 {
			t.Fatal(p)
		}
	}
	// A plain channel object has no deadline of its own.
	s.rememberPeers(nil, []tg.ChatClass{ch})
	if s.SendPermissions(id).SlowModeUntil.Unix() != next-15 {
		t.Fatal("lost timer")
	}
	s.slowModeResult(id, tgerr.New(420, "SLOWMODE_WAIT_7"))
	if left := time.Until(s.SendPermissions(topic).SlowModeUntil); left < 5*time.Second || left > 7*time.Second {
		t.Fatal(left)
	}
	// Exercise a short acknowledgement without a preceding message update.
	s.history.rememberGroupInfo(id, &tg.ChannelFull{})
	s.history.rememberGroupInfo(id, &tg.ChannelFull{SlowmodeSeconds: 60})
	s.slowModeResult(id, nil)
	if left := time.Until(s.SendPermissions(topic).SlowModeUntil); left < 58*time.Second || left > 60*time.Second {
		t.Fatal(left)
	}
	for _, role := range []string{"owner", "admin", "boost", "off"} {
		*ch = tg.Channel{ID: 91, Megagroup: true, SlowmodeEnabled: true, Creator: role == "owner"}
		if role == "admin" {
			ch.SetAdminRights(tg.ChatAdminRights{DeleteMessages: true})
		}
		if role == "boost" {
			full.BoostsApplied = 2
			full.BoostsUnrestrict = 2
		} else {
			full.BoostsApplied = 0
		}
		if role == "off" {
			full.SlowmodeSeconds = 0
			full.SlowmodeNextSendDate = 0
			ch.SlowmodeEnabled = false
		}
		refresh()
		if p := s.SendPermissions(id); !p.SlowModeUntil.IsZero() {
			t.Fatal(role, p)
		}
	}
}

func TestSlowModePending(t *testing.T) {
	s := testStore(t)
	ch := &tg.Channel{ID: 91, Megagroup: true, SlowmodeEnabled: true}
	s.rememberPeers(nil, []tg.ChatClass{ch})
	id := peerID(&tg.PeerChannel{ChannelID: 91})
	s.history.rememberGroupInfo(id, &tg.ChannelFull{SlowmodeSeconds: 30})
	now := time.Now()
	msg := &pendingMessage{chat: id, msg: model.Message{Date: now.Add(-time.Hour), Sending: true}}
	s.history.pending.list = []*pendingMessage{msg}
	if p := s.SendPermissions(id); !p.SlowModePending || !p.SlowModeUntil.IsZero() {
		t.Fatal("expected a pending send without a deadline", p)
	}
	msg.msg.SendError = "failed"
	if p := s.SendPermissions(id); p.SlowModePending || !p.SlowModeUntil.IsZero() {
		t.Fatal("failed message counted")
	}
	msg.msg.SendError = ""
	msg.scheduled = true
	if p := s.SendPermissions(id); p.SlowModePending || !p.SlowModeUntil.IsZero() {
		t.Fatal("scheduled message counted")
	}
	msg.scheduled = false
	delivered := now.Add(-3 * time.Second)
	s.mergeUpdate(model.Message{Key: model.MessageKey{ChatID: id, MessageID: 5}, Outgoing: true, Date: delivered})
	s.slowModeResult(id, nil)
	s.dropPending(msg)
	if p := s.SendPermissions(id); p.SlowModePending || p.SlowModeUntil.Unix() != delivered.Unix()+30 {
		t.Fatal("completion reset the server deadline", p)
	}
}
