// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"image/color"
	"time"
)

// StatsStore reads statistics on demand. A channel can allow statistics of
// an individual post even when the channel overview is unavailable.
type StatsStore interface {
	StatsAvailable(chat int64) bool
	PostStatsAvailable(chat int64, m Message) bool
	ChatStats(ctx context.Context, chat int64) (ChatStats, error)
	StatsGraph(ctx context.Context, chat int64, token string, x *int64) (StatsGraph, error)
	StatsPosts(ctx context.Context, chat int64, posts []StatsPost) ([]StatsPost, error)
	PostStats(ctx context.Context, chat int64, post StatsPostID) (PostStats, error)
	PublicForwards(ctx context.Context, chat int64, post StatsPostID, offset string) (PublicForwards, error)
}

var (
	ErrStatsAccess  = errors.New("statistics no longer available")
	ErrStatsReload  = errors.New("statistics token expired")
	ErrStatsDeleted = errors.New("post deleted")
)

type StatsWait struct{ Delay time.Duration }

func (e StatsWait) Error() string { return "statistics unavailable for " + e.Delay.String() }

// Chart keeps the original timestamps for zoom requests. From and To
// are inclusive indices. X holds Unix milliseconds or hours of the day.
type Chart struct {
	X                           []int64
	Lines                       []ChartLine
	From, To                    int
	NoRange, Percentages, Weeks bool
}

type ChartLine struct {
	ID, Name, ColorKey string
	Color              color.NRGBA
	Y                  []int64
	Hidden             bool
}

type StatsGraph struct {
	Chart                   Chart
	ZoomToken, Token, Error string
}

// Series names identify the metric, independent of language and chart type.
type StatsSeries struct {
	Name string
	StatsGraph
}

type StatsValue struct{ Current, Previous float64 }
type ChatStats struct {
	Start, End                              time.Time
	Followers, Views, Shares, Reactions     StatsValue
	StoryViews, StoryShares, StoryReactions StatsValue
	Notifications                           float64 // percent
	Graphs                                  []StatsSeries
	Posts                                   []StatsPost
	Group                                   *GroupStats
}

type GroupStats struct {
	Members, Messages, Viewers, Posters StatsValue
	TopPosters, TopAdmins, TopInviters  []StatsMember
}

type StatsMember struct {
	User                                                     Chat
	Messages, AvgChars, Deleted, Kicked, Banned, Invitations int
}

// StatsPostID uses positive server IDs for both messages and stories.
type StatsPostID struct {
	ID    int
	Story bool
}
type StatsPost struct {
	StatsPostID
	Views, Forwards, Reactions int
	Message                    Message
	CanViewPoll                bool
	Preview                    Preview
}

type PostStats struct {
	Post                               StatsPost
	Graphs                             []StatsSeries
	Public                             PublicForwards
	PostError, GraphError, PublicError error
}

func (p PostStats) PrivateForwards() int { return max(0, p.Post.Forwards-p.Public.Count) }

type PublicForwards struct {
	Count int
	Next  string
	Rows  []PublicForward
}
type PublicForward struct {
	Chat Chat
	StatsPostID
	Views int
}
