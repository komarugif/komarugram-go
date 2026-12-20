// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"path/filepath"
	"testing"
	"time"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/input"
	"gioui.org/io/key"
	"gioui.org/op"
)

// TestWalletCardFliesOutOfTheBalancePill is the wallet card of the
// profile's user, as Telegram Desktop's CardView: a click on the balance
// pill under the status lifts the pill's content out of it and slides
// the card out, standing upright, to its place over the dimmed info;
// Escape flies it back into the pill, the content returning into it.
func TestWalletCardFliesOutOfTheBalancePill(t *testing.T) {
	skipFrames(t)
	var router input.Router
	var ops op.Ops
	var images imageOps
	p := newChatInfo(mockstore.New(time.Now(), 0), &images, func() {})
	defer p.Destroy()
	p.Open(model.Chat{ID: 2, Title: "Анна Смирнова", Kind: model.KindUser})
	l := localization.For("en")
	size := image.Pt(760, 660)
	now := time.Now()
	frame := func() {
		settleBubble()
		now = now.Add(frameStep)
		ops.Reset()
		gtx := sharedContext(&ops, size)
		gtx.Now, gtx.Source = now, router.Source()
		images.BeginFrame()
		fillRect(gtx, scheme(gtx).Surface.Color, size)
		p.Layout(gtx, l, true)
		images.EndFrame()
		router.Frame(&ops)
	}
	waitFor(t, "the profile with its wallet card", frame, func() bool {
		return p.profile.WalletCard != nil && p.balance.slot.Dy() > 0 && p.modal.Entered()
	})
	var win *headless.Window
	capture := func(stage string) {
		if dir := os.Getenv("PROFILE_PNG_DIR"); dir != "" && win != nil {
			saveInfoFrame(t, win, &ops, size, filepath.Join(dir, "profile-wallet-card-"+stage+".png"))
		}
	}
	if dir := os.Getenv("PROFILE_PNG_DIR"); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		var err error
		win, err = headless.NewWindow(size.X, size.Y)
		if err != nil {
			t.Fatal(err)
		}
		defer win.Release()
	}
	clickLabel(t, &router, l.T("info.wallet_balance"), 0)
	frame() // the click is taken by the pill's surface in a frame
	if p.walletCard == nil || !p.balance.empty {
		t.Fatal("the card view did not take over the pill")
	}
	v := p.walletCard
	// The first frames the card stands in the pill, clipped to below
	// it, the pill's content lifting out.
	for range 6 {
		frame()
	}
	f := v.frame(now)
	if !f.clip || f.lift <= 0 || f.dim <= 0 {
		t.Fatalf("the card did not fly out of the pill: %+v", f)
	}
	if win != nil {
		// The slide out of the pill must paint the card: a broken warp
		// or pass clip has left it invisible before (the flight's
		// frame said one thing, the screen showed nothing).
		if err := win.Frame(&ops); err != nil {
			t.Fatal(err)
		}
		shot := image.NewRGBA(image.Rect(0, 0, size.X, size.Y))
		if err := win.Screenshot(shot); err != nil {
			t.Fatal(err)
		}
		if n := cardBluePixels(shot); n < 2000 {
			t.Fatalf("the card in the pill's slot paints %d pixels of its blue", n)
		}
	}
	capture("out")
	// Once the flight is over the card is at its place, free of the
	// pill, the info dimmed behind it.
	waitFor(t, "the card at its place", frame, func() bool {
		f := v.frame(now)
		return f.done && !f.clip && f.lift >= 1 && f.dim >= 1
	})
	if got := v.frame(now).center; got != centerOf(v.rest) {
		t.Fatalf("the card settled at %v, want the center of %v", got, v.rest)
	}
	capture("rest")
	// Escape flies it back into the pill, and the pill's content
	// returns into it.
	router.Queue(key.Event{Name: key.NameEscape, State: key.Press})
	frame() // the Escape is taken by the view in a frame
	if !v.closing {
		t.Fatal("Escape did not start the flight back")
	}
	for range 8 {
		frame()
	}
	capture("back")
	waitFor(t, "the card back in the pill", frame, func() bool {
		return p.walletCard == nil
	})
	if p.balance.empty {
		t.Fatal("the pill's content did not return")
	}
}

// cardBluePixels counts the card's bright blue gradient in a frame:
// the card standing in the pill's slot and the settled card both show a
// solid field of it, and nothing else in the profile is that blue.
func cardBluePixels(img image.Image) int {
	n := 0
	for y := 0; y < img.Bounds().Dy(); y++ {
		for x := 0; x < img.Bounds().Dx(); x++ {
			r, g, b, _ := img.At(x, y).RGBA()
			r, g, b = r>>8, g>>8, b>>8
			if b > 150 && b > r+60 && g > 70 && g < b {
				n++
			}
		}
	}
	return n
}

// centerOf is the center of rect.
func centerOf(rect image.Rectangle) f32.Point {
	return f32.Pt(float32(rect.Min.X+rect.Max.X)/2, float32(rect.Min.Y+rect.Max.Y)/2)
}
