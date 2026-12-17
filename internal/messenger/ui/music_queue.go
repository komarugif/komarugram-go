// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math/rand/v2"
	"slices"

	"komarugram/internal/messenger/model"
)

type musicHistorySource interface {
	HistorySince(int64, uint64) (model.History, bool)
}

type musicListOrigin struct {
	chat    int64
	section model.SharedKind
	own     bool
}
type musicRepeat uint8

const (
	repeatOff musicRepeat = iota
	repeatAll
	repeatOne
)

// musicQueue lives on the account player, under its lock. Tracks published to
// either window are immutable; edits replace the slice that window received.
type musicQueue struct {
	reversed     bool
	gap          int // Position of the playing song if it disappears from the source.
	anchor       model.MessageKey
	origin       musicListOrigin
	pendingMoves []savedSongMove
	saving       map[profileSongID]bool
	confirmed    []model.Message
	moveError    error
	tracks       []model.Message
	unsupported  map[model.MessageKey]string // media id rejected by the decoder in this queue
	added        map[model.MessageKey]model.Message
	addedRev     map[int64]uint64
	edited       bool
	sourceRev    uint64
	haveSource   bool
	repeat       musicRepeat
	shuffle      bool
	// remaining is a shuffled bag. Back and forward record actual navigation.
	remaining, back, forward []model.MessageKey
}

func playableSong(m model.Message) bool {
	return m.Kind == model.MessageMusic && !m.Deleted && internalAudio(m)
}
func songIndex(tracks []model.Message, k model.MessageKey) int {
	return slices.IndexFunc(tracks, func(m model.Message) bool { return m.Key == k })
}
func (q *musicQueue) contains(k model.MessageKey) bool { return songIndex(q.tracks, k) >= 0 }

func (q *musicQueue) sync(messages []model.Message, current model.MessageKey) {
	if i := songIndex(q.tracks, current); i >= 0 {
		q.gap = i
	}
	available := make(map[model.MessageKey]model.Message)
	var source []model.MessageKey
	for _, m := range messages {
		delete(q.added, m.Key) // The source now supplies the authoritative version.
		if playableSong(m) {
			if id, failed := q.unsupported[m.Key]; failed && id == m.Media.ID {
				continue
			}
			if _, exists := available[m.Key]; !exists {
				source = append(source, m.Key)
			}
			available[m.Key] = m
		}
	}
	for k, m := range q.added {
		available[k] = m
	}
	tracks := make([]model.Message, 0, len(available))
	take := func(k model.MessageKey) {
		if m, ok := available[k]; ok {
			tracks = append(tracks, m)
			delete(available, k)
		}
	}
	if q.edited {
		for _, m := range q.tracks {
			take(m.Key)
		}
	}
	for _, k := range source {
		take(k)
	}
	for _, m := range q.tracks {
		take(m.Key)
	}
	if q.shuffle {
		old := make(map[model.MessageKey]bool, len(q.tracks))
		for _, m := range q.tracks {
			old[m.Key] = true
		}
		live := make(map[model.MessageKey]bool, len(tracks))
		for _, m := range tracks {
			live[m.Key] = true
			// What plays is not in the bag of what is still to play.
			if !old[m.Key] && m.Key != current {
				q.remaining = append(q.remaining, m.Key)
				i := rand.IntN(len(q.remaining))
				last := len(q.remaining) - 1
				q.remaining[i], q.remaining[last] = q.remaining[last], q.remaining[i]
			}
		}
		missing := func(k model.MessageKey) bool { return !live[k] }
		q.remaining = slices.DeleteFunc(q.remaining, missing)
		q.back = slices.DeleteFunc(q.back, missing)
		q.forward = slices.DeleteFunc(q.forward, missing)
	}
	q.tracks = tracks
	if q.origin.own {
		q.confirmed = slices.Clone(messages)
		q.alignSaved(q.projectedOrder())
	}
}

// reject removes only the playback copy. Keep the gap so that stepping
// in either direction, including in reverse order, finds its neighbour.
func (q *musicQueue) reject(m model.Message) {
	if q.unsupported == nil {
		q.unsupported = make(map[model.MessageKey]string)
	}
	q.unsupported[m.Key] = m.Media.ID
	delete(q.added, m.Key)
	if i := songIndex(q.tracks, m.Key); i >= 0 {
		q.gap = i
		q.tracks = slices.Delete(slices.Clone(q.tracks), i, i+1)
	}
	bad := func(k model.MessageKey) bool { return k == m.Key }
	q.remaining = slices.DeleteFunc(q.remaining, bad)
	q.back = slices.DeleteFunc(q.back, bad)
	q.forward = slices.DeleteFunc(q.forward, bad)
}

func sameSongSource(a, b []model.Message) bool {
	return slices.EqualFunc(a, b, func(x, y model.Message) bool {
		return x.Key == y.Key && x.Media == y.Media && x.Kind == y.Kind && x.Deleted == y.Deleted
	})
}

// A song picked from another chat may subsequently be deleted or replaced.
// An absent row may simply be outside that chat's loaded history.
func (q *musicQueue) refreshAdded(source model.ConversationStore, current model.MessageKey) {
	for chat, rev := range q.addedRev {
		var h model.History
		if s, ok := source.(musicHistorySource); ok && rev != 0 {
			var changed bool
			h, changed = s.HistorySince(chat, rev)
			if !changed {
				continue
			}
		} else {
			h = source.History(chat)
		}
		q.addedRev[chat] = h.Revision
		for _, m := range h.Messages {
			old, ok := q.added[m.Key]
			if !ok {
				continue
			}
			i := songIndex(q.tracks, m.Key)
			if i < 0 {
				continue
			}
			if playableSong(m) {
				if old.Media != m.Media {
					q.added[m.Key] = m
					q.tracks = slices.Clone(q.tracks)
					q.tracks[i] = m
				}
			} else {
				if m.Key == current {
					q.gap = i
				}
				delete(q.added, m.Key)
				q.tracks = slices.Delete(slices.Clone(q.tracks), i, i+1)
				gone := func(k model.MessageKey) bool { return k == m.Key }
				q.back = slices.DeleteFunc(q.back, gone)
				q.remaining = slices.DeleteFunc(q.remaining, gone)
				q.forward = slices.DeleteFunc(q.forward, gone)
			}
		}
	}
}

func (v *audioPlayer) refreshMusicLocked(owner bool) {
	q := v.music
	q.refreshAdded(v.page.source, v.key)
	if v.pages != nil {
		v.refreshAudioPagesLocked(owner)
		return
	}
	if v.page.audioList != nil {
		if !owner {
			return
		}
		if v.page.audioListOrigin != nil && v.page.audioListOrigin() != q.origin {
			return
		}
		fresh := v.page.audioList()
		if v.page.audioListOrigin == nil && !queued(fresh, q.anchor) {
			return
		}
		if sameSongSource(fresh, v.queue) {
			return
		}
		v.queue = slices.Clone(fresh)
		q.sync(v.queue, v.key)
	} else {
		var h model.History
		if s, ok := v.page.source.(musicHistorySource); ok && q.haveSource {
			var changed bool
			h, changed = s.HistorySince(v.list, q.sourceRev)
			if !changed {
				return
			}
		} else {
			h = v.page.source.History(v.list)
			if q.haveSource && h.Revision != 0 && q.sourceRev == h.Revision {
				return
			}
			if h.Revision == 0 && q.haveSource && sameSongSource(h.Messages, v.queue) {
				return
			}
			if h.Revision == 0 {
				v.queue = slices.Clone(h.Messages)
			}
		}
		q.haveSource, q.sourceRev = true, h.Revision
		q.sync(h.Messages, v.key)
	}
	if owner {
		v.notifyMusicWindowLocked()
	}
}

func (q *musicQueue) fillBag(current model.MessageKey, includeCurrent bool) {
	q.remaining = q.remaining[:0]
	for _, m := range q.tracks {
		if m.Key != current || includeCurrent {
			q.remaining = append(q.remaining, m.Key)
		}
	}
	rand.Shuffle(len(q.remaining), func(i, j int) { q.remaining[i], q.remaining[j] = q.remaining[j], q.remaining[i] })
	n := len(q.remaining)
	if n > 1 && q.remaining[n-1] == current {
		q.remaining[0], q.remaining[n-1] = q.remaining[n-1], q.remaining[0]
	}
}

func (q *musicQueue) linearIndex(current model.MessageKey, delta int) int {
	if q.reversed {
		delta = -delta
	}
	if i := songIndex(q.tracks, current); i >= 0 {
		return i + delta
	}
	i := min(q.gap, len(q.tracks))
	if delta < 0 {
		i--
	}
	return i
}

func (q *musicQueue) canStep(current model.MessageKey, delta int) bool {
	if len(q.tracks) == 0 {
		return false
	}
	if q.shuffle {
		if delta < 0 {
			return len(q.back) > 0
		}
		return len(q.forward) > 0 || len(q.remaining) > 0 || q.repeat == repeatAll
	}
	i := q.linearIndex(current, delta)
	return q.repeat == repeatAll || i >= 0 && i < len(q.tracks)
}

func popSong(stack *[]model.MessageKey) model.MessageKey {
	i := len(*stack) - 1
	k := (*stack)[i]
	*stack = (*stack)[:i]
	return k
}

func (q *musicQueue) remember(k model.MessageKey) {
	if !q.contains(k) {
		return
	}
	// Bound the journal across repeated cycles.
	if n := len(q.tracks); n > 0 && len(q.back) >= 2*n {
		q.back = slices.Delete(q.back, 0, n)
	}
	q.back = append(q.back, k)
}

func (q *musicQueue) selectTrack(k model.MessageKey) {
	q.remaining = slices.DeleteFunc(q.remaining, func(other model.MessageKey) bool { return k == other })
	q.forward = nil
}

func (q *musicQueue) step(current model.MessageKey, delta int, natural bool) (model.Message, bool) {
	if natural && q.repeat == repeatOne {
		if i := songIndex(q.tracks, current); i >= 0 {
			return q.tracks[i], true
		}
	}
	if !q.canStep(current, delta) {
		return model.Message{}, false
	}
	if !q.shuffle {
		n := len(q.tracks)
		i := (q.linearIndex(current, delta) + n) % n
		return q.tracks[i], true
	}
	var k model.MessageKey
	if delta < 0 {
		if q.contains(current) {
			q.forward = append(q.forward, current)
		}
		k = popSong(&q.back)
	} else {
		q.remember(current)
		if len(q.forward) > 0 {
			k = popSong(&q.forward)
		} else {
			if len(q.remaining) == 0 {
				q.fillBag(current, true)
			}
			k = popSong(&q.remaining)
		}
	}
	if i := songIndex(q.tracks, k); i >= 0 {
		return q.tracks[i], true
	}
	return model.Message{}, false
}

// musicStepLocked consumes a manual or natural transition atomically with
// replacing the source. It releases mu on all paths.
func (v *audioPlayer) musicStepLocked(delta int, natural bool) {
	v.refreshMusicLocked(false)
	if !(natural && v.music.repeat == repeatOne) && v.waitingForAudioLocked(delta) {
		v.mu.Unlock()
		return
	}
	page := v.page
	next, ok := v.music.step(v.key, delta, natural)
	if !ok {
		if natural {
			v.stopLocked()
			v.notifyMusicWindowLocked()
		}
		v.mu.Unlock()
	} else if next.Key == v.key {
		func() {
			defer v.mu.Unlock()
			if v.playback != nil {
				_ = v.playback.SeekSample(0)
				v.playback.Resume()
			}
			v.notifyMusicWindowLocked()
		}()
	} else {
		if natural {
			// The next track of the queue fades in, as this one faded out.
			v.arriving = v.fade
		}
		v.startLocked(page, v.list, next, nil, -1, audioStep{v.key, delta})
	}
	v.redraw(page)
}

func (v *audioPlayer) queueView() (*musicQueue, []model.Message, bool, musicRepeat) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.music == nil {
		return nil, nil, false, repeatOff
	}
	v.refreshMusicLocked(false)
	q := v.music
	return q, q.tracks, q.shuffle, q.repeat
}

func (v *audioPlayer) playQueued(session *musicQueue, k model.MessageKey) {
	v.mu.Lock()
	q := v.music
	if q == nil || q != session {
		v.mu.Unlock()
		return
	}
	v.refreshMusicLocked(false)
	i := songIndex(q.tracks, k)
	if i < 0 {
		v.mu.Unlock()
		return
	}
	if k == v.key {
		if v.playback != nil {
			v.playback.Resume()
		}
		v.mu.Unlock()
		return
	}
	if q.shuffle {
		q.remember(v.key)
		q.selectTrack(k)
	}
	v.startLocked(v.page, v.list, q.tracks[i], nil, -1, audioStep{v.key, 1})
}

func (v *audioPlayer) changeQueue(session *musicQueue, change func(*musicQueue, model.MessageKey)) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.music != nil && session == v.music {
		v.refreshMusicLocked(false)
		change(v.music, v.key)
		v.notifyMusicWindowLocked()
	}
}

// The queue source determines whether the plus button edits saved music.
func (v *audioPlayer) addQueued(session *musicQueue, m model.Message) {
	if !playableSong(m) {
		return
	}
	v.changeQueue(session, func(q *musicQueue, _ model.MessageKey) {
		if !q.origin.own {
			q.add(m)
			return
		}
		id := profileIdentity(m.Media)
		if q.saving[id] || v.page.saveProfileSong == nil {
			return
		}
		for _, song := range q.confirmed {
			if song.Media != nil && profileIdentity(song.Media) == id {
				return
			}
		}
		if q.saving == nil {
			q.saving = make(map[profileSongID]bool)
		}
		q.saving[id] = true
		v.page.saveProfileSong(m, q.origin.chat, func(saved model.Message, err error) {
			v.mu.Lock()
			defer v.mu.Unlock()
			delete(q.saving, id)
			if err != nil {
				q.moveError = err
			} else {
				if q.shuffle && !q.contains(saved.Key) {
					q.remaining = append(q.remaining, saved.Key)
				}
				q.confirmed = prependSavedSong(q.confirmed, saved)
				q.tracks = prependSavedSong(q.tracks, saved)
			}
			if v.music == q {
				v.notifyMusicWindowLocked()
			}
		})
	})
}

func (q *musicQueue) add(m model.Message) {
	if !playableSong(m) || q.contains(m.Key) {
		return
	}
	if q.added == nil {
		q.added = make(map[model.MessageKey]model.Message)
	}
	q.added[m.Key] = m
	if q.addedRev == nil {
		q.addedRev = map[int64]uint64{}
	}
	q.addedRev[m.Key.ChatID] = 0
	q.tracks = append(slices.Clone(q.tracks), m)
	if q.shuffle {
		q.remaining = append(q.remaining, m.Key)
	}
}

func (q *musicQueue) move(k, to model.MessageKey) {
	from, end := songIndex(q.tracks, k), songIndex(q.tracks, to)
	if from < 0 || end < 0 || from == end {
		return
	}
	tracks := slices.Clone(q.tracks)
	m := tracks[from]
	q.tracks = slices.Insert(slices.Delete(tracks, from, from+1), end, m)
	q.edited = true
}

// Keep locally added tracks in their queue slots while reconciling the
// relative order of songs from the account's profile.
func (q *musicQueue) alignSaved(source []model.Message) {
	index := make(map[model.MessageKey]model.Message, len(source))
	for _, m := range q.tracks {
		if m.Playlist {
			index[m.Key] = m
		}
	}
	var ordered []model.Message
	for _, m := range source {
		if t, ok := index[m.Key]; ok {
			ordered = append(ordered, t)
		}
	}
	if len(ordered) != len(index) {
		return
	}
	var tracks []model.Message
	for i, m := range q.tracks {
		if !m.Playlist {
			continue
		}
		next := ordered[0]
		ordered = ordered[1:]
		if next.Key != m.Key {
			if tracks == nil {
				tracks = slices.Clone(q.tracks)
			}
			tracks[i] = next
		}
	}
	if tracks != nil {
		q.tracks = tracks
	}
}

func (q *musicQueue) projectedOrder() []model.Message {
	list := q.confirmed
	for _, m := range q.pendingMoves {
		list = m.apply(list)
	}
	return list
}

// profileMove projects a queue drag onto the full profile playlist. Local
// additions never become Telegram documents or insertion anchors. Songs the
// player cannot decode still count when inserting before a visible song.
func (q *musicQueue) profileMove(from, to int) (savedSongMove, bool) {
	song := q.tracks[from]
	if _, added := q.added[song.Key]; !q.origin.own || added || !song.Playlist {
		return savedSongMove{}, false
	}
	list := q.projectedOrder()
	if songIndex(list, song.Key) < 0 {
		return savedSongMove{}, false
	}
	step := 1
	if to > from {
		step = -1
	}
	for i := to; i != from; i += step {
		target := q.tracks[i]
		if _, added := q.added[target.Key]; added || !target.Playlist {
			continue
		}
		pos := songIndex(list, target.Key)
		if pos < 0 {
			continue
		}
		if to < from {
			pos--
		}
		move := savedSongMove{song: song}
		if pos >= 0 {
			after := list[pos]
			move.after = &after
		}
		return move, true
	}
	return savedSongMove{}, false
}

func (v *audioPlayer) moveQueued(session *musicQueue, k, to model.MessageKey) {
	v.changeQueue(session, func(q *musicQueue, _ model.MessageKey) {
		from, end := songIndex(q.tracks, k), songIndex(q.tracks, to)
		if from < 0 || end < 0 || from == end {
			return
		}
		before := q.tracks
		move, save := q.profileMove(from, end)
		q.move(k, to)
		if !save || v.page.saveProfileMove == nil {
			return
		}
		optimistic := q.tracks
		q.pendingMoves = append(q.pendingMoves, move)
		v.page.saveProfileMove(move, func(err error) {
			v.mu.Lock()
			defer v.mu.Unlock()
			q.pendingMoves = q.pendingMoves[1:]
			if err == nil {
				q.confirmed = move.apply(q.confirmed)
			} else {
				q.moveError = err
				if !slicesDiffer(q.tracks, optimistic) {
					q.tracks = before
				}
			}
			if len(q.pendingMoves) == 0 {
				q.alignSaved(q.confirmed)
			}
			if v.music == q {
				v.notifyMusicWindowLocked()
			}
		})
	})
}

func (v *audioPlayer) takeQueueError() error {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.music == nil {
		return nil
	}
	err := v.music.moveError
	v.music.moveError = nil
	return err
}
