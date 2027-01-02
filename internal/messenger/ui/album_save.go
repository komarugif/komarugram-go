// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"image"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"gio-mw/token"

	"gioui.org/io/event"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op/clip"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/savefile"
)

// Saving an album: the menu opened on one of its parts asks whether to
// save that part or the whole album; opened beside them, it saves the
// whole album. Its photos go into the user's pictures, the rest into the
// downloads, as each alone would.

// albumPart is the part of an album pressed last with the right button, or
// with a finger, which may be held for the menu.
type albumPart struct {
	album, id model.MessageID
	at        time.Duration
}

// partPresses notes the presses that may open the menu on member, a part of album, laid out
// in child.
func (p *chatPage) partPresses(gtx layout.Context, album model.Message, child *messageRow, member model.Message) {
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: &child.partPress, Kinds: pointer.Press})
		if !ok {
			break
		}
		if e, ok := ev.(pointer.Event); ok && maybeMenuPress(e) {
			p.messageMenu.part = albumPart{album: album.Key.MessageID, id: member.Key.MessageID, at: e.Time}
		}
	}
}

// partPressArea takes the presses on a part of an album, of size, laid out
// in child, over it, passing them on.
func partPressArea(gtx layout.Context, child *messageRow, size image.Point) {
	defer pointer.PassOp{}.Push(gtx.Ops).Pop()
	defer clip.Rect{Max: size}.Push(gtx.Ops).Pop()
	event.Op(gtx.Ops, &child.partPress)
}

// menuPart is the part of album m the menu was opened on, if it was opened
// on one.
func (p *chatPage) menuPart(m model.Message) (model.Message, bool) {
	part, ok := p.menuAlbumMember(m)
	return part, ok && p.saveWayOf(part) != saveNone
}

func (p *chatPage) menuAlbumMember(m model.Message) (model.Message, bool) {
	menu := &p.messageMenu
	if len(m.Attachments) < 2 || menu.part.album != m.Key.MessageID || menu.part.at != menu.pressed {
		return model.Message{}, false
	}
	for _, part := range m.Attachments {
		if part.Key.MessageID == menu.part.id {
			return part, true
		}
	}
	return model.Message{}, false
}

// canSave reports whether the menu of m offers to save its file, or the
// files of its album.
func (p *chatPage) canSave(m model.Message) bool {
	if len(m.Attachments) < 2 {
		return p.saveWayOf(m) != saveNone
	}
	for _, part := range m.Attachments {
		if p.albumWayOf(part) != saveNone {
			return true
		}
	}
	return false
}

// albumWayOf is how part is saved with its album: as alone, but into the
// downloads where it would be saved where the user chooses, which the
// system's dialog would ask for each part.
func (p *chatPage) albumWayOf(part model.Message) saveWay {
	switch way := p.saveWayOf(part); way {
	case saveAs:
		if _, ok := p.source.(model.Downloader); ok {
			return saveToDownloads
		}
		return saveNone
	default:
		return way
	}
}

// saveAlbum saves the files of parts in the background, one after another,
// and tells how many and where. Those that go into the downloads are on
// their way from the start, each to be cancelled by itself.
func (p *chatPage) saveAlbum(parts []model.Message, l localization.Catalog) {
	ways := make([]saveWay, len(parts))
	for i, part := range parts {
		ways[i] = p.albumWayOf(part)
	}
	f := p.ownFiles()
	type download struct {
		ctx context.Context
		d   *fileDownload
		end func()
	}
	downloads := make([]download, len(parts))
	for i, part := range parts {
		if ways[i] != saveToDownloads {
			continue
		}
		ctx, d, end, ok := f.begin(part, p.invalidate)
		if !ok {
			// It is on its way alone, and tells of itself.
			ways[i] = saveNone
			continue
		}
		downloads[i] = download{ctx, d, end}
	}
	source := p.source
	f.wg.Go(func() {
		defer func() {
			for _, one := range downloads {
				if one.end != nil {
					one.end()
				}
			}
		}()
		defer crash.Recover("save album", func(e *crash.Panic) { p.reportMedia(e) })
		var archive *albumArchive
		if browserDownloads && len(parts) != 0 {
			var err error
			archive, err = newAlbumArchive(f)
			if err != nil {
				p.reportMedia(err)
				return
			}
			defer archive.discard()
		}
		var dirs []string
		saved := 0
		var failed error
		for i, part := range parts {
			var path string
			var err error
			switch ways[i] {
			case saveNone:
				continue
			case saveToPictures:
				ctx, cancel := context.WithTimeout(f.ctx, time.Minute)
				var data []byte
				if data, err = source.Media(ctx, part); err == nil {
					if browserDownloads {
						err = archive.add(i, savedPhotoName(data, part), bytes.NewReader(data))
					} else {
						path, err = savePhoto(data, part)
					}
				}
				cancel()
			case saveToDownloads:
				one := downloads[i]
				if one.d.cancelled.Load() {
					one.end()
					continue
				}
				path, err = source.(model.Downloader).Download(one.ctx, part, appDownloadsDir(), func(done, total int64) {
					f.progress(one.d, done, total, p.invalidate)
				})
				if browserDownloads && err == nil {
					err = one.ctx.Err()
				}
				one.end()
				if err != nil && one.d.cancelled.Load() {
					continue
				}
				if browserDownloads && err == nil {
					err = archive.addFile(i, part, path)
				}
			}
			if err != nil {
				if browserDownloads {
					// Never offer a broken or incomplete ZIP after a read or write failure.
					p.reportMedia(err)
					return
				}
				if failed == nil {
					failed = err
				}
				continue
			}
			saved++
			if dir := filepath.Dir(path); !browserDownloads && !containsString(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
		if failed != nil {
			p.reportMedia(failed)
		}
		if saved > 0 {
			destination := strings.Join(dirs, ", ")
			if browserDownloads {
				if f.ctx.Err() != nil {
					return
				}
				var err error
				destination, err = archive.download(parts[0])
				if err != nil {
					p.reportMedia(err)
					return
				}
			}
			p.reportNotice(l.Count("menu.album_saved", saved, map[string]string{"path": destination}))
		}
	})
}

type albumArchive struct {
	file   *os.File
	writer *zip.Writer
}

func newAlbumArchive(f *attachmentFiles) (*albumArchive, error) {
	dir, err := f.directory()
	if err != nil {
		return nil, err
	}
	file, err := os.CreateTemp(dir, "album-*.zip")
	if err != nil {
		return nil, err
	}
	return &albumArchive{file: file, writer: zip.NewWriter(file)}, nil
}

func (a *albumArchive) discard() {
	_ = a.file.Close()
	_ = os.Remove(a.file.Name())
}

func (a *albumArchive) download(first model.Message) (string, error) {
	if err := a.writer.Close(); err != nil {
		return "", err
	}
	if err := a.file.Close(); err != nil {
		return "", err
	}
	name := fmt.Sprintf("album_%s_%d.zip", first.Date.Local().Format("2006-01-02_15-04-05"), first.Key.MessageID)
	return name, openLocalFile(a.file.Name(), name)
}

func (a *albumArchive) addFile(index int, part model.Message, path string) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	return a.add(index, savefile.Name(part), file)
}

// Preserve album order and distinguish equal filenames. Media is usually
// already compressed, so store it directly without deflating it in Wasm.
func (a *albumArchive) add(index int, name string, r io.Reader) error {
	entry, err := a.writer.CreateHeader(&zip.FileHeader{Name: fmt.Sprintf("%02d_%s", index+1, name), Method: zip.Store})
	if err != nil {
		return err
	}
	_, err = io.Copy(entry, r)
	return err
}

func containsString(list []string, s string) bool {
	for _, one := range list {
		if one == s {
			return true
		}
	}
	return false
}

// albumSaveDialog asks whether to save the part of an album the menu was
// opened on, or the whole album.
type albumSaveDialog struct {
	modal            modal
	album, part      model.Message
	one, all, cancel surface
}

func (d *albumSaveDialog) open(album, part model.Message) {
	*d = albumSaveDialog{album: album, part: part}
	d.modal.Open()
}

func (d *albumSaveDialog) layout(gtx layout.Context, p *chatPage, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	if !d.modal.closing {
		switch {
		case d.one.Clicked(gtx):
			d.modal.Close()
			p.saveMessage(d.part, p.saveWayOf(d.part), l)
		case d.all.Clicked(gtx):
			d.modal.Close()
			p.saveAlbum(d.album.Attachments, l)
		case d.cancel.Clicked(gtx):
			d.modal.Close()
		}
	}
	d.modal.confirms(&d.all.click)
	shown := d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("album_save.title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 1)
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					text := l.Count("album_save.text", len(d.album.Attachments), nil)
					return label(gtx, text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							return textButton(gtx, &d.cancel, l.T("album_save.cancel"))
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.one, l.T("album_save.one")) }),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, &d.all, l.T("album_save.all")) }),
					)
				}),
			)
		}, defaultCardPadding)
	})
	if !shown {
		*d = albumSaveDialog{}
	}
}
