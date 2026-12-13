// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
	"time"
)

type FolderUpdates struct {
	Peers      []FolderInvitePeer
	CheckAfter time.Duration
	Changed    <-chan struct{} // Closed when another window replaces or dismisses this offer.
}

type FolderLeaveChoices struct {
	Peers     []FolderInvitePeer
	Suggested []int64
}

type SharedFolderActions interface {
	CheckFolderUpdates(context.Context, Folder) (FolderUpdates, error)
	ApplyFolderUpdates(context.Context, Folder, []int64) error // Empty selection dismisses the offer.
	FolderLeaveChoices(context.Context, Folder) (FolderLeaveChoices, error)
	LeaveSharedFolder(context.Context, Folder, []int64) error
}

var ErrSharedFolderSync = errors.New("Telegram accepted the folder change, local refresh failed")
