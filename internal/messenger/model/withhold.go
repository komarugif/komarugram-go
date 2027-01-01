// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"slices"
	"sync"
	"time"
)

// Withholder is a Store that can leave out of what it shows what is about to
// be deleted: while the deletion can be undone nothing is asked of Telegram,
// and every window of the account shows the chats and the histories as they
// will be. Each method returns what shows it again, which is called when the
// deletion was undone, was refused, or is done; more calls of it do nothing.
type Withholder interface {
	// WithholdRemoval leaves out what plan takes away: the chat, or its
	// history. The plan returned asks to clear no more than what is left
	// out; Telegram may still take what comes while it waits.
	WithholdRemoval(plan RemovalPlan) (RemovalPlan, func())
	// WithholdMessages leaves out messages of chat.
	WithholdMessages(chat int64, ids []MessageID) func()
}

// FolderWithholder is a Withholder of folders: one removed is out of Folders
// while it can be undone.
type FolderWithholder interface {
	WithholdFolder(folder int64) func()
}

// Withholding is what a Store leaves out, for a Withholder. The zero value
// leaves nothing out; it is safe for concurrent use.
type Withholding struct {
	mu    sync.Mutex
	items []*withheld
	// epoch goes up with every change: the histories' revisions have it.
	epoch uint64
	// from and out are the list asked for last and what was made of it, at
	// the epoch made: the list is asked for in every frame.
	from, out []Chat
	made      uint64
}

// withheld is a chat, its history up to a message, or some of its messages;
// the pins of some of its messages, or of all; or a folder.
type withheld struct {
	chat int64
	upTo MessageID
	ids  map[MessageID]bool
	// pins: the messages stay, and are not pinned.
	pins   bool
	folder int64
}

func (w *withheld) whole() bool { return w.upTo == 0 && w.ids == nil && !w.pins && w.folder == 0 }

func (w *withheld) hides(id MessageID) bool {
	return !w.pins && id > 0 && (id <= w.upTo || w.ids[id])
}

// Chat leaves chat out of the lists.
func (w *Withholding) Chat(chat int64) (release func()) {
	return w.add(&withheld{chat: chat})
}

// Through leaves out the history of chat up to a message.
func (w *Withholding) Through(chat int64, upTo MessageID) (release func()) {
	if upTo <= 0 {
		return func() {}
	}
	return w.add(&withheld{chat: chat, upTo: upTo})
}

// Messages leaves out messages of chat.
func (w *Withholding) Messages(chat int64, ids []MessageID) (release func()) {
	item := &withheld{chat: chat, ids: make(map[MessageID]bool, len(ids))}
	for _, id := range ids {
		item.ids[id] = true
	}
	return w.add(item)
}

// Pins leaves messages of chat out of those pinned, all when ids are none.
func (w *Withholding) Pins(chat int64, ids []MessageID) (release func()) {
	item := &withheld{chat: chat, pins: true}
	if len(ids) > 0 {
		item.ids = make(map[MessageID]bool, len(ids))
		for _, id := range ids {
			item.ids[id] = true
		}
	}
	return w.add(item)
}

// HidesPin reports whether a pinned message is left out of those pinned.
func (w *Withholding) HidesPin(key MessageKey) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return slices.ContainsFunc(w.items, func(item *withheld) bool {
		return item.chat == key.ChatID && (item.pins && (item.ids == nil || item.ids[key.MessageID]) || item.hides(key.MessageID))
	})
}

// Folder leaves a folder out.
func (w *Withholding) Folder(id int64) (release func()) { return w.add(&withheld{folder: id}) }

func (w *Withholding) hidesFolder(id int64) bool {
	return id != 0 && slices.ContainsFunc(w.items, func(item *withheld) bool { return item.folder == id })
}

// Folders are folders without those left out.
func (w *Withholding) Folders(folders []Folder) []Folder {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !slices.ContainsFunc(w.items, func(item *withheld) bool { return item.folder != 0 }) {
		return folders
	}
	return slices.DeleteFunc(slices.Clone(folders), func(f Folder) bool { return w.hidesFolder(f.ID) })
}

// FolderOrder is order, of the folders shown, with those of folders left out
// put back in their places: Telegram has them still.
func (w *Withholding) FolderOrder(folders []Folder, order []int64) []int64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, f := range folders {
		if w.hidesFolder(f.ID) && !slices.Contains(order, f.ID) {
			order = slices.Insert(slices.Clone(order), min(i, len(order)), f.ID)
		}
	}
	return order
}

func (w *Withholding) add(item *withheld) func() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.items = append(w.items, item)
	w.epoch++
	return func() {
		w.mu.Lock()
		defer w.mu.Unlock()
		if i := slices.Index(w.items, item); i >= 0 {
			w.items = slices.Delete(w.items, i, i+1)
			w.epoch++
		}
		if len(w.items) == 0 {
			w.from, w.out = nil, nil
		}
	}
}

// of are what is left out of chat, and the epoch.
func (w *Withholding) of(chat int64) (items []*withheld, epoch uint64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, item := range w.items {
		if item.chat == chat && item.folder == 0 && !item.whole() {
			items = append(items, item)
		}
	}
	return items, w.epoch
}

// Hides reports whether the message is left out of its history.
func (w *Withholding) Hides(key MessageKey) bool {
	items, _ := w.of(key.ChatID)
	return slices.ContainsFunc(items, func(item *withheld) bool { return item.hides(key.MessageID) })
}

// Revision is the revision of a history of the store as it shows it: it goes
// up with what is left out, too.
func (w *Withholding) Revision(revision uint64) uint64 {
	w.mu.Lock()
	defer w.mu.Unlock()
	return revision + w.epoch
}

// History takes what is left out from h, a copy of the history of chat, or of
// a thread in it.
func (w *Withholding) History(chat int64, h *History) {
	items, epoch := w.of(chat)
	h.Revision += epoch
	if len(items) == 0 {
		return
	}
	h.Messages = slices.DeleteFunc(slices.Clone(h.Messages), func(m Message) bool {
		return slices.ContainsFunc(items, func(item *withheld) bool { return item.hides(m.Key.MessageID) })
	})
	if slices.ContainsFunc(items, func(item *withheld) bool { return item.upTo > 0 }) {
		// All that is older is cleared too: there is nothing to load.
		h.HasOlder, h.LoadingOlder = false, false
	}
}

// Chats takes what is left out from chats, which stay as they are: the chats
// deleted, and of the others the previews and the counts of what is cleared.
// last is what is left to show as the last message of a chat, false when that
// is not known. The slice returned is the same until either changes.
func (w *Withholding) Chats(chats []Chat, last func(chat int64) (Preview, time.Time, bool)) []Chat {
	w.mu.Lock()
	if len(w.items) == 0 {
		w.mu.Unlock()
		return chats
	}
	if w.made == w.epoch && len(chats) > 0 && len(w.from) == len(chats) && &w.from[0] == &chats[0] {
		defer w.mu.Unlock()
		return w.out
	}
	items, epoch := slices.Clone(w.items), w.epoch
	w.mu.Unlock()

	out := make([]Chat, 0, len(chats))
	for _, c := range chats {
		gone := false
		for _, item := range items {
			switch {
			case item.chat != c.ID || item.folder != 0:
			case item.whole():
				gone = true
			case item.upTo > 0 && c.Last.ID >= 0 && c.Last.ID <= item.upTo:
				// The time keeps the chat's place in the list.
				c.Last = Preview{}
				c.Unread, c.UnreadMentions, c.UnreadReactions = 0, 0, 0
			case item.hides(c.Last.ID) || c.Last.Album != nil && item.hides(c.Last.Album.Last):
				if p, at, ok := last(c.ID); ok {
					c.Last = p
					if !at.IsZero() {
						c.LastTime = at
					}
				}
			}
		}
		if !gone {
			out = append(out, c)
		}
	}
	SortChats(out)

	w.mu.Lock()
	defer w.mu.Unlock()
	w.from, w.out, w.made = chats, out, epoch
	return out
}
