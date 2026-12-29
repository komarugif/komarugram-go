// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/jpeg"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"gioui.org/layout"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/sendfiles"
)

// The box of files also changes the files of a message there is: it gives a
// text its first one, replaces one, alone or in an album, as Telegram
// Desktop's EditCaptionBox does, and adds to a scheduled message, which
// Telegram Desktop does not. An album that was sent takes no more files:
// Telegram has no way to add one.

// boxEdit is what the box of files does with its files, when they are not for
// a message of their own.
type boxEdit struct {
	// m is the message, or the part of an album, whose file it is; text and
	// entities are its text as the box's caption has it.
	m        model.Message
	text     string
	entities []model.Entity
	// add are the parts of a scheduled message the files join, and room how
	// many it takes.
	add  []model.ScheduledID
	room int
}

// fileEdit is a change of a message's files on its way to Telegram. The box is
// gone by then: the message shows the new file, with how far it went over it,
// as one being sent does.
type fileEdit struct {
	edit        *boxEdit
	chat        int64
	paths       []string
	documents   bool
	stop        context.CancelFunc
	done        chan error
	sent, total atomic.Int64
	// shown are the files as the message shows them meanwhile, and pictures
	// what the box showed of them, nil for a file without one: nothing else
	// has them, and the preview a message carries is a blurred one.
	shown    []model.Message
	pictures []*image.RGBA
}

// album is the kind the files must be of, AlbumNone for any.
func (e *boxEdit) album() model.AlbumType {
	if e.m.GroupedID != 0 || e.add != nil {
		return model.AlbumTypeOf(e.m)
	}
	return model.AlbumNone
}

// takes tells whether f may go where the box's files go. strict is for a file
// about to go: a video that may still be converted passes before.
func (e *boxEdit) takes(f sendfiles.File, documents, strict bool) bool {
	album := sendfiles.AlbumOf(f, sendfiles.Way{Group: true, Documents: documents})
	switch e.album() {
	case model.AlbumVisual:
		return album == sendfiles.PhotoVideoAlbum || !strict && f.Kind == sendfiles.KindVideo
	case model.AlbumFiles:
		return album == sendfiles.FileAlbum
	case model.AlbumMusic:
		return album == sendfiles.MusicAlbum
	}
	return true
}

func (e *boxEdit) title(l localization.Catalog) string {
	switch {
	case e.add != nil:
		return l.T("attachment.add")
	case e.m.Media == nil:
		return l.T("attachment.attach")
	}
	return l.T("editor.replace")
}

// canEditFile tells whether the file of m, a message of a chat of kind, may be
// changed from the composer.
func (c *messageComposer) canEditFile(m model.Message, kind model.ChatKind) bool {
	if _, ok := c.source.(model.AttachmentEditor); !ok || !c.permissions(c.chat).Any(model.SendAttachments) {
		return false
	}
	editor, ok := c.source.(model.MessageEditor)
	return ok && model.CanEditAttachment(m, kind, time.Now(), editor.EditTimeLimit())
}

// editingFile is the change of the file of the message d edits, with the text
// of the field; nil when it has none to change.
func (c *messageComposer) editingFile(d *messageDraft) *boxEdit {
	if d.editing == nil || d.sending || !c.canEditFile(*d.editing, d.editKind) {
		return nil
	}
	return &boxEdit{m: *d.editing, text: d.editor.Text(), entities: d.entities}
}

// chooseEdit asks for the files of e.
func (c *messageComposer) chooseEdit(e *boxEdit) {
	if c.choosing || c.files.Shown() {
		return
	}
	c.choosing = true
	ctx, chat, choose := c.ctx, c.chat, c.chooser
	go func() {
		defer crash.Recover("choose files", func(p *crash.Panic) {
			select {
			case c.fileResults <- fileChoice{chat: chat, menu: true, err: p}:
				c.invalidate()
			case <-ctx.Done():
			}
		})
		var filter *fileFilter
		if e.album() == model.AlbumVisual {
			filter = &mediaFilter
		}
		f := choose(ctx, filter, e.add != nil)
		f.chat, f.menu, f.edit = chat, true, e
		select {
		case c.fileResults <- f:
			c.invalidate()
		case <-ctx.Done():
		}
	}()
}

// editPaths opens the box with the files at paths for e.
func (b *filesBox) editPaths(c *messageComposer, paths []string, e *boxEdit) {
	if b.Shown() && !b.modal.closing {
		return
	}
	documents := e.m.Kind == model.MessageFile
	if e.add == nil {
		paths = paths[:min(1, len(paths))]
	} else {
		paths = paths[:min(e.room, len(paths))]
	}
	b.opening = e
	b.addPaths(c, paths, documents)
}

// begin sets the box, just opened, up for e.
func (b *filesBox) begin(e *boxEdit) {
	b.edit = e
	if e.add != nil {
		// Its caption stays as it is.
		b.caption.SetText("")
		b.modal.field = nil
		return
	}
	b.caption.SetText(e.text)
	end := b.caption.Len()
	b.caption.SetCaret(end, end)
}

// captionChanged keeps the formatting of the text under what is typed.
func (e *boxEdit) captionChanged(b *filesBox) {
	if text := b.caption.Text(); text != e.text {
		caret, _ := b.caption.Selection()
		e.entities = shiftEntities(e.text, text, e.entities, caret)
		e.text = text
	}
}

// startEditFiles sends what the box holds to the message it is for, and closes
// the box: the message tells the rest.
func (c *messageComposer) startEditFiles(l localization.Catalog) {
	b := &c.files
	e := b.edit
	editor, ok := c.source.(model.AttachmentEditor)
	if !ok || !b.ready() {
		return
	}
	for _, f := range b.files {
		if !e.takes(f.File, b.way.Documents, true) {
			b.modal.Toast(l.T("attachment.album_kind"))
			return
		}
	}
	files := model.OutgoingFiles{Documents: b.way.Documents, HighQuality: b.way.HighQuality, Group: true, Animated: boxAnimated(b.files),
		Spoilers: boxSpoilers(b.files, b.way), SilentAsVideo: c.silentAsVideo != nil && c.silentAsVideo()}
	ctx, cancel := context.WithCancel(c.ctx)
	c.fileEditSeq++
	job := &fileEdit{edit: e, chat: c.chat, documents: b.way.Documents, stop: cancel, done: make(chan error, 1)}
	text := (model.RichText{Text: e.text, Entities: e.entities}).Trimmed()
	for i, f := range b.files {
		files.Paths = append(files.Paths, f.Path)
		job.total.Add(f.Size)
		job.shown = append(job.shown, shownFile(f, fmt.Sprintf("attachment/%d/%d", c.fileEditSeq, i), b.way))
		job.pictures = append(job.pictures, f.thumb)
		if _, temporary := c.pasted[f.Path]; temporary {
			c.uploading[f.Path] = true
		}
	}
	if e.add == nil {
		job.shown[0].Text, job.shown[0].Entities = text.Text, text.Entities
	}
	job.paths = files.Paths
	c.fileEdits = append(c.fileEdits, job)
	m, add, chat, ffmpeg, invalidate := e.m, e.add, c.chat, c.ffmpegPath(), c.invalidate
	progress := func(done, total int64) {
		if total > 0 {
			job.sent.Store(done)
			job.total.Store(total)
		}
	}
	go func() {
		defer cancel()
		defer invalidate()
		defer crash.Recover("change the files of a message", func(p *crash.Panic) { job.done <- p })
		if add != nil {
			job.done <- editor.AddScheduledFiles(ctx, chat, add, files, ffmpeg, progress)
			return
		}
		_, err := editor.EditAttachment(ctx, m, model.AttachmentEdit{Path: files.Paths[0], FFmpeg: ffmpeg, Documents: files.Documents, HighQuality: files.HighQuality,
			Animated: files.IsAnimated(0), Spoiler: files.IsSpoiler(0), SilentAsVideo: files.SilentAsVideo, Text: text.Text, Entities: text.Entities}, progress)
		job.done <- err
	}()
	if d := c.draft(c.chat); d.editing != nil && sameMessage(*d.editing, e.m) {
		c.endEdit(c.chat)
	}
	b.edit = nil
	b.modal.Close()
	c.invalidate()
}

// shownFile is f, going as way says, as a message shows it before Telegram has
// it.
func shownFile(f *boxFile, id string, way sendfiles.Way) model.Message {
	m := model.Message{Kind: model.MessageFile, MediaSpoiler: f.spoiler && !way.Documents}
	m.Media = &model.MessageMedia{ID: id, FileName: f.Name, MIMEType: f.MIME, Size: f.Size, Width: f.Width, Height: f.Height, Duration: f.Duration, Title: f.Title, Performer: f.Performer}
	if !way.Documents {
		switch f.Kind {
		case sendfiles.KindPhoto:
			m.Kind = model.MessagePhoto
		case sendfiles.KindVideo:
			m.Kind = model.MessageVideo
		case sendfiles.KindAnimation:
			m.Kind = model.MessageGIF
		}
	}
	if f.Kind == sendfiles.KindMusic {
		m.Kind = model.MessageMusic
	}
	if f.shown != (image.Point{}) {
		m.Media.Width, m.Media.Height, m.Media.Duration = f.shown.X, f.shown.Y, f.long
	}
	if f.thumb != nil {
		if m.Kind == model.MessageMusic {
			// Its button shows the cover the message carries.
			var b bytes.Buffer
			if jpeg.Encode(&b, f.thumb, &jpeg.Options{Quality: 85}) == nil {
				m.Media.Preview = b.Bytes()
			}
		}
		if m.Media.Width <= 0 || m.Media.Height <= 0 {
			m.Media.Width, m.Media.Height = f.thumb.Rect.Dx(), f.thumb.Rect.Dy()
		}
	}
	return m
}

// sameMessage tells whether a and b are one message: of the scheduled, by its
// place in the queue, which keeps where its row's key may change.
func sameMessage(a, b model.Message) bool {
	if a.Scheduled != nil && b.Scheduled != nil {
		return a.Scheduled.ID == b.Scheduled.ID
	}
	return a.Key == b.Key
}

// fileEditsShown is messages, of a chat, with the files on their way to them.
func (c *messageComposer) fileEditsShown(chat int64, messages []model.Message) []model.Message {
	cloned := false
	for _, job := range c.fileEdits {
		if job.chat != chat {
			continue
		}
		at := -1
		for i, m := range messages {
			if job.edit.add == nil && sameMessage(m, job.edit.m) || job.edit.add != nil && m.Scheduled != nil && m.Scheduled.ID == job.edit.add[len(job.edit.add)-1] {
				at = i
				break
			}
		}
		if at < 0 {
			continue
		}
		if !cloned {
			messages, cloned = slices.Clone(messages), true
		}
		if job.edit.add == nil {
			messages[at] = job.over(messages[at])
			continue
		}
		// They join the message, one album with it.
		last := messages[at]
		if last.GroupedID == 0 {
			last.GroupedID = int64(last.Key.MessageID)
			messages[at].GroupedID = last.GroupedID
		}
		var added []model.Message
		for i, m := range job.shown {
			m.Key, m.Date, m.Outgoing, m.SenderID, m.SenderName = last.Key, last.Date, last.Outgoing, last.SenderID, last.SenderName
			m.Key.MessageID += model.MessageID(i + 1)
			m.GroupedID, m.Sending = last.GroupedID, true
			// Of the message's date, and of no place in the queue yet.
			m.Scheduled = &model.ScheduledMessage{Schedule: last.Scheduled.Schedule}
			m.ContentRevision = model.Revision(m)
			added = append(added, m)
		}
		messages = slices.Insert(messages, at+1, added...)
	}
	return messages
}

// over is m with the file on its way to it.
func (job *fileEdit) over(m model.Message) model.Message {
	shown := job.shown[0]
	m.Kind, m.Media, m.MediaSpoiler, m.WebPage = shown.Kind, shown.Media, shown.MediaSpoiler, nil
	m.Text, m.Entities = shown.Text, shown.Entities
	m.ContentRevision = model.Revision(m)
	return m
}

// fileEditOf is the change whose file m shows, nil for any other message.
func (c *messageComposer) fileEditOf(m model.Message) *fileEdit {
	if c == nil || m.Media == nil {
		return nil
	}
	for _, job := range c.fileEdits {
		for _, shown := range job.shown {
			if shown.Media.ID == m.Media.ID {
				return job
			}
		}
	}
	return nil
}

// fileEditPicture is the picture of the file m shows on its way, nil for
// none.
func (c *messageComposer) fileEditPicture(m model.Message) image.Image {
	if job := c.fileEditOf(m); job != nil {
		for i, shown := range job.shown {
			if shown.Media.ID == m.Media.ID && job.pictures[i] != nil {
				return job.pictures[i]
			}
		}
	}
	return nil
}

// takeFileEdits takes what came of the changes. One that failed opens its box
// again, with the files and the text as they were.
func (c *messageComposer) takeFileEdits(p *chatPage, l localization.Catalog) {
	for _, job := range slices.Clone(c.fileEdits) {
		var err error
		select {
		case err = <-job.done:
		default:
			continue
		}
		c.fileEdits = slices.DeleteFunc(c.fileEdits, func(o *fileEdit) bool { return o == job })
		c.fileEditSeq++
		if err == nil || errors.Is(err, context.Canceled) {
			c.forgetPasted(job.paths)
			continue
		}
		text := l.T("editor.failed") + ": " + editFailureText(err, l)
		if errors.Is(err, model.ErrScheduleTooSoon) {
			text = l.T("schedule.invalid")
		}
		if job.chat != c.chat || c.files.Shown() {
			c.forgetPasted(job.paths)
			p.toast.Show(text)
			continue
		}
		c.files.editPaths(c, job.paths, job.edit)
		c.files.way.Documents = job.documents
		c.files.modal.Toast(text)
	}
}

// takeEditFiles refuses files that cannot join the album they are for.
func (c *messageComposer) takeEditFiles(p *chatPage, l localization.Catalog) {
	b := &c.files
	e := b.edit
	if e == nil || !b.modal.Shown() || b.modal.closing {
		return
	}
	kept := b.files[:0:0]
	for _, f := range b.files {
		if !f.ready || e.takes(f.File, b.way.Documents, false) {
			kept = append(kept, f)
		}
	}
	if len(kept) == len(b.files) {
		return
	}
	b.files = kept
	if len(kept) == 0 {
		b.modal.Close()
		p.toast.Show(l.T("attachment.album_kind"))
	} else {
		b.modal.Toast(l.T("attachment.album_kind"))
	}
}

// attachTarget is the message of m whose file the menu changes: m, or the part
// of an album the menu was opened on.
func (p *chatPage) attachTarget(m model.Message) (part model.Message, album, ok bool) {
	if len(m.Attachments) < 2 {
		return m, false, true
	}
	part, ok = p.menuAlbumMember(m)
	return part, true, ok
}

// attachActions are what the menu of m does with its files.
func (p *chatPage) attachActions(m model.Message) []menuAction {
	if p.composer == nil || p.composer.source == nil || p.frozen.Frozen() {
		return nil
	}
	for _, part := range messageParts(m) {
		if p.composer.fileEditOf(part) != nil {
			return nil
		}
	}
	var out []menuAction
	part, album, ok := p.attachTarget(m)
	if ok && p.composer.canEditFile(part, p.kind) {
		if part.Media == nil {
			out = append(out, actionAttachFile)
		} else {
			out = append(out, actionReplaceFile)
		}
	}
	if _, editor := p.composer.source.(model.AttachmentEditor); editor && p.queue != nil && p.composer.permissions(p.chat).Any(model.SendAttachments) &&
		model.CanAddScheduledFiles(messageParts(m), p.kind, sendfiles.MaxAlbum) > 0 {
		out = append(out, actionAddFiles)
	}
	if ok && album && p.canDetach(part) {
		out = append(out, actionDetachFile)
	}
	return out
}

func (p *chatPage) canDetach(part model.Message) bool {
	if p.queue != nil {
		return part.Scheduled != nil && part.Scheduled.ID > 0
	}
	return p.rightsFor([]model.Message{part}).Delete
}

// attachDo does a, one of attachActions, and tells whether it is.
func (p *chatPage) attachDo(gtx layout.Context, a menuAction, m model.Message) bool {
	part, _, ok := p.attachTarget(m)
	switch a {
	case actionAttachFile, actionReplaceFile:
		if ok {
			p.composer.chooseEdit(&boxEdit{m: part, text: part.Text, entities: model.EditableEntities(part)})
		}
	case actionAddFiles:
		e := &boxEdit{m: messageParts(m)[0]}
		for _, part := range messageParts(m) {
			if part.Scheduled == nil {
				return true
			}
			e.add = append(e.add, part.Scheduled.ID)
		}
		e.room = sendfiles.MaxAlbum - len(e.add)
		p.composer.chooseEdit(e)
	case actionDetachFile:
		if !ok {
			return true
		}
		if p.queue != nil {
			p.queue.ask(gtx, actionDelete, []model.Message{part})
			p.queue.action.carry = captionHeir(m, part)
			return true
		}
		parts := []model.Message{part}
		p.openDeleteParts(gtx, parts, p.rightsFor(parts))
		p.deletion.carry = captionHeir(m, part)
	default:
		return false
	}
	return true
}

// carriedCaption is the caption of a part taken out of its album, which another
// part takes over: Telegram shows it as the album's.
type carriedCaption struct {
	to       model.Message
	text     string
	entities []model.Entity
}

// captionHeir is who takes the caption of part, of the album m; nil when it has
// none, or the album has another.
func captionHeir(m, part model.Message) *carriedCaption {
	if strings.TrimSpace(part.Text) == "" {
		return nil
	}
	var to *model.Message
	for i, other := range m.Attachments {
		if other.Key == part.Key {
			continue
		}
		if other.Text != "" {
			return nil
		}
		if to == nil {
			to = &m.Attachments[i]
		}
	}
	if to == nil {
		return nil
	}
	return &carriedCaption{to: *to, text: part.Text, entities: model.EditableEntities(part)}
}

// carry gives the caption over, then does remove; when that fails, the caption
// is taken back.
func (k *carriedCaption) carry(ctx context.Context, edit func(ctx context.Context, m model.Message, text string, entities []model.Entity) error, remove func() error) error {
	if k == nil {
		return remove()
	}
	if err := edit(ctx, k.to, k.text, k.entities); err != nil {
		return err
	}
	err := remove()
	if err != nil {
		undo, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
		defer cancel()
		_ = edit(undo, k.to, "", nil)
	}
	return err
}
