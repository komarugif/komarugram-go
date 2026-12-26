// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/png"
	"sync/atomic"
	"testing"
	"time"

	"gio-mw/defaults/schemes"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// clearingStore is a store whose cache is cleared: downloads counts what is
// asked of Telegram, and cached is what the disk holds, nil for nothing.
type clearingStore struct {
	*mockstore.Store
	activity  model.MediaActivity
	downloads atomic.Int32
	picture   []byte
	cached    atomic.Bool
}

func newClearingStore(t *testing.T) *clearingStore {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, 8, 8))); err != nil {
		t.Fatal(err)
	}
	return &clearingStore{Store: mockstore.New(time.Now(), 0), picture: b.Bytes()}
}

func (s *clearingStore) MediaActivity() *model.MediaActivity { return &s.activity }

// Avatar has the blurred preview that comes with a chat.
func (s *clearingStore) Avatar(int64) (model.Message, bool) {
	return model.Message{Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "avatar/1/2", MIMEType: "image/png", Preview: s.picture}}, true
}

func (s *clearingStore) Media(context.Context, model.Message) ([]byte, error) {
	s.downloads.Add(1)
	return s.picture, nil
}

func (s *clearingStore) CachedMedia(context.Context, model.Message) ([]byte, error) {
	if !s.cached.Load() {
		return nil, errors.New("not cached")
	}
	return s.picture, nil
}

// A photo cleared from the cache while its tile is shown is not downloaded
// again by itself, and a click on the tile's mark brings it back there
// rather than open the viewer over a tile left empty.
func TestClickLoadsClearedPhoto(t *testing.T) {
	store := newClearingStore(t)
	p := newChatPage(store, func() {})
	t.Cleanup(p.Close)
	p.images = &imageOps{}
	opened := 0
	p.openPhoto = func(model.Message) { opened++ }
	m := model.Message{Key: model.MessageKey{ChatID: 2, MessageID: 5}, Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "photo/5/x", MIMEType: "image/png", Width: 100, Height: 100}}
	r := &messageRow{}
	var router input.Router
	frame := func() {
		settleBubble()
		gtx := layout.Context{Ops: new(op.Ops), Source: router.Source(), Now: time.Now(), Constraints: layout.Constraints{Max: image.Pt(300, 300)}, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, schemes.SchemeBaselineLight()))
		p.images.BeginFrame()
		p.media.BeginFrame()
		p.mediaLayout(gtx, r, m, localization.For("en"), false)
		p.media.EndFrame()
		p.images.EndFrame()
		router.Frame(gtx.Ops)
	}
	click := func() {
		for _, k := range []pointer.Kind{pointer.Press, pointer.Release} {
			router.Queue(pointer.Event{Kind: k, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: f32.Pt(22, 22)})
			frame()
		}
	}
	shown := func() bool { return p.media.Status(m, false).Frame != nil }
	waitFor(t, "the photo", frame, shown)
	// It may have come after the frame was drawn: the click is for one with it.
	frame()
	click()
	if opened != 1 {
		t.Fatal("a click on the photo did not open it")
	}
	if err := store.activity.Clear([]string{"photo/5"}, func([]string) error { return nil }); err != nil {
		t.Fatal(err)
	}
	for range 5 {
		frame()
	}
	if st := p.media.Status(m, false); !st.Cancelled || store.downloads.Load() != 1 {
		t.Fatalf("downloaded again by itself: %d, %+v", store.downloads.Load(), st)
	}
	click()
	waitFor(t, "the photo again", frame, shown)
	if opened != 1 || store.downloads.Load() != 2 {
		t.Fatalf("the click opened %d, downloaded %d", opened, store.downloads.Load())
	}
}

// Storage Usage shows the photos the cache holds, not only those the chat
// list has loaded, and downloads none; once the page is left, one that came
// to the cache since is found.
func TestUsageAvatarsFromCache(t *testing.T) {
	store := newClearingStore(t)
	var _ cachedSource = store
	s := newCachedAvatars(store, func() {})
	t.Cleanup(s.media.Close)
	frame := func() {
		s.media.BeginFrame()
		s.photo(1, false)
		s.media.EndFrame()
	}
	msg, _ := store.Avatar(1)
	waitFor(t, "the missing photo to be given up", frame, func() bool { return s.media.Status(msg, false).Err != nil })
	if s.photo(1, false) != nil {
		t.Fatal("a photo that is not coming shows blurred, not as letters")
	}
	store.cached.Store(true)
	s.media.Clear()
	waitFor(t, "the photo from the cache", frame, func() bool { return s.photo(1, false) != nil })
	if n := store.downloads.Load(); n != 0 {
		t.Fatalf("listing the chats downloaded %d photos", n)
	}
}
