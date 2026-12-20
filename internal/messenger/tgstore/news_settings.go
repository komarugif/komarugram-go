// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"log"
	"slices"
	"sync"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// The feed's settings are Telegram's (FeedSettings, layer 237): the
// client keeps a copy, as Telegram for Android does, and every answer
// that carries them replaces it — feed.getSettings, every Added page,
// the setters and updateForYouSettings. The copy is kept beside the
// account's history cache, so News opens on the right tab before
// Telegram answers.

const newsSettingsKey = "news/settings"

// newsSettingsState is the kept copy, guarded by its own mutex. read
// says the cache was looked at; known that Telegram has told the
// settings, now or in an earlier session.
type newsSettingsState struct {
	mu          sync.Mutex
	settings    model.NewsSettings
	read, known bool
}

// newsSettingsStored is the copy in the cache.
type newsSettingsStored struct {
	model.NewsSettings
	Known bool `json:",omitempty"`
}

// NewsSettings is the kept copy of the feed's settings: ok once Telegram
// has told them.
func (s *Store) NewsSettings() (model.NewsSettings, bool) {
	st := &s.newsSettings
	st.mu.Lock()
	// The cache is read once it is open: a look before that would miss it.
	if cache := s.historyCache(); !st.read && cache != nil {
		st.read = true
		var saved newsSettingsStored
		if ok, _ := cache.Get(context.Background(), newsSettingsKey, &saved); ok && !st.known {
			st.settings, st.known = saved.NewsSettings, saved.Known
		}
	}
	settings, known := cloneNewsSettings(st.settings), st.known
	st.mu.Unlock()
	return settings, known
}

// LoadNewsSettings asks Telegram for the feed's settings.
func (s *Store) LoadNewsSettings(ctx context.Context) (model.NewsSettings, error) {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return model.NewsSettings{}, err
	}
	defer done()
	settings, err := api.FeedGetSettings(ctx)
	if err != nil {
		return model.NewsSettings{}, err
	}
	return s.applyNewsSettings(settings), nil
}

// SetNewsTab keeps the tab the user picked: the copy at once, Telegram
// off the frame with feed.setSelectedTab. A tab already kept sends
// nothing.
func (s *Store) SetNewsTab(tab model.NewsTab) {
	added := tab == model.NewsAdded
	s.NewsSettings() // reads the cache before the copy changes
	st := &s.newsSettings
	st.mu.Lock()
	if st.settings.OpenAdded == added {
		st.mu.Unlock()
		return
	}
	st.settings.OpenAdded = added
	st.mu.Unlock()
	s.saveNewsSettings()
	s.goSend("news tab", func(ctx context.Context, api *tg.Client) error {
		settings, err := api.FeedSetSelectedTab(ctx, added)
		if err != nil {
			log.Printf("tgstore: news tab: %v", err)
			return err
		}
		s.applyNewsSettings(settings)
		return nil
	})
}

// SetNewsSources saves the Added feed's sources. Layer 237 has no setter
// of its own for them: a feed.getFeed of one post carries them, as
// Telegram for Android saves them, and its answer tells the settings
// kept. Folders empty is every channel.
func (s *Store) SetNewsSources(ctx context.Context, excludeArchive bool, folders []int64) (model.NewsSettings, error) {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return model.NewsSettings{}, err
	}
	defer done()
	sources := tg.FeedSourcesSettings{ExcludeArchive: excludeArchive}
	ids := make([]int, 0, len(folders))
	for _, id := range folders {
		ids = append(ids, int(id))
	}
	sources.SetFilterIDs(ids)
	req := &tg.FeedGetFeedRequest{Limit: 1}
	req.SetSettings(sources)
	response, err := api.FeedGetFeed(ctx, req)
	if err != nil {
		return model.NewsSettings{}, err
	}
	settings, ok := feedMessagesSettings(response)
	if !ok {
		return model.NewsSettings{}, errors.New("no feed settings in the answer")
	}
	return s.applyNewsSettings(settings), nil
}

// SetNewsTranslation saves For You's translation with
// feed.setForYouSettings: the target, empty to turn it off, and the
// languages never translated, as Telegram Desktop's ForYouRequest sends
// them, the target left out when it is off.
func (s *Store) SetNewsTranslation(ctx context.Context, to string, skip []string) (model.NewsSettings, error) {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return model.NewsSettings{}, err
	}
	defer done()
	req := &tg.FeedSetForYouSettingsRequest{}
	if to != "" {
		req.SetTranslateToLang(to)
	}
	req.SetDoNotTranslateLangs(append([]string{}, skip...))
	settings, err := api.FeedSetForYouSettings(ctx, req)
	if err != nil {
		return model.NewsSettings{}, err
	}
	return s.applyNewsSettings(settings), nil
}

// newsHiddenPage is how many hidden channels a page asks for, as
// Telegram for Android's list does.
const newsHiddenPage = 50

// HiddenNewsChannels pages the channels hidden from For You.
func (s *Store) HiddenNewsChannels(ctx context.Context, query, offset string, limit int) (model.NewsHiddenChannels, error) {
	var out model.NewsHiddenChannels
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return out, err
	}
	defer done()
	if limit <= 0 {
		limit = newsHiddenPage
	}
	req := &tg.FeedGetHiddenChannelsRequest{Offset: offset, Limit: limit}
	if query != "" {
		req.SetQuery(query)
	}
	page, err := api.FeedGetHiddenChannels(ctx, req)
	if err != nil {
		return out, err
	}
	peers := s.peerList(page.Users, page.Chats)
	out.Count, out.Next = page.Count, page.NextOffset
	for _, item := range page.Items {
		id := peerID(item.Peer)
		if id == 0 || slices.ContainsFunc(out.Channels, func(c model.Chat) bool { return c.ID == id }) {
			continue
		}
		out.Channels = append(out.Channels, s.chatFor(id, peers))
	}
	return out, nil
}

// SetNewsChannelHidden hides a channel from For You, or brings it back,
// with feed.setChannelHidden.
func (s *Store) SetNewsChannelHidden(ctx context.Context, channel int64, hidden bool) error {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return err
	}
	defer done()
	c := s.history
	c.mu.Lock()
	peer, ok := c.peers[channel]
	c.mu.Unlock()
	if !ok || peer.Kind != "channel" {
		return errors.New("missing news channel")
	}
	return s.setChannelHidden(ctx, api, peer, hidden)
}

// setChannelHidden is the request itself, with Telegram's refusals told
// apart: a full hidden list is model.ErrHiddenChannelsLimit.
func (s *Store) setChannelHidden(ctx context.Context, api *tg.Client, peer peerRecord, hidden bool) error {
	ok, err := api.FeedSetChannelHidden(ctx, &tg.FeedSetChannelHiddenRequest{
		Channel: &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash},
		Hidden:  hidden,
	})
	switch {
	case tgerr.Is(err, "HIDDEN_CHANNELS_LIMIT"):
		return model.ErrHiddenChannelsLimit
	case err != nil:
		return err
	case !ok:
		return errors.New("Telegram declined to change the hidden channel")
	}
	return nil
}

// applyNewsSettings replaces the kept copy with Telegram's answer and
// keeps it in the cache.
func (s *Store) applyNewsSettings(raw *tg.FeedSettings) model.NewsSettings {
	if raw == nil {
		settings, _ := s.NewsSettings()
		return settings
	}
	settings := model.NewsSettings{
		OpenAdded:      raw.OpenAdded,
		ExcludeArchive: raw.ExcludeArchive,
		ExpandedView:   raw.ExpandedView,
	}
	for _, id := range raw.FilterIDs {
		settings.Folders = append(settings.Folders, int64(id))
	}
	settings.TranslateTo, _ = raw.GetForYouTranslateToLang()
	if langs, ok := raw.GetForYouDoNotTranslateLangs(); ok {
		settings.DoNotTranslate = slices.Clone(langs)
	}
	st := &s.newsSettings
	st.mu.Lock()
	st.read, st.known = true, true
	st.settings = settings
	st.mu.Unlock()
	s.saveNewsSettings()
	return cloneNewsSettings(settings)
}

// saveNewsSettings writes the kept copy to the account's cache.
func (s *Store) saveNewsSettings() {
	cache := s.historyCache()
	if cache == nil {
		return
	}
	st := &s.newsSettings
	st.mu.Lock()
	saved := newsSettingsStored{NewsSettings: cloneNewsSettings(st.settings), Known: st.known}
	st.mu.Unlock()
	if err := cache.Put(context.Background(), newsSettingsKey, saved); err != nil {
		log.Printf("tgstore: news settings: %v", err)
	}
}

// feedMessagesSettings is the settings an Added answer carries, modified
// or not.
func feedMessagesSettings(response tg.FeedFeedMessagesClass) (*tg.FeedSettings, bool) {
	switch page := response.(type) {
	case *tg.FeedFeedMessages:
		return &page.Settings, true
	case *tg.FeedFeedMessagesNotModified:
		return &page.Settings, true
	}
	return nil, false
}

func cloneNewsSettings(s model.NewsSettings) model.NewsSettings {
	s.Folders = slices.Clone(s.Folders)
	s.DoNotTranslate = slices.Clone(s.DoNotTranslate)
	return s
}
