// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"image/color"
	"math"
	"strconv"
	"time"

	"komarugram/internal/messenger/model"
)

var _ model.StatsStore = (*Store)(nil)

func (*Store) StatsAvailable(chat int64) bool { return chat == 8 || chat == 3 }
func (*Store) PostStatsAvailable(chat int64, m model.Message) bool {
	return chat == 8 && m.Key.ChatID == chat && m.Key.MessageID > 0 && !m.Local() && m.Kind != model.MessageService && m.Story == nil
}

func (s *Store) demoGraph(name string, x *int64) model.StatsGraph {
	names := []string{"Views", "Shares"}
	n, step := 90, 24*time.Hour
	start := s.created.UTC().Truncate(step).Add(-89 * step).UnixMilli()
	switch name {
	case "growth":
		names = []string{"Followers"}
	case "group_growth":
		names = []string{"Members"}
	case "followers", "members":
		names = []string{"Joined", "Left", "Invited by other members"}
	case "mute":
		names = []string{"Enabled", "Disabled"}
	case "hours", "group_hours":
		n = 24
		names = []string{"This week", "Last week"}
	case "weekdays":
		names = []string{"Monday", "Tuesday", "Wednesday", "Thursday", "Friday", "Saturday", "Sunday"}
		n, step = 7, 7*24*time.Hour
		start = s.created.UTC().Truncate(24 * time.Hour).Add(-7 * step).UnixMilli()
	case "messages":
		names = []string{"Text", "Photos", "Videos", "Other"}
	case "actions":
		names = []string{"Deleted messages", "Removed members"}
	case "languages", "group_languages":
		names = []string{"English", "Русский", "Français", "Deutsch", "Other"}
	case "views_source", "members_source", "followers_source":
		names = []string{"Channels", "Groups", "Search", "Other"}
	case "reactions", "story_reactions":
		names = []string{"❤", "👍", "🔥"}
	case "votes":
		names = []string{"Light", "Dark", "Automatic"}
	}
	if x != nil {
		start, n, step = *x, 24, time.Hour
	}
	c := model.Chart{To: n - 1, Weeks: name == "weekdays", NoRange: n == 24, Percentages: name == "languages" || name == "group_languages" || name == "weekdays"}
	if n > 30 {
		c.From = n - 30
	}
	for i := range n {
		t := start + int64(i)*step.Milliseconds()
		if n == 24 && x == nil {
			t = int64(i)
		}
		c.X = append(c.X, t)
	}
	palette := []color.NRGBA{{50, 127, 229, 255}, {224, 83, 86, 255}, {97, 199, 82, 255}, {242, 140, 57, 255}, {127, 121, 243, 255}, {64, 208, 202, 255}, {235, 165, 45, 255}}
	for j, title := range names {
		line := model.ChartLine{ID: strconv.Itoa(j), Name: title, Color: palette[j], Hidden: name == "followers" && j == 2}
		for i := range n {
			f := float64(i) + float64(j)*2.3
			v := int64(72+21*math.Sin(f*.61)+13*math.Cos(f*1.83)+20*math.Sin(f*.15)) / int64(j+1)
			switch name {
			case "growth":
				v = 14200 + int64(i*12) + v - 60
			case "group_growth":
				v = 7 + int64(i*5/(n-1))
				if x != nil {
					v = 12
				}
			case "hours", "group_hours":
				v = int64(float64(v) * (1.2 - .85*math.Cos((f-3)*math.Pi/12)))
			case "interactions", "instant", "story_interactions", "actions":
				if j == 0 {
					v *= 48
				}
			}
			line.Y = append(line.Y, v)
		}
		c.Lines = append(c.Lines, line)
	}
	g := model.StatsGraph{Chart: c}
	if x == nil && n > 24 && !c.Percentages {
		g.ZoomToken = name
	}
	return g
}

func (s *Store) StatsGraph(ctx context.Context, chat int64, token string, x *int64) (model.StatsGraph, error) {
	return s.demoGraph(token, x), ctx.Err()
}

func (s *Store) demoSeries(names ...string) []model.StatsSeries {
	var out []model.StatsSeries
	for _, name := range names {
		var g model.StatsGraph
		switch name {
		case "views_source", "story_interactions":
			g.Token = name
		case "instant":
			g.Error = "No Instant View data"
		default:
			g = s.demoGraph(name, nil)
		}
		out = append(out, model.StatsSeries{Name: name, StatsGraph: g})
	}
	return out
}

func (s *Store) ChatStats(ctx context.Context, chat int64) (model.ChatStats, error) {
	if !s.StatsAvailable(chat) {
		return model.ChatStats{}, model.ErrStatsAccess
	}
	end := s.created.UTC().Truncate(24 * time.Hour)
	v := func(a, b float64) model.StatsValue { return model.StatsValue{Current: a, Previous: b} }
	out := model.ChatStats{Start: end.AddDate(0, 0, -7), End: end}
	if chat == 3 {
		g := &model.GroupStats{Members: v(12, 10), Messages: v(768, 749), Viewers: v(11, 12), Posters: v(7, 6)}
		s.mu.Lock()
		people := []model.Chat{s.myself()}
		s.mu.Unlock()
		for _, c := range append(people, s.Chats()...) {
			if c.Kind == model.KindUser && len(g.TopPosters) < 3 {
				g.TopPosters = append(g.TopPosters, model.StatsMember{User: c, Messages: 120 - len(g.TopPosters)*32, AvgChars: 64})
				g.TopAdmins = append(g.TopAdmins, model.StatsMember{User: c, Deleted: 5, Kicked: 2, Banned: 1})
				g.TopInviters = append(g.TopInviters, model.StatsMember{User: c, Invitations: 2})
			}
		}
		out.Group = g
		out.Graphs = s.demoSeries("growth", "members", "members_source", "group_languages", "messages", "actions", "group_hours", "weekdays")
		out.Graphs[0].StatsGraph = s.demoGraph("group_growth", nil)
		return out, ctx.Err()
	}
	out.Followers, out.Notifications = v(15320, 15200), 42.5
	out.Views, out.StoryViews = v(4110, 4420), v(1230, 1150)
	out.Shares, out.StoryShares = v(31.5, 27.2), v(8, 8)
	out.Reactions, out.StoryReactions = v(88, 80), v(39, 44)
	out.Graphs = s.demoSeries("growth", "followers", "mute", "hours", "views_source", "followers_source", "languages", "interactions", "instant", "reactions", "story_interactions", "story_reactions")
	for _, post := range s.demoStatsPosts() {
		post.Message = model.Message{}
		out.Posts = append(out.Posts, post)
	}
	return out, ctx.Err()
}

func (s *Store) demoStatsPosts() []model.StatsPost {
	var posts []model.StatsPost
	add := func(m model.Message) {
		i := len(posts)
		id := model.StatsPostID{ID: int(m.Key.MessageID)}
		if m.Story != nil {
			id = model.StatsPostID{Story: true, ID: model.StoryID(m.Key.MessageID)}
		}
		m.Date = s.created.Add(-time.Duration(i+1) * 6 * time.Hour)
		posts = append(posts, model.StatsPost{StatsPostID: id, Message: m, CanViewPoll: m.Poll != nil, Views: 4120 + 37*i, Forwards: 31 + i, Reactions: 88 + i})
	}
	add(model.Message{Key: model.MessageKey{ChatID: 8, MessageID: model.StoryMessage(1)}, Story: &model.Story{}, Kind: model.MessagePhoto, Media: demoPhoto(1)})
	history := s.History(8).Messages
	for _, kind := range []model.MessageKind{model.MessagePhoto, model.MessageVideo, model.MessagePoll, model.MessageText} {
		for _, m := range history {
			if m.Kind == kind && m.Key.MessageID > 0 {
				add(m)
				if kind != model.MessageText || len(posts) >= 18 {
					break
				}
			}
		}
	}
	return posts
}

func (s *Store) StatsPosts(ctx context.Context, chat int64, posts []model.StatsPost) ([]model.StatsPost, error) {
	all := s.demoStatsPosts()
	var out []model.StatsPost
	for _, p := range posts {
		for _, v := range all {
			if v.StatsPostID == p.StatsPostID {
				p.Message = v.Message
				p.Preview = messagePreview(v.Message, false)
				out = append(out, p)
				break
			}
		}
	}
	return out, ctx.Err()
}

func (s *Store) PostStats(ctx context.Context, chat int64, id model.StatsPostID) (model.PostStats, error) {
	out := model.PostStats{Graphs: s.demoSeries("interactions", "reactions")}
	for _, p := range s.demoStatsPosts() {
		if p.StatsPostID == id {
			out.Post = p
			break
		}
	}
	if out.Post.ID == 0 && !id.Story {
		for _, m := range s.History(chat).Messages {
			if int(m.Key.MessageID) == id.ID {
				out.Post = model.StatsPost{StatsPostID: id, Message: m, Views: 812, Forwards: 4, Reactions: 15, CanViewPoll: m.Poll != nil}
				break
			}
		}
	}
	if out.Post.ID == 0 {
		return out, model.ErrStatsDeleted
	}
	out.Post.Preview = messagePreview(out.Post.Message, false)
	if out.Post.CanViewPoll {
		out.Graphs = append(out.Graphs, s.demoSeries("votes")...)
	}
	out.Public, out.PublicError = s.PublicForwards(ctx, chat, id, "")
	return out, ctx.Err()
}

func (s *Store) PublicForwards(ctx context.Context, chat int64, id model.StatsPostID, offset string) (model.PublicForwards, error) {
	out := model.PublicForwards{Count: 2}
	// The second to share it is a group, which has members.
	want := int64(3)
	if offset == "" {
		out.Next = "2"
		want = 4
	}
	for _, c := range s.Chats() {
		if c.ID == want {
			out.Rows = append(out.Rows, model.PublicForward{Chat: c, StatsPostID: model.StatsPostID{ID: 315}, Views: 901})
		}
	}
	return out, ctx.Err()
}
