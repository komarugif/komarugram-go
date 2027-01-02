// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/sendfiles"
)

// fileRemoved offers to put f, taken out of the box of files to send, back in
// its place i, while that box is open, as Telegram Desktop's
// send_files_box_undo does. The last one closes the box, and is not offered.
func (c *messageComposer) fileRemoved(p *chatPage, f *boxFile, i int, l localization.Catalog) {
	if p.undo == nil || !f.ready {
		// One not read yet would stay so: its reading goes with it.
		return
	}
	b := &c.files
	box := b.generation
	open := func() bool { return b.generation == box && b.modal.Shown() && !b.modal.closing }
	key := "undo.file_removed"
	switch f.Kind {
	case sendfiles.KindPhoto:
		key = "undo.photo_removed"
	case sendfiles.KindVideo:
		key = "undo.video_removed"
	}
	p.undo.offer(undoAction{
		text:   l.T(key),
		stands: open,
		undo: func() {
			if open() && !slices.Contains(b.files, f) {
				b.files = slices.Insert(b.files, min(i, len(b.files)), f)
			}
		},
	}, l)
}
