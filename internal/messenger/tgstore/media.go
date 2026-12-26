// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"komarugram/internal/diagnostics"
	"komarugram/internal/messenger/historycache"
	"komarugram/internal/messenger/model"
	"komarugram/internal/traffic"
	"komarugram/pkg/dcpool"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"
)

// MaxMediaBytes is model.MaxMediaBytes, which downloads read whole stay
// within.
const MaxMediaBytes = model.MaxMediaBytes

// cappedBuffer enforces the limit against server data, not just metadata.
type cappedBuffer struct{ bytes.Buffer }

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > MaxMediaBytes {
		return 0, model.ErrMediaTooLarge
	}
	return b.Buffer.Write(p)
}
func (s *Store) Media(ctx context.Context, m model.Message) ([]byte, error) {
	return s.MediaProgress(ctx, m, nil)
}

// errNotCached is media the account does not keep.
var errNotCached = errors.New("media: not in the cache")

// CachedMedia is Media from what the account keeps on the disk alone: it
// downloads nothing.
func (s *Store) CachedMedia(ctx context.Context, m model.Message) ([]byte, error) {
	cache := s.Cache()
	if m.Media == nil || cache == nil {
		return nil, errNotCached
	}
	b, err := cache.LocalMedia(ctx, m.Media.ID)
	if err == nil && len(b) == 0 {
		b, err = cache.Media(ctx, m.Media.ID)
	}
	if err == nil && len(b) == 0 {
		err = errNotCached
	}
	return b, err
}

func (s *Store) MediaProgress(ctx context.Context, m model.Message, progress func(int64, int64)) ([]byte, error) {
	if m.Media == nil {
		return nil, errors.New("no media")
	}
	if m.Media.Size > MaxMediaBytes {
		return nil, model.ErrMediaTooLarge
	}
	c := s.history
	c.mu.Lock()
	cache, pool, account := c.cache, c.pool, c.account
	ref, ok := c.refs[m.Media.ID]
	c.mu.Unlock()
	if strings.HasPrefix(m.Media.ID, "outbox/") {
		var id int64
		var file int
		if _, err := fmt.Sscanf(m.Media.ID, "outbox/%d/%d", &id, &file); err != nil {
			return nil, err
		}
		var b cappedBuffer
		if cache == nil {
			return nil, errors.New("outbox: cache unavailable")
		}
		if err := cache.WriteOutgoingFile(ctx, id, file, &b); err != nil {
			return nil, err
		}
		return b.Bytes(), nil
	}
	if cache == nil {
		return nil, errors.New("media: connection not ready")
	}
	ctx = s.mediaActivity.DownloadContext(ctx)
	if model.ClearedDuringDownload(ctx, m.Media.ID) {
		return nil, context.Canceled
	}
	retain := func(b []byte) error {
		cache.NoteMedia(ctx, &m)
		pinned, err := cache.LocalMediaPinned(ctx, m.Media.ID)
		if err != nil {
			return s.spare("read local media", err)
		}
		if m.LocalPremium || pinned {
			return s.spare("keep local media", cache.SaveLocalMedia(ctx, m.Media.ID, b))
		}
		return nil
	}
	start := diagnostics.Start()
	if b, err := cache.LocalMedia(ctx, m.Media.ID); len(b) > 0 {
		return b, nil
	} else if err = s.spare("read local media", err); err != nil {
		return nil, err
	}
	b, e := cache.Media(ctx, m.Media.ID)
	if e = s.spare("read media", e); e != nil {
		return nil, e
	}
	if !start.IsZero() {
		name := "media.cache-miss"
		if len(b) > 0 {
			name = "media.cache-hit"
		}
		s.profileHistory(name, m.Key.ChatID, 0, 0, len(b), start, e)
	}
	if len(b) > 0 {
		return b, retain(b)
	}
	if b := mediaFromDownload(ctx, cache, m); b != nil {
		// The user's download of it, every chunk as it was tagged.
		if err := s.spare("keep media", cache.SaveMediaKind(ctx, m.Media.ID, b, m.CachedKind(m.Media.ID))); err != nil {
			return nil, err
		}
		return b, retain(b)
	}
	if strings.HasSuffix(m.Media.ID, webmFirstSuffix) {
		return s.webmFirstPicture(ctx, m)
	}
	if model.IsAutomatic(ctx) && !s.autoAllows(m) {
		return nil, model.ErrNotAutomatic
	}
	// Telegram said to wait before this file again: asked meanwhile, it
	// says so again, on every show of what draws it.
	c.mu.Lock()
	until := c.floodUntil[m.Media.ID].until
	c.mu.Unlock()
	if wait := time.Until(until); wait > 0 {
		return nil, fmt.Errorf("media: Telegram asked to wait %v before asking for it again", wait.Round(time.Second))
	}
	if pool == nil {
		return nil, errors.New("media unavailable offline")
	}
	if !ok {
		ok, e = cache.Get(ctx, "ref/"+m.Media.ID, &ref)
		if e = s.spare("read where media download from", e); e != nil {
			return nil, e
		}
		if !ok && m.Key.MessageID == 0 && m.Media.StickerSet != nil {
			// A UI sticker can be known by its document ID and public set
			// before this account has ever seen its file location.
			if err := s.refreshReference(ctx, m); err != nil {
				return nil, err
			}
			c.mu.Lock()
			ref, ok = c.refs[m.Media.ID]
			c.mu.Unlock()
		}
		if !ok {
			return nil, errors.New("media location missing")
		}
	}
	download := func() ([]byte, error) {
		if ref.WebURL != "" {
			return downloadPickerWeb(traffic.WithAccount(ctx, account), pool, ref)
		}
		out := &cappedFile{progress: func(n int64) {
			if progress != nil {
				progress(n, m.Media.Size)
			}
		}}
		err := downloadFile(ctx, dcpool.DownloadClient(pool, ctx, ref.DC), ref.input(), m.Media.Size, out, func(wait time.Duration) {
			s.noteFloodWait(m.Media.ID, wait)
		})
		return out.data, err
	}
	start = diagnostics.Start()
	b, e = download()
	if !start.IsZero() {
		s.profileHistory("media.download", m.Key.ChatID, 0, 0, len(b), start, e)
	}
	if tgerr.Is(e, "FILE_ID_INVALID") {
		s.avatarGone(ctx, m.Media.ID)
	}
	if tgerr.Is(e, "FILE_REFERENCE_EXPIRED", "FILE_REFERENCE_EMPTY", "FILE_REFERENCE_INVALID") {
		if e = s.refreshReference(ctx, m); e != nil {
			return nil, e
		}
		c.mu.Lock()
		ref, ok = c.refs[m.Media.ID]
		c.mu.Unlock()
		if !ok {
			return nil, errors.New("media changed")
		}
		b, e = download()
	}
	if e != nil {
		return nil, e
	}
	if m.Media.Size > 0 && int64(len(b)) != m.Media.Size {
		return nil, fmt.Errorf("media size mismatch: received %d, expected %d", len(b), m.Media.Size)
	}
	if e = s.spare("keep media", cache.SaveMediaKind(ctx, m.Media.ID, b, m.CachedKind(m.Media.ID))); e != nil {
		return nil, e
	}
	if e = retain(b); e != nil {
		return nil, e
	}
	return b, nil
}

// floodBackoff is the least a file refused with FLOOD_WAIT waits before it
// is asked for again, doubled each time it is refused again, up to
// floodBackoffMost.
const (
	floodBackoff     = 10 * time.Second
	floodBackoffMost = 30 * time.Minute
)

// floodState is how long a file Telegram refused waits, and how many times
// it was refused.
type floodState struct {
	until time.Time
	times int
}

// noteFloodWait keeps how long the media of key waits, refused with a
// FLOOD_WAIT of wait, before it is asked for again: as long as Telegram
// said, and more each time it is refused again. Telegram may refuse a file
// every time, a few seconds named each: asked again as soon as said, it was
// all along.
func (s *Store) noteFloodWait(key string, wait time.Duration) {
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.floodUntil == nil {
		c.floodUntil = map[string]floodState{}
	}
	f := c.floodUntil[key]
	backoff := floodBackoff << min(f.times, 10)
	f.times++
	f.until = time.Now().Add(max(wait, min(backoff, floodBackoffMost)))
	c.floodUntil[key] = f
}

func (s *Store) refreshReference(ctx context.Context, m model.Message) error {
	if m.AdminEventID != 0 {
		return s.refreshAdminReference(ctx, m.Original())
	}
	// A version of an edited message is asked for as the message.
	m = m.Original()
	c := s.history
	c.mu.Lock()
	api, peer, start := c.api, c.peers[m.Key.ChatID], c.generation
	c.mu.Unlock()
	if api == nil {
		return errors.New("media reference expired while offline")
	}
	var ref fileLocation
	c.mu.Lock()
	ref, found := c.refs[m.Media.ID]
	cache := c.cache
	c.mu.Unlock()
	if !found && cache != nil {
		_, _ = cache.Get(ctx, "ref/"+m.Media.ID, &ref)
	}
	if m.Key.MessageID == 0 && ref.StickerSet == 0 && !ref.SavedGIF {
		// Media of no message: the picker's. A message with the same
		// document keeps its reference under the same id, without what
		// renews the picker's, which the item itself tells: its set, or
		// the saved GIFs it, or the GIF it is the thumbnail of, is among.
		if set := m.Media.StickerSet; set != nil && set.ID != 0 {
			ref.StickerSet, ref.StickerSetHash = set.ID, set.AccessHash
		} else if set != nil && set.Type == "short_name" && set.ShortName != "" {
			_, err := s.StickerSet(ctx, *set)
			return err
		} else if s.savedGIFMedia(m.Media.ID) {
			ref.SavedGIF = true
		}
	}
	if m.Key.MessageID == 0 {
		if ok, e := s.renewCatalogGift(ctx, api, m.Media.ID); ok {
			return e
		}
	}
	if ref.WallpaperID != 0 {
		wall, e := api.AccountGetWallPaper(ctx, &tg.InputWallPaper{ID: ref.WallpaperID, AccessHash: ref.WallpaperHash})
		if e != nil {
			return e
		}
		s.wallpaper(ctx, wall)
		return nil
	}
	if model.IsProfilePhoto(m.Key.MessageID) {
		return s.refreshProfilePhoto(ctx, api, peer, ref)
	}
	if key, ok := strings.CutSuffix(m.Media.ID, "/"+ref.Thumb); ok && ref.Thumb != "" && strings.HasPrefix(key, "avatar/") && strings.HasSuffix(key, "/video") {
		// A profile video, of no message: the profile's full info renews
		// it. It was asked of messages.getMessages for message 0, which
		// renewed nothing, on every show of the avatar.
		_, e := s.avatarVideo(ctx, key, true)
		return e
	}
	if m.Key.MessageID == 0 && ref.StickerSet != 0 {
		// A sticker or an emoji of the picker, perhaps from its cache: its
		// set renews it.
		raw, e := api.MessagesGetStickerSet(ctx, &tg.MessagesGetStickerSetRequest{Stickerset: &tg.InputStickerSetID{ID: ref.StickerSet, AccessHash: ref.StickerSetHash}})
		if e != nil {
			return e
		}
		if pack, ok := raw.(*tg.MessagesStickerSet); ok {
			s.pickerItems(ctx, pack.Documents)
		}
		return nil
	}
	if m.Key.MessageID == 0 && ref.SavedGIF && s.localGIF(fmt.Sprintf("document/%d", ref.ID)) {
		// Telegram's list no longer has it, nor renews it.
		if ok, e := s.renewKeptGIF(ctx, api, ref.ID); ok {
			return e
		}
	}
	if m.Key.MessageID == 0 && ref.SavedGIF {
		res, e := api.MessagesGetSavedGifs(ctx, 0)
		if e != nil {
			return e
		}
		if gifs, ok := res.(*tg.MessagesSavedGifs); ok {
			s.savedGIFItems(ctx, gifs.Gifs)
		}
		return nil
	}
	if ref.SavedMusicUser != 0 {
		return s.refreshSavedMusic(ctx, api, ref)
	}
	if ref.Gift {
		chat := ref.GiftChat
		if chat == 0 {
			chat = m.Key.ChatID
		}
		_, err := s.SharedCollection(ctx, chat, model.SharedGifts, ref.GiftOffset, 60)
		return err
	}
	if ref.Story != 0 {
		// A story of those over the list, whatever the viewer keys it by.
		c.mu.Lock()
		owner, ok := c.peers[ref.StoryPeer]
		c.mu.Unlock()
		if !ok {
			return errors.New("story of an unknown peer")
		}
		stories, e := api.StoriesGetStoriesByID(ctx, &tg.StoriesGetStoriesByIDRequest{Peer: owner.input(), ID: []int{ref.Story}})
		if e != nil {
			return e
		}
		s.rememberPeers(stories.Users, stories.Chats)
		// Where it downloads from, kept for the next start: a story of
		// a chat's message is not one of those over the list.
		for _, raw := range stories.Stories {
			if item, ok := raw.(*tg.StoryItem); ok {
				if shown, ok := s.storyMessage(ref.StoryPeer, item); ok {
					return s.keepStoryRefs(ctx, []model.Message{shown})
				}
			}
		}
		return errStoryGone
	}
	if m.Key.MessageID < 0 {
		stories, e := api.StoriesGetStoriesByID(ctx, &tg.StoriesGetStoriesByIDRequest{Peer: peer.input(), ID: []int{-int(m.Key.MessageID)}})
		if e != nil {
			return e
		}
		for _, raw := range stories.Stories {
			if story, ok := raw.(*tg.StoryItem); ok {
				_, e = s.collectionMessage(ctx, peer, &tg.Message{ID: -story.ID, Media: story.Media, Date: story.Date})
				return e
			}
		}
		return errors.New("story no longer available")
	}
	if m.Key.MessageID == 0 || peer.ID == 0 {
		return errors.New("media reference of no message")
	}
	ids := []tg.InputMessageClass{&tg.InputMessageID{ID: int(m.Key.MessageID)}}
	var res tg.MessagesMessagesClass
	var e error
	if peer.Kind == "channel" {
		res, e = api.ChannelsGetMessages(ctx, &tg.ChannelsGetMessagesRequest{Channel: &tg.InputChannel{ChannelID: peer.ID, AccessHash: peer.Hash}, ID: ids})
	} else {
		res, e = api.MessagesGetMessages(ctx, ids)
	}
	if e != nil {
		return e
	}
	mod, ok := res.AsModified()
	if !ok {
		return fmt.Errorf("message unavailable")
	}
	_, e = s.ingest(ctx, mod.GetMessages(), false, start)
	return ifRoom(e)
}

// CustomEmoji is the document of custom emoji id: kept, or asked of
// Telegram with the others asked for meanwhile (custom_emoji.go).
func (s *Store) CustomEmoji(ctx context.Context, id int64) (model.Message, error) {
	c := s.history
	c.mu.Lock()
	api, cache := c.api, c.cache
	c.mu.Unlock()
	var m model.Message
	if cache == nil {
		return m, errors.New("emoji: connection not ready")
	}
	if ok, e := cache.Get(ctx, emojiKey(id), &m); e != nil || ok && (api == nil || m.Media != nil && m.Media.PremiumKnown) {
		return m, e
	}
	if api == nil {
		return m, errors.New("emoji unavailable offline")
	}
	return s.askEmoji(ctx, id)
}

// cappedFile is a bounded random-access destination for parallel DC downloads.
type cappedFile struct {
	progress func(int64)
	received int64
	mu       sync.Mutex
	data     []byte
}

func (b *cappedFile) WriteAt(p []byte, off int64) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if off < 0 || off > MaxMediaBytes || int64(len(p)) > MaxMediaBytes-off {
		return 0, model.ErrMediaTooLarge
	}
	end := int(off) + len(p)
	if end > len(b.data) {
		b.data = append(b.data, make([]byte, end-len(b.data))...)
	}
	copy(b.data[int(off):end], p)
	b.received += int64(len(p))
	if b.progress != nil {
		b.progress(b.received)
	}
	return len(p), nil
}

// ChatPhotos pages the chat's photos and videos; the local cache remains available offline.
// A page of the cache tells no total, and has more photos when it is full.
func (s *Store) ChatPhotos(ctx context.Context, chat int64, anchor model.MessageID, dir, limit int) (model.GalleryPage, error) {
	return s.gallery(ctx, model.SharedPhotoVideos, (*historycache.Cache).Photos, chat, anchor, dir, limit)
}

// ChatGIFs pages the chat's GIFs, as ChatPhotos its photos and videos.
func (s *Store) ChatGIFs(ctx context.Context, chat int64, anchor model.MessageID, dir, limit int) (model.GalleryPage, error) {
	return s.gallery(ctx, model.SharedGIFs, (*historycache.Cache).GIFs, chat, anchor, dir, limit)
}

// ChatRounds filters the voice section on the server, in either direction.
func (s *Store) ChatRounds(ctx context.Context, chat int64, anchor model.MessageID, dir, limit int) (model.GalleryPage, error) {
	return s.gallery(ctx, model.SharedRounds, (*historycache.Cache).Rounds, chat, anchor, dir, limit)
}

// gallery pages the chat's media of kind from Telegram, and from the cache
// with cached when Telegram cannot be asked.
func (s *Store) gallery(ctx context.Context, kind model.SharedKind, cached func(*historycache.Cache, context.Context, int64, int, int, int) ([]model.Message, error), chat int64, anchor model.MessageID, dir, limit int) (model.GalleryPage, error) {
	page, err := s.searchMedia(ctx, chat, kind, anchor, dir, limit)
	// A full page may consist entirely of deleted or unsupported items.
	// Advance by the raw cursor before handing control back to the strip.
	for kind == model.SharedRounds && err == nil && page.More && len(page.Messages) == 0 {
		page, err = s.searchMedia(ctx, chat, kind, page.Next, dir, limit)
	}
	if err == nil {
		sort.Slice(page.Messages, func(i, j int) bool { return page.Messages[i].Key.MessageID < page.Messages[j].Key.MessageID })
		return model.GalleryPage{Messages: page.Messages, Total: page.Total, More: page.More}, nil
	}
	if cache := s.Cache(); cache != nil {
		found, err := cached(cache, ctx, chat, int(anchor), dir, limit)
		return model.GalleryPage{Messages: found, More: len(found) >= limit}, err
	}
	return model.GalleryPage{}, err
}
