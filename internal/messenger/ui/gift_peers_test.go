// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"testing"

	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// giftMessage is the message with the gift title of the demo's chat.
func giftMessage(t *testing.T, h *columnHarness, chat int64, title string) model.Message {
	t.Helper()
	for _, m := range h.a.store.(*mockstore.Store).History(chat).Messages {
		if m.Gift != nil && m.Gift.Title == title {
			return m
		}
	}
	t.Fatalf("chat %d has no gift %q", chat, title)
	return model.Message{}
}

// openGiftOf opens chat and the dialog of its gift title.
func (h *columnHarness) openGiftOf(chat int64, title string) *giftDialog {
	h.t.Helper()
	h.a.open(chatPick{ID: chat})
	h.frames(3)
	h.a.history.openGift(giftMessage(h.t, h, chat, title))
	h.frames(3)
	return h.a.history.gift
}

// pressPeer clicks the peer name of the gift's table, drawn over the chat,
// whose header may have a button of the same name.
func (h *columnHarness) pressPeer(name string) {
	h.t.Helper()
	found := semanticsOf(&h.router).controls(semantic.Button, name)
	if len(found) == 0 {
		h.t.Fatalf("no button %q", name)
	}
	h.finger().tap(center(found[len(found)-1].Desc.Bounds))
}

// The table of a gift names who sent it and who got it, and a click on
// either opens their info: over the gift, which is there once it closes. The
// account's own is its profile page.
func TestGiftPeersOpenProfiles(t *testing.T) {
	t.Chdir(assetsRoot)
	l := localization.For("ru")
	h := newColumnHarness(t, phoneSize)
	a := h.a
	me := a.store.Me()
	d := h.openGiftOf(2, "Ракета")
	fields := map[string]string{}
	for _, f := range d.fields {
		fields[f.label] = f.value
	}
	if fields[l.T("gift.from")] != me.Name() || fields[l.T("gift.to")] != "Анна Смирнова" {
		t.Fatalf("a gift sent tells %v", fields)
	}
	h.pressPeer("Анна Смирнова")
	h.frames(3)
	if !a.info.visible || a.info.chat.ID != 2 || a.info.openChat != nil {
		t.Fatalf("the info is open %v, of %d", a.info.visible, a.info.chat.ID)
	}
	h.escape()
	if a.info.visible || a.history.gift != d {
		t.Fatalf("after Back the info is open %v, the gift %v", a.info.visible, a.history.gift != nil)
	}
	h.pressPeer(me.Name())
	h.frames(3)
	if a.section.kind != sectionProfile {
		t.Fatalf("the account's own profile is not open: %v", a.section)
	}

	// One the account has no chat with is asked for.
	a.section = section{kind: sectionAll}
	h.openGiftOf(2, "Мишка")
	h.pressPeer("Демонстрация")
	waitFor(t, "the sender", h.frame, func() bool { return a.info.visible })
	if a.info.chat.Title != "Демонстрация" || a.info.openChat == nil {
		t.Fatalf("the info is of %+v", a.info.chat)
	}
}

// giftStranger is a store that knows no sender.
type giftStranger struct{ *mockstore.Store }

func (giftStranger) SenderChat(context.Context, model.Message) (model.Chat, error) {
	return model.Chat{}, model.ErrLinkNotFound
}

// A sender hidden is nobody to open, and one Telegram does not give is told
// of in the gift's dialog.
func TestGiftPeersUnknown(t *testing.T) {
	t.Chdir(assetsRoot)
	l := localization.For("ru")
	hidden := model.Message{Gift: &model.Gift{SenderID: 42, SenderName: "Анна", SenderHidden: true}}
	if row := giftFields(hidden, false, giftPeer{}, l)[0]; row.peer.id != 0 || row.value != l.T("gift.hidden_sender") {
		t.Errorf("a hidden sender is %+v", row)
	}
	if row := giftFields(hidden, true, giftPeer{}, l)[0]; row.peer.id != 42 {
		t.Errorf("a hidden sender is, to the gift's owner, %+v", row)
	}
	h := newColumnHarness(t, phoneSize)
	d := h.openGiftOf(2, "Мишка")
	h.a.store = giftStranger{h.a.store.(*mockstore.Store)}
	h.pressPeer("Демонстрация")
	waitFor(t, "the answer", h.frame, func() bool { return !h.a.giftPeers.busy })
	h.frames(1)
	if h.a.info.visible || d.modal.toast.Text() == "" {
		t.Errorf("the info is open %v, told %q", h.a.info.visible, d.modal.toast.Text())
	}
	if n := len(semanticsOf(&h.router).controls(semantic.Button, "Демонстрация")); n != 1 {
		t.Errorf("%d buttons with the sender", n)
	}
}
