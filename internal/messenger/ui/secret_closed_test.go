// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"slices"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/secretchat"
)

// A chat the other side closed is read, copied from and removed, and
// nothing more is sent to it.
func TestSecretClosedChat(t *testing.T) {
	skipFrames(t)
	rendering(t, func(t *testing.T) {
		h := newColumnHarness(t, phoneSize)
		a := h.a
		p := &a.secrets
		*p = *demoSecretPage("chat", secretchat.Established)
		d := p.store.(*privateDemo)
		d.state = secretchat.Chat{ID: d.state.ID, Peer: 2, State: secretchat.Closed, Kept: true, Readable: true}
		d.history = slices.Clone(d.history) // leaving wipes the page's own
		p.leave()
		h.frame()
		clickLabel(t, &h.router, a.catalog().T("secret_chat.title")+", "+d.SecretPeerName(2), 0)
		waitFor(t, "the closed chat", h.frame, func() bool { return p.page != nil && len(p.page.messages) > 0 })
		if !h.shows(d.history[0].Text) || !h.shows(a.catalog().T("secret_chat.closed_hint")) {
			t.Fatal("the closed chat does not show what was said")
		}
		if p.page.composer.permissions(p.chat.ID).Any(model.SendAll) {
			t.Fatal("a closed chat still takes messages")
		}
		actions := p.page.menuActions(p.page.messages[0])
		if slices.Contains(actions, actionReply) || !slices.Contains(actions, actionCopyText) || !slices.Contains(actions, actionDelete) {
			t.Fatal("the menu of a message in a closed chat", actions)
		}
		if got := p.page.chatMenuActions(); !slices.Equal(got, []chatMenuAction{chatMenuSearch, chatMenuDelete}) {
			t.Fatal("the menu of a closed chat", got)
		}
		p.screen = "remove"
		h.frame()
		h.tap(a.catalog().T("secret_chat.remove"))
		waitFor(t, "the chat to go", h.frame, func() bool { return slices.Contains(d.actions, secretchat.Discard) && !p.inChat() })
	})
}

// A timer keeps an attachment from being copied and saved; the rest of a
// secret chat may be, and never forwarded.
func TestSecretKeeping(t *testing.T) {
	m := model.Message{Key: model.MessageKey{ChatID: model.SecretDialogID(7), MessageID: 1}, Kind: model.MessagePhoto, NoForwards: true, Media: &model.MessageMedia{ID: "secret/7/1"}}
	p := &chatPage{}
	if !mayKeep(m) || p.saveWayOf(m) != saveToPictures {
		t.Fatal("a photo of a secret chat cannot be saved")
	}
	m.MediaSpoiler = true
	if mayKeep(m) || p.saveWayOf(m) != saveNone {
		t.Fatal("a timed photo can be saved")
	}
	m.MediaSpoiler, m.Key.ChatID = false, 7
	if mayKeep(m) {
		t.Fatal("a protected chat lost its protection")
	}
}
