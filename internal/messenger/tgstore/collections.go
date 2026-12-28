// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"komarugram/internal/messenger/model"

	"github.com/gotd/td/tg"
)

func (p peerRecord) output() tg.PeerClass {
	switch p.Kind {
	case "channel":
		return &tg.PeerChannel{ChannelID: p.ID}
	case "chat":
		return &tg.PeerChat{ChatID: p.ID}
	default:
		return &tg.PeerUser{UserID: p.ID}
	}
}

// collectionMessage registers downloads without putting story/gift IDs in the
// message history table, where Telegram's message IDs have different semantics.
func (s *Store) collectionMessage(ctx context.Context, peer peerRecord, raw *tg.Message) (model.Message, error) {
	return s.detachedMessage(ctx, peer, raw, true)
}

// detachedMessage remembers where to fetch the files of a message, without
// saving the message or consulting deletion marks. A transient admin log
// keeps even the references and preview bytes in memory only.
func (s *Store) detachedMessage(ctx context.Context, peer peerRecord, raw tg.MessageClass, persist bool) (model.Message, error) {
	switch raw := raw.(type) {
	case *tg.Message:
		raw.PeerID = peer.output()
	case *tg.MessageService:
		raw.PeerID = peer.output()
	}
	return s.detachedContent(ctx, raw, persist)
}

// detachedContent keeps media references without consulting history IDs.
func (s *Store) detachedContent(ctx context.Context, raw tg.MessageClass, persist bool) (model.Message, error) {
	c := s.history
	c.mu.Lock()
	names, _ := c.peerNames()
	account, cache := c.account, c.cache
	c.mu.Unlock()
	m, ref := convertMessage(account, raw, names)
	refs, inlines := messageRefs(raw, m, ref)
	c.mu.Lock()
	for id, r := range refs {
		c.refs[id] = r
	}
	c.mu.Unlock()
	if cache == nil || !persist {
		return m, nil
	}
	for _, inline := range inlines {
		if err := s.spare("keep a preview", cache.SaveMediaKind(ctx, inline.ID, inline.Preview, m.CachedKind(inline.ID))); err != nil {
			return m, err
		}
	}
	for id, r := range refs {
		if err := ifRoom(cache.Put(ctx, "ref/"+id, r)); err != nil {
			return m, err
		}
	}
	return m, nil
}

func (s *Store) SharedCollection(ctx context.Context, chat int64, kind model.SharedKind, cursor string, limit int) (model.SharedCollectionPage, error) {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return model.SharedCollectionPage{}, err
	}
	defer done()
	out := model.SharedCollectionPage{}
	limit = min(100, max(1, limit))
	switch kind {
	case model.SharedStories, model.SharedStoryArchive:
		offset, _ := strconv.Atoi(cursor)
		var res *tg.StoriesStories
		var e error
		if kind == model.SharedStoryArchive {
			res, e = api.StoriesGetStoriesArchive(ctx, &tg.StoriesGetStoriesArchiveRequest{Peer: peer.input(), OffsetID: offset, Limit: limit})
		} else {
			res, e = api.StoriesGetPinnedStories(ctx, &tg.StoriesGetPinnedStoriesRequest{Peer: peer.input(), OffsetID: offset, Limit: limit})
		}
		if e != nil {
			return out, e
		}
		out.Total = res.Count
		s.rememberPeers(res.Users, res.Chats)
		last := 0
		for _, item := range res.Stories {
			last = item.GetID()
			story, ok := item.(*tg.StoryItem)
			if !ok {
				continue
			}
			m, e := s.collectionMessage(ctx, peer, &tg.Message{ID: -story.ID, Date: story.Date, Message: story.Caption, Entities: story.Entities, Media: story.Media})
			if e != nil {
				return out, e
			}
			out.Messages = append(out.Messages, m)
		}
		if len(res.Stories) >= limit && last > 0 && last != offset {
			out.Next = strconv.Itoa(last)
		}
	case model.SharedGifts:
		// Hidden gifts are their owner's to see, as Telegram Desktop shows them.
		res, e := api.PaymentsGetSavedStarGifts(ctx, &tg.PaymentsGetSavedStarGiftsRequest{Peer: peer.input(), Offset: cursor, Limit: limit, ExcludeUnsaved: !s.managesGifts(peer)})
		if e != nil {
			return out, e
		}
		out.Total, out.Next = res.Count, res.NextOffset
		s.rememberPeers(res.Users, res.Chats)
		for i, gift := range res.Gifts {
			m, e := s.savedGiftMessage(ctx, peer, gift, cursor, i)
			if e != nil {
				return out, e
			}
			out.Messages = append(out.Messages, m)
		}
	case model.SharedSavedMusic:
		if peer.Kind != "user" {
			return out, nil
		}
		offset, _ := strconv.Atoi(cursor)
		res, e := api.UsersGetSavedMusic(ctx, &tg.UsersGetSavedMusicRequest{ID: &tg.InputUser{UserID: peer.ID, AccessHash: peer.Hash}, Offset: offset, Limit: limit})
		if e != nil {
			return out, e
		}
		music, ok := res.(*tg.UsersSavedMusic)
		if !ok {
			return out, nil
		}
		out.Total = music.Count
		for i, doc := range music.Documents {
			m, e := s.savedMusicMessage(ctx, peer, doc, offset+i)
			if e != nil {
				return out, e
			}
			out.Messages = append(out.Messages, m)
		}
		if next := offset + len(music.Documents); len(music.Documents) > 0 && next < music.Count {
			out.Next = strconv.Itoa(next)
		}
	case model.SharedGroups:
		if peer.Kind != "user" {
			return out, nil
		}
		offset, _ := strconv.ParseInt(cursor, 10, 64)
		res, e := api.MessagesGetCommonChats(ctx, &tg.MessagesGetCommonChatsRequest{UserID: &tg.InputUser{UserID: peer.ID, AccessHash: peer.Hash}, MaxID: offset, Limit: limit})
		if e != nil {
			return out, e
		}
		chats := res.GetChats()
		out.Total = len(chats)
		if slice, ok := res.(*tg.MessagesChatsSlice); ok {
			out.Total = slice.Count
		}
		s.rememberPeers(nil, chats)
		for _, c := range chats {
			title := ""
			var id int64
			var username string
			switch c := c.(type) {
			case *tg.Chat:
				title = c.Title
				id = peerID(&tg.PeerChat{ChatID: c.ID})
			case *tg.Channel:
				title = c.Title
				id = peerID(&tg.PeerChannel{ChannelID: c.ID})
				username = c.Username
			}
			if title == "" {
				continue
			}
			m := model.Message{Key: model.MessageKey{ChatID: chat, MessageID: model.MessageID(id)}, Text: title, Date: time.Unix(0, 0), ContentRevision: 1}
			if username != "" {
				m.Buttons = [][]model.MessageButton{{{Text: "@" + username, URL: "https://t.me/" + username, Kind: "url"}}}
			}
			out.Messages = append(out.Messages, m)
		}
		if len(chats) >= limit {
			out.Next = strconv.FormatInt(chats[len(chats)-1].GetID(), 10)
			if out.Next == cursor {
				out.Next = ""
			}
		}
	default:
		return out, fmt.Errorf("unknown collection: %s", kind)
	}
	return out, nil
}

// savedMusicMessage is song i of the playlist of peer's profile as a
// message, keyed by its place in the playlist: the playlist has no
// messages, and a song's document ID does not fit a message's.
func (s *Store) savedMusicMessage(ctx context.Context, peer peerRecord, doc tg.DocumentClass, i int) (model.Message, error) {
	m, err := s.collectionMessage(ctx, peer, &tg.Message{ID: -(i + 1), Media: &tg.MessageMediaDocument{Document: doc}})
	m.Playlist = true
	if err != nil || m.Media == nil {
		return m, err
	}
	// The playlist renews the song's file reference, and its cover's: no
	// message of the history, nor story, has it.
	ids := []string{m.Media.ID}
	if thumb := m.Media.Thumbnail; thumb != nil {
		ids = append(ids, thumb.ID)
	}
	c := s.history
	values := map[string]any{}
	c.mu.Lock()
	for _, id := range ids {
		if ref, ok := c.refs[id]; ok {
			ref.SavedMusicUser = peer.ID
			c.refs[id] = ref
			values["ref/"+id] = ref
		}
	}
	cache := c.cache
	c.mu.Unlock()
	if cache != nil && len(values) > 0 {
		err = ifRoom(cache.PutAll(ctx, values))
	}
	return m, err
}

// refreshSavedMusic renews the file reference of the song of ref, on the
// playlist of user's profile, as Telegram Desktop asks for a saved music
// item: by users.getSavedMusicByID.
func (s *Store) refreshSavedMusic(ctx context.Context, api *tg.Client, ref fileLocation) error {
	c := s.history
	c.mu.Lock()
	peer, ok := c.peers[ref.SavedMusicUser]
	c.mu.Unlock()
	if !ok || peer.Kind != "user" {
		return errors.New("song of an unknown user")
	}
	res, err := api.UsersGetSavedMusicByID(ctx, &tg.UsersGetSavedMusicByIDRequest{
		ID:        &tg.InputUser{UserID: peer.ID, AccessHash: peer.Hash},
		Documents: []tg.InputDocumentClass{&tg.InputDocument{ID: ref.ID, AccessHash: ref.Hash, FileReference: ref.Reference}},
	})
	if err != nil {
		return err
	}
	music, ok := res.(*tg.UsersSavedMusic)
	if !ok || len(music.Documents) == 0 {
		return errors.New("song no longer on the profile")
	}
	// Its place does not matter: the references are kept by its media.
	_, err = s.savedMusicMessage(ctx, peer, music.Documents[0], 0)
	return err
}
