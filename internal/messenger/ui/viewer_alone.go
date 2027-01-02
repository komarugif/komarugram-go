// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// ViewerPlays reports whether the viewer plays m, or shows it, by the settings and
// by what there is to decode it; a video it does not play is for the external
// player.
func ViewerPlays(prefs *preferences.Store, m model.Message) bool {
	return m.Kind != model.MessageVideo || videoEngineBy(prefs.Global(), m) != videoExternal
}

// ViewerSpec is a window of the media viewer showing m, for a client that
// has no window of its own to open it from (cmd/cli). It goes through what
// a click on m in a chat's history would, a video playing at once; known
// are the messages of the chat the client has. m is one that is Viewable.
func ViewerSpec(prefs *preferences.Store, store model.Store, source model.ConversationStore, m model.Message, known []model.Message) appwindow.Spec {
	chat := m.Key.ChatID
	return viewerWindowSpec(prefs, store, chat, func(w *appwindow.Window) *viewerWindow {
		catalog := localization.For(prefs.Global().Language)
		window := newEmptyViewerWindow(w, prefs, source, catalog)
		v := window.viewer
		v.window = w
		if model.IsSecretDialog(chat) {
			// What is decoded of a secret chat is overwritten after.
			v.full.SetPrivate()
			v.mid.SetPrivate()
			v.thumbs.SetPrivate()
		}
		v.followSettings(prefs)
		// What it forwards and saves goes to the account's own chats.
		v.share.chats = func() []model.Chat { return model.DialogsOf(store) }
		v.share.picker.folders = store.Folders
		v.savedChat = func() int64 { return savedChatOf(store) }
		v.openAmong(chat, m, known)
		return window
	})
}

// openAmong shows m of chat in the gallery of its kind, among known, a video
// playing at once.
func (v *mediaViewer) openAmong(chat int64, m model.Message, known []model.Message) {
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
