// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"slices"
	"testing"
	"time"

	"gio-mw/wdk"

	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// On the account's own profile the price of a gift that is not unique has
// a pill that converts it, once it is confirmed: the gift leaves the list,
// and its dialog closes. A unique gift, one got too long ago and one of
// another's have none.
func TestConvertOwnGift(t *testing.T) {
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
	now := time.Now()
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
	at := func(msgID int) int {
		return slices.IndexFunc(p.messages, func(m model.Message) bool { return m.Gift.MsgID == msgID })
	}
	sell := l.Count("gift.sell", 43, nil)
	buttons := func(label string) int { return len(semanticsOf(&router).controls(semantic.Button, label)) }
	open := func(msgID int) {
		p.openGift(p.messages[at(msgID)])
		frame()
		frame()
	}
	open(4)
	if buttons(sell) != 0 {
		t.Fatal("a unique gift is offered to be converted")
	}
	p.gift = nil
	before := len(p.messages)
	open(1)
	clickLabel(t, &router, sell, 0)
	frame()
	frame()
	if !p.gift.convert.modal.Shown() {
		t.Fatal("converting a gift does not ask")
	}
	// Escape goes back to the gift, not out of it.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	waitFor(t, "the question to close", frame, func() bool { return !p.gift.convert.modal.Shown() })
	if p.gift.modal.closing || len(p.messages) != before {
		t.Fatal("refusing to convert a gift closed it")
	}
	clickLabel(t, &router, sell, 0)
	frame()
	frame()
	clickLabel(t, &router, l.T("gift.convert"), 0)
	waitFor(t, "the gift to be converted", frame, func() bool { return at(1) < 0 })
	waitFor(t, "its dialog to close", frame, func() bool { return p.gift == nil })
	if len(p.messages) != before-1 {
		t.Fatalf("%d gifts of %d are left", len(p.messages), before)
	}

	// The time to convert it goes by while its dialog is open.
	open(5)
	if buttons(sell) != 1 {
		t.Fatal("the next gift is not offered")
	}
	now = p.gift.message.Date.Add(store.ConvertPeriod() + time.Second)
	frame()
	frame()
	if buttons(sell) != 0 {
		t.Fatal("a gift is offered to be converted past its time")
	}
}

// A gift of the history is converted from its dialog, and its card tells
// the Stars it gave.
func TestConvertHistoryGift(t *testing.T) {
	skipFrames(t)
	store := mockstore.New(time.Now(), 0)
	const chat = 2
	received := func() (got, sent model.Message) {
		for _, m := range store.History(chat).Messages {
			if m.Gift != nil && !m.Gift.Unique {
				if m.Outgoing {
					sent = m
				} else {
					got = m
				}
			}
		}
		return got, sent
	}
	got, sent := received()
	p := &chatPage{source: store, chat: chat, kind: model.KindUser, title: "Анна Смирнова", invalidate: func() {}}
	p.openGift(sent)
	if p.gift.convert.manage != nil {
		t.Fatal("a gift the account sent is its to convert")
	}
	p.openGift(got)
	gtx := layout.Context{Ops: new(op.Ops), Now: time.Now()}
	if p.gift.convert.manage == nil || p.gift.giftConvertLeft(gtx.Now) <= 0 {
		t.Fatalf("the gift got cannot be converted: %+v", *got.Gift)
	}
	p.gift.convert.manage.do(giftToStars, *p.gift.message.Gift, p.invalidate)
	l := localization.For("en")
	waitFor(t, "the gift to be converted", func() { p.updateGiftConvert(l) }, func() bool { return !p.giftOps.busy() })
	if !p.gift.modal.closing {
		t.Fatal("the dialog of a gift that is gone stays")
	}
	got, _ = received()
	if text := p.giftAbout(got, l); text != l.Count("gift.history_converted", 13, nil) {
		t.Fatalf("the card of the gift converted says %q", text)
	}
	p.openGift(got)
	if p.gift.convert.manage != nil {
		t.Fatal("a gift converted is offered again")
	}
}
