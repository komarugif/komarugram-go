// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/pkg/mp4"
	"komarugram/pkg/webm"
)

// The demo may be given a directory of files of one's own (-demo-dir), which
// nothing builds in: its files are the messages of a chat, its stickers are
// packs of the picker, one for each directory with some, and a file named as
// one of the demo's own (demoAssets) is shown in its place.

// DemoDirChat is the chat of the directory's files, there once UseDir took one.
const DemoDirChat = 1 << 40

// demoAssets are the files of assets/ the demo reads: the ones a directory
// may have in their place, by the same names.
const (
	assetTGS   = "stickers/sample.tgs"
	assetWebM  = "stickers/circle.webm"
	assetVideo = "video.mp4"
)

// maxDirFiles bounds what the demo takes of a directory: one pointed at by
// mistake, a home directory say, must not be read whole.
const maxDirFiles = 1000

var errDirEmpty = errors.New("no files to show")

// demoDir is a directory the demo shows.
type demoDir struct {
	root string
	// paths are the files listed, by the ID of their media.
	paths    map[string]string
	messages []model.Message
	packs    []model.PickerPack
	// video is what stands for the demo's own video, nil for none.
	video *model.MessageMedia
	// clock is the ticks of a second of its picture, the demo's own when
	// not known.
	clock uint32
}

// UseDir shows the files of dir in the demo. It is for a store just made,
// before anything reads it.
func (s *Store) UseDir(dir string) error {
	root, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	info, err := os.Stat(root)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a directory", root)
	}
	d := &demoDir{root: root, paths: map[string]string{}}
	packs := map[string]int{}
	// As of a file system of its own, which reads a root that is a link.
	err = fs.WalkDir(os.DirFS(root), ".", func(name string, e fs.DirEntry, err error) error {
		switch {
		case err != nil && name == ".":
			return err
		case err != nil:
			log.Printf("the demo's directory: %v", err)
			return nil
		case name != "." && strings.HasPrefix(e.Name(), "."):
			if e.IsDir() {
				return fs.SkipDir
			}
			return nil
		case !e.Type().IsRegular():
			return nil
		case len(d.messages) == maxDirFiles:
			log.Printf("the demo's directory: only its first %d files are shown", maxDirFiles)
			return fs.SkipAll
		}
		m, err := d.message(name)
		if err != nil {
			log.Printf("the demo's directory: %s: %v", name, err)
			return nil
		}
		m.Key = model.MessageKey{AccountID: "demo", ChatID: DemoDirChat, MessageID: model.MessageID(len(d.messages) + 1)}
		m.Date = s.created.Add(-time.Minute)
		d.messages = append(d.messages, m)
		d.paths[m.Media.ID] = filepath.Join(root, filepath.FromSlash(name))
		if name == assetVideo {
			d.video, d.clock = m.Media, demoVideoClock
			if meta, err := readMeta(d.paths[m.Media.ID], m.Media.Size, mp4.ReadMeta); err == nil {
				d.clock = meta.Timescale
			}
		}
		if m.Kind == model.MessageSticker {
			of := path.Dir(name)
			i, ok := packs[of]
			if !ok {
				i = len(d.packs)
				packs[of] = i
				title := path.Base(of)
				if of == "." {
					title = filepath.Base(root)
				}
				id := int64(dirPacks + i)
				d.packs = append(d.packs, model.PickerPack{ID: id, Title: title, Ref: *demoSetRef(id)})
			}
			// A click on the sticker shows the rest of its directory.
			m.Media.StickerSet = demoSetRef(d.packs[i].ID)
			d.packs[i].Items = append(d.packs[i].Items, model.PickerItem{ID: m.Media.ID, Emoji: "🙂", Media: model.Message{Kind: m.Kind, Media: m.Media}})
		}
		return nil
	})
	if err != nil {
		return err
	}
	if len(d.messages) == 0 {
		return fmt.Errorf("%s: %w", root, errDirEmpty)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.dir = d
	if s.histories == nil {
		s.histories = map[int64]model.History{}
	}
	s.histories[DemoDirChat] = model.History{Messages: d.messages, Revision: 1}
	s.chats = append(s.chats, model.Chat{ID: DemoDirChat, Kind: model.KindUser, Title: filepath.Base(root), ReadOutbox: demoReadOutbox})
	s.setLast(DemoDirChat, d.messages)
	model.Renumbered(s.chats)
	return nil
}

// HasDir tells whether the demo shows a directory's files.
func (s *Store) HasDir() bool { return s.dir != nil }

// message is the message Telegram would make of the file name.
func (d *demoDir) message(name string) (model.Message, error) {
	file := filepath.Join(d.root, filepath.FromSlash(name))
	info, err := os.Stat(file)
	if err != nil {
		return model.Message{}, err
	}
	f, err := sendfiles.Inspect(file)
	if err != nil {
		return model.Message{}, err
	}
	// The time goes in the ID: a file changed is another to what keeps media
	// by it.
	media := &model.MessageMedia{ID: fmt.Sprintf("demo/dir/%d/%s", info.ModTime().UnixNano(), name), FileName: f.Name, MIMEType: f.MIME,
		Size: f.Size, Width: f.Width, Height: f.Height, Duration: f.Duration, Title: f.Title, Performer: f.Performer}
	m := model.Message{SenderID: DemoDirChat, SenderName: filepath.Base(d.root), Kind: model.MessageFile, Media: media, ContentRevision: 1}
	switch ext := strings.ToLower(path.Ext(name)); {
	case ext == ".tgs":
		m.Kind, media.MIMEType, media.Width, media.Height = model.MessageSticker, "application/x-tgsticker", 512, 512
	case ext == ".webm":
		media.MIMEType = "video/webm"
		meta, err := readMeta(file, f.Size, webm.ReadMeta)
		if err != nil {
			return m, nil // As a file, which is all it can be shown as.
		}
		media.Width, media.Height, media.Duration = meta.Width, meta.Height, meta.Duration
		m.Kind = model.MessageVideo
		if meta.CodecID == "V_VP9" && !meta.Sound && stickerSized(meta.Width, meta.Height) {
			m.Kind = model.MessageSticker
		}
	case ext == ".webp" && stickerSized(f.Width, f.Height):
		m.Kind, media.MIMEType = model.MessageSticker, "image/webp"
	case f.MIME == "video/mp4" || f.MIME == "video/quicktime":
		meta, err := readMeta(file, f.Size, mp4.ReadMeta)
		if err != nil {
			return m, nil
		}
		media.Width, media.Height, media.Duration = meta.Width, meta.Height, meta.Duration
		// Without sound it is a GIF, as Telegram takes one.
		m.Kind = model.MessageGIF
		if meta.Sound {
			m.Kind = model.MessageVideo
		}
	case f.Kind == sendfiles.KindPhoto:
		m.Kind = model.MessagePhoto
	case f.Kind == sendfiles.KindAnimation:
		m.Kind = model.MessageGIF
	case f.Kind == sendfiles.KindMusic:
		m.Kind = model.MessageMusic
	}
	return m, nil
}

// stickerSized tells whether a picture w×h is of a sticker's size: one side of
// 512 and the other no longer.
func stickerSized(w, h int) bool { return w > 0 && h > 0 && max(w, h) == 512 }

func readMeta[M any](file string, size int64, read func(io.ReaderAt, int64) (*M, error)) (*M, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return read(f, size)
}

// open opens the file of the directory that media id is: one of its own, or
// one in the place of the demo's; nil for neither.
func (d *demoDir) open(id string) (*os.File, error) {
	if d == nil {
		return nil, nil
	}
	if file, ok := d.paths[id]; ok {
		return os.Open(file)
	}
	name := ""
	switch id {
	case "demo/tgs":
		name = assetTGS
	case "demo/webm":
		name = assetWebM
	case "demo/video", "demo/gifv", "demo/round":
		name = assetVideo
	default:
		return nil, nil
	}
	f, err := os.Open(filepath.Join(d.root, filepath.FromSlash(name)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	return f, err
}

// has tells whether media id is a file of the directory.
func (d *demoDir) has(id string) bool { return d != nil && d.paths[id] != "" }

// fit gives the messages that show the demo's video the size and the length
// of the one in its place.
func (d *demoDir) fit(messages []model.Message) {
	if d == nil || d.video == nil {
		return
	}
	as := func(m *model.MessageMedia) {
		if m == nil {
			return
		}
		switch m.ID {
		case "demo/video", "demo/gifv", "demo/round":
			// The demo's thumbnail is of its own video's shape.
			m.Width, m.Height, m.Size, m.Duration, m.Thumbnail = d.video.Width, d.video.Height, d.video.Size, d.video.Duration, nil
			for i := range m.RoundShapes {
				e := &m.RoundShapes[i]
				e.PTS = e.PTS * int64(d.clock) / demoVideoClock
			}
		}
	}
	for i := range messages {
		as(messages[i].Media)
		if p := messages[i].WebPage; p != nil {
			as(p.Video)
		}
	}
}
