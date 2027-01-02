// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"fmt"
	"slices"
	"time"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

var _ model.AttachmentEditor = (*Store)(nil)

// EditAttachment gives a message of the demo another file, within the rules
// of Telegram.
func (s *Store) EditAttachment(ctx context.Context, m model.Message, edit model.AttachmentEdit, progress func(done, total int64)) (model.Message, error) {
	if err := ctx.Err(); err != nil {
		return model.Message{}, err
	}
	f, err := sendfiles.Inspect(edit.Path)
	if err != nil {
		return model.Message{}, err
	}
	if edit.Animated {
		f = f.AsAnimation()
	}
	way := sendfiles.Way{Documents: edit.Documents, HighQuality: edit.HighQuality}
	if progress != nil {
		progress(f.Size, f.Size)
	}
	preview := videoPreviews(ctx, model.OutgoingMessage{FFmpeg: edit.FFmpeg, Files: &model.OutgoingFiles{Paths: []string{edit.Path}, Documents: edit.Documents}})[edit.Path]
	chat := m.Key.ChatID
	s.History(chat)
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	kind := model.KindUser
	for _, c := range s.chats {
		if c.ID == chat {
			kind = c.Kind
		}
	}
	change := func(old model.Message) (model.Message, error) {
		grouped := model.AlbumTypeOf(old)
		id := fmt.Sprintf("demo/attached/%d/%d", chat, time.Now().UnixNano())
		if err := s.fillFile(&old, id, f, way, preview); err != nil {
			return old, err
		}
		if old.GroupedID != 0 && model.AlbumTypeOf(old) != grouped {
			return old, model.ErrMediaInvalid
		}
		old.Text, old.Entities, old.MediaSpoiler = edit.Text, slices.Clone(edit.Entities), edit.Spoiler
		old.WebPage = nil
		old.EditedAt = time.Now()
		old.ContentRevision++
		return old, nil
	}
	if m.Scheduled != nil {
		for i, item := range s.scheduled[chat] {
			if item.ID != m.Scheduled.ID {
				continue
			}
			if item.Message, err = change(item.Message); err != nil {
				return model.Message{}, err
			}
			s.scheduled[chat][i] = item
			s.scheduledRevision++
			got := item.Message
			got.Key, got.Date, got.Scheduled = m.Key, m.Date, &item
			return got, nil
		}
		return model.Message{}, model.ErrEditForbidden
	}
	h := s.histories[chat]
	at := slices.IndexFunc(h.Messages, func(o model.Message) bool { return o.Key.MessageID == m.Key.MessageID })
	if at < 0 || !model.CanEditAttachment(h.Messages[at], kind, time.Now(), s.EditTimeLimit()) {
		return model.Message{}, model.ErrEditForbidden
	}
	got, err := change(h.Messages[at])
	if err != nil {
		return model.Message{}, err
	}
	h.Messages = slices.Clone(h.Messages)
	h.Messages[at] = got
	h.Revision++
	s.histories[chat] = h
	if at == len(h.Messages)-1 {
		s.setLast(chat, h.Messages)
	}
	return got, nil
}

// AddScheduledFiles schedules the message anew with more files, as Telegram
// has to be asked to.
func (s *Store) AddScheduledFiles(ctx context.Context, chat int64, ids []model.ScheduledID, files model.OutgoingFiles, ffmpeg string, progress func(done, total int64)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	way := sendfiles.Way{Documents: files.Documents, HighQuality: files.HighQuality, Group: true}
	previews := videoPreviews(ctx, model.OutgoingMessage{FFmpeg: ffmpeg, Files: &files})
	defer s.tellChanged()
	s.mu.Lock()
	defer s.mu.Unlock()
	queue := s.scheduled[chat]
	wanted, err := model.ScheduledSelection(queue, ids)
	if err != nil {
		return err
	}
	var album []model.Message
	var when model.Schedule
	for _, item := range queue {
		if wanted[item.ID] {
			album, when = append(album, item.Message), item.Schedule
		}
	}
	if len(album) == 0 || len(album)+len(files.Paths) > sendfiles.MaxAlbum {
		return model.ErrEditForbidden
	}
	kind := model.AlbumTypeOf(album[0])
	for i, path := range files.Paths {
		f, err := sendfiles.Inspect(path)
		if err != nil {
			return err
		}
		m := album[0]
		m.Text, m.Entities, m.EditedAt = "", nil, time.Time{}
		if err := s.fillFile(&m, fmt.Sprintf("demo/added/%d/%d/%d", chat, time.Now().UnixNano(), i), f, way, previews[path]); err != nil {
			return err
		}
		if model.AlbumTypeOf(m) != kind {
			return model.ErrMediaInvalid
		}
		m.MediaSpoiler = files.IsSpoiler(i)
		album = append(album, m)
	}
	group := time.Now().UnixNano()
	for i := range album {
		album[i].GroupedID = group
	}
	s.scheduled[chat] = slices.DeleteFunc(slices.Clone(queue), func(m model.ScheduledMessage) bool { return wanted[m.ID] })
	s.schedule(chat, when, album)
	return nil
}
