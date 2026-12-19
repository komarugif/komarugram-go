// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"testing"

	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// A location opens on a map, asked as any link; a contact Telegram knows
// opens its chat; a gift's button opens its dialog.
func TestPlaceContactAndGiftCardsOpen(t *testing.T) {
	h := newMenuHarnessOn(t, func(_ *menuStore, m []model.Message) {
		m[3].Text, m[3].Place = "", &model.Place{Lat: 55.75, Long: 37.62}
		m[1].Text, m[1].Contact = "", &model.Contact{FirstName: "Ann", Phone: "+100", UserID: 9}
		m[2].Text, m[2].Contact = "", &model.Contact{FirstName: "Plumber", Phone: "+200"}
		m[4].Text, m[4].Contact = "", &model.Contact{FirstName: "Bob", Phone: "+300", UserID: 10}
		m[0].Kind, m[0].Text = model.MessageService, ""
		m[0].Service = &model.ServiceAction{Kind: model.ServiceStarGift, Count: 15}
		m[0].Gift = &model.Gift{Title: "Bear", Stars: 15, Sticker: &model.MessageMedia{ID: "document/71", MIMEType: "application/x-tgsticker"}}
	}, func(s *menuStore) model.ConversationStore { return contactStore{s} })
	var opened []model.Message
	h.page.openSender = func(m model.Message) { opened = append(opened, m) }
	h.frames(3)
	l := localization.For("en")
	click := func(label string) {
		t.Helper()
		found := semanticsOf(&h.router).controls(semantic.Button, label)
		if len(found) == 0 {
			t.Fatalf("no button %q:\n%s", label, semanticsOf(&h.router))
		}
		h.press(pointer.ButtonPrimary, center(found[0].Desc.Bounds))
		h.frames(2)
	}
	click(l.T("gift.view"))
	if h.page.gift == nil || h.page.gift.message.Gift == nil || h.page.gift.message.Media == nil {
		t.Fatalf("the gift's button opened %+v", h.page.gift)
	}
	h.page.gift = nil
	h.frames(2)
	click(l.T("history.open_map") + ": " + l.T("history.location"))
	if want := (model.Place{Lat: 55.75, Long: 37.62}).MapURL(); h.page.link != want {
		t.Fatalf("the location asks to open %q, not %q", h.page.link, want)
	}
	h.page.link = ""
	h.page.linkModal.Hide()
	h.frames(2)
	// The card and its first button write to the contact; the second
	// would add it, which the client cannot yet, and says so.
	for _, b := range semanticsOf(&h.router).controls(semantic.Button, l.T("history.contact_message")+": Ann") {
		h.press(pointer.ButtonPrimary, center(b.Desc.Bounds))
		h.frames(2)
	}
	if len(opened) != 2 || opened[0].SenderID != 9 || opened[1].SenderID != 9 || opened[0].Key.MessageID != 2 {
		t.Fatalf("the contact opened %+v", opened)
	}
	click(l.T("history.contact_add") + ": Ann")
	if got := h.page.toast.Text(); got != l.T("history.contact_add_soon") {
		t.Fatalf("adding a contact told %q", got)
	}
	// A contact already is not offered to be added.
	if found := semanticsOf(&h.router).controls(semantic.Button, l.T("history.contact_add")+": Bob"); len(found) != 0 {
		t.Fatal("a contact is offered to be added")
	}
	// One Telegram does not know is no button.
	if found := semanticsOf(&h.router).controls(semantic.Button, l.T("history.contact_message")+": Plumber"); len(found) != 0 {
		t.Fatal("a contact of no user is a button")
	}
}

// contactStore knows Bob, 10, for a contact of the account's.
type contactStore struct{ *menuStore }

func (contactStore) IsContact(user int64) bool { return user == 10 }

// The phone of a shared contact is grouped as it is read, by its country.
func TestContactPhoneFormatted(t *testing.T) {
	for in, want := range map[string]string{
		"79001234567":     "+7 900 123 45 67",
		"+7 495 000-0000": "+7 495 000 00 00",
		"no digits":       "no digits",
	} {
		if got := contactPhone(in); got != want {
			t.Errorf("%q is %q, not %q", in, got, want)
		}
	}
}
