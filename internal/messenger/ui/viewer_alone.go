// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// ViewerShows reports whether the media viewer shows what m carries.
func ViewerShows(m model.Message) bool {
	if m.StoryOf != nil {
		return m.StoryShown()
	}
	switch m.Kind {
	case model.MessagePhoto, model.MessageVideo, model.MessageGIF, model.MessageRound:
		return m.Media != nil
	}
	return false
}

// ViewerSpec is a window of the media viewer showing m, for a client that
// has no window of its own to open it from (cmd/cli). It goes through what
// a click on m in a chat's history would, a video playing at once; known
// are the messages of the chat the client has. m is one ViewerShows.
func ViewerSpec(prefs *preferences.Store, store model.Store, source model.ConversationStore, m model.Message, known []model.Message) appwindow.Spec {
	chat := m.Key.ChatID
	return viewerWindowSpec(prefs, store, chat, func(w *appwindow.Window) *viewerWindow {
		catalog := localization.For(prefs.Global().Language)
		window := newEmptyViewerWindow(w, prefs, source, catalog)
		v := window.viewer
		v.window = w
		v.followSettings(prefs)
		// What it forwards and saves goes to the account's own chats.
		v.share.chats = func() []model.Chat { return dialogsOf(store) }
		v.share.picker.folders = store.Folders
		v.savedChat = func() int64 { return savedChatOf(store) }
		switch {
		case m.StoryOf != nil:
			v.OpenChatStories(chat, m, known)
		case m.Kind == model.MessageGIF:
			v.OpenGIF(chat, m, known)
		case m.Kind == model.MessageRound:
			v.OpenRounds(m, known)
			v.autoplay, v.autoplayAt = m.Key.MessageID, -1
		case m.Kind == model.MessageVideo:
			v.OpenVideo(chat, m, known, -1)
		default:
			v.Open(chat, m, known)
		}
		return window
	})
}

// savedChatOf is the account's own chat, even before it has a dialog row.
func savedChatOf(store model.Store) int64 {
	for _, c := range store.Chats() {
		if c.Kind == model.KindSaved {
			return c.ID
		}
	}
	return store.Me().ID
}

// dialogsOf are the chats of every list, the archive's too.
func dialogsOf(store model.Store) []model.Chat {
	if store, ok := store.(interface{ FolderDialogs() []model.Chat }); ok {
		return store.FolderDialogs()
	}
	return store.Chats()
}
