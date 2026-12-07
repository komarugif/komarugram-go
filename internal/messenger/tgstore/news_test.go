// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

// The two endpoints use different pagination rules. An album counts as
// one recommendation, while its messages keep their individual IDs.
func TestNewsBatches(t *testing.T) {
	s := testStore(t)
	channel := &tg.Channel{ID: 8, Title: "Channel", Broadcast: true, Photo: &tg.ChatPhotoEmpty{}}
	peer := &tg.PeerChannel{ChannelID: 8}
	id := peerID(peer)
	post := func(n int) *tg.Message {
		m := &tg.Message{ID: n, Post: true, PeerID: peer, Date: 100 + n, Message: "post"}
		m.SetForwards(17)
		m.SetReplies(tg.MessageReplies{Comments: true, Replies: 2, RecentRepliers: []tg.PeerClass{&tg.PeerUser{UserID: 101}}})
		return m
	}
	cursor := model.NewsPosition{Date: 120, ChatID: id, ID: 20}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.FeedGetForYouRequest:
			if q, ok := req.GetQuery(); ok {
				if q != "design" {
					t.Fatal(q)
				}
				return &tg.FeedForYouFeed{}, nil
			}
			return &tg.FeedForYouFeed{Chats: []tg.ChatClass{channel}, Items: []tg.FeedItemClass{&tg.FeedItemMessage{Message: post(7)}, &tg.FeedItemInterestCategories{}, &tg.FeedItemMessageGroup{Messages: []tg.MessageClass{post(3), post(4)}}}}, nil
		case *tg.MessagesSendReactionRequest:
			p, ok := req.Peer.(*tg.InputPeerChannel)
			if !ok || p.ChannelID != 8 || req.MsgID != 7 || len(req.Reaction) != 1 {
				t.Fatalf("incorrect reaction target: %+v", req)
			}
			return &tg.Updates{}, nil
		case *tg.FeedGetInterestCategoriesRequest:
			return &tg.FeedInterestCategories{Categories: []tg.FeedInterestCategory{{ID: 8, Title: "Design"}}, Selected: []int{8}}, nil
		case *tg.FeedSetInterestCategoriesRequest:
			if len(req.CategoryIDs) != 1 || req.CategoryIDs[0] != 8 {
				t.Fatalf("unexpected categories %v", req)
			}
			return &tg.BoolTrue{}, nil
		case *tg.FeedGetFeedRequest:
			pos, ok := req.GetOffsetPosition()
			if !ok || pos.ID != 20 || pos.Date != 120 || peerID(pos.Peer) != id || req.FilterID != 0 {
				t.Fatalf("invalid Added cursor: %+v", req)
			}
			return &tg.FeedFeedMessages{Chats: []tg.ChatClass{channel}, Messages: []tg.MessageClass{post(5)}}, nil
		default:
			t.Fatalf("unexpected request %T", req)
			return nil, nil
		}
	})
	batch, err := s.News(t.Context(), model.NewsForYou, model.NewsPosition{})
	if err != nil || len(batch.Messages) != 3 || batch.Channels[id].Title != "Channel" || !batch.More {
		t.Fatalf("recommendations: %+v %v", batch, err)
	}
	for i, want := range []model.MessageID{7, 3, 4} {
		if batch.Messages[i].Key.MessageID != want {
			t.Fatal("recommendation order changed")
		}
	}
	postInfo := batch.Messages[0]
	if postInfo.Forwards != 17 {
		t.Fatal("feed lost forward count")
	}
	if !postInfo.CommentsOpen || postInfo.Comments != 2 || len(postInfo.Commenters) != 1 || postInfo.Commenters[0] != 101 {
		t.Fatal("feed lost discussion metadata")
	}
	chosen, err := s.ToggleNewsReaction(t.Context(), postInfo, model.Reaction{Emoji: "❤"})
	if err != nil || len(chosen) != 1 || !chosen[0].Chosen {
		t.Fatalf("reacting without opening channel history: %v, %v", chosen, err)
	}
	search, err := s.SearchNews(t.Context(), "design")
	if err != nil || search.More || len(search.Messages) != 0 {
		t.Fatalf("search: %v %v", search, err)
	}
	interests, err := s.NewsInterests(t.Context())
	if err != nil || len(interests.Categories) != 1 || interests.Categories[0].Title != "Design" {
		t.Fatalf("interests: %v %v", interests, err)
	}
	if err := s.SetNewsInterests(t.Context(), interests.Selected); err != nil {
		t.Fatal(err)
	}
	batch, err = s.News(t.Context(), model.NewsAdded, cursor)
	if err != nil || !batch.More || batch.Next != (model.NewsPosition{Date: 105, ChatID: id, ID: 5}) {
		t.Fatalf("Added: %+v %v", batch, err)
	}
}

func TestOlderNewsPosition(t *testing.T) {
	channel := peerID(&tg.PeerChannel{ChannelID: 8})
	cursor := model.NewsPosition{Date: 100, ChatID: channel, ID: 11}
	for _, test := range []struct {
		name     string
		position model.NewsPosition
		older    bool
	}{
		{"empty", model.NewsPosition{}, false},
		{"repeat", cursor, false},
		{"newer date", model.NewsPosition{Date: 101, ChatID: channel, ID: 10}, false},
		{"older date", model.NewsPosition{Date: 99, ChatID: channel, ID: 12}, true},
		{"smaller channel ID", model.NewsPosition{Date: 100, ChatID: channel + 1, ID: 12}, true},
		{"larger channel ID", model.NewsPosition{Date: 100, ChatID: channel - 1, ID: 10}, false},
		{"earlier message", model.NewsPosition{Date: 100, ChatID: channel, ID: 10}, true},
	} {
		if got := olderNewsPosition(test.position, cursor); got != test.older {
			t.Errorf("%s: older = %v, want %v", test.name, got, test.older)
		}
	}
}
