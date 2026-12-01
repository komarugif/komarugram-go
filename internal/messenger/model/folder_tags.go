// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

const FolderColorNone = -1

func (f Folder) TagColor() int {
	if f.Color != nil && *f.Color >= 0 && *f.Color < 7 {
		return *f.Color
	}
	return FolderColorNone
}

var ErrFolderTagsPremium = errors.New("folder tags require Telegram Premium")

type FolderTagStore interface {
	// Folders is nil until a cached or live account snapshot is available.
	FolderTagSnapshot() (enabled bool, folders []Folder)
	SetFolderTags(context.Context, bool) error
	SetFolderColor(context.Context, Folder, int) error
}
