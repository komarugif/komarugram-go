// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
)

var _ model.StatsStore = (*Store)(nil)

func (s *Store) StatsAvailable(chat int64) bool {
	_, p, real := s.chatPeer(chat)
	r := p.Rights
	return real == chat && p.Kind == "channel" && !r.Left && !r.Monoforum && r.Admin && r.CanViewStats
}

func (s *Store) PostStatsAvailable(chat int64, m model.Message) bool {
	_, p, real := s.chatPeer(chat)
	r := p.Rights
	return real == chat && p.Kind == "channel" && r.Broadcast && !r.Left && !r.Monoforum && r.Admin &&
		m.Key.MessageID > 0 && m.Key.ChatID == chat && !m.Local() && m.Kind != model.MessageService && m.Story == nil &&
		(r.CanViewStats || r.Post && m.Views >= 10)
}

func (s *Store) statsError(chat int64, err error) error {
	if err == nil {
		return nil
	}
	switch {
	case tgerr.Is(err, "CHAT_ADMIN_REQUIRED", "CHANNEL_PRIVATE"):
		s.history.mu.Lock()
		p, ok := s.history.peers[chat]
		if ok && p.Rights.CanViewStats {
			p.Rights.CanViewStats = false
			s.history.setPeer(chat, p)
		}
		s.history.mu.Unlock()
		s.changed()
		return model.ErrStatsAccess
	case tgerr.Is(err, "GRAPH_EXPIRED_RELOAD", "GRAPH_INVALID_RELOAD", "GRAPH_OUTDATED_RELOAD"):
		return model.ErrStatsReload
	case tgerr.Is(err, "MESSAGE_ID_INVALID"):
		return model.ErrStatsDeleted
	}
	if wait, ok := tgerr.AsFloodWait(err); ok {
		return model.StatsWait{Delay: wait}
	}
	return err
}

// The home DC's pool connections are media-only. Use the main session
// there, including when a remote statistics server redirects us back.
func routeStats(api *tg.Client, home, dc int, remote func(int) *tg.Client, request func(*tg.Client) error) (int, error) {
	for attempt := 0; ; attempt++ {
		client := api
		if dc != 0 && dc != home {
			client = remote(dc)
		}
		if client == nil {
			return dc, errors.New("statistics DC unavailable")
		}
		err := request(client)
		rpc, ok := tgerr.As(err)
		if attempt != 0 || !ok || rpc.Type != "STATS_MIGRATE" || rpc.Argument <= 0 {
			return dc, err
		}
		dc = rpc.Argument
	}
}

func (s *Store) requestStats(ctx context.Context, chat int64, request func(context.Context, *tg.Client, peerRecord) error) error {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	s.history.mu.Lock()
	pool := s.history.pool
	s.history.mu.Unlock()
	dc, err := routeStats(api, s.Me().DC, p.Rights.StatsDC, func(dc int) *tg.Client {
		if pool == nil {
			return nil
		}
		return pool.Client(ctx, dc)
	}, func(client *tg.Client) error { return request(ctx, client, p) })
	if dc != p.Rights.StatsDC {
		s.history.mu.Lock()
		if current, ok := s.history.peers[chat]; ok && current.Rights.StatsDC == p.Rights.StatsDC {
			current.Rights.StatsDC = dc
			s.history.setPeer(chat, current)
		}
		s.history.mu.Unlock()
	}
	return s.statsError(chat, err)
}

func statsChannel(p peerRecord) *tg.InputChannel {
	return &tg.InputChannel{ChannelID: p.ID, AccessHash: p.Hash}
}
func statsSeries(name string, g tg.StatsGraphClass) model.StatsSeries {
	return model.StatsSeries{Name: name, StatsGraph: statsGraph(g)}
}
func statsValue(v tg.StatsAbsValueAndPrev) model.StatsValue {
	return model.StatsValue{Current: v.Current, Previous: v.Previous}
}
func statsPeriod(period tg.StatsDateRangeDays) model.ChatStats {
	return model.ChatStats{Start: time.Unix(int64(period.MinDate), 0).UTC(), End: time.Unix(int64(period.MaxDate), 0).UTC()}
}

func (s *Store) ChatStats(ctx context.Context, chat int64) (out model.ChatStats, err error) {
	err = s.requestStats(ctx, chat, func(ctx context.Context, api *tg.Client, p peerRecord) error {
		if !p.Rights.Broadcast {
			g, err := api.StatsGetMegagroupStats(ctx, &tg.StatsGetMegagroupStatsRequest{Channel: statsChannel(p)})
			if err != nil {
				return err
			}
			out = s.groupStats(g)
			return nil
		}
		b, err := api.StatsGetBroadcastStats(ctx, &tg.StatsGetBroadcastStatsRequest{Channel: statsChannel(p)})
		if err != nil {
			return err
		}
		out = statsPeriod(b.Period)
		out.Followers = statsValue(b.Followers)
		if n := b.EnabledNotifications; n.Total > 0 {
			out.Notifications = 100 * n.Part / n.Total
		}
		out.Views, out.StoryViews = statsValue(b.ViewsPerPost), statsValue(b.ViewsPerStory)
		out.Shares, out.StoryShares = statsValue(b.SharesPerPost), statsValue(b.SharesPerStory)
		out.Reactions, out.StoryReactions = statsValue(b.ReactionsPerPost), statsValue(b.ReactionsPerStory)
		out.Graphs = []model.StatsSeries{
			statsSeries("growth", b.GrowthGraph), statsSeries("followers", b.FollowersGraph),
			statsSeries("mute", b.MuteGraph), statsSeries("hours", b.TopHoursGraph),
			statsSeries("views_source", b.ViewsBySourceGraph), statsSeries("followers_source", b.NewFollowersBySourceGraph),
			statsSeries("languages", b.LanguagesGraph), statsSeries("interactions", b.InteractionsGraph),
			statsSeries("instant", b.IvInteractionsGraph), statsSeries("reactions", b.ReactionsByEmotionGraph),
			statsSeries("story_interactions", b.StoryInteractionsGraph), statsSeries("story_reactions", b.StoryReactionsByEmotionGraph),
		}
		for _, raw := range b.RecentPostsInteractions {
			var post model.StatsPost
			switch c := raw.(type) {
			case *tg.PostInteractionCountersMessage:
				post.ID, post.Views, post.Forwards, post.Reactions = c.MsgID, c.Views, c.Forwards, c.Reactions
			case *tg.PostInteractionCountersStory:
				post.Story = true
				post.ID, post.Views, post.Forwards, post.Reactions = c.StoryID, c.Views, c.Forwards, c.Reactions
			}
			if post.ID > 0 {
				out.Posts = append(out.Posts, post)
			}
		}
		return nil
	})
	return
}

func (s *Store) statsPeer(id int64) model.Chat {
	_, p, _ := s.chatPeer(id)
	return p.withMetadata(model.Chat{ID: id})
}

func (s *Store) groupStats(g *tg.StatsMegagroupStats) model.ChatStats {
	s.rememberPeers(g.Users, nil)
	out := statsPeriod(g.Period)
	group := &model.GroupStats{Members: statsValue(g.Members), Messages: statsValue(g.Messages), Viewers: statsValue(g.Viewers), Posters: statsValue(g.Posters)}
	out.Group = group
	out.Graphs = []model.StatsSeries{
		statsSeries("growth", g.GrowthGraph), statsSeries("members", g.MembersGraph),
		statsSeries("members_source", g.NewMembersBySourceGraph), statsSeries("group_languages", g.LanguagesGraph),
		statsSeries("messages", g.MessagesGraph), statsSeries("actions", g.ActionsGraph),
		statsSeries("group_hours", g.TopHoursGraph), statsSeries("weekdays", g.WeekdaysGraph),
	}
	for _, v := range g.TopPosters {
		group.TopPosters = append(group.TopPosters, model.StatsMember{User: s.statsPeer(v.UserID), Messages: v.Messages, AvgChars: v.AvgChars})
	}
	for _, v := range g.TopAdmins {
		group.TopAdmins = append(group.TopAdmins, model.StatsMember{User: s.statsPeer(v.UserID), Deleted: v.Deleted, Kicked: v.Kicked, Banned: v.Banned})
	}
	for _, v := range g.TopInviters {
		group.TopInviters = append(group.TopInviters, model.StatsMember{User: s.statsPeer(v.UserID), Invitations: v.Invitations})
	}
	return out
}

func (s *Store) StatsGraph(ctx context.Context, chat int64, token string, x *int64) (out model.StatsGraph, err error) {
	req := &tg.StatsLoadAsyncGraphRequest{Token: token}
	if x != nil {
		req.SetX(*x)
	}
	err = s.requestStats(ctx, chat, func(ctx context.Context, api *tg.Client, _ peerRecord) error {
		g, err := api.StatsLoadAsyncGraph(ctx, req)
		if err == nil {
			out = statsGraph(g)
		}
		return err
	})
	return
}
