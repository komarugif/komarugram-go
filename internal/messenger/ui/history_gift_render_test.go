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

// TestRenderGiftsAndPlaces saves the demo's gifts, locations, contacts and
// a reply quoting a part of a message in the history, light and dark: the cards as they are, with the pointer
// over a gift's button and over a location, and the dialog the button
// opens: GIFT_PNG_DIR=/tmp/gifts.
func TestRenderGiftsAndPlaces(t *testing.T) { rendering(t, giftsAndPlacesRender) }

func giftsAndPlacesRender(t *testing.T) {
	dir := os.Getenv("GIFT_PNG_DIR")
	if dir == "" {
		t.Skip("set GIFT_PNG_DIR to a directory")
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
		renderGiftsAndPlaces(t, dir, name, dark)
	}
}

func renderGiftsAndPlaces(t *testing.T, dir, theme string, dark bool) {
	size := renderSize(image.Pt(960, 900), 1)
	window, err := headless.NewWindow(size.X, size.Y)
	if err != nil {
		t.Fatal(err)
	}
	defer window.Release()
	w := &appwindow.Window{Motion: motion.Unwatched()}
	defer w.Motion.Close()
	w.Motion.SetMode(powersave.ModeOn)
	epoch := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	now := epoch
	store := mockstore.New(now, 0)
	a := New(w, store, Services{MiniApps: miniappprefs.New(miniapp.Ephemeral)})
	defer a.Close()
	var router input.Router
	var ops op.Ops
	metric := unit.Metric{PxPerDp: 1, PxPerSp: 1}
	scheme := testTheme(layout.Context{Metric: metric}, appColors{}.scheme(dark))
	frame := func() {
		settleBubble()
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Source: router.Source(), Now: now, Constraints: layout.Exact(size), Metric: metric, Values: map[string]any{}}
		wdk.InitMaterialThemeInContext(gtx, scheme)
		a.Update(gtx)
		a.Layout(gtx)
		router.Frame(&ops)
	}
	// Frames a time apart, for what moves to come to rest.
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
	open := func(landmark string) {
		t.Helper()
		at, ok := store.Landmark(landmark)
		if !ok {
			t.Fatalf("the demo has no %s", landmark)
		}
		a.OpenMessage(at.ChatID, at.MessageID)
		settle(time.Second)
		// A sticker that plays is loading its next frames all along: what
		// is waited for is its first.
		waitFor(t, landmark+" media", func() { frame() }, func() bool {
			_, pixels := a.history.media.Stats()
			return pixels > 0
		})
		settle(time.Second)
	}
	l := localization.For("ru")
	// The first button labeled so, not its text's node.
	button := func(label string) f32.Point {
		t.Helper()
		found := semanticsOf(&router).controls(semantic.Button, label)
		if len(found) == 0 {
			t.Fatalf("no button %q:\n%s", label, semanticsOf(&router))
		}
		return center(found[0].Desc.Bounds)
	}
	hover := func(label string) f32.Point {
		pos := button(label)
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: pos})
		return pos
	}

	open("gift")
	save("gifts")
	pos := hover(l.T("gift.view"))
	settle(400 * time.Millisecond)
	save("gifts-hover")
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos})
	frame()
	router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	settle(600 * time.Millisecond)
	if a.history.gift == nil {
		t.Fatal("the gift's button opened no dialog")
	}
	save("gift-dialog")
	// Who sent it, whose info a click opens over the gift.
	pos = hover("Демонстрация")
	settle(400 * time.Millisecond)
	save("gift-dialog-hover")
	router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: pos})
	frame()
	router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: pos})
	settle(time.Second)
	save("gift-sender")
	// The way back to the gift: under the pointer, and in the header of
	// the info scrolled.
	a.info.Open(model.Chat{ID: 2, Kind: model.KindUser, Title: "Анна Смирнова"})
	a.info.steps = []infoStep{{chat: model.Chat{ID: 2}, gift: &giftDialog{}}}
	settle(time.Second)
	router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(semanticsOf(&router).control(t, semantic.Button, l.T("settings.back")).Desc.Bounds)})
	settle(400 * time.Millisecond)
	save("gift-sender-back")
	a.info.list.Position.Offset = 400
	settle(600 * time.Millisecond)
	save("gift-sender-scrolled")
	a.info.steps = nil
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	settle(600 * time.Millisecond)
	// One the account sent, with who got it.
	for _, m := range store.History(2).Messages {
		if m.Gift != nil && m.Outgoing {
			a.history.openGift(m)
		}
	}
	settle(time.Second)
	save("gift-dialog-sent")
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	settle(600 * time.Millisecond)

	open("unique-gift")
	save("unique-gift")

	// A part of a message quoted, in its sender's color and pattern.
	open("quote")
	save("quote")

	open("location")
	save("places")
	hover(l.T("history.open_map") + ": " + l.T("history.location"))
	settle(400 * time.Millisecond)
	save("places-hover")

	// A contact in its color and pattern, with its buttons, the pointer
	// over the one that adds it.
	open("contact")
	save("contact")
	hover(l.T("history.contact_add") + ": Дмитрий Козлов")
	settle(400 * time.Millisecond)
	save("contact-hover")
}
