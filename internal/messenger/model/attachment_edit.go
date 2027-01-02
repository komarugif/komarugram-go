// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"time"
)

// AttachmentEdit is a file given to a message already sent or scheduled.
type AttachmentEdit struct {
	// Path is the file, and FFmpeg the one the user set, "" for the one found.
	Path, FFmpeg string
	// Documents sends a photo or a video as a file, and Animated a video as a
	// GIF; Spoiler hides a photo or a video.
	// SilentAsVideo keeps a video without sound one.
	Documents, HighQuality, Animated, Spoiler, SilentAsVideo bool
	// Text is the message's text from then on.
	Text     string
	Entities []Entity
}

// AttachmentEditor is a store whose messages' files the account may change
// one by one. Telegram takes no file out of a message that has no other, and
// adds none to an album that was sent.
type AttachmentEditor interface {
	// EditAttachment gives m the file of edit, in place of its own or to a
	// text without one, and blocks until Telegram has it, telling progress
	// how much of it went. It returns m as it is then, under m's key. A
	// message of the scheduled is told by its Scheduled.
	EditAttachment(ctx context.Context, m Message, edit AttachmentEdit, progress func(done, total int64)) (Message, error)
	// AddScheduledFiles adds files to the scheduled message ids are the
	// parts of. Telegram adds nothing to an album: the message is scheduled
	// anew for the same time, with all its files, and the old one deleted.
	AddScheduledFiles(ctx context.Context, chat int64, ids []ScheduledID, files OutgoingFiles, ffmpeg string, progress func(done, total int64)) error
}

// AlbumType is what an album is made of: Telegram mixes photos with videos,
// and nothing else.
type AlbumType uint8

const (
	AlbumNone AlbumType = iota
	AlbumVisual
	AlbumFiles
	AlbumMusic
)

// AlbumTypeOf is the album the file of m goes in.
func AlbumTypeOf(m Message) AlbumType {
	if m.Media == nil {
		return AlbumNone
	}
	switch m.Kind {
	case MessagePhoto, MessageVideo:
		return AlbumVisual
	case MessageFile:
		return AlbumFiles
	case MessageMusic:
		return AlbumMusic
	}
	return AlbumNone
}

// CanEditAttachment tells whether m may be given another file, or its first
// one: as Telegram Desktop's HistoryItem::allowsEditMedia. One under a
// spoiler is left out, as in CanReplaceMedia.
func CanEditAttachment(m Message, kind ChatKind, now time.Time, limit time.Duration) bool {
	// What disappears once opened would come back as an ordinary file.
	if m.ViaBotID != 0 || m.MediaTTL != 0 {
		return false
	}
	switch m.Kind {
	case MessageText:
		if m.Media != nil || m.Place != nil || m.Contact != nil || m.StoryOf != nil {
			return false
		}
	case MessagePhoto, MessageVideo, MessageGIF, MessageFile, MessageMusic:
		if m.Media == nil || m.MediaSpoiler || m.StoryOf != nil {
			return false
		}
	default:
		return false
	}
	return editableNow(m, kind, now, limit)
}

// editableNow is Editable, or EditableScheduled for one of the scheduled.
func editableNow(m Message, kind ChatKind, now time.Time, limit time.Duration) bool {
	if m.Scheduled != nil {
		return m.Scheduled.ID > 0 && EditableScheduled(m, kind)
	}
	return Editable(m, kind, now, limit)
}

// CanAddScheduledFiles tells whether parts, the messages of one row of the
// scheduled, take more files: how many, 0 for none.
func CanAddScheduledFiles(parts []Message, kind ChatKind, most int) int {
	for _, m := range parts {
		if m.Scheduled == nil || m.Scheduled.ID <= 0 || m.Scheduled.Schedule.Repeat != 0 || AlbumTypeOf(m) == AlbumNone || !EditableScheduled(m, kind) {
			return 0
		}
	}
	if len(parts) == 0 {
		return 0
	}
	return max(0, most-len(parts))
}
