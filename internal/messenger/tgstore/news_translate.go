// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// newsTranslateBatch is how many posts one feed.translatePosts takes.
const newsTranslateBatch = 20

// NewsTranslationAccess implements model.NewsTranslator by the keys of the
// client's configuration both official clients read.
func (s *Store) NewsTranslationAccess() (posts, channels bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.me.Premium || s.newsTranslation.posts, s.me.Premium || s.newsTranslation.channels
}

// TranslateNewsPosts translates posts with feed.translatePosts, which
// reads them by their channel and id, as Telegram's clients translate
// For You; a channel the user is not in is translated too. Up to 20
// posts go in a request.
func (s *Store) TranslateNewsPosts(ctx context.Context, posts []model.Message, to string) ([]model.TranslatedText, error) {
	ctx, api, done, err := s.folderLinkSession(ctx)
	if err != nil {
		return nil, err
	}
	defer done()
	inputs := make([]tg.InputFeedPostClass, 0, len(posts))
	c := s.history
	c.mu.Lock()
	for _, m := range posts {
		peer, ok := c.peers[m.Key.ChatID]
		if !ok {
			c.mu.Unlock()
			return nil, errors.New("missing news channel")
		}
		inputs = append(inputs, &tg.InputFeedPost{Peer: peer.input(), MsgID: int(m.Key.MessageID)})
	}
	c.mu.Unlock()
	out := make([]model.TranslatedText, 0, len(posts))
	for start := 0; start < len(inputs); start += newsTranslateBatch {
		batch := inputs[start:min(start+newsTranslateBatch, len(inputs))]
		res, err := api.FeedTranslatePosts(ctx, &tg.FeedTranslatePostsRequest{Posts: batch, ToLang: to})
		if err != nil {
			return nil, err
		}
		for i := range batch {
			var text model.TranslatedText
			if i < len(res.Result) {
				text = model.TranslatedText{Text: res.Result[i].Text, Entities: convertEntities(res.Result[i].Entities)}
			}
			out = append(out, text)
		}
	}
	return out, nil
}
