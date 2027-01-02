// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"

	"github.com/gotd/td/tg"
)

// SetChatArchived moves a dialog and applies Telegram's confirmed membership.
func (s *Store) SetChatArchived(ctx context.Context, chat int64, archived bool) error {
	return s.SetChatsArchived(ctx, []int64{chat}, archived)
}

func (s *Store) SetChatsArchived(ctx context.Context, chats []int64, archived bool) error {
	s.archiveWrite.Lock()
	defer s.archiveWrite.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	folderID := 0
	if archived {
		folderID = 1
	}
	c := s.history
	peers := make([]tg.InputFolderPeer, 0, len(chats))
	for _, chat := range chats {
		if !archived {
			handled, err := s.clearLocalInbox(ctx, chat, inboxArchived, false)
			if err != nil {
				return err
			}
			if handled {
				continue
			}
		}
		c.mu.Lock()
		peer := c.peers[chat]
		c.mu.Unlock()
		if peer.ID == 0 {
			return errNotConnected
		}
		peers = append(peers, tg.InputFolderPeer{Peer: peer.input(), FolderID: folderID})
	}
	if len(peers) == 0 {
		return nil
	}
	c.mu.Lock()
	api := c.api
	c.mu.Unlock()
	if api == nil {
		return errNotConnected
	}
	updates, err := api.FoldersEditPeerFolders(ctx, peers)
	if err != nil {
		return err
	}
	if err = s.Handle(ctx, updates); err != nil {
		return err
	}
	if !archived {
		for _, chat := range chats {
			if _, err := s.clearLocalInbox(ctx, chat, inboxArchived, true); err != nil {
				return err
			}
		}
	}
	return err
}
