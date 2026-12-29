// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"slices"
	"time"

	"github.com/gotd/td/telegram/uploader"
	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

var _ model.AttachmentEditor = (*Store)(nil)

// EditAttachment implements model.AttachmentEditor: the file is uploaded,
// then the message edited with it. An upload that fails leaves the message
// as it was.
func (s *Store) EditAttachment(ctx context.Context, m model.Message, edit model.AttachmentEdit, progress func(done, total int64)) (model.Message, error) {
	c := s.history
	c.mu.Lock()
	chat, _ := c.threadChat(m.Key.ChatID)
	api := c.api
	c.mu.Unlock()
	if api == nil {
		return model.Message{}, errors.New("cannot edit while offline")
	}
	f, err := sendfiles.Inspect(edit.Path)
	if err != nil {
		return model.Message{}, err
	}
	if edit.Animated {
		f = f.AsAnimation()
	}
	way := sendfiles.Way{Documents: edit.Documents, HighQuality: edit.HighQuality, SilentAsVideo: edit.SilentAsVideo}
	told := chat
	if m.Scheduled != nil {
		told = 0
	}
	media, err := s.uploadMedia(ctx, api, f, way, edit.FFmpeg, s.editUploader(api, told, uploadAction(f, way), progress), nil)
	if err != nil {
		return model.Message{}, err
	}
	if doc, ok := media.(*tg.InputMediaUploadedDocument); ok && m.GroupedID != 0 && f.Kind == sendfiles.KindVideo && !doc.ForceFile {
		// Without sound it would come back a GIF, which no album takes.
		doc.NosoundVideo = true
	}
	if edit.Spoiler {
		hideUnderSpoiler(media)
	}
	if m.Scheduled != nil {
		id := m.Scheduled.ID
		if id <= 0 {
			return model.Message{}, model.ErrEditForbidden
		}
		if err := s.editScheduled(ctx, m.Key.ChatID, id, model.ScheduledEdit{Text: &edit.Text, Entities: edit.Entities}, media); err != nil {
			return model.Message{}, err
		}
		queue, err := s.ScheduledMessages(ctx, m.Key.ChatID)
		if err != nil {
			// It is done: only what it became is not known yet.
			return m, nil
		}
		for _, item := range queue {
			if item.ID == id {
				got := item.Message
				got.Key, got.Date, got.Scheduled = m.Key, m.Date, &item
				return got, nil
			}
		}
		return m, nil
	}
	if err := s.editMessage(ctx, m.Key, edit.Text, edit.Entities, media); err != nil {
		return model.Message{}, err
	}
	return s.replacedMessage(ctx, chat, m), nil
}

// editUploader is an uploader that tells progress how far it went, and chat,
// unless 0, what the account does.
func (s *Store) editUploader(api *tg.Client, chat int64, action model.ChatAction, progress func(done, total int64)) *uploader.Uploader {
	if chat != 0 {
		s.sendAction(chat, action, 0)
	}
	return uploader.NewUploader(api).WithProgress(uploadProgress{s, chat, action, func(done, total int64) {
		if progress != nil {
			progress(done, total)
		}
	}})
}

// AddScheduledFiles implements model.AttachmentEditor. The new message is
// scheduled before the old one is deleted: a failure on the way leaves the
// old one, and never none.
func (s *Store) AddScheduledFiles(ctx context.Context, chat int64, ids []model.ScheduledID, files model.OutgoingFiles, ffmpeg string, progress func(done, total int64)) error {
	chat = s.realChat(chat)
	old, err := scheduledIDs(ids)
	if err != nil {
		return err
	}
	if len(old) == 0 || len(files.Paths) == 0 || len(old)+len(files.Paths) > sendfiles.MaxAlbum {
		return errors.New("an album holds up to ten files")
	}
	way := sendfiles.Way{Documents: files.Documents, HighQuality: files.HighQuality, Group: true}
	var added []sendfiles.File
	var total int64
	for _, path := range files.Paths {
		f, err := sendfiles.Inspect(path)
		if err != nil {
			return err
		}
		if album := sendfiles.AlbumOf(f, way); album == sendfiles.NoAlbum || len(added) > 0 && album != sendfiles.AlbumOf(added[0], way) {
			return model.ErrMediaInvalid
		}
		added = append(added, f)
		total += f.Size
	}
	// The files may take longer than one question to Telegram.
	raw, err := s.rawScheduled(ctx, chat, old)
	if err != nil {
		return err
	}
	c := s.history
	c.mu.Lock()
	api, peer := c.api, c.peers[chat]
	c.mu.Unlock()
	if api == nil {
		return errNotConnected
	}
	var fresh []tg.InputMediaClass
	var before int64
	for i, f := range added {
		up := s.editUploader(api, 0, uploadAction(f, way), func(done, _ int64) {
			if progress != nil {
				progress(min(total, before+done), total)
			}
		})
		media, err := s.uploadMedia(ctx, api, f, way, ffmpeg, up, nil)
		if err != nil {
			return err
		}
		if doc, ok := media.(*tg.InputMediaUploadedDocument); ok && f.Kind == sendfiles.KindVideo && !doc.ForceFile {
			doc.NosoundVideo = true
		}
		server, err := api.MessagesUploadMedia(ctx, &tg.MessagesUploadMediaRequest{Peer: peer.input(), Media: media})
		if err == nil {
			media, err = inputMedia(server)
		}
		if err != nil {
			return fmt.Errorf("%s: %w", f.Name, err)
		}
		if files.IsSpoiler(i) && spoilerable(f, way) {
			hideUnderSpoiler(media)
		}
		fresh = append(fresh, media)
		before += f.Size
	}
	// What was edited, moved or sent meanwhile is taken as it is now.
	if raw, err = s.rawScheduled(ctx, chat, old); err != nil {
		return err
	}
	return s.replaceScheduled(ctx, chat, peer, raw, fresh)
}

// rawScheduled are the scheduled messages ids as Telegram has them; an error
// when any of them is no more.
func (s *Store) rawScheduled(ctx context.Context, chat int64, ids []int) ([]*tg.Message, error) {
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return nil, err
	}
	defer done()
	res, err := api.MessagesGetScheduledMessages(ctx, &tg.MessagesGetScheduledMessagesRequest{Peer: peer.input(), ID: ids})
	if err != nil {
		return nil, err
	}
	found, ok := res.AsModified()
	if !ok {
		return nil, model.ErrEditForbidden
	}
	var out []*tg.Message
	for _, id := range ids {
		for _, m := range found.GetMessages() {
			if m, ok := m.(*tg.Message); ok && m.ID == id {
				out = append(out, m)
			}
		}
	}
	if len(out) != len(ids) {
		return nil, model.ErrEditForbidden
	}
	return out, nil
}

// replaceScheduled schedules the messages old with fresh after them as one
// album, for the time old have, and deletes old.
func (s *Store) replaceScheduled(ctx context.Context, chat int64, peer peerRecord, old []*tg.Message, fresh []tg.InputMediaClass) error {
	ctx, api, _, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return err
	}
	defer done()
	first := old[0]
	when := model.Schedule{At: time.Unix(int64(first.Date), 0)}
	if first.Date == scheduledWhenOnline {
		when = model.Schedule{WhenOnline: true}
	}
	if first.ScheduleRepeatPeriod != 0 {
		return model.ErrEditForbidden
	}
	if err := s.checkSchedule(peer, when); err != nil {
		return err
	}
	account := s.accountID()
	req := &tg.MessagesSendMultiMediaRequest{Peer: peer.input(), Silent: first.Silent, InvertMedia: first.InvertMedia, Noforwards: first.Noforwards}
	req.SetScheduleDate(first.Date)
	if reply := replyAgain(first); reply != nil {
		req.SetReplyTo(reply)
	}
	for _, m := range old {
		media, err := inputMedia(m.Media)
		if err != nil {
			return model.ErrMediaInvalid
		}
		content, _ := convertMessage(account, m, nil)
		if content.MediaSpoiler {
			hideUnderSpoiler(media)
		}
		req.MultiMedia = append(req.MultiMedia, tg.InputSingleMedia{Media: media, RandomID: newRandomID(), Message: m.Message, Entities: inputEntities(model.EditableEntities(content))})
	}
	for _, media := range fresh {
		req.MultiMedia = append(req.MultiMedia, tg.InputSingleMedia{Media: media, RandomID: newRandomID()})
	}
	res, err := api.MessagesSendMultiMedia(ctx, req)
	if err != nil {
		return fmt.Errorf("send: %w", err)
	}
	var sent, gone []int
	for _, m := range req.MultiMedia {
		if id := sentID(res, m.RandomID); id != 0 {
			sent = append(sent, id)
		}
	}
	for _, m := range old {
		gone = append(gone, m.ID)
	}
	removed, err := api.MessagesDeleteScheduledMessages(ctx, &tg.MessagesDeleteScheduledMessagesRequest{Peer: peer.input(), ID: gone})
	if err != nil {
		// Two of them would go: the new one is taken back.
		if len(sent) > 0 {
			undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			defer cancel()
			if _, undone := api.MessagesDeleteScheduledMessages(undo, &tg.MessagesDeleteScheduledMessagesRequest{Peer: peer.input(), ID: sent}); undone != nil {
				log.Printf("scheduled: take back the new album: %v", undone)
			}
		}
		_ = s.RefreshScheduledMessages(ctx, chat)
		return fmt.Errorf("send: %w", err)
	}
	for i, id := range gone {
		// Emoji of this device go on to the message that has their text.
		var local localEmoji
		if ok, _ := s.Cache().Get(ctx, scheduledEmojiKey(chat, id), &local); ok && len(sent) == len(req.MultiMedia) {
			if err := s.keepScheduledEmoji(ctx, chat, sent[i], local.Text, local.Entities); err != nil {
				log.Printf("scheduled emoji: %v", err)
			}
		}
	}
	// Read whole, for the two never to be seen together.
	if err := s.RefreshScheduledMessages(ctx, chat); err == nil {
		return nil
	}
	if err := s.Handle(ctx, removed); err != nil {
		return err
	}
	return s.Handle(ctx, res)
}

func (s *Store) accountID() string {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	return s.history.account
}

// replyAgain is what m replies to, for a message sent in its place.
func replyAgain(m *tg.Message) tg.InputReplyToClass {
	header, ok := m.ReplyTo.(*tg.MessageReplyHeader)
	if !ok || header.ReplyToMsgID == 0 && header.ReplyToTopID == 0 {
		return nil
	}
	reply := &tg.InputReplyToMessage{ReplyToMsgID: header.ReplyToMsgID}
	if reply.ReplyToMsgID == 0 {
		reply.ReplyToMsgID = header.ReplyToTopID
	}
	switch {
	case header.ReplyToTopID != 0:
		reply.SetTopMsgID(header.ReplyToTopID)
	case header.ForumTopic:
		reply.SetTopMsgID(header.ReplyToMsgID)
	}
	if header.Quote && header.QuoteText != "" {
		reply.SetQuoteText(header.QuoteText)
		if entities := slices.Clone(header.QuoteEntities); len(entities) > 0 {
			reply.SetQuoteEntities(entities)
		}
		reply.SetQuoteOffset(header.QuoteOffset)
	}
	return reply
}
