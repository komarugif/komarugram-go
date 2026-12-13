// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"context"
	"errors"
)

var ErrFolderLinkLimit = errors.New("folder invitation link limit reached")

type FolderLink struct {
	URL, Title string
	Peers      []int64
}

type FolderLinkPeer struct {
	Chat      Chat
	CanInvite bool
}

type FolderLinks struct {
	Links []FolderLink
	Peers []FolderLinkPeer
}

func (f Folder) Shareable() bool {
	return len(f.Included)+len(f.Pinned) > 0 && f.FolderTypes == (FolderTypes{}) && len(f.Excluded) == 0 && !f.ExcludeRead && !f.ExcludeMuted && !f.ExcludeArchived
}

type FolderLinkManager interface {
	FolderLinks(context.Context, Folder) (FolderLinks, error)
	SaveFolderLink(ctx context.Context, folder Folder, previous *FolderLink, link FolderLink) (FolderLink, error)
	RevokeFolderLink(ctx context.Context, folder Folder, url string) error
}
