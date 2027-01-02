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

// TestRenderGiftMarket saves the Gift Market, light and dark and at a phone's
// width: the grid, with the pointer over a card, the menu of the orders, the
// dialogs that filter, a search that finds nothing, the gifts not for sale;
// the dialog of a gift of each kind, and its purchase step by step: for Stars,
// for Grams, by the wallet with its fee and the password, for another, and
// what the dialogs tell of a refusal: GIFT_MARKET_PNG_DIR=/tmp/gift-market.
func TestRenderGiftMarket(t *testing.T) { rendering(t, giftMarketRender) }

func giftMarketRender(t *testing.T) {
	dir := os.Getenv("GIFT_MARKET_PNG_DIR")
	if dir == "" {
		t.Skip("set GIFT_MARKET_PNG_DIR to a directory")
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
	t.Chdir(assetsRoot)
	renderGiftMarket(t, dir, "light", false)
	renderGiftMarket(t, dir, "dark", true)
}

func renderGiftMarket(t *testing.T, dir, theme string, dark bool) {
	size := renderSize(image.Pt(1080, 760), 1)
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
	frame := func() {
		settleBubble()
		ops.Reset()
		gtx := layout.Context{Ops: &ops, Source: router.Source(), Now: now, Constraints: layout.Exact(size), Metric: metric, Values: map[string]any{}}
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
		all := semanticsOf(&router).controls(semantic.Button, label)
		if len(all) == 0 {
			all = semanticsOf(&router).controls(semantic.CheckBox, label)
		}
		for _, n := range all {
			// What a dialog covers is disabled under it.
			if !n.Desc.Disabled {
				return center(n.Desc.Bounds)
			}
		}
		t.Fatalf("nothing to press is called %q", label)
		return f32.Point{}
	}
	move := func(at f32.Point) {
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
		settle(400 * time.Millisecond)
	}
	click := func(label string) {
		t.Helper()
		at := button(label)
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: at})
		frame()
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		frame()
		router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at},
			pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(1, 1)})
		settle(700 * time.Millisecond)
	}
	m := a.market
	loaded := func() {
		t.Helper()
		waitFor(t, "the listings", frame, func() bool { return m.first == nil && m.loaded && m.catalog == nil && m.money == nil })
		waitFor(t, "the gifts' pictures", frame, func() bool { _, pixels := m.page.media.Stats(); return pixels > 0 })
		settle(time.Second)
	}
	show := func(f model.GiftMarketFilter) {
		t.Helper()
		m.search.SetText(f.Query)
		m.apply(f)
		loaded()
	}
	// listing opens the dialog of the first gift of the demo's that is for.
	listing := func(is func(model.GiftListing) bool) {
		t.Helper()
		m.listing = nil
		m.buying.dismiss()
		for next := ""; ; {
			page, err := store.GiftListings(t.Context(), model.GiftMarketFilter{}, next)
			if err != nil {
				t.Fatal(err)
			}
			for _, g := range page.Listings {
				if is(g) {
					m.openListing(g)
					settle(time.Second)
					return
				}
			}
			if next = page.Next; next == "" {
				t.Fatal("the demo has no such listing")
			}
		}
	}
	buy := func(g model.GiftListing, payment model.GiftPayment) string {
		return l.Format("gift_market.buy", map[string]string{"cost": marketCost(payment, g.Price(payment), l)})
	}
	// done waits for what the purchase asked for.
	done := func() {
		t.Helper()
		waitFor(t, "an answer", frame, func() bool { return m.buying.quotes == nil && m.buying.paid == nil })
		settle(700 * time.Millisecond)
	}
	quiet := func() { router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: f32.Pt(1, 1)}) }

	a.openSection(layout.Context{Ops: &ops, Source: router.Source(), Now: now, Values: map[string]any{}}, section{kind: sectionMarket})
	loaded()
	save("grid")
	move(button(listingName(m.listings[1], l)))
	save("grid-hover")
	move(button(marketSortTitle(model.GiftSortPrice, l)))
	save("chip-hover")
	click(marketSortTitle(model.GiftSortPrice, l))
	move(button(marketSortTitle(model.GiftSortNumber, l)))
	save("sort")
	click(marketSortTitle(model.GiftSortNumber, l))
	loaded()
	click(l.T("gift_market.collection"))
	move(button("Кепка"))
	save("collections")
	click("Кепка")
	click(l.T("gift_market.show"))
	loaded()
	save("collection")
	click(l.T("gift_market.model"))
	click("Космонавт")
	click("Золотой")
	save("models")
	click(l.T("gift_market.show"))
	loaded()
	click(l.T("gift_market.backdrop"))
	click("Сапфир")
	save("backdrops")
	click(l.T("gift_market.reset"))
	click(l.T("gift_market.show"))
	loaded()
	m.list.Position.First = 10
	settle(300 * time.Millisecond)
	save("filtered-end")
	click(l.T("gift_market.unlisted_view"))
	loaded()
	save("unlisted")
	show(model.GiftMarketFilter{Query: "дракон"})
	save("nothing")
	show(model.GiftMarketFilter{Sort: model.GiftSortDate})

	var g model.GiftListing
	is := func(f func(model.GiftListing) bool) func(model.GiftListing) bool {
		return func(o model.GiftListing) bool { g = o; return f(o) }
	}
	// For Stars or for Grams of Telegram's.
	listing(is(func(g model.GiftListing) bool { return g.Stars > 0 && g.Stars < 800 && g.Nanograms > 0 }))
	save("listing")
	move(button(buy(g, model.PayStars)))
	save("listing-hover")
	click(buy(g, model.PayStars))
	save("buy-stars")
	click(buy(g, model.PayStars))
	move(button(buy(g, model.PayStars)))
	save("buy-stars-sure")
	quiet()
	click(l.T("settings.back"))
	m.buying.way = 1
	settle(500 * time.Millisecond)
	save("buy-grams")
	m.buying.way = 0
	m.buying.message.editor.SetText("FORM_SUBMIT_DUPLICATE")
	settle(300 * time.Millisecond)
	click(buy(g, model.PayStars))
	click(buy(g, model.PayStars))
	done()
	save("buy-unknown")
	// Too dear for the demo's Stars.
	listing(is(func(g model.GiftListing) bool { return g.Stars > 1500 && g.Nanograms == 0 && !g.Mine }))
	click(buy(g, model.PayStars))
	save("buy-stars-short")
	// The price goes up as it is bought.
	listing(is(func(g model.GiftListing) bool { return g.Gift.Number == 104 }))
	click(buy(g, model.PayStars))
	click(buy(g, model.PayStars))
	click(buy(g, model.PayStars))
	done()
	save("buy-price-changed")
	// By the wallet.
	listing(is(func(g model.GiftListing) bool { return g.OnChain && g.FixedSale && g.Nanograms < 700_000_000 }))
	save("listing-onchain")
	click(buy(g, model.PayWallet))
	save("buy-wallet")
	click(buy(g, model.PayWallet))
	done()
	save("buy-wallet-sure")
	m.buying.pay(m, nil)
	done()
	save("buy-wallet-password")
	m.buying.pay(m, []byte("demo"))
	done()
	settle(time.Second)
	save("bought-wallet")
	// For another.
	listing(is(func(g model.GiftListing) bool { return g.Stars > 0 && g.Stars < 300 && !g.Mine }))
	click(l.T("gift_market.buy_as_gift"))
	save("takers")
	c, _ := chatByID(store.Chats(), 5)
	m.buying.open(m, g, c)
	waitFor(t, "what the user takes", frame, func() bool { return m.buying.taking == nil })
	settle(700 * time.Millisecond)
	save("buy-gift")
	click(buy(g, model.PayStars))
	save("buy-gift-sure")
	// The account's own, and one nobody sells.
	listing(is(func(g model.GiftListing) bool { return g.Mine }))
	save("listing-mine")
}
