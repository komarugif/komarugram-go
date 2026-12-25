// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"gio-mw/exp/powersave"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/miniappprefs"
	"komarugram/internal/motion"
	"komarugram/pkg/miniapp"
)

// TestRenderGiftSending saves the dialogs that send a gift, light and dark:
// the gifts, with the pointer over one; the dialog that sends one, with a
// keyboard under it as its message is written, and with the pointer over its
// button, for a user, a channel, a user whose messages are
// paid and one who takes a limited gift only made unique; what they tell of
// a changed price, of too few Stars and of an unknown outcome; the gift in
// the chat; and the places the gifts are opened from:
// GIFT_SEND_PNG_DIR=/tmp/gift-send.
func TestRenderGiftSending(t *testing.T) { rendering(t, giftSendingRender) }

func giftSendingRender(t *testing.T) {
	dir := os.Getenv("GIFT_SEND_PNG_DIR")
	if dir == "" {
		t.Skip("set GIFT_SEND_PNG_DIR to a directory")
	}
	skipFrames(t)
	dir, err := filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The demo's sticker is read from assets/, as the demo reads it.
	t.Chdir("../../..")
	for _, dark := range []bool{false, true} {
		name := "light"
		if dark {
			name = "dark"
		}
		renderGiftSending(t, dir, name, dark)
	}
}

func renderGiftSending(t *testing.T, dir, theme string, dark bool) {
	size := renderSize(image.Pt(960, 760), 1)
	window, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer window.Release()
	w := &appwindow.Window{Motion: motion.Unwatched()}
	defer w.Motion.Close()
	w.Motion.SetMode(powersave.ModeOn)
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	store := mockstore.New(now, 0)
	a := New(w, store, Services{MiniApps: miniappprefs.New(miniapp.Ephemeral)})
	defer a.Close()
	var router input.Router
	var ops op.Ops
	metric := unit.Metric{PxPerDp: 1, PxPerSp: 1}
	scheme := testTheme(layout.Context{Metric: metric}, appColors{}.scheme(dark))
	// room is what of the window the client has, less under a keyboard.
	room := size
	frame := func() {
		settleBubble()
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Source: router.Source(), Now: now, Constraints: layout.Exact(room), Metric: metric, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, scheme)
		a.Update(gtx)
		a.Layout(gtx)
		router.Frame(&ops)
	}
	settle := func(d time.Duration) {
		for end := now.Add(d); now.Before(end); now = now.Add(16 * time.Millisecond) {
			frame()
		}
	}
	save := func(name string) {
		t.Helper()
		if err := window.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		img := image.NewRGBA(image.Rectangle{Max: size})
		if err := window.Screenshot(img); err != nil {
			t.Fatal(err)
		}
		f, err := os.Create(filepath.Join(dir, theme+"-"+name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, img); err != nil {
			t.Fatal(err)
		}
	}
	l := localization.For("ru")
	button := func(label string) f32.Point {
		t.Helper()
		return center(semanticsOf(&router).control(t, semantic.Button, label).Desc.Bounds)
	}
	move := func(at f32.Point) {
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
		settle(400 * time.Millisecond)
	}
	click := func(at f32.Point) {
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
		frame()
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		frame()
		router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		// Off all it was over.
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(1, 1)})
		settle(700 * time.Millisecond)
	}
	open := func(chat int64) {
		t.Helper()
		c, ok := chatByID(store.Chats(), chat)
		if !ok {
			t.Fatalf("the demo has no chat %d", chat)
		}
		a.gifts.dismiss()
		a.openGiftSend(c)
		waitFor(t, "the gifts", frame, func() bool { return a.gifts.loaded })
		waitFor(t, "the gifts' pictures", frame, func() bool {
			_, pixels := a.gifts.page.media.Stats()
			return pixels > 0
		})
		settle(time.Second)
	}
	choose := func(name string) {
		t.Helper()
		for _, o := range a.gifts.offer.Options {
			if o.Gift.Title == name {
				a.gifts.choose(o)
				settle(time.Second)
				return
			}
		}
		t.Fatalf("no gift %q", name)
	}
	price := func(stars int) string {
		return l.Format("gift_send.button", map[string]string{"cost": l.Count("service.gift_for_stars", stars, nil)})
	}
	write := func(text string) {
		a.gifts.order.message.editor.SetText(text)
		settle(100 * time.Millisecond)
	}

	open(5)
	save("gifts")
	card := ""
	for _, o := range a.gifts.offer.Options {
		if o.Gift.Title == "Роза" {
			card = giftOptionName(o, l)
		}
	}
	move(button(card))
	save("gifts-hover")
	click(button(l.T("gift_send.tab_collectibles")))
	save("gifts-collectibles")
	click(button(l.T("gift_send.tab_all")))
	a.gifts.list.Position.First = 10
	settle(100 * time.Millisecond)
	a.gifts.pick(a.gifts.offer.Options[len(a.gifts.offer.Options)-1], l, now)
	settle(500 * time.Millisecond)
	save("gifts-sold-out")

	open(5)
	choose("Ракета")
	write("С днём рождения! Пусть всё получится")
	save("order")
	room.Y = size.Y * 3 / 5
	router.Source().Execute(key.FocusCmd{Tag: &a.gifts.order.message.editor})
	settle(500 * time.Millisecond)
	save("order-keyboard")
	room = size
	router.Source().Execute(key.FocusCmd{})
	a.gifts.order.list.Position = layout.Position{}
	settle(500 * time.Millisecond)
	move(button(price(50)))
	save("order-hover")
	router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(1, 1)})
	a.gifts.order.upgrade.SetValues([]string{giftToggleOn})
	a.gifts.order.hide.SetValues([]string{giftToggleOn})
	settle(500 * time.Millisecond)
	save("order-options")

	open(5)
	choose("Кубок")
	click(button(price(100)))
	save("order-price-changed")
	open(5)
	choose("Диадема")
	click(button(price(2500)))
	save("order-no-stars")
	open(5)
	choose("Мишка")
	write("FORM_SUBMIT_DUPLICATE")
	click(button(price(15)))
	save("order-unknown")
	open(12)
	choose("Мишка")
	save("order-no-words")
	open(15)
	choose("Ракета")
	save("order-forced")

	open(5)
	choose("Мишка")
	write("С днём рождения!")
	click(button(price(15)))
	settle(time.Second)
	save("sent-user")

	a.open(chatPick{ID: 4})
	settle(500 * time.Millisecond)
	save("footer-channel")
	open(4)
	save("gifts-channel")
	choose("Роза")
	save("order-channel")
	click(button(price(25)))
	settle(time.Second)
	save("sent-channel")

	a.gifts.dismiss()
	a.open(chatPick{ID: 15})
	settle(500 * time.Millisecond)
	move(button(l.T("gift_send.title")))
	save("field-hover")
	click(button(l.T("chat_menu.more")))
	move(button(l.T("gift_send.title")))
	save("menu-hover")
	a.history.chatMenu.open = false
	settle(500 * time.Millisecond)
	c, _ := chatByID(store.Chats(), 2)
	a.info.Open(model.Chat{ID: c.ID, Kind: c.Kind, Title: c.Title})
	settle(time.Second)
	a.info.list.Position.Offset = 560
	settle(500 * time.Millisecond)
	move(button(l.T("gift_send.title")))
	save("info-hover")
}
