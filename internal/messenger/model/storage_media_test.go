// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"slices"
	"testing"
)

// Every size, thumbnail and rendition of a photo or a document is of its
// object; a key of no known form is its own.
func TestMediaObject(t *testing.T) {
	for key, want := range map[string]string{
		"photo/5/x":           "photo/5",
		"photo/5/":            "photo/5",
		"photo/5/video/u":     "photo/5",
		"document/7":          "document/7",
		"document/7/thumb":    "document/7",
		"document/7/first":    "document/7",
		"document/-7/thumb":   "document/-7",
		"emoji/9@64":          "emoji/9",
		"avatar/1/2":          "avatar/1/2",
		"avatar/-100/2/video": "avatar/-100/2",
		"lookup/name":         "lookup/name",
		"thumb":               "thumb",
		"outbox/3/1":          "outbox/3",
		"photo/":              "photo/",
	} {
		if got := MediaObject(key); got != want {
			t.Errorf("MediaObject(%q) = %q, want %q", key, got, want)
		}
	}
}

// A message's media are visited with their kinds, a story's as a story,
// a link preview's and an instant view's apart from the message's own.
func TestEachMedia(t *testing.T) {
	m := Message{Kind: MessageRound, Media: &MessageMedia{ID: "document/1", Thumbnail: &MessageMedia{ID: "document/1/thumb"}},
		WebPage: &WebPreview{Photo: &MessageMedia{ID: "photo/2/", Variants: []MessageMedia{{ID: "photo/2/s"}}}},
		Rich:    &RichPage{Blocks: []RichBlock{{Blocks: []RichBlock{{Media: []RichMedia{{Kind: MessageMusic, Media: &MessageMedia{ID: "document/3"}}}}}}}}}
	type visit struct {
		key  string
		kind MediaKind
	}
	var got []visit
	m.EachMedia(func(key string, kind MediaKind) { got = append(got, visit{key, kind}) })
	want := []visit{{"document/1", MediaRound}, {"document/1/thumb", MediaRound}, {"photo/2/", MediaWebPreview}, {"photo/2/s", MediaWebPreview}, {"document/3", MediaMusic}}
	if !slices.Equal(got, want) {
		t.Fatalf("visited %v, want %v", got, want)
	}
	if MediaRound.Category() != StorageVoice || MediaGIF.Category() != StorageGIFs || MediaEmoji.Category() != StorageStickers {
		t.Fatal("categories are not those agreed")
	}
	story := Message{Kind: MessageVideo, StoryOf: &StoryRef{}, Media: &MessageMedia{ID: "document/4"}}
	story.EachMedia(func(_ string, kind MediaKind) {
		if kind != MediaStory {
			t.Fatalf("a story's medium is %v", kind)
		}
	})
}
