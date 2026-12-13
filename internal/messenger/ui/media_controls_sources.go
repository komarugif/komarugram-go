// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/mpris"
)

// useMediaControls shows what m plays in c, the process's media controls.
// locked is set while the account is locked, which shows nothing of it,
// as Telegram Desktop's controls show nothing behind its passcode.
func (m *Music) useMediaControls(c *MediaControls, locked *atomic.Bool) {
	if m == nil || c == nil {
		return
	}
	if locked != nil {
		m.locked.Store(locked)
	}
	m.controls.Store(c)
	c.add(m)
}

// nowPlaying is the voice message, video message or music that plays, or
// is paused, as the audio bar tells it.
func (m *Music) nowPlaying(l localization.Catalog) (nowPlaying, bool) {
	if locked := m.locked.Load(); locked != nil && locked.Load() {
		return nowPlaying{}, false
	}
	v := m.player
	msg, st, speed, source, ok := v.mediaNow()
	if !ok || msg.Media == nil {
		return nowPlaying{}, false
	}
	// Not refreshed from the page's widgets, which only its window reads.
	before, after := v.neighbors(false)
	title, artist := audioTitle(msg, time.Now(), l)
	status := mpris.Paused
	if st.playing || st.loading {
		status = mpris.Playing
	}
	length := st.duration
	if length <= 0 {
		length = msg.Media.Duration
	}
	n := nowPlaying{key: msg.Key, state: mpris.State{
		Status: status, Title: title, Artist: artist,
		Length: length, Position: st.elapsed,
		Rate: speed, MinRate: mediaMinRate, MaxRate: mediaMaxRate,
		Volume:  v.loudness(),
		CanNext: after, CanPrevious: before, CanSeek: !st.loading,
	}}
	if msg.Kind == model.MessageMusic {
		n.coverID, n.cover = mediaCover(source, msg)
		// The order applies to music only, as the bar's buttons do.
		repeat, shuffle := v.order()
		n.state.Loop, n.state.Shuffle, n.state.CanOrder = loopOfRepeat(repeat), shuffle, true
	}
	return n, true
}

// mediaDo does what the desktop asks to what plays. The player's methods
// take its lock, as its own goroutine, that goes on to the next track, and
// the music window's do: no window needs to draw a frame for it, which
// one hidden, or behind the lock screen, may not.
func (m *Music) mediaDo(c mpris.Command) {
	v := m.player
	switch c.Kind {
	case mpris.Play:
		v.setPlaying(true)
	case mpris.Pause:
		v.setPlaying(false)
	case mpris.PlayPause:
		v.playPause()
	case mpris.Stop:
		v.stop()
	case mpris.Next:
		v.skip(1)
	case mpris.Previous:
		v.skip(-1)
	case mpris.SetPosition:
		v.seekTime(c.Position)
	case mpris.SetRate:
		v.setTempo(c.Value)
	case mpris.SetVolume:
		v.setVolume(c.Value, true)
	case mpris.SetLoop:
		_, shuffle := v.order()
		v.chooseOrder(repeatOfLoop(c.Loop), shuffle)
	case mpris.SetShuffle:
		repeat, _ := v.order()
		v.chooseOrder(repeat, c.Shuffle)
	default:
		return
	}
	v.mu.Lock()
	page := v.page
	v.notifyMusicWindowLocked()
	v.mu.Unlock()
	v.redraw(page)
}

// loopOfRepeat is the desktop's name of a repeat mode.
func loopOfRepeat(r musicRepeat) mpris.Loop {
	switch r {
	case repeatAll:
		return mpris.LoopPlaylist
	case repeatOne:
		return mpris.LoopTrack
	}
	return mpris.LoopNone
}

// repeatOfLoop is the repeat mode of the desktop's name of it.
func repeatOfLoop(l mpris.Loop) musicRepeat {
	switch l {
	case mpris.LoopPlaylist:
		return repeatAll
	case mpris.LoopTrack:
		return repeatOne
	}
	return repeatOff
}

// mediaNow is the message that plays or loads, what the player tells of
// it, its speed and the store it is in; false when there is none.
func (v *audioPlayer) mediaNow() (model.Message, audioState, float64, model.ConversationStore, bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	st := v.stateLocked(v.msg)
	var source model.ConversationStore
	if v.page != nil {
		source = v.page.source
	}
	return v.msg, st, v.tempoLocked(), source, st.active
}

// setPlaying plays what is loaded on, or pauses it.
func (v *audioPlayer) setPlaying(play bool) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.playback != nil && !v.loading && v.playback.Playing() != play {
		v.togglePlaybackLocked()
	}
}

// playPause pauses what plays, or plays what is paused on.
func (v *audioPlayer) playPause() {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.playback != nil && !v.loading {
		v.togglePlaybackLocked()
	}
}

// seekTime moves what plays to at from its start, paused or not as it was.
func (v *audioPlayer) seekTime(at time.Duration) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.playback != nil && !v.loading && v.samples > 0 {
		_ = v.playback.SeekSample(timeSeek(max(at, 0))(v.samples))
	}
}

// setTempo makes what plays, and what of its kind plays after it, play
// speed times as fast, and keeps the choice: the voice and long tracks'
// speed, or music's.
func (v *audioPlayer) setTempo(speed float64) {
	save := func() func(float64) {
		v.mu.Lock()
		defer v.mu.Unlock()
		if v.key == (model.MessageKey{}) {
			return nil
		}
		save := v.saveMusicSpeed
		if v.msg.Kind != model.MessageMusic || speedChanges(v.msg) {
			v.speed, save = speed, v.saveSpeed
		} else {
			v.musicSpeed = speed
		}
		if v.stretch != nil {
			v.stretch.SetTempo(v.tempoLocked())
		}
		return save
	}()
	if save != nil {
		save(speed)
	}
}

// viewerMedia is what a media viewer tells the desktop's media controls:
// the video it shows, as its last frame saw it, and the moves through its
// gallery the desktop asked for, for its next frame to make.
type viewerMedia struct {
	controls *MediaControls
	// locked is set while the account is locked; nil for never.
	locked *atomic.Bool
	mu     sync.Mutex
	shown  model.Message
	// prev and next tell whether a video is before it and after it in
	// the gallery.
	prev, next bool
	moves      []mpris.CommandKind
}

// useMediaControls shows the video v plays in c, the process's media
// controls, until v is destroyed.
func (v *mediaViewer) useMediaControls(c *MediaControls, locked *atomic.Bool) {
	if c == nil || v.media.controls == c {
		return
	}
	v.media.controls, v.media.locked = c, locked
	changed := v.video.changed
	v.video.changed = func() {
		changed()
		c.poke()
	}
	c.add(v)
}

// publishCurrent tells the media controls the item shown, after a frame.
func (v *mediaViewer) publishCurrent() {
	if v.media.controls == nil {
		return
	}
	// Not snapshot, which takes a move of the next frame's.
	v.mu.Lock()
	items := v.items
	v.mu.Unlock()
	if v.open && len(items) > 0 {
		v.publishMedia(items, v.currentIndex(items))
	} else {
		v.publishMedia(nil, -1)
	}
}

// publishMedia tells the media controls the video item i of items is, or
// that no video is shown when items is empty.
func (v *mediaViewer) publishMedia(items []model.Message, i int) {
	if v.media.controls == nil {
		return
	}
	var shown model.Message
	var prev, next bool
	if i >= 0 && i < len(items) && items[i].Kind == model.MessageVideo && v.open {
		shown = items[i]
		prev, next = neighborVideo(items, i, -1) >= 0, neighborVideo(items, i, 1) >= 0
	}
	v.media.mu.Lock()
	changed := shown.Key != v.media.shown.Key || shown.ContentRevision != v.media.shown.ContentRevision ||
		prev != v.media.prev || next != v.media.next
	v.media.shown, v.media.prev, v.media.next = shown, prev, next
	v.media.mu.Unlock()
	if changed {
		v.media.controls.poke()
	}
}

// neighborVideo is the index of the video nearest item i of items in the
// direction of dir, -1 when there is none.
func neighborVideo(items []model.Message, i, dir int) int {
	for j := i + dir; j >= 0 && j < len(items); j += dir {
		if items[j].Kind == model.MessageVideo {
			return j
		}
	}
	return -1
}

// nowPlaying is the video the viewer plays, or has paused.
func (v *mediaViewer) nowPlaying(l localization.Catalog) (nowPlaying, bool) {
	if v.media.locked != nil && v.media.locked.Load() {
		return nowPlaying{}, false
	}
	v.media.mu.Lock()
	m, prev, next := v.media.shown, v.media.prev, v.media.next
	v.media.mu.Unlock()
	if m.Key == (model.MessageKey{}) || m.Media == nil {
		return nowPlaying{}, false
	}
	st := v.video.state(m)
	if !st.active || st.err != nil {
		return nowPlaying{}, false
	}
	status := mpris.Paused
	if st.loading || st.playing {
		status = mpris.Playing
	}
	length := st.duration
	if length <= 0 {
		length = m.Media.Duration
	}
	title, artist := videoTitle(m, l)
	n := nowPlaying{key: m.Key, state: mpris.State{
		Status: status, Title: title, Artist: artist,
		Length: length, Position: st.position,
		Rate: v.video.currentSpeed(), MinRate: mediaMinRate, MaxRate: mediaMaxRate,
		Volume:  v.video.loudness(),
		CanNext: next, CanPrevious: prev, CanSeek: !st.loading,
	}}
	n.coverID, n.cover = mediaCover(v.source, m)
	return n, true
}

// videoTitle is what the media controls tell of video m: its file's name,
// or the first line of its caption, and who sent it, as Telegram Desktop
// tells a video of its viewer.
func videoTitle(m model.Message, l localization.Catalog) (title, artist string) {
	title = m.Media.FileName
	if title == "" {
		title, _, _ = strings.Cut(strings.TrimSpace(m.Text), "\n")
	}
	if title == "" {
		title = l.T("viewer.video")
	}
	artist = m.SenderName
	if m.ForwardName != "" {
		artist = m.ForwardName
	}
	if artist == "" {
		artist = m.PostAuthor
	}
	return title, artist
}

// mediaDo does what the desktop asks to the video shown. What plays takes
// it at once, as the video's own lock lets it; a move through the gallery,
// or closing the viewer, waits for the window's next frame, which owns
// them.
func (v *mediaViewer) mediaDo(c mpris.Command) {
	v.media.mu.Lock()
	m := v.media.shown
	v.media.mu.Unlock()
	if m.Key == (model.MessageKey{}) {
		return
	}
	switch c.Kind {
	case mpris.Play, mpris.Pause:
		if st := v.video.state(m); st.active && (st.playing && !st.ended) != (c.Kind == mpris.Play) {
			v.video.toggle()
		}
	case mpris.PlayPause:
		v.video.toggle()
	case mpris.SetPosition:
		v.video.seek(c.Position)
	case mpris.SetRate:
		v.video.setSpeed(c.Value)
	case mpris.SetVolume:
		v.video.setVolume(c.Value, true)
	case mpris.Next, mpris.Previous, mpris.Stop:
		v.media.mu.Lock()
		v.media.moves = append(v.media.moves, c.Kind)
		v.media.mu.Unlock()
	}
	v.invalidate()
}

// mediaMoves makes the moves the desktop asked for: to the video after or
// before item i of items, which plays, or out of the viewer. It reports
// whether the viewer is still open.
func (v *mediaViewer) mediaMoves(items []model.Message, i int) bool {
	v.media.mu.Lock()
	moves := v.media.moves
	v.media.moves = nil
	v.media.mu.Unlock()
	for _, k := range moves {
		if k == mpris.Stop {
			v.Close()
			return false
		}
		dir := 1
		if k == mpris.Previous {
			dir = -1
		}
		j := neighborVideo(items, i, dir)
		if j < 0 {
			continue
		}
		v.show(items, j, true)
		v.autoplay, v.autoplayAt = items[j].Key.MessageID, -1
		i = v.currentIndex(items)
	}
	return true
}
