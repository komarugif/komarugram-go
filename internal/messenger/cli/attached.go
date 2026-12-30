// SPDX-License-Identifier: Unlicense OR MIT

package cli

import (
	"image"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/gdamore/tcell/v2"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
	"komarugram/internal/terminal"
)

// attachedFile is a file that goes with what is written to a chat.
type attachedFile struct {
	path string
	size int64
}

// attached are the files of a chat's field, over which they are listed.
type attached struct {
	files []attachedFile
	// keys is whether the list has the keys, not the field, and at the file
	// chosen while it does.
	keys bool
	at   int

	// What the last frame laid out: the rows, of which those from top are
	// shown, under the count when it has one, and where the files are in them.
	rows    []line
	top     int
	counted bool
	places  []image.Rectangle
}

const (
	// maxFilesRows is how many rows the list takes at most, and fileNameWidth
	// the columns of a name.
	maxFilesRows, fileNameWidth = 4, 40
	fileCross                   = "✗ "
	fileGap                     = 3
)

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
	if p := model.SendPermissionsOf(a.session.Store, a.chat.chat.ID); !p.Any(model.SendFile | model.SendMusic) {
		a.tell(l.SendRestriction(p, model.SendFile))
		return true
	}
	for _, file := range files {
		if file.size == 0 {
			a.tell(l.Format("files.empty", map[string]string{"name": terminal.CleanLine(filepath.Base(file.path))}))
			continue
		}
		if !slices.ContainsFunc(f.files, func(had attachedFile) bool { return had.path == file.path }) {
			f.files = append(f.files, file)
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
	if k.Key() == tcell.KeyBackspace || k.Key() == tcell.KeyBackspace2 {
		f.remove(f.at)
		return true
	}
	f.keys = false
	return false
}

// layFiles lays the files of the open chat out in w columns, one after another,
// and returns the rows they take of most: where that is too few, how many there
// are is told over those that show.
func (a *App) layFiles(w, most int) int {
	f, l := a.attachedTo(), a.catalog()
	f.rows, f.places = nil, f.places[:0]
	x := 0
	for i, file := range f.files {
		size := " " + settingrules.SizeText(l, file.size)
		name := cutName(terminal.CleanLine(filepath.Base(file.path)), min(fileNameWidth, w-terminal.Width(fileCross+size)))
		n := min(terminal.Width(fileCross+name+size), w)
		if x > 0 && x+n > w {
			x = 0
		}
		if x == 0 {
			f.rows = append(f.rows, nil)
		}
		row := &f.rows[len(f.rows)-1]
		if x > 0 {
			*row = append(*row, span{repeat(" ", fileGap), plain})
		}
		item := line{{fileCross, failure}, {name, plain}, {size, dim}}
		if f.keys && i == f.at {
			item = styled(fileCross+name+size, inverse)
		}
		*row = append(*row, item...)
		f.places = append(f.places, image.Rect(x, len(f.rows)-1, x+n, len(f.rows)))
		x += n + fileGap
	}
	if f.counted = len(f.rows) > most && most > 1; f.counted {
		most--
	}
	shown := min(len(f.rows), most)
	if shown == 0 {
		return 0
	}
	at := len(f.rows) - 1
	if f.keys {
		at = f.places[f.at].Min.Y
	}
	f.top = min(max(f.top, at-shown+1), at, len(f.rows)-shown)
	if f.counted {
		shown++
	}
	return shown
}

// filesLines are the rows of the list that show.
func (a *App) filesLines() []line {
	f := a.attachedTo()
	rows := f.rows[min(f.top, len(f.rows)):]
	if f.counted {
		total := int64(0)
		for _, file := range f.files {
			total += file.size
		}
		l := a.catalog()
		rows = append([]line{styled(l.Count("files.files_selected", len(f.files), nil)+" · "+settingrules.SizeText(l, total), dim)}, rows...)
	}
	return rows
}

// clickFile takes a click on the list, at a cell of it: on a file's cross, which
// takes it out, or on its name, which chooses it.
func (a *App) clickFile(x, y int) {
	f := a.attachedTo()
	if y += f.top; f.counted {
		y--
	}
	i := slices.IndexFunc(f.places, func(r image.Rectangle) bool { return image.Pt(x, y).In(r) })
	switch {
	case i < 0 || y < f.top:
	case x < f.places[i].Min.X+terminal.Width(fileCross):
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
func pastedFiles(text string) []attachedFile {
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
func filesAt(paths []string) []attachedFile {
	var files []attachedFile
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
		files = append(files, attachedFile{path: filepath.Clean(path), size: info.Size()})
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
