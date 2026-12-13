// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/miniappprefs"
	"komarugram/internal/motion"
	"komarugram/internal/mpris"
	"komarugram/pkg/audio"
	"komarugram/pkg/miniapp"
)

// fakeMedia is a source of the media controls that plays what the test
// says, and keeps what it was asked.
type fakeMedia struct {
	mu   sync.Mutex
	now  nowPlaying
	ok   bool
	done []mpris.CommandKind
}

func (f *fakeMedia) set(key model.MessageID, status mpris.Status) {
	f.mu.Lock()
	f.now = nowPlaying{key: model.MessageKey{ChatID: 1, MessageID: key}, state: mpris.State{Status: status}}
	f.ok = status != mpris.None
	f.mu.Unlock()
}

func (f *fakeMedia) nowPlaying(localization.Catalog) (nowPlaying, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.now, f.ok
}

func (f *fakeMedia) mediaDo(c mpris.Command) {
	f.mu.Lock()
	f.done = append(f.done, c.Kind)
	f.mu.Unlock()
}

func testMediaControls() *MediaControls {
	return NewMediaControls(func() localization.Catalog { return localization.For("en") })
}

// Of the sources, what plays is shown rather than what is paused, and of
// two that play, the one that began last; the desktop's commands go to the
// one shown, and a track of its own is numbered anew.
func TestMediaControlsChoose(t *testing.T) {
	c := testMediaControls()
	music, video := &fakeMedia{}, &fakeMedia{}
	c.add(music)
	c.add(video)
	if st := c.State(); st.Status != mpris.None || st.Track != 0 {
		t.Fatalf("nothing plays: %+v", st)
	}
	music.set(10, mpris.Playing)
	first := c.State()
	if first.Status != mpris.Playing || first.Track == 0 {
		t.Fatalf("music: %+v", first)
	}
	if c.State().Track != first.Track {
		t.Error("the same track was numbered anew")
	}
	// A video starts: it pauses the music, as the viewer does.
	time.Sleep(time.Millisecond)
	video.set(20, mpris.Playing)
	music.set(10, mpris.Paused)
	if st := c.State(); st.Track == first.Track {
		t.Fatalf("the video is not shown: %+v", st)
	}
	c.Do(mpris.Command{Kind: mpris.PlayPause})
	if len(video.done) != 1 || len(music.done) != 0 {
		t.Fatalf("the command went to music %v, video %v", music.done, video.done)
	}
	// Both play: the one begun last is shown.
	music.set(10, mpris.Playing)
	c.State()
	c.Do(mpris.Command{Kind: mpris.Next})
	if len(music.done) != 1 {
		t.Fatal("the music begun last is not shown")
	}
	// The video closes: the music, paused, is back.
	video.set(0, mpris.None)
	music.set(10, mpris.Paused)
	if st := c.State(); st.Status != mpris.Paused || st.Track == first.Track {
		t.Fatalf("after the video: %+v", st)
	}
	c.remove(music)
	if st := c.State(); st.Status != mpris.None {
		t.Fatalf("a source removed is shown: %+v", st)
	}
}

// A main window's player is shown as it plays a voice message, and does
// what the desktop asks; its account's lock hides it, and closing the
// window, whose player it is, takes it away.
func TestMediaControlsVoice(t *testing.T) {
	w := &appwindow.Window{Motion: motion.New(func() {})}
	defer w.Motion.Close()
	store := mockstore.New(time.Now(), 0)
	c := testMediaControls()
	pokes := make(chan struct{}, 64)
	c.SetChanged(func() {
		select {
		case pokes <- struct{}{}:
		default:
		}
	})
	locked := new(atomic.Bool)
	a := New(w, store, Services{MiniApps: miniappprefs.New(miniapp.Shared), MediaControls: c, WindowLocked: locked})
	closed := false
	t.Cleanup(func() {
		if !closed {
			a.Close()
		}
	})
	v := a.history.audio
	v.prepare = func(src audio.Source) (audioPlayback, error) { return &silentPlayback{src: src}, nil }
	var voice model.Message
	for _, m := range store.History(2).Messages {
		if m.Kind == model.MessageVoice {
			voice = m
			break
		}
	}
	a.history.chat = 2
	v.toggle(a.history, voice, -1)
	waitAudio(t, "it did not start", func() bool { return v.state(voice).playing })
	if len(pokes) == 0 {
		t.Error("starting told the desktop nothing")
	}
	st := c.State()
	title, artist := audioTitle(voice, time.Now(), localization.For("en"))
	if st.Status != mpris.Playing || st.Title != title || st.Artist != artist || st.Length <= 0 || !st.CanSeek || st.Rate != 1 {
		t.Fatalf("playing: %+v", st)
	}
	c.Do(mpris.Command{Kind: mpris.Pause})
	if v.state(voice).playing || c.State().Status != mpris.Paused {
		t.Fatal("Pause did not pause")
	}
	c.Do(mpris.Command{Kind: mpris.Pause})
	c.Do(mpris.Command{Kind: mpris.Play})
	if !v.state(voice).playing {
		t.Fatal("Play did not play")
	}
	c.Do(mpris.Command{Kind: mpris.SetPosition, Position: 2 * time.Second})
	if at := c.State().Position; at < 2*time.Second || at > 3*time.Second {
		t.Fatalf("moved to %v", at)
	}
	c.Do(mpris.Command{Kind: mpris.SetRate, Value: 1.5})
	c.Do(mpris.Command{Kind: mpris.SetVolume, Value: 0.25})
	if st := c.State(); st.Rate != 1.5 || st.Volume != 0.25 {
		t.Fatalf("rate %v, volume %v", st.Rate, st.Volume)
	}
	locked.Store(true)
	if st := c.State(); st.Status != mpris.None {
		t.Fatalf("a locked account shows %+v", st)
	}
	locked.Store(false)
	// The player asks the state before each command, as internal/mpris does.
	c.State()
	c.Do(mpris.Command{Kind: mpris.Stop})
	if c.State().Status != mpris.None {
		t.Fatal("Stop left something playing")
	}
	a.Close()
	closed = true
	c.mu.Lock()
	left := len(c.sources)
	c.mu.Unlock()
	if left != 0 {
		t.Fatalf("%d sources left after the window closed", left)
	}
}

// The desktop's Next and Previous go through the viewer's gallery from
// video to video, which plays, past the photos; Stop closes the viewer.
func TestMediaControlsViewerMoves(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	v := newMediaViewer(store, &imageOps{}, func() {})
	t.Cleanup(v.Destroy)
	video := func(id model.MessageID) model.Message {
		return model.Message{Key: model.MessageKey{ChatID: 1, MessageID: id}, Kind: model.MessageVideo, Media: &model.MessageMedia{ID: "v"}}
	}
	photo := model.Message{Key: model.MessageKey{ChatID: 1, MessageID: 2}, Kind: model.MessagePhoto, Media: &model.MessageMedia{ID: "p"}}
	items := []model.Message{video(1), photo, video(3)}
	c := testMediaControls()
	v.useMediaControls(c, nil)
	v.open, v.current = true, 1
	v.publishMedia(items, 0)
	if !v.media.next || v.media.prev {
		t.Fatalf("around the first video: prev %v, next %v", v.media.prev, v.media.next)
	}
	v.mediaDo(mpris.Command{Kind: mpris.Next})
	if !v.mediaMoves(items, 0) || v.current != 3 || v.autoplay != 3 {
		t.Fatalf("Next: current %d, autoplay %d", v.current, v.autoplay)
	}
	v.mediaDo(mpris.Command{Kind: mpris.Previous})
	v.mediaDo(mpris.Command{Kind: mpris.Previous})
	if !v.mediaMoves(items, 2) || v.current != 1 || v.autoplay != 1 {
		t.Fatalf("Previous: current %d, autoplay %d", v.current, v.autoplay)
	}
	v.publishMedia(items, 1)
	if _, ok := v.nowPlaying(localization.For("en")); ok || v.media.shown.Key != (model.MessageKey{}) {
		t.Fatal("a photo is shown as a video")
	}
	v.publishMedia(items, 0)
	v.mediaDo(mpris.Command{Kind: mpris.Stop})
	if v.mediaMoves(items, 0) || v.open {
		t.Fatal("Stop left the viewer open")
	}
	if v.media.shown.Key != (model.MessageKey{}) {
		t.Fatal("a closed viewer shows its video")
	}
}

// The desktop sees and changes the order music plays in, which is the
// player's: LoopStatus and Shuffle; a voice message has none to change.
func TestMediaControlsOrder(t *testing.T) {
	p, _, find := audioHarnessPage(t)
	p.chat = 2
	m := &Music{player: p.audio}
	c := testMediaControls()
	m.useMediaControls(c, nil)
	music := find("demo/music")
	p.audio.toggle(p, music, -1)
	waitAudio(t, "it did not start", func() bool { return p.audio.state(music).playing })
	if st := c.State(); !st.CanOrder || st.Loop != mpris.LoopNone || st.Shuffle {
		t.Fatalf("music: %+v", st)
	}
	c.Do(mpris.Command{Kind: mpris.SetLoop, Loop: mpris.LoopTrack})
	c.Do(mpris.Command{Kind: mpris.SetShuffle, Shuffle: true})
	if st := c.State(); st.Loop != mpris.LoopTrack || !st.Shuffle {
		t.Fatalf("after the desktop chose: %+v", st)
	}
	if repeat, shuffle := p.audio.order(); repeat != repeatOne || !shuffle {
		t.Fatalf("the player repeats %v, shuffled %v", repeat, shuffle)
	}
	voice := find("demo/voice")
	p.audio.toggle(p, voice, -1)
	waitAudio(t, "the voice message did not start", func() bool { return p.audio.state(voice).playing })
	if st := c.State(); st.CanOrder || st.Shuffle {
		t.Fatalf("a voice message: %+v", st)
	}
}
