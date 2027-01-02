// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"image"
	"image/png"
	"os"
	"slices"
	"sort"
	"testing"
	"time"

	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// On the account's own profile a gift's menu, at a right click on it in
// the list, hides it and pins a unique one, and the dots of its dialog pin
// it, as Telegram Desktop; the dialog's action shows and hides it. A
// hidden gift stays in the list, marked, and leaves the top; one pinned
// goes after those pinned before it, as Telegram Desktop and Android send
// it. A drag puts the gifts pinned in another order, which Telegram is
// told; a tap on one opens it. Another's gift offers none of it.
func TestOwnGiftsShowHideAndPin(t *testing.T) {
	skipFrames(t)
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	newProfilePage(nil).attach(p)
	p.OpenOwn(store.Me())
	p.selectSection(model.SharedGifts)
	awaitShared(t, p)
	l := localization.For("en")
	var router input.Router
	now := time.Unix(1000, 0)
	frame := func() {
		settleBubble()
		ops := new(op.Ops)
		gtx := sharedContext(ops, image.Pt(1000, 800))
		gtx.Now, gtx.Source = now, router.Source()
		wdk.SetAnimationsEnabled(gtx, false)
		images.BeginFrame()
		p.LayoutPage(gtx, l, false)
		images.EndFrame()
		router.Frame(ops)
		now = now.Add(time.Second / 60)
	}
	gift := func(msgID int) *model.Gift {
		for _, m := range p.messages {
			if m.Gift != nil && m.Gift.MsgID == msgID {
				return m.Gift
			}
		}
		t.Fatalf("no gift %d among %d", msgID, len(p.messages))
		return nil
	}
	// pinned are the gifts pinned, in the order of the list.
	pinned := func() string {
		var ids []int
		for _, m := range p.messages {
			if m.Gift.PinnedToTop {
				ids = append(ids, m.Gift.MsgID)
			}
		}
		return fmt.Sprint(ids)
	}
	// order is the list, the gifts by their ids.
	order := func() string {
		var ids []int
		for _, m := range p.messages {
			ids = append(ids, m.Gift.MsgID)
		}
		return fmt.Sprint(ids)
	}
	// card is where the gift is in the list, whose cards are drawn in its
	// order.
	card := func(msgID int) f32.Point {
		frame()
		cards := semanticsOf(&router).labeled(gift(msgID).Title)
		sort.SliceStable(cards, func(i, j int) bool {
			a, b := cards[i].Desc.Bounds.Min, cards[j].Desc.Bounds.Min
			return a.Y < b.Y || a.Y == b.Y && a.X < b.X
		})
		i := slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Gift.MsgID == msgID })
		if i >= len(cards) {
			t.Fatalf("gift %d is not drawn among %d cards", msgID, len(cards))
		}
		return center(cards[i].Desc.Bounds)
	}
	rightClick := func(msgID int) {
		at := card(msgID)
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonSecondary, Position: at},
			pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		frame()
		frame()
	}
	open := func(msgID int) {
		for _, m := range p.messages {
			if m.Gift != nil && m.Gift.MsgID == msgID {
				p.openGift(m)
			}
		}
		frame()
		frame()
	}
	buttons := func(label string) int {
		return len(semanticsOf(&router).controls(semantic.Button, label))
	}
	idle := func() {
		waitFor(t, "the call on the gifts", frame, func() bool { return !p.giftOps.busy() })
	}
	// The demo pins gifts 2 and 6 and hides gift 3, which only its owner
	// sees.
	if pinned() != "[2 6]" || p.messages[0].Gift.MsgID != 2 || !gift(3).Unsaved {
		t.Fatalf("the own gifts are not as Telegram lists them: pinned %s, first %+v", pinned(), p.messages[0].Gift)
	}

	// The list's menu of a pinned gift unpins and hides it; hiding it
	// unpins it, and leaves the others pinned.
	rightClick(2)
	if buttons(l.T("gift.unpin")) != 1 || buttons(l.T("gift.menu_hide")) != 1 {
		t.Fatalf("the menu of a gift pinned is not Unpin and Hide:\n%s", semanticsOf(&router))
	}
	clickLabel(t, &router, l.T("gift.menu_hide"), 0)
	frame()
	waitFor(t, "the gift to be hidden", frame, func() bool { return gift(2).Unsaved })
	if gift(2).PinnedToTop || pinned() != "[6]" {
		t.Fatalf("hiding a gift pinned left %s pinned", pinned())
	}
	// It goes back to its place, by the date it was saved.
	if order() != "[6 1 2 3 4 5 7 8 9]" {
		t.Fatalf("the gift unpinned is not in its place: %s", order())
	}
	// A hidden gift is shown again from its menu, and cannot be pinned.
	rightClick(2)
	if buttons(l.T("gift.pin")) != 0 || buttons(l.T("gift.menu_show")) != 1 {
		t.Fatalf("the menu of a hidden gift is not Show alone:\n%s", semanticsOf(&router))
	}
	clickLabel(t, &router, l.T("gift.menu_show"), 0)
	frame()
	waitFor(t, "the gift to be shown", frame, func() bool { return !gift(2).Unsaved })

	// The dots of a unique gift's dialog pin it, after those pinned.
	open(4)
	clickLabel(t, &router, l.T("chat_menu.more"), 0)
	frame()
	frame()
	if buttons(l.T("gift.menu_hide")) != 0 {
		t.Fatal("the dialog's menu hides the gift its action hides")
	}
	clickLabel(t, &router, l.T("gift.pin"), 0)
	frame()
	waitFor(t, "the gift to be pinned", frame, func() bool { return gift(4).PinnedToTop })
	if pinned() != "[6 4]" || !p.gift.message.Gift.PinnedToTop {
		t.Fatalf("the gift pinned is not after those pinned before: %s", pinned())
	}
	// The dialog's action hides it, and shows it again.
	clickLabel(t, &router, l.T("gift.hide_from_page"), 0)
	frame()
	waitFor(t, "the gift to be hidden", frame, func() bool { return gift(4).Unsaved })
	if !p.gift.message.Gift.Unsaved || buttons(l.T("gift.show_on_page")) != 1 {
		t.Fatal("the dialog does not tell the gift hidden")
	}
	clickLabel(t, &router, l.T("gift.show_on_page"), 0)
	frame()
	waitFor(t, "the gift to be shown", frame, func() bool { return !gift(4).Unsaved })
	p.gift = nil
	frame()

	// A drag puts the gift pinned last first; Telegram keeps the order.
	rightClick(4)
	clickLabel(t, &router, l.T("gift.pin"), 0)
	frame()
	waitFor(t, "the gift to be pinned", frame, func() bool { return gift(4).PinnedToTop })
	idle()
	from, to := card(4), card(6)
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from})
	frame()
	for i := 1; i <= 4; i++ {
		at := from.Add(to.Sub(from).Mul(float32(i) / 4))
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		frame()
	}
	router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: to})
	frame()
	if pinned() != "[4 6]" {
		t.Fatalf("the drag left the gifts pinned %s", pinned())
	}
	idle()
	if p.gift != nil {
		t.Fatal("a drag opened the gift")
	}
	p.selectSection(model.SharedGifts)
	awaitShared(t, p)
	if pinned() != "[4 6]" {
		t.Fatalf("Telegram keeps the gifts pinned %s", pinned())
	}
	// Unpinned, a gift goes back to its place, as Telegram lists it.
	rightClick(4)
	clickLabel(t, &router, l.T("gift.unpin"), 0)
	frame()
	waitFor(t, "the gift to be unpinned", frame, func() bool { return !gift(4).PinnedToTop })
	idle()
	if order() != "[6 1 2 3 4 5 7 8 9]" {
		t.Fatalf("the gift unpinned is not in its place: %s", order())
	}
	p.selectSection(model.SharedGifts)
	awaitShared(t, p)
	if order() != "[6 1 2 3 4 5 7 8 9]" {
		t.Fatalf("Telegram lists the gifts %s", order())
	}
	rightClick(4)
	clickLabel(t, &router, l.T("gift.pin"), 0)
	frame()
	waitFor(t, "the gift to be pinned", frame, func() bool { return gift(4).PinnedToTop })
	idle()
	// A tap on a gift pinned opens it, as a click does.
	at := card(6)
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
	frame()
	if p.gift == nil || p.gift.message.Gift.MsgID != 6 {
		t.Fatal("a tap on a gift pinned does not open it")
	}
	p.gift = nil

	// A gift that is not unique has no menu in its dialog, which shows
	// and hides it still; another's gift, nothing.
	open(1)
	if buttons(l.T("chat_menu.more")) != 0 || buttons(l.T("gift.hide_from_page")) != 1 {
		t.Fatalf("the dialog of a gift that is not unique:\n%s", semanticsOf(&router))
	}
	p.gift = nil
	p.openGift(model.Message{Gift: &model.Gift{Unique: true}})
	if p.gift.manage != nil {
		t.Fatal("a gift Telegram does not know by its saved id is managed")
	}
}

// TestRenderOwnGifts saves the account's own gifts, one hidden and one
// pinned, and the dialogs that show, hide and pin them, with SHARED_PNG:
// SHARED_PNG=/tmp/shared saves /tmp/shared-own-gifts.png and the others.
func TestRenderOwnGifts(t *testing.T) { rendering(t, ownGiftsRender) }

func ownGiftsRender(t *testing.T) {
	prefix := os.Getenv("SHARED_PNG")
	if prefix == "" {
		t.Skip("set SHARED_PNG to a path prefix")
	}
	t.Chdir("../../..")
	store := mockstore.New(time.Now(), 0)
	var images imageOps
	p := newChatInfo(store, &images, func() {})
	defer p.Destroy()
	p.drawAvatar = avatar
	newProfilePage(nil).attach(p)
	p.OpenOwn(store.Me())
	p.selectSection(model.SharedGifts)
	awaitShared(t, p)
	size := renderSize(image.Pt(1000, 800), 1)
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	l := localization.For("ru")
	var router input.Router
	ops := new(op.Ops)
	frames := func(n int) {
		for range n {
			ops.Reset()
			gtx := sharedContext(ops, size)
			gtx.Source = router.Source()
			images.BeginFrame()
			p.LayoutPage(gtx, l, true)
			images.EndFrame()
			router.Frame(ops)
			time.Sleep(20 * time.Millisecond)
		}
	}
	// shot saves the frame drawn last.
	shot := func(name string) {
		if err := win.Frame(ops); err != nil {
			t.Fatal(err)
		}
		im := image.NewRGBA(image.Rectangle{Max: size})
		if err := win.Screenshot(im); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(prefix + "-" + name + ".png")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, im); err != nil {
			t.Fatal(err)
		}
	}
	render := func(name string) {
		frames(25)
		shot(name)
	}
	render("own-gifts")
	// A gift pinned taken over the other: as the other slides away, and
	// once it is in its place.
	cards := semanticsOf(&router).labeled("Demo Gift")
	sort.SliceStable(cards, func(i, j int) bool {
		a, b := cards[i].Desc.Bounds.Min, cards[j].Desc.Bounds.Min
		return a.Y < b.Y || a.Y == b.Y && a.X < b.X
	})
	from, to := center(cards[0].Desc.Bounds), center(cards[1].Desc.Bounds)
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from})
	frames(1)
	router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: from.Add(to).Mul(.5)},
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: to})
	frames(2)
	shot("own-gifts-drag-sliding")
	render("own-gifts-drag")
	router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: to})
	render("own-gifts-dropped")
	byID := func(msgID int) model.Message {
		i := slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Gift.MsgID == msgID })
		return p.messages[i]
	}
	// The list's menu of the gift pinned, as a right click opens it.
	g := *byID(2).Gift
	p.giftManager(&g)
	p.giftMenu = giftMenu{open: true, gift: g, at: image.Pt(330, 260), shown: giftMenuActions(g, true)}
	render("own-gift-menu")
	p.giftMenu = giftMenu{}
	for _, dialog := range []struct {
		name  string
		msgID int
	}{{"own-gift-pinned", 2}, {"own-gift-hidden", 3}, {"own-gift-unique", 4}} {
		p.openGift(byID(dialog.msgID))
		p.gift.list.Position.Offset = 1 << 20
		render(dialog.name)
		p.gift = nil
	}
	// A gift that converts to Stars, the pointer over the pill that does
	// it, and the question it asks.
	p.openGift(byID(1))
	frames(25)
	sell := semanticsOf(&router).control(t, semantic.Button, l.Count("gift.sell", 43, nil))
	router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(sell.Desc.Bounds)})
	render("own-gift-convert")
	p.gift.convert.modal.Open()
	render("own-gift-convert-sure")
	p.gift = nil
	// The menu of the dots of a unique gift's dialog.
	p.openGift(byID(4))
	p.giftMenu = giftMenu{open: true, dialog: true, gift: *byID(4).Gift, at: image.Pt(700, 70), shown: giftMenuActions(*byID(4).Gift, false)}
	render("own-gift-dialog-menu")
	p.gift, p.giftMenu = nil, giftMenu{}
}
