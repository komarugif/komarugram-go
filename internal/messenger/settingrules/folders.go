// SPDX-License-Identifier: Unlicense OR MIT

package settingrules

import (
	"errors"
	"slices"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// FolderTypeKeys are the texts of the types of chats a folder has, in the
// order of FolderTypes, and FolderExcludeKeys those of what it leaves out, in
// the order of FolderExcludes.
var (
	FolderTypeKeys    = []string{"folders.contacts", "folders.noncontacts", "folders.groups", "folders.channels", "folders.bots"}
	FolderExcludeKeys = []string{"folders.muted", "folders.read", "folders.archived"}
)

// FolderTypes are the switches of the types of f.
func FolderTypes(f *model.Folder) []*bool {
	return []*bool{&f.Contacts, &f.NonContacts, &f.Groups, &f.Channels, &f.Bots}
}

// FolderExcludes are the switches of what f leaves out.
func FolderExcludes(f *model.Folder) []*bool {
	return []*bool{&f.ExcludeMuted, &f.ExcludeRead, &f.ExcludeArchived}
}

// TagNames are the colors of the folders' tags, by Telegram's index of them.
var TagNames = [...]string{"red", "orange", "violet", "green", "cyan", "blue", "pink"}

// TagText names the color of a tag, model.FolderColorNone for none.
func TagText(l localization.Catalog, color int) string {
	if color >= 0 && color < len(TagNames) {
		return l.T("folder_tags." + TagNames[color])
	}
	return l.T("folder_tags.none")
}

// SetFolderPeers makes chosen the chats of f, those it has before the types
// say so with include, or else those it leaves out. A chat is one of the two,
// and one pinned stays pinned while it is in.
func SetFolderPeers(f *model.Folder, include bool, chosen []int64) {
	without := func(ids []int64) []int64 {
		return slices.DeleteFunc(slices.Clone(ids), func(id int64) bool { return slices.Contains(chosen, id) })
	}
	if include {
		f.Excluded = without(f.Excluded)
		f.Pinned = slices.DeleteFunc(slices.Clone(f.Pinned), func(id int64) bool { return !slices.Contains(chosen, id) })
		f.Included = slices.DeleteFunc(slices.Clone(chosen), func(id int64) bool { return slices.Contains(f.Pinned, id) })
	} else {
		f.Pinned, f.Included = without(f.Pinned), without(f.Included)
		f.Excluded = slices.Clone(chosen)
	}
}

// FolderErrorKey is the text of why a folder, a new one with created, or the
// order of the folders was not saved. One saved on Telegram alone is
// model.ErrFolderCache.
func FolderErrorKey(err error, created bool) string {
	switch {
	case errors.Is(err, model.ErrFolderCache):
		return "folders.cache_failed"
	case errors.Is(err, model.ErrFolderConflict) && created:
		return "folders.conflict"
	case errors.Is(err, model.ErrFolderConflict):
		return "folders.edit_conflict"
	case errors.Is(err, model.ErrFolderPeerLimit):
		return "folders.peer_limit"
	case errors.Is(err, model.ErrFolderDefault):
		return "folders.default"
	case errors.Is(err, model.ErrFolderLimit):
		return "folders.limit"
	case errors.Is(err, model.ErrFolderOrder):
		return "folders.changed"
	}
	return "folders.failed"
}

// FolderIcons are the icons of folders offered, by the emoticons Telegram has
// for them; none, "", is the automatic one.
var FolderIcons = []string{"🐱", "📕", "💰", "🎮", "💡", "👌", "🎵", "🎨", "✈️", "⚽️", "⭐", "🎓", "🛫", "👤", "👥", "💬", "✅", "🤖", "👑", "🌹", "🏠", "❤", "🎭", "🍸", "📈", "💼", "🔔", "📢", "📁", "📋"}
