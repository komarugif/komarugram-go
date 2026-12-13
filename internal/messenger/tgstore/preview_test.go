// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"slices"
	"testing"
	"time"

	"github.com/gotd/td/telegram/thumbnail"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
)

func TestSpoilerLoginCode(t *testing.T) {
	for _, c := range []struct {
		text     string
		entities []model.Entity
		min      int
		want     []model.Entity
	}{
		{"Login code: 52107. Do not give it", nil, 5, []model.Entity{{Kind: "spoiler", Offset: 12, Length: 5}}},
		{"Код для входа в Telegram: 52107", nil, 5, []model.Entity{{Kind: "spoiler", Offset: 26, Length: 5}}},
		{"Your code is 123-456", nil, 4, []model.Entity{{Kind: "spoiler", Offset: 13, Length: 7}}},
		// In a word, too short, or under an entity that goes on into it.
		{"Order A52107 shipped", nil, 5, nil},
		{"Code 1234", nil, 5, nil},
		{"Code 52107", []model.Entity{{Kind: "italic", Offset: 3, Length: 4}}, 5, []model.Entity{{Kind: "italic", Offset: 3, Length: 4}}},
		// An entity before it stays first.
		{"Code 52107", []model.Entity{{Kind: "italic", Offset: 0, Length: 4}}, 5, []model.Entity{{Kind: "italic", Offset: 0, Length: 4}, {Kind: "spoiler", Offset: 5, Length: 5}}},
	} {
		if got := spoilerLoginCode(c.text, c.entities, c.min); !slices.Equal(got, c.want) {
			t.Errorf("%q: %+v, want %+v", c.text, got, c.want)
		}
	}
}

// Telegram's codes are hidden in its chat, and only there.
func TestLoginCodeHiddenInServiceChat(t *testing.T) {
	m := model.Message{Key: model.MessageKey{ChatID: serviceNotifications, MessageID: 1}, Text: "Login code: 52107"}
	if p := messagePreview(m, false); len(p.Entities) != 1 || p.Entities[0].Kind != "spoiler" {
		t.Fatalf("service chat: %+v", p.Entities)
	}
	m.Key.ChatID = 5
	if p := messagePreview(m, false); len(p.Entities) != 0 {
		t.Fatalf("other chat: %+v", p.Entities)
	}
}

func photoMessage(id model.MessageID, group int64, text string) model.Message {
	media := &model.MessageMedia{ID: "photo/1/y", Width: 1280, Height: 960, Preview: []byte{1},
		Variants: []model.MessageMedia{{ID: "photo/1/s", Width: 90, Height: 68}, {ID: "photo/1/m", Width: 320, Height: 240}}}
	return model.Message{Key: model.MessageKey{ChatID: 5, MessageID: id}, Kind: model.MessagePhoto, Media: media, GroupedID: group, Text: text, Date: time.Unix(1000, 0)}
}

// A thumbnail downloads the smallest size that covers the list's square,
// its blurred picture drawn until then; media under a spoiler is not
// downloaded.
func TestPreviewThumb(t *testing.T) {
	m := photoMessage(1, 0, "")
	th, ok := previewThumb(m)
	if !ok || th.ID != "photo/1/s" || th.Blurred == nil || th.Spoiler || th.Message != 1 {
		t.Fatalf("photo: %+v", th)
	}
	m.MediaSpoiler = true
	if th, _ = previewThumb(m); !th.Spoiler || th.Blurred == nil {
		t.Fatalf("spoiler: %+v", th)
	}
	round := model.Message{Kind: model.MessageRound, Media: &model.MessageMedia{ID: "document/2", Thumbnail: &model.MessageMedia{ID: "document/2/thumb/m", Width: 320, Height: 320}}}
	if th, _ = previewThumb(round); th.ID != "document/2/thumb/m" || !th.Video || !th.Round {
		t.Fatalf("round: %+v", th)
	}
	// A GIF of which Telegram sent only the inline picture, as of one in a
	// channel that the list drew under a spoiler it did not have: drawn
	// as it is, with nothing to download.
	inline := model.Message{Kind: model.MessageGIF, Media: &model.MessageMedia{ID: "document/3", Thumbnail: &model.MessageMedia{ID: "document/3/thumb/inline", Preview: []byte{2}}}}
	if th, ok := previewThumb(inline); !ok || th.Spoiler || th.ID != "" || th.Blurred == nil {
		t.Fatalf("inline: %+v", th)
	}
	inline.MediaSpoiler = true
	if th, _ = previewThumb(inline); !th.Spoiler || th.Blurred == nil {
		t.Fatalf("inline under a spoiler: %+v", th)
	}
	for _, m := range []model.Message{
		{Kind: model.MessageSticker, Media: &model.MessageMedia{ID: "document/4"}},
		{Kind: model.MessageMusic, Media: &model.MessageMedia{ID: "document/5"}},
		{Kind: model.MessageFile, Media: &model.MessageMedia{ID: "document/6"}},
	} {
		if _, ok := previewThumb(m); ok {
			t.Fatalf("%v has a thumbnail", m.Kind)
		}
	}
}

// The messages of an album, as they come, join one preview: counted, with
// the first three thumbnails and the caption one of them has.
func TestUpdatePreviewJoinsAlbum(t *testing.T) {
	chat := model.Chat{ID: 5, Kind: model.KindUser}
	updatePreview(&chat, photoMessage(1, 77, "Caption"))
	for id := model.MessageID(2); id <= 4; id++ {
		updatePreview(&chat, photoMessage(id, 77, ""))
	}
	p := chat.Last
	if p.Album == nil || p.Album.Photos != 4 || p.Album.Captions != 1 || p.Album.Last != 4 || p.ID != 4 || len(p.Thumbs) != 3 || p.Text != "Caption" {
		t.Fatalf("album %+v %+v", p, p.Album)
	}
	// The caption edited, and an edit of the older item counted already.
	updatePreview(&chat, photoMessage(1, 77, "Edited"))
	updatePreview(&chat, photoMessage(2, 77, ""))
	if p = chat.Last; p.Text != "Edited" || p.Album.Photos != 4 || p.ID != 4 {
		t.Fatalf("edited %+v %+v", p, p.Album)
	}
	// A message before it edited, not of the album, leaves it.
	older := photoMessage(0, 0, "old")
	updatePreview(&chat, older)
	if chat.Last.Text != "Edited" {
		t.Fatalf("older edit took the preview: %+v", chat.Last)
	}
	// The next message starts anew.
	updatePreview(&chat, photoMessage(5, 0, "next"))
	if p = chat.Last; p.Album != nil || p.Text != "next" || len(p.Thumbs) != 1 {
		t.Fatalf("next %+v", p)
	}
}

// A page of dialogs has the last message of an album alone: what the
// client saw of the album stays while it is the last.
func TestKeepAlbums(t *testing.T) {
	kept := model.Chat{ID: 5}
	for id := model.MessageID(1); id <= 3; id++ {
		updatePreview(&kept, photoMessage(id, 77, map[bool]string{true: "Caption"}[id == 1]))
	}
	page := model.Chat{ID: 5}
	setPreview(&page, photoMessage(3, 77, ""))
	got := keepAlbums([]model.Chat{page}, []model.Chat{kept})[0].Last
	if got.Album.Photos != 3 || len(got.Thumbs) != 3 || got.Text != "Caption" {
		t.Fatalf("kept %+v %+v", got, got.Album)
	}
	setPreview(&page, photoMessage(4, 77, ""))
	if got = keepAlbums([]model.Chat{page}, []model.Chat{kept})[0].Last; got.Album.Photos != 1 {
		t.Fatalf("newer message took the kept album: %+v", got.Album)
	}
}

// A dialog's last message, which is in no history, brings its formatting
// and thumbnail, and where the thumbnail downloads from, kept once.
func TestDialogPreviewContent(t *testing.T) {
	s := testStore(t)
	l := newList(1)
	msg := &tg.Message{ID: 7, PeerID: &tg.PeerUser{UserID: 5}, Message: "a *b*", Date: 1000,
		Entities: []tg.MessageEntityClass{&tg.MessageEntityItalic{Offset: 2, Length: 3}},
		Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 42, AccessHash: 1, FileReference: []byte{1}, DCID: 2, Sizes: []tg.PhotoSizeClass{
			&tg.PhotoSize{Type: "s", W: 90, H: 90, Size: 900}, &tg.PhotoSize{Type: "y", W: 1280, H: 1280, Size: 90000}}}}}
	var p model.Preview
	l.previewContent(&p, msg)
	if len(p.Thumbs) != 1 || p.Thumbs[0].ID != "photo/42/s" || len(p.Entities) != 1 || p.Entities[0].Kind != "italic" {
		t.Fatalf("preview %+v", p)
	}
	if ref, ok := l.refs["photo/42/s"]; !ok || ref.Thumb != "s" || ref.ID != 42 {
		t.Fatalf("refs %+v", l.refs)
	}
	ctx := context.Background()
	if err := s.keepPreviewRefs(ctx, l.refs); err != nil {
		t.Fatal(err)
	}
	var kept fileLocation
	if ok, err := s.history.cache.Get(ctx, "ref/photo/42/s", &kept); !ok || err != nil || kept.Thumb != "s" {
		t.Fatalf("cache %v %v %+v", ok, err, kept)
	}
	// The same again writes nothing: the cache's copy is changed to see.
	if err := s.history.cache.Put(ctx, "ref/photo/42/s", fileLocation{Thumb: "marked"}); err != nil {
		t.Fatal(err)
	}
	if err := s.keepPreviewRefs(ctx, l.refs); err != nil {
		t.Fatal(err)
	}
	if _, _ = s.history.cache.Get(ctx, "ref/photo/42/s", &kept); kept.Thumb != "marked" {
		t.Fatal("the same reference was written again")
	}
	// With an inline picture, drawn in its place, the thumbnail is not
	// downloaded: where from is not kept.
	inline := newList(1)
	photo := msg.Media.(*tg.MessageMediaPhoto).Photo.(*tg.Photo)
	photo.Sizes = append(photo.Sizes, &tg.PhotoStrippedSize{Type: "i", Bytes: []byte{1, 30, 40, 0xf1}})
	p = model.Preview{}
	inline.previewContent(&p, msg)
	if len(p.Thumbs) != 1 || p.Thumbs[0].Blurred == nil || len(inline.refs) != 0 {
		t.Fatalf("with an inline picture: %+v, refs %+v", p.Thumbs, inline.refs)
	}
}

// A blurred picture is kept as Telegram sent it, stripped of the header
// its expanding added; a cached size, a JPEG of its own, as it is, unless
// it is large.
func TestStripThumb(t *testing.T) {
	stripped := []byte{1, 30, 40, 0xf1, 0xf2, 0xf3}
	jpeg, err := thumbnail.Expand(stripped)
	if err != nil {
		t.Fatal(err)
	}
	if got := stripThumb(jpeg); !bytes.Equal(got, stripped) {
		t.Fatalf("stripped % x, want % x", got, stripped)
	}
	m := photoMessage(1, 0, "")
	m.Media.Preview = jpeg
	if th, _ := previewThumb(m); !bytes.Equal(th.Blurred, stripped) {
		t.Fatalf("kept % x", th.Blurred)
	}
	cached := append([]byte{0xff, 0xd8}, bytes.Repeat([]byte{7}, 700)...)
	if got := stripThumb(cached); !bytes.Equal(got, cached) {
		t.Fatal("a cached size changed")
	}
	if got := stripThumb(make([]byte, previewBlurredMost+1)); got != nil {
		t.Fatal("a large picture kept")
	}
}

// A sticker's preview has the emoji it stands for, which the list shows
// before the word, as Telegram Desktop's does.
func TestStickerPreviewEmoji(t *testing.T) {
	doc := &tg.Document{ID: 7, AccessHash: 1, MimeType: "image/webp", Attributes: []tg.DocumentAttributeClass{
		&tg.DocumentAttributeSticker{Alt: "😀", Stickerset: &tg.InputStickerSetEmpty{}}, &tg.DocumentAttributeImageSize{W: 512, H: 512}}}
	m, _ := convertMessage("", &tg.Message{ID: 1, PeerID: &tg.PeerUser{UserID: 5}, Date: 10, Media: &tg.MessageMediaDocument{Document: doc}}, nil)
	if m.Kind != model.MessageSticker || m.Media.Emoji != "😀" {
		t.Fatalf("sticker %v %+v", m.Kind, m.Media)
	}
	if p := messagePreview(m, false); p.Media != "preview.sticker" || p.Emoji != "😀" {
		t.Fatalf("previewed %+v", p)
	}
}

// A forwarded story is named a story in the chat list, as the history's
// previews name it, not an attachment; one deleted, or of a kind not shown,
// an expired story.
func TestPreviewOfStory(t *testing.T) {
	video := &tg.MessageMediaDocument{Document: &tg.Document{ID: 1, MimeType: "video/mp4", Attributes: []tg.DocumentAttributeClass{&tg.DocumentAttributeVideo{W: 720, H: 1280}}}}
	for _, c := range []struct {
		name  string
		story tg.StoryItemClass
		want  string
	}{
		{"photo", &tg.StoryItem{ID: 1, Media: &tg.MessageMediaPhoto{Photo: &tg.Photo{ID: 1}}}, "preview.story"},
		{"video", &tg.StoryItem{ID: 2, Media: video}, "preview.story"},
		{"left out", &tg.StoryItemSkipped{ID: 3}, "preview.story"},
		{"not told", nil, "preview.story"},
		{"deleted", &tg.StoryItemDeleted{ID: 4}, "preview.story_expired"},
		{"of another kind", &tg.StoryItem{ID: 5, Media: &tg.MessageMediaGeo{}}, "preview.story_expired"},
	} {
		m := &tg.Message{Media: &tg.MessageMediaStory{Peer: &tg.PeerUser{UserID: 7}, ID: 1, Story: c.story}}
		if p, _ := preview(m); p.Media != c.want {
			t.Errorf("%s: %q, want %q", c.name, p.Media, c.want)
		}
	}
}

// A forwarded story's photo is its thumbnail in the chat list, as Telegram
// for Android draws it, downloaded by the story; a mention of the account
// in a story, and a story deleted, have none.
func TestDialogPreviewOfStoryHasThumb(t *testing.T) {
	photo := &tg.Photo{ID: 43, AccessHash: 1, FileReference: []byte{1}, DCID: 2, Sizes: []tg.PhotoSizeClass{
		&tg.PhotoSize{Type: "s", W: 90, H: 90, Size: 900}, &tg.PhotoSize{Type: "y", W: 720, H: 1280, Size: 90000}}}
	story := func(item tg.StoryItemClass, mention bool) *tg.Message {
		return &tg.Message{ID: 8, PeerID: &tg.PeerUser{UserID: 5}, Date: 1000,
			Media: &tg.MessageMediaStory{Peer: &tg.PeerUser{UserID: 9}, ID: 3, Story: item, ViaMention: mention}}
	}
	l := newList(1)
	var p model.Preview
	l.previewContent(&p, story(&tg.StoryItem{ID: 3, Media: &tg.MessageMediaPhoto{Photo: photo}}, false))
	if len(p.Thumbs) != 1 || p.Thumbs[0].ID != "photo/43/s" {
		t.Fatalf("preview %+v", p)
	}
	if ref, ok := l.refs["photo/43/s"]; !ok || ref.Story != 3 || ref.StoryPeer != peerID(&tg.PeerUser{UserID: 9}) {
		t.Fatalf("refs %+v", l.refs)
	}
	for name, msg := range map[string]*tg.Message{
		"a mention": story(&tg.StoryItem{ID: 3, Media: &tg.MessageMediaPhoto{Photo: photo}}, true),
		"deleted":   story(&tg.StoryItemDeleted{ID: 3}, false),
	} {
		var p model.Preview
		newList(1).previewContent(&p, msg)
		if len(p.Thumbs) != 0 {
			t.Errorf("%s has the thumbnail %+v", name, p.Thumbs)
		}
	}
}
