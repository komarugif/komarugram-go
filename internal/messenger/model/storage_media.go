// SPDX-License-Identifier: Unlicense OR MIT

package model

import "strings"

// MediaKind is what a cached medium is, finer than the categories the
// storage section groups media in (docs/DATA_AND_STORAGE.md). It is kept
// in the cache beside the medium: the values never change.
type MediaKind uint8

const (
	MediaUnknown MediaKind = iota
	MediaPhoto
	MediaVideo
	// MediaRound is a video message, the round one.
	MediaRound
	MediaVoice
	MediaMusic
	MediaFile
	MediaGIF
	MediaSticker
	// MediaEmoji is a custom emoji.
	MediaEmoji
	// MediaAvatar is a profile photo of a user, a chat or a channel.
	MediaAvatar
	MediaStory
	// MediaWebPreview is the photo or video of a link's preview.
	MediaWebPreview
	// MediaOther is anything else: a gift's pattern, an instant view's
	// picture.
	MediaOther
)

// StorageCategory is a part of the storage section's chart: Telegram for
// Android's, GIFs apart as in Telegram Desktop, and video messages beside
// voice messages.
type StorageCategory uint8

const (
	StoragePhotos StorageCategory = iota
	StorageVideos
	StorageGIFs
	StorageFiles
	StorageMusic
	// StorageVoice is voice and video messages.
	StorageVoice
	StorageStories
	StorageStickers
	StorageProfilePhotos
	// StorageMisc is all else, and what is cached without it being known
	// what it is.
	StorageMisc
)

// Category is the part of the chart a medium of kind k counts in.
func (k MediaKind) Category() StorageCategory {
	switch k {
	case MediaPhoto:
		return StoragePhotos
	case MediaVideo:
		return StorageVideos
	case MediaGIF:
		return StorageGIFs
	case MediaFile:
		return StorageFiles
	case MediaMusic:
		return StorageMusic
	case MediaVoice, MediaRound:
		return StorageVoice
	case MediaStory:
		return StorageStories
	case MediaSticker, MediaEmoji:
		return StorageStickers
	case MediaAvatar:
		return StorageProfilePhotos
	}
	return StorageMisc
}

// KindOfMessage is the kind of the medium of a message of kind k.
func KindOfMessage(k MessageKind) MediaKind {
	switch k {
	case MessagePhoto:
		return MediaPhoto
	case MessageVideo:
		return MediaVideo
	case MessageRound:
		return MediaRound
	case MessageVoice:
		return MediaVoice
	case MessageMusic:
		return MediaMusic
	case MessageFile:
		return MediaFile
	case MessageGIF:
		return MediaGIF
	case MessageSticker:
		return MediaSticker
	}
	return MediaUnknown
}

// KindOfKey is what a medium is, told by its key alone: avatars and custom
// emoji have keys of their own; anything else is unknown.
func KindOfKey(key string) MediaKind {
	switch {
	case strings.HasPrefix(key, "avatar/"):
		return MediaAvatar
	case strings.HasPrefix(key, "emoji/"):
		return MediaEmoji
	}
	return MediaUnknown
}

// KindOf is what the medium of key is, told by the message it is drawn with to
// be of kind k: a document's own picture, the poster of a video, is asked for
// as a photo, and says nothing of what the document is. Telegram's photos are
// objects of their own.
func KindOf(key string, k MediaKind) MediaKind {
	if k == MediaPhoto && strings.HasPrefix(key, "document/") {
		return MediaUnknown
	}
	return k
}

// MediaObject is the object a medium's key belongs to: the photo or the
// document of Telegram, whose sizes, thumbnails and renditions all have
// keys of their own. "photo/5/x" and "photo/5/" are of "photo/5",
// "document/7/thumb" of "document/7", "emoji/9@64" of "emoji/9",
// "avatar/1/2/video" of "avatar/1/2". A key of no known form is its own
// object.
func MediaObject(key string) string {
	head, rest, ok := strings.Cut(key, "/")
	id := leadingID(rest)
	if !ok || id == "" {
		return key
	}
	object := head + "/" + id
	if head == "avatar" {
		if r, ok := strings.CutPrefix(rest[len(id):], "/"); ok {
			if photo := leadingID(r); photo != "" {
				object += "/" + photo
			}
		}
	}
	return object
}

// leadingID is the number s starts with, "" when it starts with none.
func leadingID(s string) string {
	n := 0
	if n < len(s) && s[n] == '-' {
		n++
	}
	digits := n
	for n < len(s) && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	if n == digits {
		return ""
	}
	return s[:n]
}

// EachMedia calls visit with the key and kind of every medium m carries:
// its own, with its sizes, thumbnail and motion, a link's preview, a
// gift's, an instant view's. A key may come more than once.
func (m *Message) EachMedia(visit func(key string, kind MediaKind)) {
	var each func(media *MessageMedia, kind MediaKind)
	each = func(media *MessageMedia, kind MediaKind) {
		if media == nil {
			return
		}
		if media.ID != "" {
			visit(media.ID, kind)
		}
		for i := range media.Variants {
			each(&media.Variants[i], kind)
		}
		each(media.Thumbnail, kind)
		each(media.LocalPreview, kind)
		each(media.Motion, kind)
	}
	kind := KindOfMessage(m.Kind)
	if m.Story != nil || m.StoryOf != nil {
		kind = MediaStory
	}
	if kind == MediaUnknown && m.Media != nil {
		kind = MediaOther
	}
	each(m.Media, kind)
	if w := m.WebPage; w != nil {
		each(w.Photo, MediaWebPreview)
		each(w.Video, MediaWebPreview)
	}
	if g := m.Gift; g != nil {
		each(g.Pattern, MediaOther)
		each(g.Sticker, MediaSticker)
	}
	if m.Rich != nil {
		var blocks func([]RichBlock)
		blocks = func(bs []RichBlock) {
			for i := range bs {
				for _, rm := range bs[i].Media {
					k := KindOfMessage(rm.Kind)
					if k == MediaUnknown {
						k = MediaOther
					}
					each(rm.Media, k)
				}
				blocks(bs[i].Blocks)
				for _, item := range bs[i].Items {
					blocks(item.Blocks)
				}
			}
		}
		blocks(m.Rich.Blocks)
	}
}

// CachedKind classifies a rendition, including previews saved separately.
func (m *Message) CachedKind(key string) MediaKind { return KindOf(key, m.cachedKind(key)) }

func (m *Message) cachedKind(key string) MediaKind {
	if k := KindOfKey(key); k != MediaUnknown {
		return k
	}
	kind := MediaUnknown
	m.EachMedia(func(id string, k MediaKind) {
		if id == key && kind == MediaUnknown {
			kind = k
		}
	})
	if kind == MediaUnknown {
		kind = KindOfMessage(m.Kind)
	}
	if kind == MediaUnknown {
		kind = MediaOther
	}
	return kind
}
