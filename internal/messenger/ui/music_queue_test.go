// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"slices"
	"testing"
	"time"

	"gioui.org/layout"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/pkg/audio"
)

// Start from the profile's actual demo collection, then edit only the playback
// session. Later source pages and tracks added from a chat share its transport.
func TestMusicQueueSession(t *testing.T) {
	p, played, find := audioHarnessPage(t)
	profile, err := p.source.(model.SharedCollectionSource).SharedCollection(t.Context(), 2, model.SharedSavedMusic, "", 60)
	if err != nil || len(profile.Messages) < 3 {
		t.Fatal("demo playlist:", err)
	}
	a, b, c := profile.Messages[0], profile.Messages[1], profile.Messages[2]
	list := slices.Clone(profile.Messages[:2])
	p.audioList = func() []model.Message { return list }
	v := p.audio
	v.toggle(p, a, -1)
	waitAudio(t, "song did not start", func() bool { return v.state(a).playing })
	q, tracks, _, _ := v.queueView()
	if len(tracks) != 2 || tracks[1].Key != b.Key {
		t.Fatal("wrong playback source")
	}
	added := find("demo/music")
	v.moveQueued(q, b.Key, a.Key)
	v.addQueued(q, added)
	v.addQueued(q, added)
	list = append(list, c)
	v.around()
	_, tracks, _, _ = v.queueView()
	if len(tracks) != 4 || tracks[0].Key != b.Key || tracks[1].Key != a.Key || tracks[2].Key != added.Key || tracks[3].Key != c.Key || list[0].Key != a.Key {
		t.Fatal("new source page lost the session order or changed the source")
	}
	list = nil // The profile closed.
	v.around()
	played(0).end()
	waitAudio(t, "natural end did not follow edited queue", func() bool { return v.state(added).playing })
	v.changeQueue(q, func(q *musicQueue, _ model.MessageKey) { q.repeat = repeatOne })
	played(1).end()
	waitAudio(t, "repeat one did not resume", func() bool { return v.state(added).playing })
	v.skip(1)
	waitAudio(t, "manual next did not leave repeat one", func() bool { return v.state(c).playing })
	v.changeQueue(q, func(q *musicQueue, _ model.MessageKey) { q.repeat = repeatAll })
	played(2).end()
	waitAudio(t, "repeat all did not wrap", func() bool { return v.state(b).playing })
	v.playQueued(q, c.Key)
	waitAudio(t, "selection did not play its key", func() bool { return v.state(c).playing })
	v.changeQueue(q, func(q *musicQueue, _ model.MessageKey) { q.repeat = repeatOff })
	played(4).end()
	waitAudio(t, "last track did not stop", func() bool { _, _, _, active := v.current(); return !active })
}

func TestMusicQueueShuffleAndAvailability(t *testing.T) {
	p, _, _ := audioHarnessPage(t)
	page, err := p.source.(model.SharedCollectionSource).SharedCollection(t.Context(), 2, model.SharedSavedMusic, "", 60)
	if err != nil || len(page.Messages) != 3 {
		t.Fatal("demo playlist:", err)
	}
	first := page.Messages[0].Key
	q := musicQueue{}
	q.sync(page.Messages, first)
	q.reversed = true
	if q.canStep(first, 1) || !q.canStep(first, -1) {
		t.Fatal("reverse did not swap the ends")
	}
	if next, ok := q.step(page.Messages[1].Key, 1, true); !ok || next.Key != first || !sameSongSource(q.tracks, page.Messages) {
		t.Fatal("reverse changed the source or skipped the wrong song")
	}
	q.reversed = false
	q.shuffle = true
	q.fillBag(first, false)
	order := []model.MessageKey{first}
	for range 2 {
		next, ok := q.step(order[len(order)-1], 1, true)
		if !ok || slices.Contains(order, next.Key) {
			t.Fatal("shuffle repeated before exhausting the cycle")
		}
		order = append(order, next.Key)
	}
	if q.canStep(order[2], 1) {
		t.Fatal("repeat off wrapped")
	}
	back, ok := q.step(order[2], -1, false)
	if !ok || back.Key != order[1] {
		t.Fatal("previous did not retrace playback")
	}
	forward, ok := q.step(back.Key, 1, false)
	if !ok || forward.Key != order[2] {
		t.Fatal("next did not retrace forward history")
	}
	q.repeat = repeatAll
	next, ok := q.step(forward.Key, 1, true)
	if !ok || next.Key == forward.Key {
		t.Fatal("cycle boundary repeated the same song")
	}
	single := slices.Clone(page.Messages)
	single[1].Deleted = true
	single[2].Media = nil
	q.sync(single, first)
	if len(q.tracks) != 1 {
		t.Fatal("unavailable rows survived refresh")
	}
	next, ok = q.step(first, 1, true)
	if !ok || next.Key != first {
		t.Fatal("single eligible track did not repeat")
	}
}

// Moving a saved song in the player uses the profile's store, even with its
// page closed.
func TestMusicQueueMovesOwnProfile(t *testing.T) {
	profile, store, _ := ownPlaylistHarness(t)
	info := profile.info
	p := info.renderer
	v := p.audio
	v.prepare = func(src audio.Source) (audioPlayback, error) { return &silentPlayback{src: src}, nil }
	t.Cleanup(v.stop)
	initial := slices.Clone(info.messages)
	a, b, c := initial[0], initial[1], initial[2]
	v.toggle(p, a, -1)
	waitAudio(t, "song did not start", func() bool { return v.state(a).playing })
	q, _, _, _ := v.queueView()
	if !q.origin.own {
		t.Fatal("own saved-music source was not captured")
	}
	info.Close()
	v.moveQueued(q, c.Key, a.Key)
	v.moveQueued(q, a.Key, b.Key)
	want := []string{c.Media.Title, b.Media.Title, a.Media.Title}
	waitAudio(t, "player moves were not saved in order", func() bool { return slices.Equal(playlistTitles(t, store, store.Me().ID), want) })
	profile.open(store.Me())
	awaitShared(t, info)
	info.selectSection(model.SharedSavedMusic)
	awaitShared(t, info)
	info.drainMusic()
	v.around()
	_, tracks, _, _ := v.queueView()
	if !slices.Equal(songTitles(info), want) || len(tracks) != 3 || !v.state(a).playing || info.messages[2].Key != a.Key {
		t.Fatalf("reopened profile %v, queue length %d, playing %v", songTitles(info), len(tracks), v.state(a))
	}
	// A rejected write leaves the confirmed order intact.
	var finish func(error)
	p.saveProfileMove = func(_ savedSongMove, done func(error)) { finish = done }
	v.moveQueued(q, c.Key, a.Key)
	if finish == nil {
		t.Fatal("missing profile move")
	}
	refused := errors.New("move rejected")
	finish(refused)
	_, restored, _, _ := v.queueView()
	if v.takeQueueError() != refused || !sameSongSource(restored, tracks) {
		t.Fatal("failed profile edit did not restore the queue")
	}

}

func TestMusicQueueAddsToOwnProfile(t *testing.T) {
	store := mockstore.New(time.Now(), 0)
	profile := newOwnProfile(t, store, func() {})
	me := store.Me()
	profile.open(me)
	info := profile.info
	awaitShared(t, info)
	info.selectSection(model.SharedSavedMusic)
	awaitShared(t, info)
	p := info.renderer
	v := p.audio
	v.prepare = func(src audio.Source) (audioPlayback, error) { return &silentPlayback{src: src}, nil }
	t.Cleanup(v.stop)
	first := info.messages[0]
	v.toggle(p, first, -1)
	waitAudio(t, "song did not start", func() bool { return v.state(first).playing })
	q, before, _, _ := v.queueView()
	var chatSong model.Message
	for _, m := range store.History(2).Messages {
		if m.Kind == model.MessageMusic {
			chatSong = m
			break
		}
	}
	if chatSong.Media == nil {
		t.Fatal("missing chat song")
	}
	info.Close()
	v.addQueued(q, chatSong)
	v.addQueued(q, chatSong)
	waitAudio(t, "song did not appear in the saved queue", func() bool {
		_, tracks, _, _ := v.queueView()
		return len(tracks) == len(before)+1 && tracks[0].Media.Title == chatSong.Media.Title
	})
	_, tracks, _, _ := v.queueView()
	saved := tracks[0]
	if !saved.Playlist || saved.Key.ChatID != me.ID || !v.state(first).playing || playlistTitles(t, store, me.ID)[0] != chatSong.Media.Title {
		t.Fatal("wrong saved song or interrupted playback")
	}
	v.moveQueued(q, saved.Key, first.Key)
	waitAudio(t, "new song did not reorder in the profile", func() bool { return playlistTitles(t, store, me.ID)[1] == chatSong.Media.Title })
	profile.open(me)
	awaitShared(t, info)
	info.selectSection(model.SharedSavedMusic)
	awaitShared(t, info)
	info.drainMusic()
	if len(info.messages) != len(before)+1 || info.messages[1].Key != saved.Key {
		t.Fatal("reopened playlist lost or duplicated the saved song")
	}
}

// Removing the current track from a closed profile must leave playback
// running, and a second press must save it back into the retained queue.
func TestMusicHeartInRetainedQueue(t *testing.T) {
	profile, store, _ := ownPlaylistHarness(t)
	info := profile.info
	p := info.renderer
	v := p.audio
	v.prepare = func(src audio.Source) (audioPlayback, error) { return &silentPlayback{src: src}, nil }
	t.Cleanup(v.stop)
	song := info.messages[0]
	v.toggle(p, song, -1)
	waitAudio(t, "song did not start", func() bool { return v.state(song).playing })
	q, initial, _, _ := v.queueView()
	info.Close()
	w := &musicWindow{w: &appwindow.Window{}, profile: info, source: store, store: store, player: v, shown: song.Key}
	w.queuePanel.session = q
	for _, saved := range []bool{false, true} {
		w.menu.saved = store.SavedMusic(song)
		w.menu.heart.click.Click()
		w.updateMenu(layout.Context{})
		waitAudio(t, "heart did not complete", func() bool { w.updateMenu(layout.Context{}); return w.menu.pending == nil })
		_, tracks, _, _ := v.queueView()
		want := len(initial)
		if !saved {
			want--
		}
		if len(tracks) != want || store.SavedMusic(song) != saved || !v.state(song).playing {
			t.Fatalf("saved=%v, queue=%d, playing=%v", store.SavedMusic(song), len(tracks), v.state(song).playing)
		}
	}
}
