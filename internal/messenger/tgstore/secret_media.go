// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/binary"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
	"komarugram/internal/messenger/sendfiles"
	"komarugram/pkg/dcpool"
	"komarugram/pkg/mp4"
)

// Picker catalogue requests never include a dialog, draft, or search term.
// Searching a private picker is confined to the installed sets and saved GIFs.
func (s *Store) SecretPicker(ctx context.Context, tab model.PickerTab) (model.PickerPage, error) {
	return s.Picker(ctx, model.PickerRequest{Tab: tab})
}

func (s *Store) SecretMedia(ctx context.Context, m model.Message) ([]byte, error) {
	enabled, _, _ := s.SecretStatus()
	if !enabled || m.Media == nil {
		return nil, secretchat.ErrOperation
	}
	if m.Key.ChatID == 0 && !strings.HasPrefix(m.Media.ID, "secret/") && (m.Kind == model.MessageSticker || m.Kind == model.MessageGIF || m.Kind == model.MessagePhoto) {
		// A sticker set or saved GIF selected by the user. Only a public
		// catalogue item can use a cloud document reference.
		return s.Media(ctx, m)
	}
	i := s.secretInbox.Load()
	id := model.SecretChatID(m.Key.ChatID)
	if i == nil || id == 0 {
		return nil, secretchat.ErrOperation
	}
	if m.Media.Size > secretchat.PartSize && m.Kind != model.MessageSticker {
		if m.Media.Size > model.MaxMediaBytes {
			return nil, model.ErrMediaTooLarge
		}
		reader, size, closeStream, err := s.SecretStream(ctx, m)
		if err != nil {
			return nil, err
		}
		defer closeStream()
		// Read into its size at once: growing would leave copies behind.
		data := make([]byte, size)
		if _, err := io.ReadFull(io.NewSectionReader(reader, 0, size), data); err != nil {
			clear(data)
			return nil, err
		}
		return data, nil
	}
	fetch := func(ctx context.Context, dc int, loc tg.InputFileLocationClass, size int64) ([]byte, error) {
		c := s.history
		c.mu.Lock()
		pool := c.pool
		c.mu.Unlock()
		if pool == nil {
			return nil, errNotConnected
		}
		out := &cappedFile{}
		err := downloadFile(ctx, dcpool.DownloadClient(pool, ctx, dc), loc, size, out, func(time.Duration) {})
		return out.data, err
	}
	return i.Media(ctx, id, int(m.Key.MessageID), m.Media.ID, func(ctx context.Context, dc int, loc tg.InputFileLocationClass, size int64) ([]byte, error) {
		if doc, ok := loc.(*tg.InputDocumentFileLocation); ok {
			return s.fetchSecretSticker(ctx, dc, doc, size, m.Media.StickerSet, fetch)
		}
		return fetch(ctx, dc, loc, size)
	})
}

// secretItem is a sticker or a GIF of the public catalogue.
func (s *Store) secretItem(ctx context.Context, item model.PickerItem) (u secretchat.Upload, err error) {
	src := item.Media
	if src.Key.ChatID != 0 || src.Media == nil || (src.Kind != model.MessageSticker && src.Kind != model.MessageGIF) {
		return u, secretchat.ErrOperation
	}
	var sticker *secretchat.StickerDocument
	var set *model.StickerSetRef
	if src.Kind == model.MessageSticker {
		sticker, set, err = s.secretSticker(ctx, item)
		if err != nil {
			return u, err
		}
	}
	data, err := s.SecretMedia(ctx, src)
	if err != nil {
		return u, err
	}
	f := src.Media
	meta := &model.MessageMedia{Width: f.Width, Height: f.Height, FileName: filepath.Base(f.FileName), MIMEType: f.MIMEType, Size: int64(len(data)), Duration: f.Duration, Emoji: item.Emoji}
	meta.StickerSet = set
	return secretchat.Upload{Attachment: secretchat.Attachment{Kind: src.Kind, Media: meta}, Data: data, Sticker: sticker}, nil
}

// SecretFiles prepares the entire selection before committing any packet.
// None of the paths or cloud upload handles enter the private history.
func (s *Store) SecretFiles(ctx context.Context, id int64, m model.OutgoingMessage) ([]secretchat.Message, error) {
	enabled, _, _ := s.SecretStatus()
	if !enabled || !s.SecretHasInbox() {
		return nil, errNotConnected
	}
	if model.SecretChatID(id) == 0 || m.InlineChoice() != nil || m.Story != nil || len(m.Tasks) > 0 {
		return nil, secretchat.ErrOperation
	}
	op := secretchat.Operation{Kind: secretchat.SendFiles, Silent: m.Silent, ReplyTo: int(m.ReplyTo), Text: m.Text, Entities: m.Entities}
	if item := m.Item; item != nil {
		u, err := s.secretItem(ctx, *item)
		if err != nil {
			return nil, err
		}
		op.Files = []secretchat.Upload{u}
	} else {
		files := m.Files
		if files == nil {
			files = &model.OutgoingFiles{Paths: []string{m.Path}, Documents: !m.AsMedia}
		}
		if len(files.Paths) == 0 || len(files.Paths) > 100 {
			return nil, fmt.Errorf("%w: %d files", secretchat.ErrOperation, len(files.Paths))
		}
		if len(files.Spoilers) > 0 {
			return nil, fmt.Errorf("%w: a file under a spoiler", secretchat.ErrOperation)
		}
		// Prepare one file at a time inside the atomic enqueue. In particular
		// a selection never keeps a hundred converted JPEGs in memory.
		var group int64
		for index, path := range files.Paths {
			op.Files = append(op.Files, secretchat.Upload{Prepare: func() (secretchat.Upload, error) {
				if err := ctx.Err(); err != nil {
					return secretchat.Upload{}, err
				}
				u, err := secretUpload(ctx, path, m, files, index, secretchat.MaxFileSize)
				if err != nil {
					// One file stops the whole album: tell which.
					return u, fmt.Errorf("%s: %w", filepath.Base(path), err)
				}
				if files.Group && len(files.Paths) > 1 && (u.Kind == model.MessagePhoto || u.Kind == model.MessageVideo) {
					if index%10 == 0 || group == 0 {
						var b [8]byte
						rand.Read(b[:])
						group = int64(binary.LittleEndian.Uint64(b[:]))
					}
					u.Group = group
				} else {
					group = 0
				}
				return u, nil
			}})
		}
	}
	return s.SecretMessages(ctx, id, op)
}

func secretUpload(ctx context.Context, path string, m model.OutgoingMessage, files *model.OutgoingFiles, index int, left int64) (secretchat.Upload, error) {
	var u secretchat.Upload
	if len(files.TTLs) != 0 && len(files.TTLs) != len(files.Paths) {
		return u, fmt.Errorf("%w: attachment timers do not match the files", secretchat.ErrOperation)
	}
	u.TTL = files.TTL(index)
	if stat, err := os.Stat(path); err != nil {
		return u, err
	} else if stat.Size() > left {
		return u, model.ErrMediaTooLarge
	}
	f, err := sendfiles.Inspect(path)
	if err != nil {
		return u, err
	}
	meta := &model.MessageMedia{FileName: f.Name, MIMEType: f.MIME, Size: f.Size}
	u.Kind, u.Media = model.MessageFile, meta
	switch {
	case m.Voice != nil:
		u.Kind = model.MessageVoice
		meta.Duration, meta.Waveform = m.Voice.Duration, m.Voice.Waveform
		meta.FileName = "voice" + filepath.Ext(path)
	case m.Round != nil:
		u.Kind = model.MessageRound
		meta.Width, meta.Height, meta.Duration = m.Round.Side, m.Round.Side, m.Round.Duration
		meta.FileName, meta.MIMEType = "video.mp4", "video/mp4"
		if thumb, err := sendfiles.CoverThumbnail(m.Round.Thumbnail, 90); err == nil {
			secretThumbnail(&u, thumb)
		}
	case f.Kind == sendfiles.KindMusic:
		u.Kind = model.MessageMusic
		meta.Title, meta.Performer, meta.Duration = f.Title, f.Performer, f.Duration
	case !files.Documents && f.Kind == sendfiles.KindPhoto:
		photo, err := sendfiles.PreparePhoto(path, files.HighQuality)
		if err != nil {
			return u, err
		}
		u.Kind, u.Data = model.MessagePhoto, photo.JPEG
		meta.Width, meta.Height, meta.Size = photo.Width, photo.Height, int64(len(photo.JPEG))
		meta.FileName, meta.MIMEType = "photo.jpg", "image/jpeg"
		if meta.Size > left {
			return secretchat.Upload{}, model.ErrMediaTooLarge
		}
		if thumb, err := sendfiles.CoverThumbnail(u.Data, 90); err == nil {
			secretThumbnail(&u, thumb)
		}
		return u, nil
	case !files.Documents && (f.Kind == sendfiles.KindVideo || f.Kind == sendfiles.KindAnimation):
		u.Kind = model.MessageVideo
		meta.Width, meta.Height = f.Width, f.Height
		if strings.HasPrefix(f.MIME, "video/") {
			if attr, err := videoAttribute(ctx, path, m.FFmpeg); err == nil {
				meta.Width, meta.Height, meta.Duration = attr.W, attr.H, time.Duration(attr.Duration*float64(time.Second))
			} else if ctx.Err() != nil {
				return u, ctx.Err()
			} else {
				u.Kind = model.MessageFile
			}
		}
		if f.Kind == sendfiles.KindAnimation || files.IsAnimated(index) {
			u.Kind = model.MessageGIF
		}
		if u.Kind == model.MessageVideo || u.Kind == model.MessageGIF && strings.HasPrefix(f.MIME, "video/") {
			if thumb, err := sendfiles.VideoThumbnail(ctx, m.FFmpeg, path, 90); err == nil {
				secretThumbnail(&u, thumb)
			}
		}
	}
	if f.Size > left {
		return u, model.ErrMediaTooLarge
	}
	open := func() (io.ReadCloser, error) {
		file, err := os.Open(path)
		if err != nil {
			return nil, err
		}
		if u.Kind == model.MessageVideo || u.Kind == model.MessageGIF || u.Kind == model.MessageRound {
			var head [8]byte
			if _, err := file.ReadAt(head[:], 0); err == nil && string(head[4:]) == "ftyp" {
				patches, err := mp4.MetadataPatches(file, f.Size)
				if err != nil {
					// One it cannot read through goes as it is, like uploadScrubbed.
					return file, nil
				}
				return struct {
					io.Reader
					io.Closer
				}{mp4.Patched(file, f.Size, patches), file}, nil
			}
		}
		return file, nil
	}
	if f.Size > secretchat.PartSize {
		u.Open = open
		return u, nil
	}
	reader, err := open()
	if err != nil {
		return u, err
	}
	defer reader.Close()
	u.Data, err = io.ReadAll(io.LimitReader(reader, f.Size+1))
	if err == nil && int64(len(u.Data)) != f.Size {
		err = fmt.Errorf("%w: the file changed while it was read", secretchat.ErrOperation)
	}
	return u, err
}

// Keep the preview in the same encrypted layer as the file metadata.
func secretThumbnail(u *secretchat.Upload, img image.Image) {
	var b bytes.Buffer
	if img == nil || img.Bounds().Dx() > 90 || img.Bounds().Dy() > 90 || jpeg.Encode(&b, img, &jpeg.Options{Quality: 65}) != nil || b.Len() > 6000 {
		return
	}
	u.Media.Preview = b.Bytes()
	u.ThumbW, u.ThumbH = img.Bounds().Dx(), img.Bounds().Dy()
}

func (s *Store) SecretStream(ctx context.Context, m model.Message) (io.ReaderAt, int64, func(), error) {
	i := s.secretInbox.Load()
	id := model.SecretChatID(m.Key.ChatID)
	if enabled, _, _ := s.SecretStatus(); !enabled || i == nil || id == 0 || m.Media == nil {
		return nil, 0, nil, secretchat.ErrOperation
	}
	return i.Stream(ctx, id, int(m.Key.MessageID), m.Media.ID, func(ctx context.Context, dc int, loc *tg.InputEncryptedFileLocation, off int64) ([]byte, error) {
		c := s.history
		c.mu.Lock()
		pool := c.pool
		c.mu.Unlock()
		if pool == nil {
			return nil, errNotConnected
		}
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		f, err := dcpool.DownloadClient(pool, ctx, dc).UploadGetFile(ctx, &tg.UploadGetFileRequest{Location: loc, Offset: off, Limit: secretchat.PartSize, Precise: true})
		if err != nil {
			return nil, err
		}
		file, ok := f.(*tg.UploadFile)
		if !ok {
			return nil, secretchat.ErrUnsupported
		}
		return file.Bytes, nil
	})
}

func (s *Store) SecretUploadStatus(key model.MessageKey) (model.UploadStatus, bool) {
	if i := s.secretInbox.Load(); i != nil {
		return i.UploadStatus(key)
	}
	return model.UploadStatus{}, false
}

func (s *Store) CancelSecretUpload(key model.MessageKey) {
	if i := s.secretInbox.Load(); i != nil {
		i.CancelUpload(key)
	}
}
