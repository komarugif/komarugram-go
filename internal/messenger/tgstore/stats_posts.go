// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"slices"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
	"komarugram/internal/messenger/model"
)

// StatsPosts fills previews in server order, keeping the counters from
// recent_posts_interactions. A detail page asks for fresh counters instead.
func (s *Store) StatsPosts(ctx context.Context, chat int64, posts []model.StatsPost) ([]model.StatsPost, error) {
	return s.statsPosts(ctx, chat, posts, false)
}

func (s *Store) statsPosts(ctx context.Context, chat int64, posts []model.StatsPost, fresh bool) ([]model.StatsPost, error) {
	ctx, api, p, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return nil, err
	}
	defer done()
	cache := s.Cache()
	found := make(map[model.StatsPostID]model.StatsPost)
	var ids []tg.InputMessageClass
	var stories []int
	for _, post := range posts {
		if post.ID <= 0 {
			continue
		}
		if post.Story {
			stories = append(stories, post.ID)
			continue
		}
		if !fresh && cache != nil {
			if m, ok, _ := cache.Message(ctx, chat, post.ID); ok {
				post.Message = m
				found[post.StatsPostID] = post
				continue
			}
		}
		ids = append(ids, &tg.InputMessageID{ID: post.ID})
	}
	for batch := range slices.Chunk(ids, 100) {
		res, err := api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: statsChannel(p), ID: batch})
		if err != nil {
			return nil, s.statsError(chat, err)
		}
		mod, ok := res.AsModified()
		if !ok {
			continue
		}
		s.rememberPeers(mod.GetUsers(), mod.GetChats())
		for _, raw := range mod.GetMessages() {
			msg, ok := raw.(*tg.Message)
			if !ok || peerID(msg.PeerID) != chat {
				continue
			}
			post := s.statsMessage(msg)
			found[post.StatsPostID] = post
		}
	}
	for batch := range slices.Chunk(stories, 100) {
		res, err := api.StoriesGetStoriesByID(ctx, &tg.StoriesGetStoriesByIDRequest{Peer: p.input(), ID: batch})
		if tgerr.Is(err, "STORIES_NEVER_CREATED") {
			break
		}
		if err != nil {
			return nil, s.statsError(chat, err)
		}
		s.rememberPeers(res.Users, res.Chats)
		for _, raw := range res.Stories {
			if item, ok := raw.(*tg.StoryItem); ok {
				m, ok := s.storyMessage(chat, item)
				if !ok {
					continue
				}
				id := model.StatsPostID{ID: item.ID, Story: true}
				found[id] = model.StatsPost{StatsPostID: id, Message: m, Views: item.Views.ViewsCount, Forwards: item.Views.ForwardsCount, Reactions: item.Views.ReactionsCount}
			}
		}
	}
	var out []model.StatsPost
	for _, post := range posts {
		if v, ok := found[post.StatsPostID]; ok {
			if !fresh {
				v.Views, v.Forwards, v.Reactions = post.Views, post.Forwards, post.Reactions
			}
			v.Preview = messagePreview(v.Message, false)
			out = append(out, v)
		}
	}
	return out, nil
}

// Remember just the media locations. Isolated messages must never
// introduce gaps into a chat's history or be saved as statistics.
func (s *Store) statsMessage(msg *tg.Message) model.StatsPost {
	c := s.history
	c.mu.Lock()
	account := c.account
	names, _ := c.peerNames()
	c.mu.Unlock()
	m, ref := convertMessage(account, msg, names)
	refs, _ := messageRefs(msg, m, ref)
	c.mu.Lock()
	for id, r := range refs {
		c.refs[id] = r
	}
	c.mu.Unlock()
	post := model.StatsPost{StatsPostID: model.StatsPostID{ID: msg.ID}, Message: m, Views: msg.Views, Forwards: msg.Forwards}
	for _, reaction := range msg.Reactions.Results {
		post.Reactions += reaction.Count
	}
	if poll, ok := msg.Media.(*tg.MessageMediaPoll); ok {
		post.CanViewPoll = poll.Results.CanViewStats
	}
	return post
}

func (s *Store) PostStats(ctx context.Context, chat int64, id model.StatsPostID) (model.PostStats, error) {
	var out model.PostStats
	posts, err := s.statsPosts(ctx, chat, []model.StatsPost{{StatsPostID: id}}, true)
	if len(posts) > 0 {
		out.Post = posts[0]
	} else {
		out.Post.StatsPostID = id
		if err == nil {
			err = model.ErrStatsDeleted
		}
		out.PostError = err
	}
	out.GraphError = s.requestStats(ctx, chat, func(ctx context.Context, api *tg.Client, p peerRecord) error {
		var views, reactions tg.StatsGraphClass
		if id.Story {
			g, err := api.StatsGetStoryStats(ctx, &tg.StatsGetStoryStatsRequest{Peer: p.input(), ID: id.ID})
			if err != nil {
				return err
			}
			views, reactions = g.ViewsGraph, g.ReactionsByEmotionGraph
		} else {
			g, err := api.StatsGetMessageStats(ctx, &tg.StatsGetMessageStatsRequest{Channel: statsChannel(p), MsgID: id.ID})
			if err != nil {
				return err
			}
			views, reactions = g.ViewsGraph, g.ReactionsByEmotionGraph
		}
		out.Graphs = []model.StatsSeries{statsSeries("interactions", views), statsSeries("reactions", reactions)}
		return nil
	})
	if out.Post.CanViewPoll {
		err := s.requestStats(ctx, chat, func(ctx context.Context, api *tg.Client, p peerRecord) error {
			g, err := api.StatsGetPollStats(ctx, &tg.StatsGetPollStatsRequest{Peer: p.input(), MsgID: id.ID})
			if err == nil {
				out.Graphs = append(out.Graphs, statsSeries("votes", g.VotesGraph))
			}
			return err
		})
		if out.GraphError == nil {
			out.GraphError = err
		}
	}
	out.Public, out.PublicError = s.PublicForwards(ctx, chat, id, "")
	if out.PostError != nil && out.GraphError != nil && out.PublicError != nil && len(out.Graphs) == 0 {
		return out, errors.Join(out.PostError, out.GraphError, out.PublicError)
	}
	return out, ctx.Err()
}

func (s *Store) PublicForwards(ctx context.Context, chat int64, id model.StatsPostID, offset string) (model.PublicForwards, error) {
	var res *tg.StatsPublicForwards
	err := s.requestStats(ctx, chat, func(ctx context.Context, api *tg.Client, p peerRecord) error {
		var err error
		if id.Story {
			res, err = api.StatsGetStoryPublicForwards(ctx, &tg.StatsGetStoryPublicForwardsRequest{Peer: p.input(), ID: id.ID, Offset: offset, Limit: 100})
		} else {
			res, err = api.StatsGetMessagePublicForwards(ctx, &tg.StatsGetMessagePublicForwardsRequest{Channel: statsChannel(p), MsgID: id.ID, Offset: offset, Limit: 100})
		}
		return err
	})
	if tgerr.Is(err, "STORIES_NEVER_CREATED") {
		return model.PublicForwards{}, nil
	}
	if err != nil {
		return model.PublicForwards{}, err
	}
	s.rememberPeers(res.Users, res.Chats)
	out := model.PublicForwards{Count: res.Count}
	if res.NextOffset != offset {
		out.Next = res.NextOffset
	}
	seen := map[int64]bool{}
	for _, raw := range res.Forwards {
		var peer int64
		var v model.PublicForward
		switch f := raw.(type) {
		case *tg.PublicForwardMessage:
			if m, ok := f.Message.(*tg.Message); ok {
				peer, v.ID, v.Views = peerID(m.PeerID), m.ID, m.Views
			}
		case *tg.PublicForwardStory:
			if item, ok := f.Story.(*tg.StoryItem); ok {
				peer, v.Story, v.ID, v.Views = peerID(f.Peer), true, item.ID, item.Views.ViewsCount
			}
		}
		if peer == 0 || v.ID <= 0 || seen[peer] {
			continue
		}
		seen[peer] = true
		v.Chat = s.personChat(peer)
		out.Rows = append(out.Rows, v)
	}
	return out, nil
}
