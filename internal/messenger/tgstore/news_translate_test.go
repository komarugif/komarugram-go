// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"fmt"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

// Posts go to feed.translatePosts by their channel and id, 20 at most in
// a request, and the texts come back in the posts' order, formatting
// kept; a post Telegram left out is an empty text.
func TestTranslateNewsPosts(t *testing.T) {
	s := testStore(t)
	chat := peerID(&tg.PeerChannel{ChannelID: 7})
	s.history.peers[chat] = peerRecord{Kind: "channel", ID: 7, Hash: 77}
	var sizes []int
	s.history.api = composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		req, ok := in.(*tg.FeedTranslatePostsRequest)
		if !ok {
			t.Fatalf("unexpected request %T", in)
		}
		if req.ToLang != "ru" {
			t.Fatalf("translated to %q", req.ToLang)
		}
		sizes = append(sizes, len(req.Posts))
		var res tg.MessagesTranslateResult
		for i, raw := range req.Posts {
			post := raw.(*tg.InputFeedPost)
			if peer, ok := post.Peer.(*tg.InputPeerChannel); !ok || peer.ChannelID != 7 || peer.AccessHash != 77 {
				t.Fatalf("post of peer %v", post.Peer)
			}
			// The last post of the last request comes back short.
			if len(sizes) == 2 && i == len(req.Posts)-1 {
				break
			}
			res.Result = append(res.Result, tg.TextWithEntities{
				Text:     fmt.Sprintf("пост %d", post.MsgID),
				Entities: []tg.MessageEntityClass{&tg.MessageEntityBold{Offset: 0, Length: 4}},
			})
		}
		return &res, nil
	})
	posts := make([]model.Message, 25)
	for i := range posts {
		posts[i] = model.Message{Key: model.MessageKey{ChatID: chat, MessageID: model.MessageID(i + 1)}, Text: "post"}
	}
	texts, err := s.TranslateNewsPosts(t.Context(), posts, "ru")
	if err != nil {
		t.Fatal(err)
	}
	if len(sizes) != 2 || sizes[0] != 20 || sizes[1] != 5 {
		t.Fatalf("requests of %v posts, want 20 and 5", sizes)
	}
	if len(texts) != 25 {
		t.Fatalf("%d texts for 25 posts", len(texts))
	}
	for i, text := range texts[:24] {
		if want := fmt.Sprintf("пост %d", i+1); text.Text != want || len(text.Entities) != 1 || text.Entities[0].Kind != "bold" {
			t.Fatalf("text %d is %+v, want %q in bold", i, text, want)
		}
	}
	if texts[24].Text != "" {
		t.Fatalf("a post left out came back as %q", texts[24].Text)
	}
}
