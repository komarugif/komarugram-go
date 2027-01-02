// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// assetsRoot is the root of the repository from this package.
var assetsRoot, _ = filepath.Abs("../../..")

// giftGate is the demo's shop with its payments counted, and held until
// released, or answered by fail.
type giftGate struct {
	*mockstore.Store
	payments atomic.Int32
	hold     chan struct{}
	fail     func(model.GiftOrder) error
}

func (g *giftGate) SendGift(ctx context.Context, chat int64, order model.GiftOrder) (model.GiftReceipt, error) {
	g.payments.Add(1)
	if g.hold != nil {
		<-g.hold
	}
	if g.fail != nil {
		if err := g.fail(order); err != nil {
			return model.GiftReceipt{}, err
		}
	}
	return g.Store.SendGift(ctx, chat, order)
}

// giftWindow is the demo's window with chat's gifts open.
func giftWindow(t *testing.T, size image.Point, chat int64) (*columnHarness, *giftGate) {
	t.Helper()
	// The demo's sticker is read from assets/: a failure to read it is told
	// in the chat's toast, where the gift's outcome is.
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, size)
	gate := &giftGate{Store: h.a.store.(*mockstore.Store)}
	h.a.gifts.store = gate
	h.openGifts(chat)
	return h, gate
}

func (h *columnHarness) openGifts(chat int64) {
	h.t.Helper()
	c, ok := chatByID(h.a.store.Chats(), chat)
	if !ok {
		h.t.Fatalf("the demo has no chat %d", chat)
	}
	h.a.openGiftSend(c)
	waitFor(h.t, "the gifts", h.frame, func() bool { return h.a.gifts.loaded })
	h.frames(2)
}

// chooseGift clicks the gift of the demo's catalog named name.
func (h *columnHarness) chooseGift(name string) {
	h.t.Helper()
	l := localization.For("ru")
	for _, o := range h.a.gifts.offer.Options {
		if o.Gift.Title == name {
			at := semanticsOf(&h.router).control(h.t, semantic.Button, giftOptionName(o, l)).Desc.Bounds
			h.finger().tap(center(at))
			h.frames(2)
			return
		}
	}
	h.t.Fatalf("no gift %q is offered", name)
}

func giftButtonText(price int) string {
	l := localization.For("ru")
	return l.Format("gift_send.button", map[string]string{"cost": l.Count("service.gift_for_stars", price, nil)})
}

func (h *columnHarness) press(label string) {
	h.t.Helper()
	h.finger().tap(center(semanticsOf(&h.router).control(h.t, semantic.Button, label).Desc.Bounds))
}

func (h *columnHarness) settleGift() {
	h.t.Helper()
	waitFor(h.t, "the payment's outcome", h.frame, func() bool { return h.a.gifts.paid == nil })
	h.frames(2)
}

// told is what the window tells in a toast, the open chat's or its own.
func (h *columnHarness) told() string {
	if p := h.a.pageToast(); p != nil && p.Text() != "" {
		return p.Text()
	}
	return h.a.toast.Text()
}

// lastGift is the gift of the chat's last message, nil for another.
func (h *columnHarness) lastGift(chat int64) *model.Gift {
	messages := h.a.store.(*mockstore.Store).History(chat).Messages
	if len(messages) == 0 {
		return nil
	}
	return messages[len(messages)-1].Gift
}

// A gift is chosen, words are given, it is paid once, however many times the
// button is pressed, and the chat with it opens: a user's and a channel's.
func TestSendGift(t *testing.T) {
	for _, chat := range []int64{5, 4} {
		h, gate := giftWindow(t, phoneSize, chat)
		gate.hold = make(chan struct{})
		h.chooseGift("Мишка")
		h.a.gifts.order.message.editor.SetText("Поздравляю")
		h.frames(1)
		h.press(giftButtonText(15))
		at := center(semanticsOf(&h.router).labeled(localization.For("ru").T("gift_send.sending"))[0].Desc.Bounds)
		h.finger().tap(at)
		h.finger().tap(at)
		// Locked: neither Back nor the cross takes the dialog away.
		h.escape()
		if !h.a.gifts.order.modal.Shown() || h.a.gifts.order.modal.closing {
			t.Fatal("Back closed the dialog of a payment going on")
		}
		close(gate.hold)
		h.settleGift()
		if n := gate.payments.Load(); n != 1 {
			t.Fatalf("chat %d: %d payments", chat, n)
		}
		h.frames(3)
		if h.a.gifts.shown() || h.a.selected != chat {
			t.Fatalf("chat %d: the dialogs are open %v, the chat is %d", chat, h.a.gifts.shown(), h.a.selected)
		}
		g := h.lastGift(chat)
		if g == nil || g.Title != "Мишка" || g.Message == nil || g.Message.Text != "Поздравляю" {
			t.Fatalf("chat %d: the last message has the gift %+v", chat, g)
		}
		if text := h.told(); !strings.Contains(text, "15") {
			t.Fatalf("chat %d: told %q", chat, text)
		}
	}
}

// Two clicks in one frame are one payment.
func TestSendGiftDoubleClick(t *testing.T) {
	h, gate := giftWindow(t, phoneSize, 5)
	gate.hold = make(chan struct{})
	h.chooseGift("Мишка")
	l := localization.For("ru")
	h.a.gifts.send(l)
	h.a.gifts.send(l)
	close(gate.hold)
	h.settleGift()
	if n := gate.payments.Load(); n != 1 {
		t.Fatalf("%d payments", n)
	}
}

// A payment whose outcome is not known is not made again: the button leads
// to the chat instead.
func TestSendGiftUnknown(t *testing.T) {
	h, gate := giftWindow(t, phoneSize, 5)
	gate.fail = func(model.GiftOrder) error {
		return &model.GiftError{Problem: model.GiftUnknown, Err: errors.New("connection lost")}
	}
	l := localization.For("ru")
	h.chooseGift("Мишка")
	h.press(giftButtonText(15))
	h.settleGift()
	if !h.shows(l.T("gift_send.unknown")) || h.shows(giftButtonText(15)) {
		t.Fatalf("the dialog tells:\n%s", semanticsOf(&h.router))
	}
	h.a.gifts.send(l)
	h.press(l.T("gift_send.open_chat"))
	h.frames(3)
	if h.a.gifts.shown() || h.a.selected != 5 {
		t.Fatalf("the dialogs are open %v, the chat is %d", h.a.gifts.shown(), h.a.selected)
	}
	if n := gate.payments.Load(); n != 1 {
		t.Fatalf("%d payments", n)
	}
}

// Another price is shown and waits for another click, which pays it.
func TestSendGiftPriceChanged(t *testing.T) {
	h, gate := giftWindow(t, phoneSize, 5)
	h.chooseGift("Кубок")
	h.press(giftButtonText(100))
	h.settleGift()
	h.frames(20)
	if n := gate.payments.Load(); n != 1 || h.lastGift(5) != nil {
		t.Fatalf("%d payments, the gift %+v", n, h.lastGift(5))
	}
	if !strings.Contains(h.a.gifts.order.note, "125") {
		t.Fatalf("told %q", h.a.gifts.order.note)
	}
	h.press(giftButtonText(125))
	h.settleGift()
	if g := h.lastGift(5); g == nil || g.Stars != 125 {
		t.Fatalf("the gift %+v", g)
	}
}

// Each refusal of Telegram's has a text of its own, and nothing is sent.
func TestSendGiftRefusals(t *testing.T) {
	h, _ := giftWindow(t, phoneSize, 5)
	l := localization.For("ru")
	told := map[string]string{}
	for word, problem := range mockstore.DemoGiftRefusals {
		h.chooseGift("Мишка")
		h.a.gifts.order.message.editor.SetText(word)
		h.press(giftButtonText(15))
		h.settleGift()
		text := h.a.gifts.order.note
		if !h.shows(text) || problem == model.GiftUnknown && text != l.T("gift_send.unknown") {
			t.Errorf("%s: %q is not told", word, text)
		}
		if text == "" || told[text] != "" {
			t.Errorf("%s: told %q, as %s", word, text, told[text])
		}
		told[text] = word
		h.escape()
		waitFor(t, "the dialog to close", h.frame, func() bool { return !h.a.gifts.order.modal.Shown() && h.a.gifts.offers == nil })
		h.frames(1)
	}
	if g := h.lastGift(5); g != nil {
		t.Fatalf("a gift refused is in the chat: %+v", g)
	}
	h.escape()
	if h.a.gifts.shown() {
		t.Fatal("Back did not close the gifts")
	}
}

// What cannot be sent tells why at a click, and opens nothing.
func TestGiftsNotForSale(t *testing.T) {
	h, gate := giftWindow(t, phoneSize, 5)
	h.a.gifts.offer.Premium = false
	for name, want := range map[string]string{"Звезда": "продан", "Кольцо": "Premium", "Письмо": "можно будет"} {
		h.a.gifts.modal.toast.Hide()
		if name == "Звезда" {
			// The last, under the others.
			h.a.gifts.list.Position.First = 10
			h.frames(2)
		} else {
			h.a.gifts.list.Position.First = 0
			h.frames(2)
		}
		h.chooseGift(name)
		waitFor(t, name, h.frame, func() bool { return h.a.gifts.modal.toast.Text() != "" })
		if text := h.a.gifts.modal.toast.Text(); !strings.Contains(text, want) || h.a.gifts.order.modal.Shown() {
			t.Errorf("%s: told %q, the dialog is open %v", name, text, h.a.gifts.order.modal.Shown())
		}
	}
	if n := gate.payments.Load(); n != 0 {
		t.Fatalf("%d payments", n)
	}
}

// Dropped in the middle of a payment, as after a panic, the dialogs leave no
// way to pay a second time meanwhile, and the outcome is told over the
// window.
func TestSendGiftDismissedWhilePaying(t *testing.T) {
	h, gate := giftWindow(t, phoneSize, 5)
	gate.hold = make(chan struct{})
	h.chooseGift("Мишка")
	h.press(giftButtonText(15))
	h.a.gifts.layingOut = true
	if !h.a.gifts.recoverFrame() || h.a.gifts.shown() {
		t.Fatal("the dialogs did not close")
	}
	h.openGifts(5)
	h.chooseGift("Мишка")
	h.press(giftButtonText(15))
	if n := gate.payments.Load(); n != 1 {
		t.Fatalf("%d payments at once", n)
	}
	close(gate.hold)
	h.settleGift()
	if h.told() == "" || !h.a.gifts.order.modal.Shown() {
		t.Fatalf("told %q", h.told())
	}
}

// The gift's entries are where a gift may be sent, and nowhere else.
func TestGiftEntries(t *testing.T) {
	t.Chdir(assetsRoot)
	l := localization.For("ru")
	h := newColumnHarness(t, phoneSize)
	for _, c := range []struct {
		chat                int64
		menu, footer, field bool
	}{
		{15, true, false, true}, {5, true, false, false}, {4, true, true, false}, {8, false, false, false}, {2, true, false, false}, {9, true, false, false},
	} {
		h.a.open(chatPick{ID: c.chat})
		h.frames(3)
		p := h.a.history
		menu := false
		for _, a := range p.chatMenuActions() {
			menu = menu || a == chatMenuGift
		}
		if menu != c.menu {
			t.Errorf("chat %d: the menu offers a gift: %v", c.chat, menu)
		}
		if got := h.shows(l.T("composer.gift")); got != (c.footer || c.field) {
			t.Errorf("chat %d: a button of gifts is shown: %v", c.chat, got)
		}
	}
	// The button leaves the field to what is written, as it is for Мама, who
	// has a draft, and comes back.
	h.a.open(chatPick{ID: 5})
	h.frames(2)
	h.a.history.composer.draft(5).editor.SetText("")
	h.frames(2)
	if !h.shows(l.T("gift_send.title")) {
		t.Error("no button in an empty field")
	}
	h.press(l.T("gift_send.title"))
	h.frames(2)
	if !h.a.gifts.shown() || h.a.gifts.chat.ID != 5 {
		t.Error("the button in the field opened no gifts")
	}
	h.a.gifts.dismiss()
	// A user who takes no gifts is told of, and no dialog opens.
	chat, _ := chatByID(h.a.store.Chats(), 9)
	h.a.openGiftSend(chat)
	h.frames(1)
	if h.a.gifts.shown() || h.told() != l.T("gift_send.refused") {
		t.Fatalf("the dialog is open %v, told %q", h.a.gifts.shown(), h.told())
	}
}

// giftsTaken has every chat take gifts, as a channel; it sells none.
type giftsTaken struct{ model.GiftSender }

func (giftsTaken) GiftTaker(int64) model.GiftTaker {
	return model.GiftTaker{Known: true, Offered: true, Channel: true}
}

// giftTakingStore is the demo with every chat taking gifts.
type giftTakingStore struct{ *mockstore.Store }

func (giftTakingStore) GiftTaker(chat int64) model.GiftTaker { return giftsTaken{}.GiftTaker(chat) }

// Every button of a channel's footer fits a phone, whether the account is in
// the channel or has yet to join it and may add it to News.
func TestGiftFooterFits(t *testing.T) {
	l := localization.For("ru")
	for _, left := range []bool{false, true} {
		h := newComposerHarness(t)
		h.still, h.size = true, image.Pt(360, 780)
		s := newsMembershipHarness(h, false)
		s.state.Left = left
		restrictComposer(h, model.SendPermissions{Unavailable: true, Broadcast: true, DiscussionID: 9, DirectMessagesID: 40})
		h.frame()
		h.frame()
		buttons := []string{l.T("composer.mute"), l.T("composer.discussion"), l.T("composer.gift")}
		if left {
			buttons = []string{l.T("news.add_channel"), l.T("composer.gift")}
		}
		end := 0
		for _, name := range buttons {
			at := semanticsOf(&h.router).control(t, semantic.Button, name).Desc.Bounds
			if at.Min.X < end || at.Max.X > 360 || at.Dx() < 40 {
				t.Errorf("left %v: %s is at %v, after %d", left, name, at, end)
			}
			end = at.Max.X
		}
	}
}

// With too few Stars the dialog leads to where they are sold, and asks for
// the balance again once the window is back from there.
func TestGiftBuyStars(t *testing.T) {
	h, gate := giftWindow(t, phoneSize, 5)
	l := localization.For("ru")
	var opened []string
	h.a.gifts.page.openSite = func(link string) bool { opened = append(opened, link); return true }
	h.chooseGift("Мишка")
	if h.shows(l.T("gift_send.buy_stars")) {
		t.Fatal("Stars are offered with enough of them")
	}
	h.escape()
	h.a.gifts.choose(model.GiftOption{Gift: model.Gift{ID: "107", Stars: 2500}})
	h.frames(2)
	h.press(l.T("gift_send.buy_stars"))
	h.frames(1)
	if len(opened) != 1 || opened[0] != starsShop {
		t.Fatalf("opened %v", opened)
	}
	// A refusal holds until then.
	h.press(giftButtonText(2500))
	h.settleGift()
	waitFor(t, "the gifts after the refusal", h.frame, func() bool { return h.a.gifts.offers == nil })
	if h.a.gifts.order.note == "" || !h.a.gifts.order.short {
		t.Fatal("the refusal is not told")
	}
	h.a.gifts.order.option.Gift.Stars = 900
	h.a.gifts.offer.Balance = 0
	h.a.SetFocused(false)
	h.a.SetFocused(true)
	waitFor(t, "the balance", h.frame, func() bool { return h.a.gifts.offer.Balance == 1000 })
	if h.a.gifts.order.note != "" || h.a.gifts.order.short {
		t.Fatalf("with enough Stars told %q", h.a.gifts.order.note)
	}
	h.a.gifts.order.option.Gift.Stars = 2500
	h.frames(2)
	if n := gate.payments.Load(); n != 1 {
		t.Fatalf("%d payments", n)
	}
	// Of a site the user no longer trusts, the link is asked about first, and
	// Back closes that dialog alone.
	h.a.gifts.page.openSite = func(string) bool { return false }
	h.press(l.T("gift_send.buy_stars"))
	h.frames(2)
	if h.a.gifts.page.link != starsShop {
		t.Fatalf("asked about %q", h.a.gifts.page.link)
	}
	h.escape()
	if h.a.gifts.page.link != "" || !h.a.gifts.order.modal.Shown() {
		t.Fatalf("after Back the link is %q, the gift open %v", h.a.gifts.page.link, h.a.gifts.order.modal.Shown())
	}
}

// The keyboard of a phone leaves the dialog little room, and the message
// tapped was under the end of what it showed: it is scrolled to, and stays
// where the user scrolls it.
func TestGiftMessageOverKeyboard(t *testing.T) {
	h, _ := giftWindow(t, phoneSize, 5)
	h.chooseGift("Ракета")
	d := &h.a.gifts.order
	box := func() image.Rectangle {
		return semanticsOf(&h.router).control(t, semantic.Editor, localization.For("ru").T("gift_send.message")).Desc.Bounds
	}
	h.finger().tap(center(box()))
	h.size.Y = phoneSize.Y * 3 / 5
	h.frames(4)
	inView := func() bool {
		pay := semanticsOf(&h.router).control(t, semantic.Button, giftButtonText(50)).Desc.Bounds
		at := box()
		return at.Min.Y > h.size.Y/8 && at.Max.Y <= pay.Min.Y && at.Dy() > 30
	}
	if !inView() {
		t.Fatalf("the message is at %v of a window %d high", box(), h.size.Y)
	}
	// Away from it, to see the gift, and back with what is typed.
	d.list.Position.Offset = 0
	h.frames(4)
	if d.list.Position.Offset != 0 {
		t.Fatal("the dialog does not stay where it was scrolled")
	}
	h.router.Queue(key.EditEvent{Text: "С днём рождения"})
	h.frames(4)
	if !inView() {
		t.Fatalf("typed in, the message is at %v", box())
	}
}

// A mouse that stays over the scrim closes the dialog that sends a gift, and
// then the gifts under it, a click each. They got no events while they were
// covered, so their scrim took the pointer for having left it, and dropped
// each click until the pointer went away and came back.
func TestGiftDialogsCloseByTheScrim(t *testing.T) {
	h, _ := giftWindow(t, image.Pt(1200, 800), 5)
	g := h.a.gifts
	send := func(kind pointer.Kind, buttons pointer.Buttons, at f32.Point) {
		h.router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: buttons, Position: at})
		h.frame()
	}
	click := func() {
		send(pointer.Press, pointer.ButtonPrimary, f32.Pt(60, 400))
		send(pointer.Release, 0, f32.Pt(60, 400))
		h.frames(3)
	}
	// Over the scrim, and over the gifts, where one is chosen.
	send(pointer.Move, 0, f32.Pt(60, 400))
	var card *surface
	for _, o := range g.offer.Options {
		if o.Gift.Title == "Мишка" {
			card = g.cards[o.Gift.ID]
			at := center(semanticsOf(&h.router).control(t, semantic.Button, giftOptionName(o, localization.For("ru"))).Desc.Bounds)
			send(pointer.Move, 0, at)
			h.frames(2)
			if !card.click.Hovered() {
				t.Fatal("the gift under the pointer is not hovered")
			}
			send(pointer.Press, pointer.ButtonPrimary, at)
			send(pointer.Release, 0, at)
			h.frames(2)
		}
	}
	if !g.order.modal.Shown() {
		t.Fatal("the click did not choose the gift")
	}
	send(pointer.Move, 0, f32.Pt(60, 400))
	click()
	if card.click.Hovered() {
		t.Fatal("the gift the pointer left while it was covered is still hovered")
	}
	if g.order.modal.Shown() || !g.modal.Shown() {
		t.Fatalf("after a click the gift is open %v, the gifts %v", g.order.modal.Shown(), g.modal.Shown())
	}
	click()
	if g.modal.Shown() {
		t.Fatal("a click of the pointer that stayed did not close the gifts")
	}
}

// Each Escape closes a dialog, and a tap then reaches the chat, with no frame
// but those asked for: the last frame of a dialog animating out was the last
// one, and what it covered was laid out in it with no input.
func TestGiftDialogsCloseOneAfterAnother(t *testing.T) {
	h, _ := giftWindow(t, phoneSize, 5)
	g := h.a.gifts
	h.escape()
	h.frames(3)
	h.tap("Мама")
	h.openGifts(5)
	h.animated = true
	h.chooseGift("Мишка")
	h.idle(2 * time.Second)
	escape := func() {
		h.router.Queue(key.Event{Name: key.NameEscape, State: key.Press}, key.Event{Name: key.NameEscape, State: key.Release})
		h.frame()
		h.idle(time.Second)
	}
	escape()
	if g.order.modal.Shown() || !g.modal.Shown() {
		t.Fatalf("after Escape the gift is open %v, the gifts %v", g.order.modal.Shown(), g.modal.Shown())
	}
	escape()
	if g.modal.Shown() {
		t.Fatal("the second Escape did not close the gifts")
	}
	h.finger().tap(center(semanticsOf(&h.router).labeled("Назад")[0].Desc.Bounds))
	h.idle(time.Second)
	if h.a.chatOpen() {
		t.Fatal("the tap after the dialogs did not leave the chat")
	}
}
