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
		if m.Key.MessageID == v.selected {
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
			if m.MediaSpoiler && !a.covered(m) {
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

// chosenAlbum is the place of the album with the chosen part, and that of the
// part in it; false when no album's is chosen.
func (v *chatView) chosenAlbum() (at, part int, ok bool) {
	if v.selected == 0 {
		return 0, 0, false
	}
	for i, m := range v.messages {
		if part := partOf(m, v.selected); part >= 0 {
			return i, part, isAlbum(m)
		}
	}
	return 0, 0, false
}

// stepPart chooses the part of the album before or after the chosen one.
func (v *chatView) stepPart(dir int) {
	at, part, ok := v.chosenAlbum()
	if !ok {
		return
	}
	parts := v.messages[at].Attachments
	if part += dir; part >= 0 && part < len(parts) {
		v.selected = parts[part].Key.MessageID
		v.showPart(at)
	}
}

// showPart scrolls the chosen part of the album at a place into sight.
func (v *chatView) showPart(at int) {
	v.block(at)
	i := slices.IndexFunc(v.media[at], func(area mediaArea) bool { return area.part.Key.MessageID == v.selected })
	if i < 0 {
		return
	}
	if !slices.ContainsFunc(v.visible(), func(s place) bool { return s.index == at }) {
		v.showFrom(at)
	}
	for _, s := range v.visible() {
		if s.index != at {
			continue
		}
		area := v.media[at][i].at
		if top, bottom := s.start+area.Min.Y, s.start+area.Max.Y; top < 0 {
			v.scroll(top)
		} else if bottom > v.h {
			v.scroll(min(bottom-v.h, top))
		}
		return
	}
}
