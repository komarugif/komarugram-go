// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image/png"
	"os"
	"sync/atomic"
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

// lostPictures has the photo opened before its time was out, and nothing else
// of what the timers have ended.
type lostPictures struct {
	*menuStore
	asked atomic.Int64
}

func (s *lostPictures) Media(ctx context.Context, m model.Message) ([]byte, error) {
	if m.Media.ID == "photo/9/x" {
		var b bytes.Buffer
		err := png.Encode(&b, gradientImage(320, 180, 1))
		return b.Bytes(), err
	}
	if model.IsAutomatic(ctx) {
		return nil, model.ErrNotAutomatic
	}
	s.asked.Add(1)
	return nil, errors.New("FILE_REFERENCE_EXPIRED")
}

// An attachment kept after its time is out shows what there is of it: the
// photo opened, not a size of it that never came, and a video whose poster is
// lost its preview. Nothing is asked for again, and no failure told.
func TestExpiredMediaTile(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		store := &lostPictures{}
		h := newMenuHarnessOn(t, func(_ *menuStore, messages []model.Message) {
			for i, kind := range []model.MessageKind{model.MessagePhoto, model.MessageVideo, model.MessageRound} {
				m := &messages[len(messages)-1-i]
				m.Text, m.Kind, m.MediaTTL, m.Deleted = "", kind, 10, true
				m.Media = &model.MessageMedia{ID: "photo/9/x", MIMEType: "image/jpeg", Width: 320, Height: 180, Size: 10,
					Variants: []model.MessageMedia{{ID: "photo/9/m", Width: 319, Height: 179}}}
				if kind != model.MessagePhoto {
					m.Media = &model.MessageMedia{ID: fmt.Sprintf("document/%d", kind), MIMEType: "video/mp4", Width: 320, Height: 180, Size: 10, Duration: time.Second,
						Thumbnail: &model.MessageMedia{ID: fmt.Sprintf("document/%d/thumb", kind), Width: 320, Height: 180}}
				}
			}
		}, func(s *menuStore) model.ConversationStore { store.menuStore = s; return store })
		h.kind = model.KindUser
		h.settle(t)
		waitFor(t, "the photo", func() { h.settle(t) }, func() bool { n, _ := h.page.media.Stats(); return n > 0 })
		for range 10 {
			time.Sleep(20 * time.Millisecond)
			h.settle(t)
		}
		if n := store.asked.Load(); n != 0 || h.page.toast.Text() != "" {
			t.Fatalf("asked %d times, told %q", n, h.page.toast.Text())
		}
	})
}
