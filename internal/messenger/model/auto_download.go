// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

// Automatic downloads are those nobody asked for: of the media the history
// shows, as it comes to the screen. Which start is the user's to say
// (AutoPolicy); what they click, play or save downloads whatever the policy.
// Thumbnails, stickers and emoji are not under it.

// AutoPeer is the type of chats an AutoRule is for.
type AutoPeer uint8

const (
	AutoPrivate AutoPeer = iota
	// AutoGroups is groups and supergroups.
	AutoGroups
	AutoChannels
	AutoPeers
)

// AutoRule is which media of a type of chats download on their own.
type AutoRule struct {
	Photos bool
	// GIFs are those that play in the chat (MessageMedia.Whole); a larger
	// one plays as a video, and is under Videos.
	GIFs bool
	// Videos and Files are the videos and the documents of Limit bytes at
	// most. Music and voice messages come as they are played.
	Videos, Files bool
	Limit         int64
}

// AutoPolicy is the AutoRule of each AutoPeer.
type AutoPolicy [AutoPeers]AutoRule

// Allows tells whether media of a message of kind, of size bytes, download on
// their own. A kind under no rule does.
func (r AutoRule) Allows(kind MessageKind, media *MessageMedia) bool {
	switch {
	case kind == MessagePhoto:
		return r.Photos
	case kind == MessageGIF && media.Whole():
		return r.GIFs
	case kind == MessageVideo, kind == MessageGIF:
		return r.Videos && media.Size <= r.Limit
	case kind == MessageFile:
		return r.Files && media.Size <= r.Limit
	}
	return true
}

// ErrElsewhere is media the cache does not have while another client has the
// account, which alone can download them.
var ErrElsewhere = errors.New("media: not in the cache, and another client has the account")

// ErrNotAutomatic is media that AutoPolicy does not download on their own,
// asked for so (AutomaticDownload), and that are not in the cache.
var ErrNotAutomatic = errors.New("media: not downloaded automatically")

type automaticKey struct{}

// AutomaticDownload marks what ctx is for as asked for by nobody: a store
// reads it from the cache, and downloads it only where AutoPolicy says.
func AutomaticDownload(ctx context.Context) context.Context {
	return context.WithValue(ctx, automaticKey{}, true)
}

// IsAutomatic reports whether ctx is marked with AutomaticDownload.
func IsAutomatic(ctx context.Context) bool {
	automatic, _ := ctx.Value(automaticKey{}).(bool)
	return automatic
}

// AutoDownloader is a store that downloads the videos and files shown into
// its cache, as AutoPolicy says.
type AutoDownloader interface {
	// AutoDownload tells that the video or the file of m is on the screen,
	// and how far it went on its way into the cache, ok false when it is on
	// none. With start, it is put on its way if the policy allows and the
	// cache lacks it. A frame calls it for each it draws: one waiting for
	// its turn is dropped once no frame does.
	AutoDownload(m Message, start bool) (done, total int64, ok bool)
	// CancelAutoDownload stops that of m, which does not start again.
	CancelAutoDownload(m Message)
}

// AutoRevision is a source whose AutoPolicy changes: media it refused may be
// asked for again once the revision is another.
type AutoRevision interface{ AutoRevision() uint64 }
