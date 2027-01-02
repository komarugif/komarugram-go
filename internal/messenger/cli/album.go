// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"math"
	"slices"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/terminal"
)

// The history shows an album as one message (model.GroupAlbums), and chooses
// and opens its parts: chatView.selected is always the id of a part.

// isAlbum reports whether m, a message of the history, is several.
func isAlbum(m model.Message) bool { return len(m.Attachments) > 1 }

// partsOf are the messages m is of: an album's, or m alone.
func partsOf(m model.Message) []model.Message {
	if isAlbum(m) {
		return m.Attachments
	}
	return []model.Message{m}
}

// partOf is the place in m of its part id, -1 when it has none.
func partOf(m model.Message, id model.MessageID) int {
	if !isAlbum(m) {
		if m.Key.MessageID == id {
			return 0
		}
		return -1
	}
	return slices.IndexFunc(m.Attachments, func(part model.Message) bool { return part.Key.MessageID == id })
}

// lastID is the id of the last message m is of.
func lastID(m model.Message) model.MessageID {
	if isAlbum(m) {
		return m.Attachments[len(m.Attachments)-1].Key.MessageID
	}
	return m.Key.MessageID
}

// tiled reports whether the parts of an album are beside one another, as
// pictures are; files and music are a list, as in Telegram Desktop.
func tiled(parts []model.Message) bool {
	return !slices.ContainsFunc(parts, func(m model.Message) bool {
		return m.Kind != model.MessagePhoto && m.Kind != model.MessageVideo && m.Kind != model.MessageGIF
	})
}

// captions are the parts of m whose words show, in their order.
func captions(m model.Message) []model.Message {
	if !isAlbum(m) || !tiled(m.Attachments) {
		return partsOf(m)
	}
	// Some clients give each part the same words.
	said := map[string]bool{}
	var out []model.Message
	for _, part := range m.Attachments {
		if !said[part.Text] {
			said[part.Text] = true
			out = append(out, part)
		}
	}
	return out
}

// mediaArea is where a part's media is in the rows of its message.
type mediaArea struct {
	part model.Message
	at   image.Rectangle
	// picture is where its picture starts.
	picture image.Point
}

const (
	// albumWidth is the most cells an album takes across, and albumHeight
	// the most rows a picture of it does.
	albumWidth, albumHeight = 72, 9
	// albumAcross is how many pictures are beside one another at most, and
	// albumColumn the cells there are to be for each.
	albumAcross, albumColumn = 3, 16
)

// albumRows shares n pictures out among rows of at most across, as evenly as
// they go, the shorter rows first.
func albumRows(n, across int) []int {
	rows := make([]int, (n+across-1)/across)
	for i := range rows {
		rows[i] = (n + i) / len(rows)
	}
	return rows
}

// tileBoxes are the boxes of a row of pictures in w cells, a cell between
// them, all of one height, at most h: shapes are the widths of the pictures
// to their heights, aspect that of a cell, and labels the widths of what is
// over them, which widen a column as far as its fair share.
func tileBoxes(shapes []float64, labels []int, w, h int, aspect float64) (boxes []image.Point, columns []int) {
	room := max(w-len(shapes)+1, len(shapes))
	fair := room / len(shapes)
	boxes, columns = make([]image.Point, len(shapes)), make([]int, len(shapes))
	for ; ; h-- {
		total := 0
		for i, shape := range shapes {
			across := max(int(float64(h)*shape/aspect+0.5), 1)
			if h <= 1 {
				across = min(across, fair)
			}
			boxes[i], columns[i] = image.Pt(across, max(h, 1)), max(across, min(labels[i], fair))
			total += columns[i]
		}
		if total <= room || h <= 1 {
			return boxes, columns
		}
	}
}

// albumTiles are the rows of an album's parts beside one another in w cells,
// each named over its picture, and where each is. Without pictures the names
// alone follow one another.
func (a *App) albumTiles(v *chatView, album model.Message, w int, l localization.Catalog) (out []line, areas []mediaArea) {
	parts, whole := album.Attachments, wholeAlbum(album)
	w = max(min(w, albumWidth), 1)
	name := func(m model.Message, w int) span {
		style := link
		if v.onMedia(m.Key.MessageID) {
			style = style.Reverse(true)
		}
		return span{terminal.Cut(a.partLine(whole, m, l), w), style}
	}
	if !a.Preferences.Global().Terminal.PicturesInHistory {
		x := 0
		for _, m := range parts {
			label := name(m, w)
			n := terminal.Width(label.text)
			if len(out) == 0 || x+1+n > w {
				out, x = append(out, nil), 0
			} else {
				out[len(out)-1] = append(out[len(out)-1], span{" ", plain})
				x++
			}
			y := len(out) - 1
			out[y] = append(out[y], label)
			areas = append(areas, mediaArea{m, image.Rect(x, y, x+n, y+1), image.Pt(x, y)})
			x += n
		}
		return out, areas
	}

	across := min(max(w/albumColumn, 1), albumAcross)
	height := min(albumHeight, max(v.h/3, 3))
	for _, n := range albumRows(len(parts), across) {
		row := parts[:n]
		parts = parts[n:]
		shapes, labels := make([]float64, n), make([]int, n)
		for i, m := range row {
			shapes[i] = 1
			if media := m.Media; media != nil && media.Width > 0 && media.Height > 0 {
				// Not so far from a square that one leaves the others no room.
				shapes[i] = min(max(float64(media.Width)/float64(media.Height), 0.6), 1.8)
			}
			// As wide uncovered as covered, for the others not to move.
			labels[i] = terminal.Width(a.partLine(whole, m, l))
			if m.MediaSpoiler && !a.covered(m) && !isTimed(m) {
				labels[i] += terminal.Width(" · " + l.T("cli.spoiler"))
			}
		}
		boxes, columns := tileBoxes(shapes, labels, w, height, a.pictures.cellShape())
		pictures, rows := make([][]line, n), 0
		for i, m := range row {
			pictures[i] = a.inlinePicture(v, m, boxes[i])
			rows = max(rows, len(pictures[i]))
		}
		top := len(out)
		for y := range rows + 1 {
			var joined line
			for i, m := range row {
				if i > 0 {
					joined = append(joined, span{" ", plain})
				}
				var cells line
				if y == 0 {
					cells = line{name(m, columns[i])}
				} else if y <= len(pictures[i]) {
					cells = pictures[i][y-1]
				}
				joined = append(joined, cells...)
				if pad := columns[i] - cells.width(); pad > 0 {
					joined = append(joined, span{repeat(" ", pad), plain})
				}
			}
			out = append(out, joined)
		}
		x := 0
		for i, m := range row {
			areas = append(areas, mediaArea{m, image.Rect(x, top, x+columns[i], top+1+rows), image.Pt(x, top+1)})
			x += columns[i] + 1
		}
	}
	return out, areas
}

// partLine is mediaLine for a part of an album, which may be deleted by
// itself. whole is the album's wholeAlbum.
func (a *App) partLine(whole, m model.Message, l localization.Catalog) string {
	words := a.mediaLine(m, l)
	if m.Deleted && !whole.Deleted {
		words += " " + a.deletedMark(l)
	}
	return words
}

// wholeAlbum is m with what the marks after a message tell of all its parts:
// deleted when each is, edited or not sent when any is.
func wholeAlbum(m model.Message) model.Message {
	if !isAlbum(m) {
		return m
	}
	m.Deleted = true
	for _, part := range m.Attachments {
		m.Deleted = m.Deleted && part.Deleted
		m.Sending = m.Sending || part.Sending
		if m.SendError == "" {
			m.SendError = part.SendError
		}
		if part.EditedAt.After(m.EditedAt) {
			m.EditedAt = part.EditedAt
		}
	}
	m.Key.MessageID = lastID(m)
	return m
}

// anywhere is a column past any row.
const anywhere = math.MaxInt32

// part is message id of those shown, an album's by itself.
func (v *chatView) part(id model.MessageID) (model.Message, bool) {
	for _, m := range v.messages {
		if i := partOf(m, id); i >= 0 {
			return partsOf(m)[i], true
		}
	}
	return model.Message{}, false
}

// each are the messages shown, those of albums one by one.
func (v *chatView) each() []model.Message {
	out := make([]model.Message, 0, len(v.messages))
	for _, m := range v.messages {
		out = append(out, partsOf(m)...)
	}
	return out
}

// stops are what Left and Right go through in m, and Enter opens: its media, of
// an album each, its links, and the reactions to it. A file and a voice message,
// which do not open here, are none where there is a link.
func (v *chatView) stops(m model.Message) (out []stopPlace) {
	if m.Kind == model.MessageService {
		return nil
	}
	linksOf := func(part model.Message) (out []stopPlace) {
		_, in := v.words(part)
		for _, k := range in.links {
			out = append(out, k.place)
		}
		return out
	}
	switch {
	case isAlbum(m) && !tiled(m.Attachments):
		for _, part := range m.Attachments {
			out = append(append(out, stopPlace{part: part.Key.MessageID}), linksOf(part)...)
		}
	case isAlbum(m):
		for _, part := range m.Attachments {
			out = append(out, stopPlace{part: part.Key.MessageID})
		}
		for _, part := range captions(m) {
			out = append(out, linksOf(part)...)
		}
	default:
		links := linksOf(m)
		if m.Media != nil && (len(links) == 0 || v.viewable != nil && v.viewable(m)) || m.StoryOf != nil {
			out = append(out, stopPlace{part: m.Key.MessageID})
		}
		out = append(out, links...)
	}
	return append(out, v.reactionStops(m)...)
}

// pick chooses message id, and none of its links and reactions.
func (v *chatView) pick(id model.MessageID) { v.selected, v.stop = id, stopPlace{} }

// onMedia reports whether message id, a part of an album, is chosen, and not a
// link or a reaction of it.
func (v *chatView) onMedia(id model.MessageID) bool {
	return v.selected == id && (v.stop.part != id || v.stop.media())
}

// pickStop chooses what a stop is.
func (v *chatView) pickStop(s stopPlace) {
	if v.pick(s.part); !s.media() {
		v.stop = s
	}
}

// enter chooses message i as it is come to from the one after it, with dir
// below zero, or before: the stop next to there, of its media when it has some,
// and never a reaction, which an Enter would send for others to see.
func (v *chatView) enter(i, dir int) {
	m := v.messages[i]
	stops := slices.DeleteFunc(v.stops(m), stopPlace.reacts)
	if media := slices.DeleteFunc(slices.Clone(stops), func(s stopPlace) bool { return !s.media() }); len(media) > 0 {
		stops = media
	}
	at := 0
	if dir < 0 {
		at = len(stops) - 1
	}
	switch {
	case len(stops) > 0:
		v.pickStop(stops[at])
	default:
		v.pick(m.Key.MessageID)
	}
}

// chosenStops are the place of the message chosen, its stops and which of them
// is chosen, -1 for none.
func (v *chatView) chosenStops() (at int, stops []stopPlace, stop int) {
	if v.selected == 0 {
		return -1, nil, -1
	}
	at = slices.IndexFunc(v.messages, func(m model.Message) bool { return partOf(m, v.selected) >= 0 })
	if at < 0 {
		return at, nil, -1
	}
	now := stopPlace{part: v.selected}
	if v.stop.part == v.selected {
		now = v.stop
	}
	stops = v.stops(v.messages[at])
	return at, stops, slices.Index(stops, now)
}

// manyStops reports whether there is a stop to go to from the one chosen.
func manyStops(stops []stopPlace, stop int) bool {
	return len(stops) > 1 || len(stops) == 1 && stop < 0
}

// chosenLink is the link chosen, false for none.
func (v *chatView) chosenLink() (linkAt, bool) {
	if v.selected == 0 || v.stop.n == 0 || v.stop.part != v.selected {
		return linkAt{}, false
	}
	m, ok := v.part(v.selected)
	if !ok {
		return linkAt{}, false
	}
	if _, in := v.words(m); v.stop.n <= len(in.links) {
		return in.links[v.stop.n-1], true
	}
	return linkAt{}, false
}

// stepStop chooses what is before or after what is chosen in the message.
func (v *chatView) stepStop(dir int) {
	at, stops, stop := v.chosenStops()
	if stop < 0 && dir < 0 {
		stop = len(stops)
	}
	if stop += dir; stop >= 0 && stop < len(stops) {
		v.pickStop(stops[stop])
		v.showStop(at)
	}
}

// showStop scrolls what is chosen of message at into sight.
func (v *chatView) showStop(at int) {
	v.block(at)
	var area image.Rectangle
	if !v.stop.media() && v.stop.part == v.selected {
		for _, k := range v.areas[at] {
			if k.place == v.stop {
				area = area.Union(k.at)
			}
		}
	} else if i := slices.IndexFunc(v.media[at], func(area mediaArea) bool { return area.part.Key.MessageID == v.selected }); i >= 0 {
		area = v.media[at][i].at
	}
	if area.Empty() {
		return
	}
	if !slices.ContainsFunc(v.visible(), func(s place) bool { return s.index == at }) {
		v.showFrom(at)
	}
	for _, s := range v.visible() {
		if s.index != at {
			continue
		}
		if top, bottom := s.start+area.Min.Y, s.start+area.Max.Y; top < 0 {
			v.scroll(top)
		} else if bottom > v.h {
			v.scroll(min(bottom-v.h, top))
		}
		return
	}
}
