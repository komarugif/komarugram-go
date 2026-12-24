// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"os"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/testenv"
	"komarugram/pkg/audio"
	"komarugram/pkg/video"
)

// Where a video plays: the external player when chosen, or for a video
// the sandbox does not take; FFmpeg, any; the sandbox, HD MP4.
func TestVideoEngineOf(t *testing.T) {
	video := func(mime string, w, h int) model.Message {
		return model.Message{Kind: model.MessageVideo, Media: &model.MessageMedia{MIMEType: mime, Width: w, Height: h}}
	}
	for _, c := range []struct {
		name    string
		m       model.Message
		player  string
		sandbox bool
		want    string
	}{
		{"chosen external", video("video/mp4", 1280, 720), "external", false, videoExternal},
		{"FFmpeg, 4K", video("video/x-matroska", 3840, 2160), "", false, videoFFmpeg},
		{"FFmpeg chosen", video("video/mp4", 640, 360), "internal", false, videoFFmpeg},
		{"sandbox, HD", video("video/mp4", 1280, 720), "", true, videoWASM},
		{"sandbox, HD upright", video("video/mp4", 720, 1280), "", true, videoWASM},
		{"sandbox, Full HD", video("video/mp4", 1920, 1080), "", true, videoExternal},
		{"sandbox, Matroska", video("video/x-matroska", 640, 360), "", true, videoWASM},
		{"sandbox, MOV", video("video/quicktime", 640, 360), "", true, videoWASM},
		{"sandbox, 3GP", video("video/3gpp", 352, 288), "", true, videoWASM},
		{"sandbox, AVI", video("video/x-msvideo", 640, 360), "", true, videoExternal},
		{"not a video", model.Message{Kind: model.MessageGIF, Media: &model.MessageMedia{MIMEType: "video/mp4", Width: 320, Height: 240}}, "", false, videoExternal},
	} {
		if got := videoEngineOf(c.m, c.player, c.sandbox, false); got != c.want {
			t.Errorf("%s: %s, not %s", c.name, got, c.want)
		}
	}
}

// The viewer's GIFs stay in the sandbox with an FFmpeg to hand: it is theirs.
func TestViewerGIFsStayInTheSandbox(t *testing.T) {
	if video.ResolveFFmpeg("") == "" {
		t.Skip("no FFmpeg")
	}
	var images imageOps
	v := newMediaViewer(mockstore.New(time.Now(), 0), &images, func() {})
	defer v.Destroy()
	configureViewerDecoders(v, false, true, "")
	for _, m := range []*chatmedia.Manager{v.full, v.mid, v.thumbs} {
		if !m.SandboxGIFs() {
			t.Fatal("a GIF of the viewer goes to FFmpeg")
		}
	}
}

// With an FFmpeg it plays what the sandbox does not, in the sandbox being chosen too:
// a Full HD video is for it to draw, not for the external player, unless that is what
// the settings choose.
func TestVideoEngineWithFFmpeg(t *testing.T) {
	video := func(mime string, w, h int) model.Message {
		return model.Message{Kind: model.MessageVideo, Media: &model.MessageMedia{MIMEType: mime, Width: w, Height: h}}
	}
	if got := videoEngineOf(video("video/mp4", 1920, 1080), "", true, true); got != videoFFmpeg {
		t.Errorf("Full HD: %s", got)
	}
	if got := videoEngineOf(video("video/x-msvideo", 640, 360), "", true, true); got != videoFFmpeg {
		t.Errorf("AVI: %s", got)
	}
	if got := videoEngineOf(video("video/mp4", 1280, 720), "", true, true); got != videoWASM {
		t.Errorf("HD, the sandbox chosen: %s", got)
	}
	if got := videoEngineOf(video("video/mp4", 1920, 1080), "external", true, true); got != videoExternal {
		t.Errorf("the external player chosen: %s", got)
	}
	if got := videoEngineOf(video("video/mp4", 1920, 1080), "", true, false); got != videoExternal {
		t.Errorf("no FFmpeg: %s", got)
	}
}

// videoGallery is a gallery whose video's file is the demo's video.
type videoGallery struct {
	*galleryStore
	data []byte
}

func (s videoGallery) Media(ctx context.Context, m model.Message) ([]byte, error) {
	if m.Media.ID == "v20/file" {
		return s.data, nil
	}
	return s.galleryStore.Media(ctx, m)
}

// videoViewer is a viewer whose second item is the demo's video, played
// with engine into a silent output; external records what goes to the
// external player, from where.
func videoViewer(t *testing.T, engine string) (*viewerHarness, model.Message, *[]time.Duration) {
	t.Helper()
	data, err := os.ReadFile("../../../assets/video.mp4")
	if err != nil {
		t.Fatal(err)
	}
	h := &viewerHarness{t: t, size: image.Pt(800, 600), store: newGalleryStore(), now: time.Unix(1000, 0), changed: make(chan struct{}, 64)}
	m := &h.store.photos[1]
	m.Kind = model.MessageVideo
	m.Media = &model.MessageMedia{ID: "v20/file", MIMEType: "video/mp4", Width: 720, Height: 1280, Duration: 36 * time.Second, Size: int64(len(data)),
		Thumbnail: &model.MessageMedia{ID: "v20/t", Width: 180, Height: 320}}
	h.viewer = newMediaViewer(videoGallery{h.store, data}, &h.images, func() {
		select {
		case h.changed <- struct{}{}:
		default:
		}
	})
	t.Cleanup(h.viewer.Destroy)
	h.viewer.videoEngine = func(model.Message) string { return engine }
	h.viewer.video.play = func(src audio.Source) (audioPlayback, error) {
		return &silentPlayback{src: src, playing: true}, nil
	}
	var external []time.Duration
	h.viewer.play = func(_ layout.Context, _ model.Message, at time.Duration, _ localization.Catalog) {
		external = append(external, at)
	}
	return h, *m, &external
}

// untilLong is until with more time, for decoders that start.
func (h *viewerHarness) untilLong(what string, cond func() bool) {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for h.frame(); !cond(); h.frame() {
		if time.Now().After(deadline) {
			h.t.Fatalf("timed out waiting for %s", what)
		}
		select {
		case <-h.changed:
		case <-time.After(10 * time.Millisecond):
		}
	}
}

// A video plays in the viewer, in the sandbox or with FFmpeg: from the
// time it was opened at, its pictures drawn; its controls pause it, it
// moves, and it goes to the external player from where it is; another
// item stops it, and lets its sound go.
func TestViewerPlaysVideo(t *testing.T) {
	for _, engine := range []string{videoWASM, videoFFmpeg} {
		t.Run(engine, func(t *testing.T) {
			switch engine {
			case videoWASM:
				roundDecoders(t)
			case videoFFmpeg:
				if video.ResolveFFmpeg("") == "" || video.ResolveFFprobe("") == "" {
					t.Skip("no FFmpeg")
				}
			}
			h, m, external := videoViewer(t, engine)
			audioPaused := false
			h.viewer.pauseAudio = func() { audioPaused = true }
			h.viewer.OpenVideo(1, m, nil, 10*time.Second)
			state := func() videoState { return h.viewer.video.state(m) }
			h.untilLong("the video plays", func() bool { return state().playing })
			if !audioPaused {
				t.Fatal("the window's audio player plays on under the video")
			}
			if s := state(); s.position < 10*time.Second || s.position > 11*time.Second || s.duration < 35*time.Second {
				t.Fatalf("it plays at %v of %v, not from 0:10", s.position, s.duration)
			}
			h.untilLong("its picture", func() bool { return h.viewer.video.picture(m, time.Now(), image800) != nil })

			// Hidden while it plays, the controls show once the pointer
			// moves; a press where they were shows them too.
			h.now = h.now.Add(videoControlsIdle)
			// They fade out.
			for range 40 {
				h.frame()
			}
			h.click(108, 480)
			if !state().playing || !h.viewer.open {
				t.Fatal("a press where the hidden controls are paused it, or closed the viewer")
			}
			// The play button of the controls, at the left of their plate:
			// the stage is 72…728 by 56…516, the plate 48 high, 12 over its
			// bottom and 12 in from its sides.
			h.click(108, 480)
			if state().playing {
				t.Fatal("the play button did not pause it")
			}
			h.click(108, 480)
			if !state().playing {
				t.Fatal("the play button did not play it on")
			}
			h.viewer.video.seek(30 * time.Second)
			h.untilLong("the move", func() bool { return state().position >= 30*time.Second })

			// The external player's button, at the right end of the plate.
			h.click(692, 480)
			if len(*external) != 1 || (*external)[0] < 30*time.Second {
				t.Fatalf("the external player got %v", *external)
			}
			if state().active {
				t.Fatal("it plays on in the viewer with the external player")
			}

			// Played again, another item stops it.
			h.viewer.OpenVideo(1, m, nil, -1)
			h.untilLong("the video plays again", func() bool { return state().playing })
			h.viewer.video.mu.Lock()
			playback := h.viewer.video.playback.(*silentPlayback)
			h.viewer.video.mu.Unlock()
			h.key(key.NameRightArrow)
			if state().active || !playback.isClosed() {
				t.Fatal("the next item did not stop it")
			}
		})
	}
}

// image800 is a box the viewer's video is drawn in.
var image800 = image.Pt(800, 600)

// A click on a video in the chat, or a timestamp of one, shows it in the
// viewer and plays it there, when the settings choose the viewer.
func TestChatVideoOpensViewer(t *testing.T) {
	p := newChatPage(nil, func() {})
	t.Cleanup(p.Close)
	m := model.Message{Key: model.MessageKey{ChatID: 1, MessageID: 5}, Kind: model.MessageVideo, Media: &model.MessageMedia{MIMEType: "video/mp4", Width: 1280, Height: 720}}
	var opened []time.Duration
	p.openVideo = func(_ model.Message, at time.Duration) { opened = append(opened, at) }
	p.videoEngine = func(model.Message) string { return videoWASM }
	gtx := layout.Context{Ops: new(op.Ops)}
	p.playVideo(gtx, m, -1, localization.For("en"))
	p.playVideo(gtx, m, 42*time.Second, localization.For("en"))
	if len(opened) != 2 || opened[0] != -1 || opened[1] != 42*time.Second {
		t.Fatalf("the viewer opened at %v", opened)
	}
}

// The controls stay while the pointer rests on their plate, over one of its
// buttons, however long it rests: they hid under it once, came back as the
// pointer met the plate again, and hid again, for ever.
func TestViewerControlsStayUnderThePointer(t *testing.T) {
	engine := videoFFmpeg
	if video.ResolveFFmpeg("") == "" || video.ResolveFFprobe("") == "" {
		engine = videoWASM
		roundDecoders(t)
	}
	testenv.Integration(t, "plays a video")
	h, m, _ := videoViewer(t, engine)
	h.viewer.OpenVideo(1, m, nil, 0)
	state := func() videoState { return h.viewer.video.state(m) }
	h.untilLong("the video plays", func() bool { return state().playing })
	// The pointer onto the play button, at the left of the plate (see
	// TestViewerPlaysVideo), and it rests there.
	move := func(x float32) {
		h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(x, 480), Time: time.Duration(h.now.UnixNano())})
		for range 10 {
			h.frame()
		}
	}
	// A hand on the mouse moves it a little, now and then, over the
	// button, once the plate shows.
	move(108)
	move(109)
	for range 3 {
		h.now = h.now.Add(videoControlsIdle)
		for range 40 {
			h.frame()
			// The plate holds the pointer over its button: it is not
			// left to hide and show again.
			if !h.viewer.controls.over {
				t.Fatal("the controls let go of the pointer resting on their play button")
			}
		}
	}
	// Shown, a press on the button pauses; hidden, it would only show them.
	h.click(108, 480)
	if state().playing {
		t.Fatal("the controls hid under the pointer resting on their play button")
	}
}

// The speed button of a video opens the music player's menu of the speed
// above it: a speed picked plays, and closes the menu; Escape closes the
// menu, and leaves the viewer open.
func TestViewerSpeedMenu(t *testing.T) {
	engine := videoFFmpeg
	if video.ResolveFFmpeg("") == "" || video.ResolveFFprobe("") == "" {
		engine = videoWASM
		roundDecoders(t)
	}
	testenv.Integration(t, "plays a video")
	h, m, _ := videoViewer(t, engine)
	h.viewer.OpenVideo(1, m, nil, 0)
	h.untilLong("the video plays", func() bool { return h.viewer.video.state(m).playing })
	settle := func() {
		for range 30 {
			h.frame()
		}
	}
	// The plate is 84…716 by 456…504 (see TestViewerPlaysVideo); from its
	// right end, the external player's button, 40 wide, the volume's, and
	// the speed's, 48 wide: 584…632.
	h.router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(608, 480), Time: time.Duration(h.now.UnixNano())})
	settle()
	h.click(608, 480)
	settle()
	if !h.viewer.controls.speedOpen {
		t.Fatal("the speed button did not open the menu")
	}
	// The menu stands 8 over the plate, 48 a row: the strip, then 0.5×,
	// 1×, 1.2×, 1.5× in the fifth row, 304…352.
	h.click(608, 328)
	settle()
	if got := h.viewer.video.currentSpeed(); got != 1.5 || h.viewer.controls.speedOpen {
		t.Fatalf("picked 1.5×: plays at %v, the menu open %v", got, h.viewer.controls.speedOpen)
	}
	h.click(608, 480)
	settle()
	h.key(key.NameEscape)
	settle()
	if h.viewer.controls.speedOpen || !h.viewer.open {
		t.Fatalf("Escape: the menu open %v, the viewer open %v", h.viewer.controls.speedOpen, h.viewer.open)
	}
}
