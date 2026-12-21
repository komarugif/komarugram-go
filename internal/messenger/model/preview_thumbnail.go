// SPDX-License-Identifier: Unlicense OR MIT

package model

import "strings"

// previewThumbPx is the side, in pixels, the smallest size of a photo a
// preview's thumbnail downloads covers: the list's square at three pixels
// to a dp.
const previewThumbPx = 48

// PreviewThumbnail is the small picture of what m carries, as Telegram
// Desktop's list draws before the text: of a photo, a video, a GIF, a
// video message, a file with a thumbnail, a link's photo or video; and of
// a forwarded story's photo or video, as Telegram for Android's list draws
// it, where Telegram Desktop's has none.
func (m Message) PreviewThumbnail() (PreviewThumb, bool) {
	if s := m.StoryOf; s != nil && (s.Mention || s.Expired) {
		// A mention is a line of the history; an expired story has
		// nothing to show.
		return PreviewThumb{}, false
	}
	t := PreviewThumb{Message: m.Key.MessageID, Spoiler: m.MediaSpoiler}
	var media *MessageMedia
	switch m.Kind {
	case MessagePhoto:
		if m.Media != nil {
			media = m.Media.Variant(previewThumbPx, previewThumbPx)
			t.Blurred = m.Media.Preview
		}
	case MessageVideo, MessageRound, MessageGIF, MessageFile:
		if m.Media != nil {
			media = m.Media.Thumbnail
		}
		t.Video, t.Round = m.Kind == MessageVideo || m.Kind == MessageRound, m.Kind == MessageRound
	case MessageText:
		if p := m.WebPage; p != nil && (p.Type == "photo" || p.Type == "video" || p.Type == "document" || p.Video != nil) {
			switch {
			case p.Video != nil:
				media, t.Video = p.Video.Thumbnail, p.VideoKind == MessageVideo
			case p.Photo != nil:
				media, t.Blurred = p.Photo.Variant(previewThumbPx, previewThumbPx), p.Photo.Preview
			}
		}
	}
	if media == nil {
		return PreviewThumb{}, false
	}
	if t.Blurred == nil {
		t.Blurred = media.Preview
	}
	if strings.HasSuffix(media.ID, "/inline") {
		// Only its inline picture came: there is nothing to download, and
		// the picture is drawn as Telegram Desktop's list draws it, under
		// a spoiler only when the message puts its media under one.
		if t.Blurred == nil {
			return PreviewThumb{}, false
		}
		return t, true
	}
	t.ID = media.ID
	return t, true
}
