// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// musicResult is what a change of the account's playlist brought: done is
// told when it went, err when it did not.
type musicResult struct {
	removed *model.Message
	err     error
	done    string
	move    *savedSongMove
	added   *model.Message
}

// Saved music has document identities but Telegram gives the UI positional
// message IDs. Keep the same UI key across reloads while playback owns it.
// Demo songs share one document and differ by title and performer.
type profileSongID struct{ document, title, performer string }

func profileIdentity(media *model.MessageMedia) profileSongID {
	if strings.HasPrefix(media.ID, "document/") {
		return profileSongID{document: media.ID}
	}
	return profileSongID{media.ID, media.Title, media.Performer}
}

func (p *chatInfo) profileSongKey(m model.Message) model.MessageID {
	p.musicWrites.mu.Lock()
	defer p.musicWrites.mu.Unlock()
	if p.songKeys == nil {
		p.songKeys = make(map[profileSongID]model.MessageID)
	}
	id := profileIdentity(m.Media)
	if k, ok := p.songKeys[id]; ok {
		return k
	}
	k := -model.MessageID(len(p.songKeys) + 1)
	p.songKeys[id] = k
	return k
}

type savedSongMove struct {
	song  model.Message
	after *model.Message
}

// apply returns an independent snapshot, preserving all other songs.
func (m savedSongMove) apply(songs []model.Message) []model.Message {
	from := songIndex(songs, m.song.Key)
	if from < 0 {
		return songs
	}
	to := 0
	if m.after != nil {
		i := songIndex(songs, m.after.Key)
		if i < 0 || i == from {
			return songs
		}
		to = i + 1
		if from < i {
			to--
		}
	}
	if from == to {
		return songs
	}
	result := slices.Clone(songs)
	song := result[from]
	return slices.Insert(slices.Delete(result, from, from+1), to, song)
}

// Both windows submit to the same writer. Telegram must see rapid drops
// in submission order, even while the account window is minimized.
type profileMusicWrites struct {
	mu      sync.Mutex
	tail    chan struct{}
	results []musicResult
}

func (p *chatInfo) changeMusic(change func(context.Context, model.SavedMusicStore) error, result musicResult, completed func(error)) {
	store, ok := p.source.(model.SavedMusicStore)
	if !ok {
		return
	}
	w := &p.musicWrites
	w.mu.Lock()
	previous := w.tail
	finished := make(chan struct{})
	w.tail = finished
	w.mu.Unlock()
	go func() {
		defer close(finished)
		if previous != nil {
			<-previous
		}
		err := func() (err error) {
			defer crash.Recover("playlist", func(e *crash.Panic) { err = e })
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			return change(ctx, store)
		}()
		defer crash.Recover("playlist completion", nil)
		result.err = err
		if completed != nil {
			completed(err)
		}
		w.mu.Lock()
		w.results = append(w.results, result)
		w.mu.Unlock()
		p.invalidate()
	}()
}

func (p *chatInfo) saveSongMove(move savedSongMove, completed func(error)) {
	p.changeMusic(func(ctx context.Context, s model.SavedMusicStore) error {
		return s.MoveMusic(ctx, move.song, move.after)
	}, musicResult{move: &move}, completed)
}

// Save using the original chat document. Publish the profile representation
// with the same stable key that loading the saved playlist will assign.
func (p *chatInfo) saveProfileSong(song model.Message, owner int64, completed func(model.Message, error)) {
	key := song.Key
	key.ChatID, key.MessageID = owner, p.profileSongKey(song)
	saved := model.Message{Key: key, Kind: model.MessageMusic, Media: song.Media, Playlist: true, ContentRevision: song.ContentRevision}
	p.changeMusic(func(ctx context.Context, s model.SavedMusicStore) error { return s.SaveMusic(ctx, song) }, musicResult{added: &saved}, func(err error) { completed(saved, err) })
}

func prependSavedSong(list []model.Message, song model.Message) []model.Message {
	out := make([]model.Message, 1, len(list)+1)
	out[0] = song
	for _, m := range list {
		if m.Key != song.Key {
			out = append(out, m)
		}
	}
	return out
}

func (p *chatInfo) drainMusic() {
	w := &p.musicWrites
	w.mu.Lock()
	results := w.results
	w.results = nil
	w.mu.Unlock()
	for _, r := range results {
		if r.err != nil {
			p.modal.Toast(mediaErrorText(r.err))
			if p.section == model.SharedSavedMusic {
				p.selectSection(model.SharedSavedMusic)
			}
			continue
		}
		if r.removed != nil && p.ownPlaylist() {
			p.selectSection(model.SharedSavedMusic)
		}
		if r.added != nil && p.ownPlaylist() {
			if p.loading || p.more {
				p.selectSection(model.SharedSavedMusic)
			} else {
				p.messages = prependSavedSong(p.messages, *r.added)
				if p.counts != nil {
					p.counts[model.SharedSavedMusic] = len(p.messages)
				}
			}
		}
		if r.move != nil && p.ownPlaylist() {
			if p.loading || songIndex(p.messages, r.move.song.Key) < 0 || r.move.after != nil && songIndex(p.messages, r.move.after.Key) < 0 {
				p.selectSection(model.SharedSavedMusic)
			} else {
				p.messages = r.move.apply(p.messages)
			}
		}
		if r.done != "" {
			p.modal.Toast(r.done)
		}
		p.loadProfile()
	}
}

// removeSong takes song off the account's playlist, as Telegram Desktop's
// Delete in it does: at once, and told.
func (p *chatInfo) removeSong(song model.Message, l localization.Catalog) {
	i := slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Key == song.Key })
	if i < 0 {
		return
	}
	p.messages = slices.Delete(p.messages, i, i+1)
	if n, ok := p.counts[model.SharedSavedMusic]; ok && n > 0 {
		p.counts[model.SharedSavedMusic] = n - 1
	}
	p.changeMusic(func(ctx context.Context, store model.SavedMusicStore) error {
		return store.RemoveMusic(ctx, song)
	}, musicResult{done: l.T("menu.music_removed")}, nil)
}

// moveSong puts the song at place from of the account's playlist at place
// to, as Telegram Desktop's reorder does: after the song before it there.
func (p *chatInfo) moveSong(from, to int) {
	if from == to || from < 0 || to < 0 || from >= len(p.messages) || to >= len(p.messages) {
		return
	}
	song := p.messages[from]
	p.messages = slices.Insert(slices.Delete(p.messages, from, from+1), to, song)
	var after *model.Message
	if to > 0 {
		prev := p.messages[to-1]
		after = &prev
	}
	p.saveSongMove(savedSongMove{song, after}, nil)
}

// songHandleWidth is how much of the end of a song of the account's
// playlist takes the press that drags it: the handle in its bubble, and
// the bubble's edge.
const songHandleWidth = 64

// ownPlaylist tells whether the section shown is the account's own
// playlist, whose songs it reorders.
func (p *chatInfo) ownPlaylist() bool {
	_, ok := p.source.(model.SavedMusicStore)
	return ok && p.own != nil && p.section == model.SharedSavedMusic && !p.themePage
}

// songID tells a song of the playlist apart for the drag.
func songID(m model.Message) string {
	return strconv.Itoa(int(m.Key.MessageID))
}

// layoutOwnPlaylist draws the account's playlist: its songs in one block,
// each with a handle at its right that drags it to another place, as the
// settings' menus reorder their items; then what loads more, or tells.
func (p *chatInfo) layoutOwnPlaylist(gtx layout.Context, l localization.Catalog, animate bool) layout.Dimensions {
	ids := make([]string, len(p.messages))
	for i, m := range p.messages {
		ids[i] = songID(m)
	}
	taken := p.songs.dragging
	if order, ok := p.songs.update(gtx, ids, max(1, p.songHeight)); ok {
		p.moveSong(slices.Index(ids, taken), slices.Index(order, taken))
		for i, m := range p.messages {
			ids[i] = songID(m)
		}
	}
	shown := p.songs.shown(ids)
	byID := make(map[string]model.Message, len(p.messages))
	for _, m := range p.messages {
		byID[songID(m)] = m
	}
	// The handle is in the bubble; the bubble taken is of another color.
	r := p.renderer
	r.songHandle = func(gtx layout.Context, _ model.Message) layout.Dimensions {
		size := image.Pt(gtx.Dp(32), gtx.Dp(32))
		return exact(gtx, size, func(gtx layout.Context) layout.Dimensions {
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return exact(gtx, image.Pt(gtx.Dp(20), gtx.Dp(20)), func(gtx layout.Context) layout.Dimensions {
					return iconMenuDrag(gtx, scheme(gtx).SurfaceVariant.OnColor)
				})
			})
		})
	}
	defer func() { r.songHandle, r.lifted = nil, model.MessageKey{} }()
	dims := p.list.Layout(gtx, 2, func(gtx layout.Context, i int) layout.Dimensions {
		if i == 1 {
			return p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions {
				return p.layoutMediaRow(gtx, l, animate, false, 1, 0, 0)
			})
		}
		return p.inColumn(gtx, func(gtx layout.Context) layout.Dimensions {
			return p.layoutSongs(gtx, l, animate, shown, byID)
		})
	})
	if p.more && !p.loading && p.problem == nil && p.list.Position.First+p.list.Position.Count >= 2 {
		p.load(false)
	}
	return dims
}

// layoutSongs draws the songs of shown, by their IDs, one under another
// where the drag puts them, all as high as the highest.
func (p *chatInfo) layoutSongs(gtx layout.Context, l localization.Catalog, animate bool, shown []string, byID map[string]model.Message) layout.Dimensions {
	width := gtx.Constraints.Max.X
	type drawn struct {
		call op.CallOp
		size image.Point
	}
	rows := make(map[string]drawn, len(shown))
	height := 0
	for _, id := range shown {
		m := byID[id]
		row := gtx
		row.Constraints = layout.Constraints{Max: image.Pt(width, gtx.Constraints.Max.Y)}
		p.renderer.lifted = model.MessageKey{}
		if p.songs.dragging == id {
			p.renderer.lifted = m.Key
		}
		macro := op.Record(gtx.Ops)
		dims := p.renderer.row(row, m, false, 0, l, animate)
		p.cellInput(row, m, dims.Size)
		rows[id] = drawn{macro.Stop(), dims.Size}
		height = max(height, dims.Size.Y)
	}
	p.songHeight = height
	p.songs.top = 0
	for _, id := range p.songs.drawOrder(shown) {
		r, ok := rows[id]
		if !ok {
			continue
		}
		y := p.songs.rowY(gtx, id, slices.Index(shown, id), height)
		offset(gtx, image.Pt(0, y+(height-r.size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			r.call.Add(gtx.Ops)
			return layout.Dimensions{Size: r.size}
		})
		// The handle the bubble draws is at its end; the press is taken
		// here, in the rows' own place, which the drag counts from.
		p.songs.handle(gtx, image.Rect(width-gtx.Dp(songHandleWidth), y, width, y+height))
	}
	return layout.Dimensions{Size: image.Pt(width, len(shown)*height)}
}
