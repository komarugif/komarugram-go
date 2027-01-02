// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"
	"time"

	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// A client without a window opens each kind of media in the gallery a click
// in the history would, and nothing the viewer does not show.
func TestViewerOpensAmong(t *testing.T) {
	media := &model.MessageMedia{ID: "demo/photo", MIMEType: "image/png", Width: 640, Height: 360}
	known := func(m model.Message) []model.Message {
		next := m
		next.Key.MessageID++
		return []model.Message{m, next, {Key: model.MessageKey{ChatID: 2, MessageID: 900}, Text: "words"}}
	}
	for name, c := range map[string]struct {
		m       model.Message
		shows   bool
		gallery viewerGallery
		plays   bool
	}{
		"photo":        {model.Message{Kind: model.MessagePhoto, Media: media}, true, galleryPhotos, false},
		"video":        {model.Message{Kind: model.MessageVideo, Media: media}, true, galleryPhotos, true},
		"GIF":          {model.Message{Kind: model.MessageGIF, Media: media}, true, galleryGIFs, false},
		"round":        {model.Message{Kind: model.MessageRound, Media: media}, true, galleryRounds, true},
		"story":        {model.Message{StoryOf: &model.StoryRef{}, Media: media}, true, galleryChatStories, false},
		"story gone":   {model.Message{StoryOf: &model.StoryRef{Expired: true}, Media: media}, false, 0, false},
		"no media yet": {model.Message{Kind: model.MessagePhoto}, false, 0, false},
		"file":         {model.Message{Kind: model.MessageFile, Media: media}, false, 0, false},
		"text":         {model.Message{Text: "words"}, false, 0, false},
	} {
		c.m.Key = model.MessageKey{ChatID: 2, MessageID: 700}
		if got := c.m.Viewable(); got != c.shows {
			t.Errorf("%s: shows %v", name, got)
		}
		if !c.shows {
			continue
		}
		// The bare interface has no gallery to page, which would add to the
		// items whenever it came.
		v := newMediaViewer(struct{ model.ConversationStore }{mockstore.New(time.Now(), 0)}, &imageOps{}, func() {})
		v.openAmong(2, c.m, known(c.m))
		v.mu.Lock()
		gallery, items := v.gallery, len(v.items)
		v.mu.Unlock()
		if !v.open || v.current != 700 || gallery != c.gallery || items != 2 {
			t.Errorf("%s: open %v at %d, gallery %d of %d", name, v.open, v.current, gallery, items)
		}
		if plays := v.autoplay == 700; plays != c.plays {
			t.Errorf("%s: plays %v", name, plays)
		}
		v.Destroy()
	}
}
