// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"os"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/pointer"

	"komarugram/internal/messenger/model"
)

type cloudViewerStore struct {
	model.ConversationStore
	opened, closed int
	until          time.Time
}

func (s *cloudViewerStore) OpenTimedMedia(m model.Message) (time.Time, bool) {
	s.opened++
	return s.until, true
}
func (s *cloudViewerStore) CloseTimedMedia(model.MessageKey) { s.closed++ }
func (s *cloudViewerStore) MediaDeadline(model.MessageKey) (time.Time, bool) {
	return s.until, s.opened > s.closed
}

func TestCloudMediaViewer(t *testing.T) {
	h := newViewerHarness(t)
	v := h.viewer
	s := &cloudViewerStore{ConversationStore: h.store}
	v.source = s
	v.popout = func(int64, model.Message, mediaList) { t.Fatal("detached a timed view") }
	m := &h.store.photos[1]
	m.MediaTTL, m.MediaSpoiler, m.NoForwards = 10, true, true
	if items := mergeMedia(galleryPhotos, nil, h.store.photos[:3]); len(items) != 2 {
		t.Fatal("timed photo in the regular gallery")
	}
	h.store.hold = make(chan struct{})
	v.Open(1, *m, h.store.photos)
	h.until("download started", func() bool { return len(h.store.read()) > 0 })
	if h.count() != 1 || s.opened != 0 || len(v.barActions(*m, english())) != 0 {
		t.Fatal("loading consumed a view or exposed gallery actions")
	}
	s.until = h.now.Add(10 * time.Second)
	close(h.store.hold)
	h.until("first decoded frame", func() bool { return s.opened == 1 })
	h.frame()
	if !v.open || s.opened != 1 || s.closed != 0 {
		t.Fatal("view did not stay open")
	}
	h.now = s.until
	h.frame()
	if v.open || s.closed != 1 {
		t.Fatal("expired viewer stayed open")
	}
	m.MediaTTL = model.ViewOnce
	s.until = time.Time{}
	v.Open(1, *m, nil)
	h.until("single view", func() bool { return s.opened == 2 })
	h.now = h.now.Add(time.Hour)
	h.frame()
	if !v.open {
		t.Fatal("View Once ended before close")
	}
	v.Close()
	v.Close()
	if s.closed != 2 {
		t.Fatal("view was not consumed exactly once")
	}
}

func TestCloudMediaTile(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newMenuHarness(t, func(_ *menuStore, messages []model.Message) {
			for i, ttl := range []int{10, model.ViewOnce} {
				m := &messages[i+1]
				m.Text, m.Kind, m.MediaSpoiler, m.MediaTTL = "", model.MessagePhoto, true, ttl
				m.Media = &model.MessageMedia{ID: "photo/timed", MIMEType: "image/jpeg", Width: 320, Height: 180}
			}
		})
		h.kind = model.KindUser
		h.fx = new(effects)
		h.settle(t)
		opened := 0
		h.page.openPhoto = func(m model.Message) {
			if m.MediaTTL == 10 {
				opened++
			}
		}
		if dir := os.Getenv("EFFECTS_PNG_DIR"); dir != "" {
			shots := newEffectsShots(t, h, dir)
			shots.save("cloud-timed-media", shots.take())
		}
		box := h.rowBox(2)
		h.press(pointer.ButtonPrimary, f32.Pt(float32(box.Min.X+box.Dx()/3), float32(box.Min.Y+box.Dy()/3)))
		if opened != 1 || h.page.rows[2].mediaRevealed {
			t.Fatal("timed photo was revealed inline or failed to open directly")
		}
	})
}
