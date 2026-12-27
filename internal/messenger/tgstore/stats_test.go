// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/telegram"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/dcpool"
	"komarugram/pkg/middlewares/readonly"
)

func TestStatsReadOnly(t *testing.T) {
	for _, req := range []interface{ TypeName() string }{
		&tg.StatsGetBroadcastStatsRequest{}, &tg.StatsGetMegagroupStatsRequest{}, &tg.StatsLoadAsyncGraphRequest{}, &tg.StatsGetMessageStatsRequest{}, &tg.StatsGetStoryStatsRequest{}, &tg.StatsGetPollStatsRequest{}, &tg.StatsGetMessagePublicForwardsRequest{}, &tg.StatsGetStoryPublicForwardsRequest{}, &tg.ChannelsGetMessagesRequest{}, &tg.StoriesGetStoriesByIDRequest{},
	} {
		if !readonly.Reads(req.TypeName()) {
			t.Error(req.TypeName())
		}
	}
}

func TestStatsDC(t *testing.T) {
	main, remote := new(tg.Client), new(tg.Client)
	for _, dc := range []int{0, 2, 4} {
		calls := 0
		migrated, err := routeStats(main, 2, dc, func(d int) *tg.Client {
			if d != 4 {
				t.Fatalf("pool DC %d", d)
			}
			return remote
		}, func(api *tg.Client) error {
			calls++
			if (api == remote) != (calls == 1 && dc == 4) {
				t.Fatalf("DC %d call %d", dc, calls)
			}
			return tgerr.New(303, "STATS_MIGRATE_2")
		})
		if calls != 2 || migrated != 2 || !tgerr.Is(err, "STATS_MIGRATE") {
			t.Fatal(calls, migrated, err)
		}
	}
}

func statsStore(t *testing.T, invoke telegram.InvokeFunc) (*Store, int64) {
	t.Helper()
	s := testStore(t)
	ch := superChat(22)
	s.history.mu.Lock()
	s.history.peers[ch] = peerRecord{ID: 22, Kind: "channel", Rights: peerRights{Admin: true, Broadcast: true, Post: true}}
	s.history.api = tg.NewClient(invoke)
	s.history.mu.Unlock()
	return s, ch
}

func TestStatsPermissions(t *testing.T) {
	full := &tg.ChannelFull{ID: 22, CanViewStats: true, StatsDC: 4}
	s, ch := statsStore(t, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		out.(*tg.MessagesChatFull).FullChat = full
		return nil
	})
	m := model.Message{Key: model.MessageKey{ChatID: ch, MessageID: 5}, Views: 9}
	if s.StatsAvailable(ch) || s.PostStatsAvailable(ch, m) {
		t.Fatal("unavailable stats offered")
	}
	m.Views++
	if !s.PostStatsAvailable(ch, m) {
		t.Fatal("ten views")
	}
	if err := s.RefreshSendPermissions(t.Context(), ch); err != nil {
		t.Fatal(err)
	}
	for i, c := range []*tg.Channel{{ID: 22, Broadcast: true, Creator: true}, {ID: 22, Min: true}, {ID: 22, Broadcast: true}} {
		s.rememberPeers(nil, []tg.ChatClass{c})
		_, p, _ := s.chatPeer(ch)
		if !p.Rights.CanViewStats || p.Rights.StatsDC != 4 || s.StatsAvailable(ch) != (i != 2) || s.PostStatsAvailable(ch, m) != (i != 2) {
			t.Fatal(i, p.Rights)
		}
	}
	if !errors.Is(s.statsError(ch, tgerr.New(400, "CHAT_ADMIN_REQUIRED")), model.ErrStatsAccess) {
		t.Fatal("access")
	}
	_, p, _ := s.chatPeer(ch)
	if p.Rights.CanViewStats {
		t.Fatal("stale access")
	}
}

func TestStatsPostPartial(t *testing.T) {
	s, ch := statsStore(t, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		switch req := in.(type) {
		case *tg.ChannelsGetMessagesRequest:
			out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{&tg.Message{ID: 5, PeerID: &tg.PeerChannel{ChannelID: 22}, Message: "found", Views: 101, Forwards: 1}}}
		case *tg.StatsGetMessageStatsRequest:
			return tgerr.New(400, "GRAPH_OUTDATED_RELOAD")
		case *tg.StatsGetMessagePublicForwardsRequest:
			if req.Limit != 100 {
				t.Fatal(req)
			}
			f := &tg.PublicForwardMessage{Message: &tg.Message{ID: 12, PeerID: &tg.PeerChannel{ChannelID: 33}}}
			*out.(*tg.StatsPublicForwards) = tg.StatsPublicForwards{Count: 2, NextOffset: "end", Forwards: []tg.PublicForwardClass{f, f}, Chats: []tg.ChatClass{&tg.Channel{ID: 33, Title: "Other"}}}
		default:
			t.Fatalf("unexpected %T", req)
		}
		return nil
	})
	id := model.StatsPostID{ID: 5}
	p, err := s.PostStats(t.Context(), ch, id)
	if err != nil || !errors.Is(p.GraphError, model.ErrStatsReload) || p.Post.Views != 101 || p.PrivateForwards() != 0 || len(p.Public.Rows) != 1 || p.Public.Rows[0].Chat.Title != "Other" {
		t.Fatal(p, err)
	}
	page, err := s.PublicForwards(t.Context(), ch, id, p.Public.Next)
	if err != nil || page.Next != "" {
		t.Fatal(page, err)
	}
	posts, err := s.StatsPosts(t.Context(), ch, []model.StatsPost{{StatsPostID: id, Views: 90}, {StatsPostID: model.StatsPostID{ID: 6}}})
	if err != nil || len(posts) != 1 || posts[0].Views != 90 || posts[0].Message.Text != "found" {
		t.Fatal(posts, err)
	}
	if around, err := s.Cache().Around(t.Context(), ch, 5, 10); err != nil || len(around) != 0 {
		t.Fatal(around, err)
	}
}

func TestStatsBatches(t *testing.T) {
	requests := 0
	s, ch := statsStore(t, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		ids := in.(*tg.ChannelsGetMessagesRequest).ID
		requests++
		if len(ids) > 100 {
			t.Fatal(len(ids))
		}
		var messages []tg.MessageClass
		for i := len(ids) - 1; i >= 0; i-- {
			messages = append(messages, &tg.Message{ID: ids[i].(*tg.InputMessageID).ID, PeerID: &tg.PeerChannel{ChannelID: 22}})
		}
		out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: messages}
		return nil
	})
	posts := make([]model.StatsPost, 201)
	for i := range posts {
		posts[i].ID = i + 1
	}
	got, err := s.StatsPosts(t.Context(), ch, posts)
	if err != nil || len(got) != len(posts) || requests != 3 {
		t.Fatal(err, len(got), requests)
	}
	for i, p := range got {
		if int(p.Message.Key.MessageID) != i+1 {
			t.Fatalf("post %d out of order", p.ID)
		}
	}
}

func TestStatsPoll(t *testing.T) {
	for _, allowed := range []bool{false, true} {
		called := false
		s, ch := statsStore(t, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
			switch req := in.(type) {
			case *tg.ChannelsGetMessagesRequest:
				poll := &tg.MessageMediaPoll{Results: tg.PollResults{CanViewStats: allowed}}
				out.(*tg.MessagesMessagesBox).Messages = &tg.MessagesMessages{Messages: []tg.MessageClass{&tg.Message{ID: 5, PeerID: &tg.PeerChannel{ChannelID: 22}, Media: poll}}}
			case *tg.StatsGetMessageStatsRequest, *tg.StatsGetMessagePublicForwardsRequest:
			case *tg.StatsGetPollStatsRequest:
				called = true
				if req.MsgID != 5 || req.Dark {
					t.Fatal(req)
				}
				out.(*tg.StatsPollStats).VotesGraph = &tg.StatsGraph{JSON: tg.DataJSON{Data: sampleChart}}
			default:
				t.Fatalf("unexpected %T", req)
			}
			return nil
		})
		p, err := s.PostStats(t.Context(), ch, model.StatsPostID{ID: 5})
		if err != nil || called != allowed || allowed && (len(p.Graphs) != 3 || len(p.Graphs[2].Chart.X) != 3) {
			t.Fatal(called, allowed, err)
		}
	}
}

type statsPool struct {
	dcpool.Pool
	client *tg.Client
}

func (p statsPool) Client(_ context.Context, dc int) *tg.Client {
	if dc == 4 {
		return p.client
	}
	return nil
}
func (statsPool) Close() error { return nil }

func TestStatsMigration(t *testing.T) {
	calls := 0
	s, ch := statsStore(t, func(context.Context, bin.Encoder, bin.Decoder) error {
		calls++
		return tgerr.New(303, "STATS_MIGRATE_4")
	})
	s.history.pool = statsPool{client: tg.NewClient(telegram.InvokeFunc(func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		if in.(*tg.StatsGetBroadcastStatsRequest).Dark {
			t.Fatal("unexpected dark flag")
		}
		out.(*tg.StatsBroadcastStats).Period.MaxDate = 1700000000
		return nil
	}))}
	for range 2 {
		got, err := s.ChatStats(t.Context(), ch)
		if err != nil || got.End.Unix() != 1700000000 || calls != 1 {
			t.Fatal(got.End, err, calls)
		}
	}
}

func TestStatsGraphRequest(t *testing.T) {
	var x *int64
	s, ch := statsStore(t, func(_ context.Context, in bin.Encoder, out bin.Decoder) error {
		req := in.(*tg.StatsLoadAsyncGraphRequest)
		if v, ok := req.GetX(); ok != (x != nil) || ok && v != *x {
			t.Fatalf("x=%d, present=%t", v, ok)
		}
		out.(*tg.StatsGraphBox).StatsGraph = &tg.StatsGraph{JSON: tg.DataJSON{Data: sampleChart}}
		return nil
	})
	for _, v := range []*int64{nil, new(int64), new(int64(1700000000000))} {
		x = v
		g, err := s.StatsGraph(t.Context(), ch, "token", x)
		if err != nil || len(g.Chart.X) != 3 {
			t.Fatal(g, err)
		}
	}
}
