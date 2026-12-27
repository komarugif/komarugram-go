// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/middlewares/readonly"
	"testing"
)

func managedStore(t *testing.T, channel *tg.Channel, invoke telegram.InvokeFunc) (*Store, int64) {
	t.Helper()
	s := testStore(t)
	s.rememberPeers(nil, []tg.ChatClass{channel})
	s.history.mu.Lock()
	s.history.api = tg.NewClient(invoke)
	s.history.mu.Unlock()
	return s, peerID(&tg.PeerChannel{ChannelID: channel.ID})
}
func TestChannelManage(t *testing.T) {
	ch := &tg.Channel{ID: 20, Broadcast: true, Title: "A", AccessHash: 50}
	ch.SetAdminRights(tg.ChatAdminRights{InviteUsers: true})
	s, id := managedStore(t, ch, func(ctx context.Context, in bin.Encoder, out bin.Decoder) error {
		if _, ok := in.(*tg.ChannelsGetFullChannelRequest); !ok || !readonly.Reads("channels.getFullChannel") {
			t.Fatal(in)
		}
		*out.(*tg.MessagesChatFull) = tg.MessagesChatFull{FullChat: &tg.ChannelFull{ID: 20, ParticipantsCount: 30}, Chats: []tg.ChatClass{ch}}
		return nil
	})
	s.rememberPeers(nil, []tg.ChatClass{&tg.Channel{ID: 20, Min: true, Broadcast: true}})
	if !s.CanManage(id) {
		t.Fatal("lost rights after min")
	}
	m, err := s.ChannelManage(context.Background(), id)
	if err != nil || m.Members != 30 || !m.Can(model.AdminAdd) || m.Can(model.AdminInfo) {
		t.Fatal(m, err)
	}
	for _, v := range []*tg.Channel{{ID: 20, Broadcast: true}, {ID: 20, Creator: true, Megagroup: true}, {ID: 20, Broadcast: true, Creator: true, Monoforum: true}} {
		s.rememberPeers(nil, []tg.ChatClass{v})
		if s.CanManage(id) {
			t.Fatal("unexpected access")
		}
	}
}
