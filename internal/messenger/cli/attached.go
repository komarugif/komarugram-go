// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"bytes"
	"fmt"
	"image"
	"image/png"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
	"komarugram/pkg/video"
)

// attachedFile is a file that goes with what is written to a chat.
type attachedFile struct {
	path string
	size int64

	// info is what the file is, once looked is set, and media its picture, whose
	// bytes are its Preview once read is set; nil for none.
	info         sendfiles.File
	looked, read bool
	media        *model.MessageMedia
	long         time.Duration
}

// attached are the files of a chat's field, over which they are listed.
type attached struct {
	files []*attachedFile
	// documents sends photos and videos as files.
	documents bool
	// keys is whether the list has the keys, not the field, and at the file
	// chosen while it does.
	keys bool
	at   int

	// What the last frame laid out: the tiles of the files in shelves, one under
	// another, of which those from first to till are shown; over them a row that
	// tells of all, if there is one.
	tiles       []attachedTile
	shelves     []shelf
	first, till int
	header      line
}

// attachedTile is a file in the list: its picture, of so many cells, over its name, in
// a place counted from the first shelf.
type attachedTile struct {
	at      image.Rectangle
	picture image.Point
	name    string
	about   string
}

// shelf is the files from one to before another, side by side.
type shelf struct{ from, to, top, rows int }

const (
	// maxFilesRows is how many rows the list takes at most, plainFilesRows of
	// names alone, and picturesFrom the rows of a terminal it has pictures in.
	maxFilesRows, plainFilesRows, picturesFrom = 11, 4, 24
	// fileNameWidth is the columns of a name, and tileNameWidth of one under a
	// picture.
	fileNameWidth, tileNameWidth = 40, 24
	fileCross                    = "✗ "
	fileGap                      = 3
	// attachedMedia starts the ID of a picture that is its message's own.
	attachedMedia = "attached/"
	// attachedSide is how large the pictures are read.
	attachedSide = 640
)

// fileBox is the most cells a picture of the list takes.
var fileBox = image.Pt(16, 4)

// attachedTo are the files of the open chat's field.
func (a *App) attachedTo() *attached {
	id := a.chat.chat.ID
	f := a.attached[id]
	if f == nil {
		f = new(attached)
		a.attached[id] = f
	}
	return f
}

// hasDraft reports whether there is something to send in the open chat, which
// Enter does then.
func (a *App) hasDraft() bool {
	return a.refusal(a.catalog()) == "" && (a.composer().GetText() != "" || len(a.attachedTo().files) > 0)
}

// attachPasted takes the files pasted, or dropped on the terminal, into the
// list, and reports whether text was of files and of nothing else.
func (a *App) attachPasted(text string) bool {
	files := pastedFiles(text)
	if len(files) == 0 {
		return false
	}
	l, f := a.catalog(), a.attachedTo()
	a.shown, a.set = nil, nil
	a.inChat, a.picker.keys, a.chat.selected = true, false, 0
	if !a.picker.docked {
		a.closePicker()
	}
	if p := model.SendPermissionsOf(a.session.Store, a.chat.chat.ID); !p.Any(model.SendAttachments) {
		a.tell(l.SendRestriction(p, model.SendFile))
		return true
	}
	for _, file := range files {
		if file.size == 0 {
			a.tell(l.Format("files.empty", map[string]string{"name": terminal.CleanLine(filepath.Base(file.path))}))
			continue
		}
		if !slices.ContainsFunc(f.files, func(had *attachedFile) bool { return had.path == file.path }) {
			f.files = append(f.files, file)
			a.lookAt(f, file)
		}
	}
	f.keys = false
	return true
}

// remove takes file i out of the list.
func (f *attached) remove(i int) {
	f.files = slices.Delete(f.files, i, i+1)
	if f.at > i || f.at == len(f.files) {
		f.at = max(f.at-1, 0)
	}
	f.keys = f.keys && len(f.files) > 0
}

// enter gives the keys to the list, whose last file is next to the field.
func (f *attached) enter() { f.keys, f.at = true, len(f.files)-1 }

// key takes a key while the list has them, and reports whether it was one of
// its own; else the field has them again.
func (f *attached) key(k *tcell.EventKey) bool {
	if k.Modifiers() == 0 {
		switch k.Key() {
		case tcell.KeyLeft:
			f.at = max(f.at-1, 0)
			return true
		case tcell.KeyRight:
			if f.at++; f.at >= len(f.files) {
				f.keys = false
			}
			return true
		case tcell.KeyDelete:
			f.remove(f.at)
			return true
		case tcell.KeyEscape:
			f.keys = false
			return true
		}
	}
	if k.Key() == tcell.KeyRune && k.Rune() == ' ' && f.choosesWay() {
		f.documents = !f.documents
		return true
	}
	if k.Key() == tcell.KeyBackspace || k.Key() == tcell.KeyBackspace2 {
		f.remove(f.at)
		return true
	}
	f.keys = false
	return false
}

// lookAt reads what file is, then its picture.
func (a *App) lookAt(f *attached, file *attachedFile) {
	ctx, turn, ffmpeg := a.ctx, a.pictures.turn, a.Preferences.Global().FFmpegPath
	failed := func(err error) {
		if i := slices.Index(f.files, file); i >= 0 {
			f.remove(i)
			a.tell(terminal.CleanLine(filepath.Base(file.path) + ": " + err.Error()))
		}
	}
	// One without a picture goes as well as another.
	bare := func(error) { file.read, file.media = true, nil }
	a.do("look at a file", failed, func() func() {
		info, err := sendfiles.Inspect(file.path)
		if err != nil {
			return func() { failed(err) }
		}
		return func() {
			file.info, file.looked = info, true
			switch info.Kind {
			case sendfiles.KindPhoto, sendfiles.KindVideo, sendfiles.KindAnimation:
			default:
				if len(info.Cover) == 0 {
					file.read = true
					return
				}
			}
			// Its room is kept until the picture is there.
			file.media = &model.MessageMedia{Width: info.Width, Height: info.Height}
			a.do("read a file's picture", bare, func() func() {
				turn <- struct{}{}
				defer func() { <-turn }()
				p := sendfiles.PreviewOf(ctx, video.ResolveFFmpeg(ffmpeg), info, attachedSide)
				var data bytes.Buffer
				if p.Picture != nil {
					if err := (&png.Encoder{CompressionLevel: png.BestSpeed}).Encode(&data, p.Picture); err != nil {
						data.Reset()
					}
				}
				return func() {
					file.read, file.long = true, p.Duration
					if file.media = nil; data.Len() > 0 {
						size := p.Picture.Rect.Size()
						file.media = &model.MessageMedia{ID: attachedMedia + strconv.FormatInt(model.RandomID(), 36), MIMEType: "image/png",
							Width: size.X, Height: size.Y, Preview: data.Bytes()}
					}
				}
			})
		}
	})
}

// message is one whose photo the picture of the file is.
func (file *attachedFile) message() model.Message {
	return model.Message{Kind: model.MessagePhoto, Media: file.media}
}

// choosesWay reports whether there is a photo or a video, which goes as one or as
// a file.
func (f *attached) choosesWay() bool {
	return slices.ContainsFunc(f.files, func(file *attachedFile) bool {
		return sendfiles.HasDocumentsOption([]sendfiles.File{file.info})
	})
}

// inOrder are the files as they go: those that share an album together. Until it is
// known what each is, they are as they were put.
func (f *attached) inOrder() []*attachedFile {
	var infos []sendfiles.File
	for _, file := range f.files {
		if !file.looked {
			return f.files
		}
		infos = append(infos, file.info)
	}
	var out []*attachedFile
	for _, i := range sendfiles.Gather(infos, sendfiles.Way{Documents: f.documents, Group: true}) {
		out = append(out, f.files[i])
	}
	return out
}

// layFiles lays the files of the open chat out in w columns of a terminal of h
// rows, side by side, and returns the rows they take.
func (a *App) layFiles(w, h int) int {
	f, l := a.attachedTo(), a.catalog()
	f.tiles, f.shelves, f.header = f.tiles[:0], f.shelves[:0], nil
	if len(f.files) == 0 {
		return 0
	}
	most, pictures := max(min(plainFilesRows, h/4), 1), h >= picturesFrom
	if pictures {
		most = min(maxFilesRows, h/4)
	}
	x, total := 0, int64(0)
	for i, file := range f.files {
		total += file.size
		t := attachedTile{about: " " + settingrules.SizeText(l, file.size)}
		if file.long > 0 {
			t.about += " · " + playLength(file.long)
		}
		wide := fileNameWidth
		if pictures && file.media != nil {
			if _, key, ok := a.pictures.keyOf(file.message(), image.Pt(min(fileBox.X, w), fileBox.Y)); ok {
				t.picture, wide = key.size, tileNameWidth
			}
		}
		t.name = cutName(terminal.CleanLine(filepath.Base(file.path)), min(wide, w-terminal.Width(fileCross+t.about)))
		n := min(max(terminal.Width(fileCross+t.name+t.about), t.picture.X), w)
		if x > 0 && x+n > w {
			x = 0
		}
		if x == 0 {
			top := 0
			if i > 0 {
				last := f.shelves[len(f.shelves)-1]
				top = last.top + last.rows
			}
			f.shelves = append(f.shelves, shelf{from: i, top: top})
		}
		s := &f.shelves[len(f.shelves)-1]
		s.to, s.rows = i+1, max(s.rows, t.picture.Y+1)
		t.at = image.Rect(x, 0, x+n, 0)
		f.tiles = append(f.tiles, t)
		x += n + fileGap
	}
	at := len(f.shelves) - 1
	for i, s := range f.shelves {
		for j := s.from; j < s.to; j++ {
			f.tiles[j].at.Min.Y, f.tiles[j].at.Max.Y = s.top+s.rows-1-f.tiles[j].picture.Y, s.top+s.rows
		}
		if f.keys && f.at >= s.from && f.at < s.to {
			at = i
		}
	}

	last := f.shelves[len(f.shelves)-1]
	if f.choosesWay() && most > 1 {
		mark, way := boxOff, "files.documents"
		if f.documents {
			mark = boxOn
		}
		if len(f.files) == 1 {
			way = "files.document"
		}
		f.header = styled(marks[mark]+l.T(way), plain)
	}
	if last.top+last.rows > most-min(len(f.header), 1) && most > 1 {
		count := l.Count("files.files_selected", len(f.files), nil) + " · " + settingrules.SizeText(l, total)
		if f.header != nil {
			count = " · " + count
		}
		f.header = append(f.header, span{count, dim})
	}
	if f.header != nil {
		most--
	}
	// The shelf of the file chosen shows, or the last one, and as many about it as
	// there is room for, those before it first.
	rows := func(from, till int) int { return f.shelves[till-1].top + f.shelves[till-1].rows - f.shelves[from].top }
	f.first = min(f.first, at)
	for f.first < at && rows(f.first, at+1) > most {
		f.first++
	}
	for f.first > 0 && rows(f.first-1, len(f.shelves)) <= most {
		f.first--
	}
	f.till = at + 1
	for f.till < len(f.shelves) && rows(f.first, f.till+1) <= most {
		f.till++
	}
	shown := min(rows(f.first, f.till), most)
	if f.header != nil {
		shown++
	}
	return shown
}

// playLength is how long a video lasts, as a message tells it.
func playLength(long time.Duration) string {
	s := int(long.Round(time.Second) / time.Second)
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}

// filesLines are the rows of the list that show, with the pictures, which are put
// on their way.
func (a *App) filesLines() []line {
	f := a.attachedTo()
	var out []line
	if f.header != nil {
		out = append(out, f.header)
	}
	for _, s := range f.shelves[min(f.first, len(f.shelves)):min(f.till, len(f.shelves))] {
		rows, wide := make([]line, s.rows), make([]int, s.rows)
		put := func(y, x int, what line) {
			rows[y] = append(append(rows[y], span{repeat(" ", x-wide[y]), plain}), what...)
			wide[y] = x + what.width()
		}
		for i := s.from; i < s.to; i++ {
			t := f.tiles[i]
			if t.picture != (image.Point{}) {
				picture := a.filePicture(f.files[i], t.picture)
				for y, row := range picture[:min(len(picture), t.picture.Y)] {
					put(s.rows-1-t.picture.Y+y, t.at.Min.X, row)
				}
			}
			text := line{{fileCross, failure}, {t.name, plain}, {t.about, dim}}
			if f.keys && i == f.at {
				text = styled(fileCross+t.name+t.about, inverse)
			}
			put(s.rows-1, t.at.Min.X, text)
		}
		out = append(out, rows...)
	}
	return out
}

// filePicture is the picture of a file of the list, or its room.
func (a *App) filePicture(file *attachedFile, size image.Point) []line {
	if file.media != nil && file.read {
		var p *picture
		if a.pictures.still {
			p = a.settling(file.message(), size)
		} else {
			p = a.drawn(file.message(), size, false)
		}
		if p != nil && p.rows != nil {
			return p.rows
		}
		if p == nil || p.err != nil {
			return nil
		}
	}
	rows := make([]line, size.Y)
	for i := range rows {
		rows[i] = styled(repeat("·", size.X), dim)
	}
	return rows
}

// clickFile takes a click on the list, at a cell of it: on a file's cross, which
// takes it out, on its name or picture, which chooses it, or on the row over
// them, which has photos and videos go as files or not.
func (a *App) clickFile(x, y int) {
	f := a.attachedTo()
	if f.header != nil {
		if y == 0 {
			f.documents = f.documents != f.choosesWay()
			return
		}
		y--
	}
	if f.first >= len(f.shelves) {
		return
	}
	y += f.shelves[f.first].top
	i := slices.IndexFunc(f.tiles, func(t attachedTile) bool { return image.Pt(x, y).In(t.at) })
	switch {
	case i < 0:
	case y == f.tiles[i].at.Max.Y-1 && x < f.tiles[i].at.Min.X+terminal.Width(fileCross):
		f.remove(i)
	default:
		a.chat.selected = 0
		f.keys, f.at = true, i
	}
}

// cutName is a file's name in w columns, with what tells its kind.
func cutName(name string, w int) string {
	kind := filepath.Ext(name)
	if n := terminal.Width(kind); terminal.Width(name) > w && n <= 8 && w > n+4 {
		return terminal.Cut(strings.TrimSuffix(name, kind), w-n) + kind
	}
	return terminal.Cut(name, max(w, 1))
}

// pastedFiles are the files text names by their absolute paths, as a terminal
// writes those dropped on it or as a file manager copies them; none when any of
// it is something else.
func pastedFiles(text string) []*attachedFile {
	lines := strings.FieldsFunc(text, func(r rune) bool { return r == '\n' || r == '\r' })
	for i := range lines {
		lines[i] = strings.TrimSpace(lines[i])
	}
	lines = slices.DeleteFunc(lines, func(s string) bool { return s == "" })
	// A path as it is may have spaces and quotes of its own.
	if files := filesAt(lines); files != nil {
		return files
	}
	return filesAt(shellWords(text, runtime.GOOS == "windows"))
}

// filesAt are the files at paths, nil unless each is one.
func filesAt(paths []string) []*attachedFile {
	var files []*attachedFile
	for _, path := range paths {
		if u, err := url.Parse(path); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") {
			path = u.Path
			if runtime.GOOS == "windows" {
				path = filepath.FromSlash(strings.TrimPrefix(path, "/"))
			}
		}
		// To look at a file of another machine Windows signs in to it, which is
		// not for a text pasted to have it do.
		if !filepath.IsAbs(path) || len(filepath.VolumeName(path)) > 2 {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() {
			return nil
		}
		files = append(files, &attachedFile{path: filepath.Clean(path), size: info.Size()})
	}
	return files
}

// shellWords are the words of text as a shell reads them: in quotes, or with
// what is not of letters after a backslash. That of windows is of the path, and
// its quotes are double. A quote left open makes none.
func shellWords(text string, windows bool) []string {
	var words []string
	var word strings.Builder
	quote, begun, escaped := rune(0), false, false
	for _, r := range text {
		switch {
		case escaped:
			if quote == '"' && !strings.ContainsRune("\"\\$`", r) {
				word.WriteRune('\\')
			}
			word.WriteRune(r)
			escaped = false
		case r == '\\' && quote != '\'' && !windows:
			escaped, begun = true, true
		case quote != 0 && r == quote:
			quote = 0
		case quote != 0:
			word.WriteRune(r)
		case r == '"' || r == '\'' && !windows:
			quote, begun = r, true
		case strings.ContainsRune(" \t\r\n", r):
			if begun {
				words = append(words, word.String())
			}
			word.Reset()
			begun = false
		default:
			word.WriteRune(r)
			begun = true
		}
	}
	if quote != 0 || escaped {
		return nil
	}
	if begun {
		words = append(words, word.String())
	}
	return words
}
