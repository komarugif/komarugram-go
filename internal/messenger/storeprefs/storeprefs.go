// SPDX-License-Identifier: Unlicense OR MIT

// Package storeprefs gives a store what the settings say of its account:
// what it tells others, what its cache keeps, the parts of Local Premium.
// The clients with windows and in a terminal share it: a store told less
// would drop what the other client keeps.
package storeprefs

import (
	"log"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// Tell gives store the settings of account id. It is called again when they
// change.
func Tell(store any, prefs *preferences.Store, id string) {
	if local, ok := store.(model.LocalPremiumStore); ok {
		local.SetLocalPremium(model.LocalPremium(prefs.LocalPremiumOf(id)))
	}
	v := prefs.VisibilityOf(id)
	if j, ok := store.(model.JournalStore); ok {
		j.SetJournal(v.Journal.On, v.Journal.Days)
	}
	if g, ok := store.(model.GhostStore); ok {
		g.SetGhost(Ghost(v.Ghost))
	}
	if k, ok := store.(model.KeepStore); ok {
		k.SetKeep(model.Keep{Deleted: v.Keep.Deleted, Edits: v.Keep.Edits})
	}
}

// Ghost is what an account with Ghost Mode p tells others.
func Ghost(p preferences.Ghost) model.Ghost {
	t := p.Tells()
	return model.Ghost{SendRead: t.Read, SendOnline: t.Online, SendTyping: t.Typing, SendUploads: t.Uploads, SendRecording: t.Recording, SendStickers: t.Stickers, SendStories: t.Stories, ReadOnInteract: p.ReadOnInteract, SendLater: p.On && p.SendLater}
}

// RememberStorage tells store the channel the settings keep for Local
// Premium's lists of account id, and has the settings follow it. It is
// called once an account, before Tell: Local Premium starts looking for a
// channel. It reports whether store has such a channel.
func RememberStorage(store any, prefs *preferences.Store, id string) bool {
	storage, ok := store.(model.StorageChannels)
	if !ok {
		return false
	}
	// The store keeps the function for as long as the account runs: it
	// holds on to the settings alone, not to a window.
	storage.RememberStorage(model.StorageBinding(prefs.StorageChannelOf(id)), func(b model.StorageBinding) {
		if err := prefs.SetStorageChannelOf(id, preferences.StorageChannel(b)); err != nil {
			log.Printf("save settings: %v", err)
		}
	})
	return true
}
