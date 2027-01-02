// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"testing"
	"time"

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
			page := &tg.FeedForYouFeed{Chats: []tg.ChatClass{channel}, Items: []tg.FeedItemClass{&tg.FeedItemMessage{Message: post(7)}, &tg.FeedItemInterestCategories{}, &tg.FeedItemMessageGroup{Messages: []tg.MessageClass{post(3), post(4)}}}}
			page.SetRecommendationID(77)
			return page, nil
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
	// The recommendation id names the batch, and the ranks count its
	// recommendations, the interests marker apart: the album's members
	// share their group's rank.
	for i, want := range []int{1, 2, 2} {
		if batch.Messages[i].RecommendationID != 77 || batch.Messages[i].RecommendationRank != want {
			t.Fatalf("recommendation attribution: %+v", batch.Messages[i])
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

// The Added feed's read frontier only moves forward: the debounced
// feed.readFeed tells what the user saw, a page's read_max_position and
// updateReadFeed advance it, and the unread counts follow the update.
func TestNewsReadFeed(t *testing.T) {
	s := testStore(t)
	s.newsRead.delay = time.Millisecond
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	reads := make(chan *tg.FeedReadFeedRequest, 4)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.FeedReadFeedRequest:
			reads <- req
			update := &tg.UpdateReadFeed{MaxPosition: req.MaxPosition}
			update.SetUnreadCount(7)
			update.SetUnreadMutedCount(2)
			return &tg.Updates{Updates: []tg.UpdateClass{update}}, nil
		case *tg.FeedGetFeedRequest:
			page := &tg.FeedFeedMessages{}
			page.SetReadMaxPosition(tg.FeedPosition{Date: 111, Peer: &tg.PeerChannel{ChannelID: 8}, ID: 11})
			return page, nil
		default:
			t.Fatalf("unexpected request %T", req)
			return nil, nil
		}
	})
	confirmed := func() model.NewsPosition {
		r := &s.newsRead
		r.mu.Lock()
		defer r.mu.Unlock()
		return r.confirmed
	}
	wait := func(want model.NewsPosition) {
		t.Helper()
		deadline := time.Now().Add(2 * time.Second)
		for confirmed() != want {
			if time.Now().After(deadline) {
				t.Fatalf("read frontier stayed at %+v, want %+v", confirmed(), want)
			}
			time.Sleep(time.Millisecond)
		}
	}
	older := model.NewsPosition{Date: 101, ChatID: id, ID: 1}
	s.ReadNewsFeed(older)
	wait(older)
	select {
	case req := <-reads:
		if req.FilterID != 0 || req.MaxPosition.ID != 1 || req.MaxPosition.Date != 101 || peerID(req.MaxPosition.Peer) != id {
			t.Fatalf("read the wrong position: %+v", req)
		}
	default:
		t.Fatal("feed.readFeed was not sent")
	}
	// The same or an older sighting tells nothing again.
	time.Sleep(20 * time.Millisecond)
	select {
	case req := <-reads:
		t.Fatalf("repeat read told again: %+v", req)
	default:
	}
	// A newer post is told, and its answer's updateReadFeed carries the
	// unread counts the badge shows.
	newer := model.NewsPosition{Date: 105, ChatID: id, ID: 5}
	s.ReadNewsFeed(newer)
	wait(newer)
	// The answer moves the frontier first, then its update brings the counts.
	for deadline := time.Now().Add(2 * time.Second); s.NewsUnread() != 5; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("unread after the server's counts: %d, want 5", s.NewsUnread())
		}
	}
	// Telegram's word of an older position does not move the frontier back.
	stale := &tg.UpdateReadFeed{MaxPosition: tg.FeedPosition{Date: 103, Peer: &tg.PeerChannel{ChannelID: 8}, ID: 3}}
	stale.SetUnreadCount(7)
	if err := s.Handle(t.Context(), &tg.Updates{Updates: []tg.UpdateClass{stale}}); err != nil {
		t.Fatal(err)
	}
	if confirmed() != newer {
		t.Fatalf("older updateReadFeed moved the frontier: %+v", confirmed())
	}
	// A page's read_max_position, read on another device, advances it.
	if _, err := s.News(t.Context(), model.NewsAdded, model.NewsPosition{Date: 120, ChatID: id, ID: 20}); err != nil {
		t.Fatal(err)
	}
	wait(model.NewsPosition{Date: 111, ChatID: id, ID: 11})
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
		if got := test.position.Older(cursor); got != test.older {
			t.Errorf("%s: older = %v, want %v", test.name, got, test.older)
		}
	}
}

// The ratings tune For You: feed.likePost and feed.dislikePost, their
// answers only Bool. The album's lowest id names the post.
func TestNewsRatings(t *testing.T) {
	s := testStore(t)
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	s.history.peers[id] = peerRecord{Kind: "channel", ID: 8, Hash: 88}
	rated := func(p tg.InputPeerClass) int64 {
		switch p := p.(type) {
		case *tg.InputPeerChannel:
			return peerID(&tg.PeerChannel{ChannelID: p.ChannelID})
		case *tg.InputPeerUser:
			return peerID(&tg.PeerUser{UserID: p.UserID})
		}
		return 0
	}
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.FeedLikePostRequest:
			if req.MsgID != 3 || rated(req.Peer) != id {
				t.Fatalf("like: %+v", req)
			}
			return &tg.BoolTrue{}, nil
		case *tg.FeedDislikePostRequest:
			if req.MsgID != 3 || rated(req.Peer) != id {
				t.Fatalf("dislike: %+v", req)
			}
			return &tg.BoolFalse{}, nil
		default:
			t.Fatalf("unexpected request %T", req)
			return nil, nil
		}
	})
	post := model.Message{Key: model.MessageKey{ChatID: id, MessageID: 3}}
	if err := s.RateNewsPost(t.Context(), post, true); err != nil {
		t.Fatal(err)
	}
	if err := s.RateNewsPost(t.Context(), post, false); err == nil {
		t.Fatal("a declined rating passed")
	}
}

// A Not interested answer waits in the store's queue until its post card
// releases it, and then hides its channel from For You too, even when the
// dislike itself fails; an undo drops it without a request.
func TestNewsDislikeHold(t *testing.T) {
	s := testStore(t)
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	s.history.peers[id] = peerRecord{Kind: "channel", ID: 8, Hash: 88}
	requests := make(chan bin.Encoder, 4)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		requests <- in
		if _, ok := in.(*tg.FeedDislikePostRequest); ok {
			return nil, errors.New("FLOOD_WAIT_5")
		}
		return &tg.BoolTrue{}, nil
	})
	next := func(what string) bin.Encoder {
		t.Helper()
		select {
		case req := <-requests:
			return req
		case <-time.After(2 * time.Second):
			t.Fatalf("%s was not told", what)
			return nil
		}
	}
	post := model.Message{Key: model.MessageKey{ChatID: id, MessageID: 3}}
	held, undone := s.HoldNewsDislike(post), s.HoldNewsDislike(post)
	if held == undone {
		t.Fatal("the held dislikes share an id")
	}
	s.DropNewsDislike(undone)
	select {
	case req := <-requests:
		t.Fatalf("the undone dislike was told: %T", req)
	default:
	}
	s.ReleaseNewsDislike(held)
	if req, ok := next("the released dislike").(*tg.FeedDislikePostRequest); !ok || req.MsgID != 3 {
		t.Fatalf("wrong dislike told: %+v", req)
	}
	hide, ok := next("hiding the channel").(*tg.FeedSetChannelHiddenRequest)
	if !ok {
		t.Fatalf("not a hide of the channel: %T", hide)
	}
	if channel, _ := hide.Channel.(*tg.InputChannel); channel == nil || channel.ChannelID != 8 || channel.AccessHash != 88 || !hide.Hidden {
		t.Fatalf("wrong channel hidden: %+v", hide)
	}
	// Releasing what is no longer held tells nothing, and the undone
	// answer stays dropped.
	s.ReleaseNewsDislike(undone)
	s.ReleaseNewsDislike(held + 100)
	time.Sleep(20 * time.Millisecond)
	select {
	case req := <-requests:
		t.Fatalf("a released dislike told again: %T", req)
	default:
	}
}

// The feed's interaction events wait for one batch, and carry the
// recommendation that showed the post and the surface it acted on.
func TestNewsEvents(t *testing.T) {
	s := testStore(t)
	s.newsEvents.delay = time.Millisecond
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	s.history.peers[id] = peerRecord{Kind: "channel", ID: 8, Hash: 88}
	reports := make(chan []tg.InputFeedEvent, 4)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		req, ok := in.(*tg.MessagesReportFeedEventsRequest)
		if !ok {
			t.Fatalf("unexpected request %T", in)
		}
		reports <- req.Events
		return &tg.BoolTrue{}, nil
	})
	post := model.Message{Key: model.MessageKey{ChatID: id, MessageID: 3}, RecommendationID: 5, RecommendationRank: 2}
	s.ReportNewsEvent(post, "open_post", "", model.NewsSurfaceFeed)
	s.ReportNewsEvent(post, "open_media", "photo", model.NewsSurfaceAdded)
	var events []tg.InputFeedEvent
	deadline := time.After(2 * time.Second)
	for len(events) < 2 {
		select {
		case batch := <-reports:
			events = append(events, batch...)
		case <-deadline:
			t.Fatal("the events were not told")
		}
	}
	byAction := make(map[string]tg.InputFeedEvent)
	for _, event := range events {
		byAction[event.Action] = event
	}
	open := byAction["open_post"]
	if open.MsgID != 3 || open.Surface != model.NewsSurfaceFeed {
		t.Fatalf("open_post: %+v", open)
	}
	if rid, _ := open.GetRecommendationID(); rid != 5 {
		t.Fatalf("recommendation id: %+v", open)
	}
	if rank, _ := open.GetRecommendationRank(); rank != 2 {
		t.Fatalf("recommendation rank: %+v", open)
	}
	if _, ok := open.GetEventTime(); !ok {
		t.Fatalf("no event time: %+v", open)
	}
	media := byAction["open_media"]
	if kind, _ := media.GetKind(); kind != "photo" || media.Surface != model.NewsSurfaceAdded {
		t.Fatalf("open_media: %+v", media)
	}
	if _, ok := open.GetRandomID(); !ok || open.RandomID == media.RandomID {
		t.Fatalf("the events share a random id: %+v", events)
	}
	// The batch told, the queue is empty.
	time.Sleep(20 * time.Millisecond)
	select {
	case batch := <-reports:
		t.Fatalf("a batch told again: %+v", batch)
	default:
	}
}

// The feed's saved list survives the store, capped at its newest posts
// with the cursor checkpointed at the retained tail, and the Added feed's
// read frontier travels with it.
func TestNewsSnapshot(t *testing.T) {
	s := testStore(t)
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	snapshot := model.NewsSnapshot{
		Channels:     map[int64]model.Chat{id: {ID: id, Kind: model.KindChannel, Title: "News"}},
		Next:         model.NewsPosition{Date: 1, ChatID: id, ID: 1},
		More:         true,
		ScrollFirst:  7,
		ScrollOffset: 42,
	}
	for i := 0; i < newsSnapshotKept+50; i++ {
		snapshot.Messages = append(snapshot.Messages, model.Message{Key: model.MessageKey{ChatID: id, MessageID: model.MessageID(i)}, Date: time.Unix(int64(1000+i), 0)})
	}
	s.newsRead.mu.Lock()
	s.newsRead.confirmed = model.NewsPosition{Date: 1200, ChatID: id, ID: 7}
	s.newsRead.mu.Unlock()
	s.SaveNewsSnapshot(model.NewsAdded, snapshot)
	kept := s.NewsSnapshot(model.NewsAdded)
	if len(kept.Messages) != newsSnapshotKept || !kept.More || kept.Channels[id].Title != "News" {
		t.Fatalf("kept list: %d posts, %+v", len(kept.Messages), kept.Channels)
	}
	if kept.ScrollFirst != 7 || kept.ScrollOffset != 42 {
		t.Fatalf("the list's place: %+v", kept)
	}
	oldest := kept.Messages[len(kept.Messages)-1]
	want := model.NewsPosition{Date: int(oldest.Date.Unix()), ChatID: id, ID: oldest.Key.MessageID}
	if kept.Next != want {
		t.Fatalf("cursor at the retained tail: %+v, want %+v", kept.Next, want)
	}
	// The read frontier travels with the Added list, before any page
	// tells it again.
	s.newsRead.mu.Lock()
	s.newsRead.confirmed = model.NewsPosition{}
	s.newsRead.mu.Unlock()
	s.NewsSnapshot(model.NewsAdded)
	s.newsRead.mu.Lock()
	read := s.newsRead.confirmed
	s.newsRead.mu.Unlock()
	if read != (model.NewsPosition{Date: 1200, ChatID: id, ID: 7}) {
		t.Fatalf("read frontier: %+v", read)
	}
	// For You keeps its own list, without a read frontier.
	s.SaveNewsSnapshot(model.NewsForYou, model.NewsSnapshot{Messages: snapshot.Messages[:2], Channels: snapshot.Channels})
	if len(s.NewsSnapshot(model.NewsForYou).Messages) != 2 {
		t.Fatal("For You list not kept")
	}
}

// A channel Telegram refuses is told once, and one it gives again is not
// forbidden any more.
func TestNewsForbidden(t *testing.T) {
	s := testStore(t)
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	open := &tg.Channel{ID: 8, Title: "Channel", Broadcast: true, Photo: &tg.ChatPhotoEmpty{}}
	s.rememberPeers(nil, []tg.ChatClass{open})
	if s.NewsForbidden(id) || s.NewsAccessRevision() != 0 {
		t.Fatal("an open channel is forbidden")
	}
	for range 2 {
		s.rememberPeers(nil, []tg.ChatClass{&tg.ChannelForbidden{ID: 8, Title: "Channel", Broadcast: true}})
	}
	if !s.NewsForbidden(id) || s.NewsAccessRevision() != 1 {
		t.Fatalf("forbidden %v, revision %d", s.NewsForbidden(id), s.NewsAccessRevision())
	}
	s.rememberPeers(nil, []tg.ChatClass{open})
	if s.NewsForbidden(id) {
		t.Fatal("the channel stays forbidden")
	}
	s.history.channelLost(id)
	if !s.NewsForbidden(id) || s.NewsAccessRevision() != 2 {
		t.Fatal("a channel lost while it was read is not told")
	}
}

// The feed's translation is Telegram Premium's, or the configuration's: the
// posts and the channels opened from them each have a key.
func TestNewsTranslationAccess(t *testing.T) {
	s := testStore(t)
	var keys []tg.JSONObjectValue
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		return &tg.HelpAppConfig{Config: &tg.JSONObject{Value: keys}}, nil
	})
	for _, tc := range []struct {
		premium, posts, channels bool
	}{{}, {posts: true}, {channels: true}, {premium: true}} {
		keys = []tg.JSONObjectValue{
			{Key: "feed_translations_mode_nopremium", Value: &tg.JSONBool{Value: tc.posts}},
			{Key: "feed_translations_neighbors_nopremium", Value: &tg.JSONBool{Value: tc.channels}},
		}
		s.me.Premium = tc.premium
		s.loadAppConfig(t.Context(), s.history.api, tc.premium)
		posts, channels := s.NewsTranslationAccess()
		if posts != (tc.posts || tc.premium) || channels != (tc.channels || tc.premium) {
			t.Errorf("%+v: %v %v", tc, posts, channels)
		}
	}
}

// Only a channel opened from News names it in the request.
func TestTranslateMessagesRef(t *testing.T) {
	s := testStore(t)
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	s.history.peers[id] = peerRecord{Kind: "channel", ID: 8, Hash: 88}
	var ref string
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		ref, _ = in.(*tg.MessagesTranslateTextRequest).GetRef()
		return &tg.MessagesTranslateResult{Result: []tg.TextWithEntities{{Text: "text"}}}, nil
	})
	for from, want := range map[bool]string{true: "news", false: ""} {
		if _, err := s.TranslateMessages(t.Context(), id, []model.MessageID{2}, "en", from); err != nil || ref != want {
			t.Fatalf("from news %v: ref %q, %v", from, ref, err)
		}
	}
}
