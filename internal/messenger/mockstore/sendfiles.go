// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"fmt"
	"os"
	"slices"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

// appendFiles adds the files of out to the history h of chat, as messages
// as Telegram would make of them: an album is messages of one group, the
// caption on the one the box puts it on. The photos are made ready as they
// would be sent, so the demo shows what went out. s.mu must be held.
func (s *Store) appendFiles(chat int64, h model.History, first model.MessageID, out model.OutgoingMessage) error {
	way := sendfiles.Way{Documents: out.Files.Documents, Group: out.Files.Group, HighQuality: out.Files.HighQuality}
	files := make([]sendfiles.File, 0, len(out.Files.Paths))
	for i, path := range out.Files.Paths {
		f, err := sendfiles.Inspect(path)
		if err != nil {
			return fmt.Errorf("%s: %w", path, err)
		}
		if out.Files.IsAnimated(i) {
			f = f.AsAnimation()
		}
		files = append(files, f)
	}
	groups := sendfiles.Divide(files, way)
	captioned, captionedFile := sendfiles.CaptionTarget(groups)
	messages := make([]model.Message, 0, len(files))
	id := first
	now := time.Now()
	for gi, g := range groups {
		album := int64(0)
		if len(g.Files) > 1 {
			album = out.RandomID + int64(gi) + 1
		}
		for fi, f := range g.Files {
			m := model.Message{Key: model.MessageKey{AccountID: "demo", ChatID: chat, MessageID: id}, Outgoing: true, Date: now, SenderID: s.me.ID, ContentRevision: 1, ReplyToMessageID: out.ReplyTo, GroupedID: album}
			if gi == captioned && fi == captionedFile {
				m.Text, m.Entities = out.Text, out.Entities
			}
			if err := s.fillFile(&m, sentMediaID(chat, id, out), f, way); err != nil {
				return err
			}
			messages = append(messages, m)
			id++
		}
	}
	if !out.Schedule.IsZero() {
		s.schedule(chat, out.Schedule, messages)
		return nil
	}
	h.Messages = append(slices.Clone(h.Messages), messages...)
	h.Revision++
	s.histories[chat] = h
	s.setLast(chat, h.Messages)
	return nil
}

// fillFile makes f the file of m, kept as id, as Telegram would of one sent
// so. s.mu must be held.
func (s *Store) fillFile(m *model.Message, id string, f sendfiles.File, way sendfiles.Way) error {
	media := &model.MessageMedia{ID: id, FileName: f.Name, MIMEType: f.MIME, Size: f.Size}
	var data []byte
	switch {
	case f.Kind == sendfiles.KindPhoto && !way.Documents:
		photo, err := sendfiles.PreparePhoto(f.Path, way.HighQuality)
		if err != nil {
			return err
		}
		m.Kind = model.MessagePhoto
		data = photo.JPEG
		media.FileName, media.MIMEType, media.Size, media.Width, media.Height = "", "image/jpeg", int64(len(data)), photo.Width, photo.Height
	case f.Kind == sendfiles.KindAnimation && !way.Documents:
		m.Kind = model.MessageGIF
		data, _ = os.ReadFile(f.Path)
	case f.Kind == sendfiles.KindMusic:
		m.Kind = model.MessageMusic
		media.Title, media.Performer, media.Duration = f.Title, f.Performer, f.Duration
		data, _ = os.ReadFile(f.Path)
		if thumb, err := sendfiles.DocumentThumbnail(f.Cover); err == nil {
			if s.files == nil {
				s.files = map[string][]byte{}
			}
			media.Thumbnail = &model.MessageMedia{ID: media.ID + "/thumb", MIMEType: "image/jpeg"}
			s.files[media.Thumbnail.ID] = thumb
		}
	default:
		m.Kind = model.MessageFile
		// What the client reads whole is kept, for the file to open.
		if f.Size <= model.MaxMediaBytes {
			var err error
			if data, err = os.ReadFile(f.Path); err != nil {
				return err
			}
		}
	}
	m.Media = media
	if data != nil {
		if s.files == nil {
			s.files = map[string][]byte{}
		}
		s.files[media.ID] = data
	}
	return nil
}
