// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"testing"
	"time"

	"gio-mw/wdk"

	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// On the account's own profile a gift's dialog hides it and pins a unique
// one, as Telegram Desktop: a hidden gift stays in the list, marked, and
// leaves the top; one pinned goes after those pinned before it. Another's
// gift offers none of it.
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
	open := func(msgID int) {
		for _, m := range p.messages {
			if m.Gift != nil && m.Gift.MsgID == msgID {
				p.openGift(m)
			}
		}
		frame()
		// Its links are at the end of the dialog, which scrolls.
		p.gift.list.Position.Offset = 1 << 20
		frame()
		frame()
	}
	// The demo pins gift 2 and hides gift 3, which only its owner sees.
	if p.messages[0].Gift.MsgID != 2 || !gift(3).Unsaved {
		t.Fatalf("the own gifts are not as Telegram lists them: first %+v", p.messages[0].Gift)
	}

	// Hiding the pinned gift unpins it.
	open(2)
	clickLabel(t, &router, l.T("gift.hide"), 0)
	frame()
	waitFor(t, "the gift to be hidden", frame, func() bool { return gift(2).Unsaved })
	if gift(2).PinnedToTop {
		t.Fatal("a hidden gift stayed pinned")
	}
	if p.gift.message.Gift.CanPin() {
		t.Fatal("a hidden gift may be pinned")
	}
	p.gift = nil

	// Pinning a unique gift shown puts it first, the only one pinned.
	open(4)
	clickLabel(t, &router, l.T("gift.pin"), 0)
	frame()
	waitFor(t, "the gift to be pinned", frame, func() bool { return gift(4).PinnedToTop })
	if p.messages[0].Gift.MsgID != 4 {
		t.Fatalf("the gift pinned is not first: %+v", p.messages[0].Gift)
	}
	p.gift = nil

	// A gift that is not unique has no pin; another's gift, nothing.
	open(1)
	if found := semanticsOf(&router).controls(semantic.Button, l.T("gift.pin")); len(found) != 0 {
		t.Fatal("a gift that is not unique may be pinned")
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
func TestRenderOwnGifts(t *testing.T) {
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
	size := image.Pt(1000, 800)
	win, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer win.Release()
	l := localization.For("ru")
	render := func(name string) {
		ops := new(op.Ops)
		for range 25 {
			ops.Reset()
			gtx := sharedContext(ops, size)
			images.BeginFrame()
			p.LayoutPage(gtx, l, true)
			images.EndFrame()
			time.Sleep(20 * time.Millisecond)
		}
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
	render("own-gifts")
	for _, shot := range []struct {
		name  string
		msgID int
	}{{"own-gift-pinned", 2}, {"own-gift-hidden", 3}, {"own-gift-unique", 4}} {
		for _, m := range p.messages {
			if m.Gift.MsgID == shot.msgID {
				p.openGift(m)
			}
		}
		p.gift.list.Position.Offset = 1 << 20
		render(shot.name)
		p.gift = nil
	}
}
