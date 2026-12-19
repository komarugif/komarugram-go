// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// The feed's settings follow Telegram's every word of them: the getter,
// an Added page and updateForYouSettings, and the copy outlives the store.
func TestNewsSettingsFollowTelegram(t *testing.T) {
	s := testStore(t)
	if _, known := s.NewsSettings(); known {
		t.Fatal("settings known before Telegram told them")
	}
	server := tg.FeedSettings{OpenAdded: true, ExcludeArchive: true, FilterIDs: []int{3, 5}}
	server.SetForYouTranslateToLang("en")
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch in.(type) {
		case *tg.FeedGetSettingsRequest:
			return &server, nil
		case *tg.FeedGetFeedRequest:
			return &tg.FeedFeedMessagesNotModified{Settings: tg.FeedSettings{FilterIDs: []int{}}}, nil
		}
		t.Fatalf("unexpected request %T", in)
		return nil, nil
	})
	got, err := s.LoadNewsSettings(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := model.NewsSettings{OpenAdded: true, ExcludeArchive: true, Folders: []int64{3, 5}, TranslateTo: "en"}
	if !newsSettingsEqual(got, want) {
		t.Fatalf("loaded %+v, want %+v", got, want)
	}
	if kept, known := s.NewsSettings(); !known || !newsSettingsEqual(kept, want) {
		t.Fatalf("kept %+v", kept)
	}
	// A page of the Added feed tells the settings too, unmodified or not.
	if _, err := s.News(t.Context(), model.NewsAdded, model.NewsPosition{}); err != nil {
		t.Fatal(err)
	}
	if kept, _ := s.NewsSettings(); kept.OpenAdded || kept.ExcludeArchive || len(kept.Folders) != 0 {
		t.Fatalf("an Added page's settings were not kept: %+v", kept)
	}
	// And so does another device's change.
	if err := s.Handle(t.Context(), &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateForYouSettings{Settings: tg.FeedSettings{OpenAdded: true, FilterIDs: []int{9}}}}}); err != nil {
		t.Fatal(err)
	}
	kept, _ := s.NewsSettings()
	if !kept.OpenAdded || !slices.Equal(kept.Folders, []int64{9}) {
		t.Fatalf("updateForYouSettings was not kept: %+v", kept)
	}
	// The copy is read back from the cache by a store that never asked.
	s.newsSettings = newsSettingsState{}
	if again, known := s.NewsSettings(); !known || !newsSettingsEqual(again, kept) {
		t.Fatalf("cached settings %+v (known %v), want %+v", again, known, kept)
	}
}

// The sources go in a feed.getFeed of one post, as Telegram for Android
// saves them; the tab goes once, and only when it changed.
func TestNewsSourcesAndTab(t *testing.T) {
	s := testStore(t)
	tabs := make(chan bool, 4)
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.FeedGetFeedRequest:
			sources, ok := req.GetSettings()
			ids, set := sources.GetFilterIDs()
			if !ok || req.Limit != 1 || !sources.ExcludeArchive || !set || !slices.Equal(ids, []int{4}) {
				t.Errorf("sources not carried: %+v", req)
			}
			return &tg.FeedFeedMessages{Settings: tg.FeedSettings{ExcludeArchive: true, FilterIDs: ids}}, nil
		case *tg.FeedSetSelectedTabRequest:
			tabs <- req.OpenAdded
			return &tg.FeedSettings{OpenAdded: req.OpenAdded, ExcludeArchive: true, FilterIDs: []int{4}}, nil
		}
		t.Errorf("unexpected request %T", in)
		return nil, errors.New("unexpected")
	})
	got, err := s.SetNewsSources(t.Context(), true, []int64{4})
	if err != nil {
		t.Fatal(err)
	}
	if !got.ExcludeArchive || !slices.Equal(got.Folders, []int64{4}) {
		t.Fatalf("saved sources: %+v", got)
	}
	s.SetNewsTab(model.NewsAdded)
	if kept, _ := s.NewsSettings(); !kept.OpenAdded {
		t.Fatal("the tab picked was not kept at once")
	}
	select {
	case added := <-tabs:
		if !added {
			t.Fatal("wrong tab told")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the tab was not told")
	}
	s.SetNewsTab(model.NewsAdded)
	time.Sleep(20 * time.Millisecond)
	select {
	case <-tabs:
		t.Fatal("an unchanged tab was told again")
	default:
	}
}

// The hidden channels page by Telegram's offset and search, and bring a
// channel back; a full list is told apart.
func TestNewsHiddenChannels(t *testing.T) {
	s := testStore(t)
	channel := &tg.Channel{ID: 8, AccessHash: 88, Title: "Hidden", Broadcast: true, Photo: &tg.ChatPhotoEmpty{}}
	id := peerID(&tg.PeerChannel{ChannelID: 8})
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch req := in.(type) {
		case *tg.FeedGetHiddenChannelsRequest:
			if q, _ := req.GetQuery(); q != "hid" || req.Offset != "next" || req.Limit != newsHiddenPage {
				t.Errorf("wrong page asked: %+v", req)
			}
			return &tg.FeedHiddenChannels{Count: 3, Items: []tg.FeedHiddenChannel{{Peer: &tg.PeerChannel{ChannelID: 8}, HiddenAt: 1}}, Chats: []tg.ChatClass{channel}, NextOffset: "after"}, nil
		case *tg.FeedSetChannelHiddenRequest:
			ch, _ := req.Channel.(*tg.InputChannel)
			if ch == nil || ch.ChannelID != 8 || ch.AccessHash != 88 {
				t.Errorf("wrong channel: %+v", req)
			}
			if req.Hidden {
				return nil, tgerr.New(400, "HIDDEN_CHANNELS_LIMIT")
			}
			return &tg.BoolTrue{}, nil
		}
		t.Errorf("unexpected request %T", in)
		return nil, errors.New("unexpected")
	})
	page, err := s.HiddenNewsChannels(t.Context(), "hid", "next", 0)
	if err != nil {
		t.Fatal(err)
	}
	if page.Count != 3 || page.Next != "after" || len(page.Channels) != 1 || page.Channels[0].ID != id || page.Channels[0].Title != "Hidden" {
		t.Fatalf("page: %+v", page)
	}
	if err := s.SetNewsChannelHidden(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	if err := s.SetNewsChannelHidden(t.Context(), id, true); !errors.Is(err, model.ErrHiddenChannelsLimit) {
		t.Fatalf("a full list: %v", err)
	}
}

func newsSettingsEqual(a, b model.NewsSettings) bool {
	return a.OpenAdded == b.OpenAdded && a.ExcludeArchive == b.ExcludeArchive && a.ExpandedView == b.ExpandedView &&
		a.TranslateTo == b.TranslateTo && slices.Equal(a.Folders, b.Folders) && slices.Equal(a.DoNotTranslate, b.DoNotTranslate)
}
