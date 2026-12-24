// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"runtime"
	"testing"
	"weak"

	"gioui.org/io/input"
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
// either opens their info in the gift's place: Back goes to the gift, and the
// cross closes it all. The account's own is its profile page.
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
	if !a.info.visible || a.info.chat.ID != 2 || a.info.openChat != nil || a.history.gift != nil {
		t.Fatalf("the info is open %v, of %d, over the gift %v", a.info.visible, a.info.chat.ID, a.history.gift != nil)
	}
	h.press(l.T("settings.back"))
	h.frames(3)
	if a.info.visible || a.history.gift != d || !d.modal.Shown() {
		t.Fatalf("after Back the info is open %v, the gift %v", a.info.visible, a.history.gift != nil)
	}
	// Escape is Back too, and the cross closes the gift with the info.
	h.pressPeer("Анна Смирнова")
	h.frames(3)
	h.escape()
	h.frames(2)
	if a.info.visible || a.history.gift != d {
		t.Fatal("Escape did not go back to the gift")
	}
	h.pressPeer("Анна Смирнова")
	h.frames(3)
	h.press(l.T("viewer.close"))
	h.frames(3)
	if a.info.visible || a.history.gift != nil || len(a.info.steps) != 0 {
		t.Fatalf("after the cross the info is open %v, the gift %v, %d steps", a.info.visible, a.history.gift != nil, len(a.info.steps))
	}

	h.openGiftOf(2, "Ракета")
	h.pressPeer(me.Name())
	h.frames(3)
	if a.section.kind != sectionProfile || a.history.gift != nil {
		t.Fatalf("the account's own profile is not open: %v, the gift %v", a.section, a.history.gift != nil)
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

// openProfileGift opens the info of chat, its gifts, and the dialog of one
// from from.
func (h *columnHarness) openProfileGift(chat, from int64, name string) *giftDialog {
	h.t.Helper()
	info := h.a.info
	if !info.visible {
		c, _ := chatByID(h.a.store.Chats(), chat)
		info.Open(c)
	}
	info.selectSection(model.SharedGifts)
	waitFor(h.t, "the gifts of the profile", h.frame, func() bool { return !info.loading && len(info.messages) > 0 })
	m := info.messages[0]
	g := *m.Gift
	g.Unique, g.SenderID, g.SenderName, g.SenderHidden = false, from, name, false
	m.Gift = &g
	info.openGift(m)
	h.frames(3)
	return info.gift
}

// A profile opened from a gift of another's takes its place in the one
// dialog, and Back shows that profile again as it was: its section, where it
// was scrolled, and its gift. Each step goes back one.
func TestInfoStepsBack(t *testing.T) {
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, phoneSize)
	a := h.a
	back := localization.For("ru").T("settings.back")
	a.open(chatPick{ID: 3})
	h.frames(2)
	first := h.openProfileGift(2, 9, "Дмитрий Козлов")
	loaded := len(a.info.messages)
	h.pressPeer("Дмитрий Козлов")
	h.frames(3)
	if a.info.chat.ID != 9 || a.info.section != "" || a.info.gift != nil || len(a.info.steps) != 1 {
		t.Fatalf("shown %d, section %q, %d steps", a.info.chat.ID, a.info.section, len(a.info.steps))
	}
	h.openProfileGift(9, 5, "Мама")
	h.pressPeer("Мама")
	h.frames(3)
	if a.info.chat.ID != 5 || len(a.info.steps) != 2 {
		t.Fatalf("shown %d, %d steps", a.info.chat.ID, len(a.info.steps))
	}
	h.press(back)
	h.frames(3)
	if a.info.chat.ID != 9 || a.info.section != model.SharedGifts || a.info.gift == nil {
		t.Fatalf("a step back: %d, section %q, the gift %v", a.info.chat.ID, a.info.section, a.info.gift != nil)
	}
	// The gift, its section and the profile close by Back in turn, and the
	// next step is under them.
	h.escape()
	waitFor(t, "the gift to close", h.frame, func() bool { return a.info.gift == nil })
	h.escape()
	if a.info.chat.ID != 9 || a.info.section != "" {
		t.Fatalf("out of the section: %d, %q", a.info.chat.ID, a.info.section)
	}
	h.escape()
	h.frames(2)
	if a.info.chat.ID != 2 || a.info.section != model.SharedGifts || a.info.gift != first || len(a.info.messages) != loaded || len(a.info.steps) != 0 {
		t.Fatalf("the first: %d, section %q, %d messages of %d, %d steps", a.info.chat.ID, a.info.section, len(a.info.messages), loaded, len(a.info.steps))
	}
	if h.a.info.loading {
		t.Fatal("what the step had loaded is loaded again")
	}

	// The profile the gift was opened from is there already.
	g := h.openProfileGift(2, 2, "Анна Смирнова")
	h.pressPeer("Анна Смирнова")
	h.frames(3)
	if a.info.gift == g || a.info.section != "" || len(a.info.steps) != 0 {
		t.Fatalf("the same profile again: section %q, %d steps", a.info.section, len(a.info.steps))
	}
}

// letGo waits for what w points to to be collected: that nothing of the
// client holds it. Gio's router keeps the tags of the last frames in the
// spare room of its arrays until others are written over them, so the last
// dialog closed, of any kind, stays there: the test takes a new router.
func (h *columnHarness) letGo(what string, w weak.Pointer[giftDialog]) {
	h.t.Helper()
	h.router = input.Router{}
	waitFor(h.t, what+" to be collected", func() { h.frame(); runtime.GC() }, func() bool { return w.Value() == nil })
}

// Once there is no way back to them, the gift and the profile a step kept
// are collected: after the cross, a profile opened for something else, and
// the gift's chat left under the info.
func TestInfoStepsAreLetGo(t *testing.T) {
	t.Chdir(assetsRoot)
	for name, leave := range map[string]func(*columnHarness){
		"the cross": func(h *columnHarness) {
			h.press(localization.For("ru").T("viewer.close"))
			waitFor(h.t, "the info to close", h.frame, func() bool { return !h.a.info.visible })
		},
		"another profile": func(h *columnHarness) {
			c, _ := chatByID(h.a.store.Chats(), 12)
			h.a.info.Open(c)
		},
		"another chat": func(h *columnHarness) { h.a.open(chatPick{ID: 3}) },
		"the chat's messages": func(h *columnHarness) {
			c := h.a.info.chat
			h.a.openForwarded(c)
			waitFor(h.t, "the info to close", h.frame, func() bool { return !h.a.info.visible })
		},
	} {
		h := newColumnHarness(t, phoneSize)
		dialog := weak.Make(h.openGiftOf(2, "Ракета"))
		h.pressPeer("Анна Смирнова")
		h.frames(3)
		if dialog.Value() == nil || len(h.a.info.steps) != 1 {
			t.Fatalf("%s: the step does not keep the gift", name)
		}
		leave(h)
		h.frames(5)
		if n := len(h.a.info.steps); n != 0 {
			t.Errorf("%s: %d steps are kept", name, n)
		}
		h.letGo(name+": the gift's dialog", dialog)
	}

	// The way back is no longer than its limit, and the array of the steps
	// does not hold those dropped.
	h := newColumnHarness(t, phoneSize)
	a := h.a
	a.open(chatPick{ID: 3})
	h.frames(2)
	peers := []giftPeer{{9, "Дмитрий Козлов"}, {5, "Мама"}}
	oldest := weak.Make(h.openProfileGift(2, 12, "Екатерина"))
	h.pressPeer("Екатерина")
	h.frames(2)
	for i := range infoStepsMax {
		to := peers[i%2]
		h.openProfileGift(a.info.chat.ID, to.id, to.name)
		h.pressPeer(to.name)
		h.frames(2)
	}
	if n := len(a.info.steps); n != infoStepsMax {
		t.Fatalf("%d steps", n)
	}
	h.letGo("the oldest step", oldest)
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
