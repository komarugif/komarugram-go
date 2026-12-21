// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/pointer"
)

// haltedStore downloads the first part of a file, a share of its own for
// each, and then nothing until it is cancelled; its media are one picture.
type haltedStore struct {
	*menuStore
	picture []byte
}

func (s haltedStore) Media(context.Context, model.Message) ([]byte, error) {
	if s.picture == nil {
		return nil, errNoMedia
	}
	return s.picture, nil
}

func (haltedStore) Download(ctx context.Context, m model.Message, _ string, progress func(done, total int64)) (string, error) {
	progress(m.Media.Size/10*int64(m.Key.MessageID%10), m.Media.Size)
	<-ctx.Done()
	return "", ctx.Err()
}

func (haltedStore) Downloads(context.Context) ([]model.DownloadedFile, error) { return nil, nil }
func (haltedStore) DeleteDownloads(context.Context, []int64) error            { return nil }

// wideVideo makes m a video of size bytes, with nothing said of it.
func wideVideo(m *model.Message, size int64) {
	m.Kind, m.Text = model.MessageVideo, ""
	m.Media = &model.MessageMedia{ID: "document/" + string(rune('a'+m.Key.MessageID)), MIMEType: "video/mp4", Width: 480, Height: 270, Duration: 95 * time.Second, Size: size}
}

// A video on its way into the downloads shows it on its tile, which still
// opens the video; the ring in its middle, and the item of the menu that
// started it, cancel it, which tells nothing.
func TestVideoDownloadCancels(t *testing.T) {
	h := newMenuHarnessOn(t, func(_ *menuStore, messages []model.Message) { wideVideo(&messages[1], 10<<20) },
		func(s *menuStore) model.ConversationStore { return haltedStore{menuStore: s} })
	l := localization.For("en")
	opened := 0
	h.page.videoEngine = func(model.Message) string { return videoWASM }
	h.page.openVideo = func(model.Message, time.Duration) { opened++ }
	video := h.page.messages[1]
	started := func() bool { done, _, ok := h.page.downloading(video); return ok && done > 0 }
	stopped := func() bool { _, _, ok := h.page.downloading(video); return !ok }

	h.openMenu(2)
	if got := h.page.menuLabel(actionSave, l); got != l.T("menu.download") {
		t.Fatalf("the menu offers %q", got)
	}
	h.choose(actionSave)
	waitFor(t, "the video on its way", h.frame, started)
	h.frames(30)
	ring := center(semanticsOf(&h.router).node(t, l.T("menu.cancel_download")).Desc.Bounds)
	h.press(pointer.ButtonPrimary, ring.Add(f32.Pt(-60, 0)))
	h.frames(2)
	if opened != 1 || stopped() {
		t.Fatalf("beside the ring: opened %d times, cancelled %v", opened, stopped())
	}
	h.press(pointer.ButtonPrimary, ring)
	waitFor(t, "the video cancelled by its ring", h.frame, stopped)
	h.frames(30)
	if opened != 1 {
		t.Fatal("the ring opened the video")
	}
	if text := h.page.toast.Text(); text != "" {
		t.Fatalf("a cancelled video told %q", text)
	}
	h.press(pointer.ButtonPrimary, ring)
	h.frames(2)
	if opened != 2 {
		t.Fatal("the video does not open where its ring was")
	}

	h.page.saveMessage(video, saveToDownloads, l)
	waitFor(t, "the video on its way again", h.frame, started)
	h.openMenu(2)
	if got := h.page.menuLabel(actionSave, l); got != l.T("menu.cancel_download") {
		t.Fatalf("the menu offers %q while it downloads", got)
	}
	h.choose(actionSave)
	waitFor(t, "the video cancelled by its menu", h.frame, stopped)
}

// Each video of an album saved whole is on its way from the start, and
// cancelled by itself: the next one goes on.
func TestAlbumDownloadCancels(t *testing.T) {
	h := newMenuHarnessOn(t, func(_ *menuStore, messages []model.Message) {
		for i := range 2 {
			wideVideo(&messages[i], 10<<20)
			messages[i].GroupedID = 7
		}
	}, func(s *menuStore) model.ConversationStore { return haltedStore{menuStore: s} })
	album := h.page.messages[0].Attachments
	h.page.saveAlbum(album, localization.For("en"))
	for i, part := range album {
		if _, _, ok := h.page.downloading(part); !ok {
			t.Fatalf("part %d is not on its way", i)
		}
	}
	waitFor(t, "the first on its way", h.frame, func() bool { done, _, _ := h.page.downloading(album[0]); return done > 0 })
	h.page.files.cancelDownload(album[0].Key)
	waitFor(t, "the second after it", h.frame, func() bool {
		_, _, first := h.page.downloading(album[0])
		done, _, _ := h.page.downloading(album[1])
		return !first && done > 0
	})
	h.page.cancelDownloads(h.page.downloadsOf(album))
	waitFor(t, "the album cancelled", h.frame, func() bool { return len(h.page.downloadsOf(album)) == 0 })
	h.page.files.wg.Wait()
	h.frames(2)
	if text := h.page.toast.Text(); text != "" {
		t.Fatalf("a cancelled album told %q", text)
	}
}

// autoStore downloads the videos and the files it is shown into its cache, as
// far as half of them, until they are cancelled.
type autoStore struct {
	haltedStore
	cancelled map[model.MessageKey]bool
}

func (s autoStore) AutoDownload(m model.Message, _ bool) (done, total int64, ok bool) {
	if m.Kind != model.MessageVideo && m.Kind != model.MessageFile || s.cancelled[m.Key] {
		return 0, 0, false
	}
	return m.Media.Size / 2, m.Media.Size, true
}

func (s autoStore) CancelAutoDownload(m model.Message) { s.cancelled[m.Key] = true }

// MediaProgress refuses the photos nobody asked for, and is halfway through
// the GIFs.
func (s autoStore) MediaProgress(ctx context.Context, m model.Message, progress func(done, total int64)) ([]byte, error) {
	switch {
	case m.Kind == model.MessageGIF:
		progress(m.Media.Size/2, m.Media.Size)
		<-ctx.Done()
		return nil, ctx.Err()
	case model.IsAutomatic(ctx):
		return nil, model.ErrNotAutomatic
	}
	return s.Media(ctx, m)
}

// A video and a file on their way into the cache on their own show it as
// those the user downloads do, and are cancelled the same way: the video by
// its ring, which does not open it, the file by its row.
func TestAutoDownloadCancels(t *testing.T) {
	store := autoStore{cancelled: map[model.MessageKey]bool{}}
	h := newMenuHarnessOn(t, func(_ *menuStore, messages []model.Message) {
		wideVideo(&messages[1], 10<<20)
		messages[2].Kind, messages[2].Text = model.MessageFile, ""
		messages[2].Media = &model.MessageMedia{ID: "document/9", MIMEType: "application/zip", Size: 10 << 20, FileName: "build.zip"}
	}, func(s *menuStore) model.ConversationStore {
		store.haltedStore = haltedStore{menuStore: s}
		return store
	})
	opened := 0
	h.page.videoEngine = func(model.Message) string { return videoWASM }
	h.page.openVideo = func(model.Message, time.Duration) { opened++ }
	h.frames(30)
	ring := center(semanticsOf(&h.router).node(t, localization.For("en").T("menu.cancel_download")).Desc.Bounds)
	h.press(pointer.ButtonPrimary, ring)
	h.press(pointer.ButtonPrimary, h.messageAt(3))
	h.frames(2)
	for _, id := range []model.MessageID{2, 3} {
		if !store.cancelled[model.MessageKey{ChatID: 1, MessageID: id}] {
			t.Fatalf("message %d goes on", id)
		}
	}
	if opened != 0 || h.page.files != nil && len(h.page.files.active()) != 0 {
		t.Fatal("cancelled, and opened")
	}
	h.press(pointer.ButtonPrimary, ring)
	h.frames(2)
	if opened != 1 {
		t.Fatal("the video does not open where its ring was")
	}
}

// TestRenderDownloadMark saves videos on their way into the downloads, alone
// and in an album, with the pointer away and over the ring, and what comes
// into the cache on its own or waits for a click, for looking at them:
//
//	DOWNLOAD_MARK_PNG_DIR=/tmp/marks go test ./internal/messenger/ui -run RenderDownloadMark
func TestRenderDownloadMark(t *testing.T) { rendering(t, downloadMarkRender) }

func downloadMarkRender(t *testing.T) {
	dir := os.Getenv("DOWNLOAD_MARK_PNG_DIR")
	if dir == "" {
		t.Skip("set DOWNLOAD_MARK_PNG_DIR to render")
	}
	picture := image.NewNRGBA(image.Rect(0, 0, 240, 135))
	for y := range 135 {
		for x := range 240 {
			picture.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: 120, B: uint8(100 + y), A: 255})
		}
	}
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, picture); err != nil {
		t.Fatal(err)
	}
	for _, view := range []string{"download-mark", "download-mark-hover", "download-mark-auto"} {
		auto := view == "download-mark-auto"
		h := newMenuHarnessOn(t, func(_ *menuStore, messages []model.Message) {
			if auto {
				thumb := &model.MessageMedia{ID: "thumb", MIMEType: "image/png", Width: 240, Height: 135, Preview: encoded.Bytes()}
				for i := range 3 {
					wideVideo(&messages[i], 24<<20)
					messages[i].Media.Width, messages[i].Media.Height = 420, 150
					messages[i].Media.Thumbnail, messages[i].Media.Preview = thumb, encoded.Bytes()
				}
				messages[1].Kind, messages[1].Media.MIMEType, messages[1].Media.Size = model.MessagePhoto, "image/png", 180<<10
				messages[2].Kind = model.MessageGIF
				messages[3].Kind, messages[3].Text = model.MessageFile, ""
				messages[3].Media = &model.MessageMedia{ID: "document/9", MIMEType: "application/zip", Size: 24 << 20, FileName: "build.zip"}
				return
			}
			for i := range 4 {
				if i == 1 {
					continue
				}
				wideVideo(&messages[i], 48<<20)
				messages[i].Media.Thumbnail = &model.MessageMedia{ID: "thumb", MIMEType: "image/png", Width: 240, Height: 135}
				if i > 1 {
					messages[i].GroupedID = 7
				}
			}
		}, func(s *menuStore) model.ConversationStore {
			if auto {
				return autoStore{haltedStore: haltedStore{s, encoded.Bytes()}}
			}
			return haltedStore{s, encoded.Bytes()}
		})
		h.page.files = newAttachmentFiles()
		defer h.page.files.Close()
		h.animate = true
		l := localization.For("en")
		if !auto {
			h.page.saveMessage(h.page.messages[0], saveToDownloads, l)
			h.page.saveAlbum(h.page.messages[2].Attachments, l)
		}
		h.frames(40)
		if view == "download-mark-hover" {
			hoverLabel(t, &h.router, l.T("menu.cancel_download"))
			h.frames(30)
		}
		win, err := headless.NewWindow(500, 700)
		if err != nil {
			t.Fatal(err)
		}
		if err := win.Frame(h.ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rect(0, 0, 500, 700))
		if err := win.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		win.Release()
		f, err := os.Create(filepath.Join(dir, view+".png"))
		if err != nil {
			t.Fatal(err)
		}
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
		if err := f.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
