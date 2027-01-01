// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"errors"
	"image"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"gioui.org/io/semantic"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
)

// marketGate is the demo's market with what is asked of it kept, and its
// payments held until released, or answered by fail.
type marketGate struct {
	*mockstore.Store
	mu      sync.Mutex
	filters []model.GiftMarketFilter
	paid    []model.GiftPurchase
	quoted  []model.GiftPurchase
	signed  []string
	hold    chan struct{}
	fail    error
	closed  bool
}

func (g *marketGate) GiftMarketTerms() model.GiftMarketTerms {
	t := g.Store.GiftMarketTerms()
	t.Available = !g.closed
	return t
}

func (g *marketGate) GiftListings(ctx context.Context, f model.GiftMarketFilter, offset string) (model.GiftMarketPage, error) {
	if offset == "" {
		// The pages after come with the grid's own scrolling.
		g.mu.Lock()
		g.filters = append(g.filters, f)
		g.mu.Unlock()
	}
	return g.Store.GiftListings(ctx, f, offset)
}

func (g *marketGate) BuyGift(ctx context.Context, p model.GiftPurchase) (model.GiftReceipt, error) {
	g.mu.Lock()
	g.paid = append(g.paid, p)
	g.mu.Unlock()
	if g.hold != nil {
		<-g.hold
	}
	if g.fail != nil {
		return model.GiftReceipt{}, g.fail
	}
	return g.Store.BuyGift(ctx, p)
}

func (g *marketGate) QuoteGift(ctx context.Context, p model.GiftPurchase) (model.GiftWalletQuote, error) {
	g.mu.Lock()
	g.quoted = append(g.quoted, p)
	g.mu.Unlock()
	return g.Store.QuoteGift(ctx, p)
}

func (g *marketGate) PayGiftQuote(ctx context.Context, q model.GiftWalletQuote, password []byte) (model.WalletTransferPhase, error) {
	g.mu.Lock()
	g.signed = append(g.signed, string(password))
	g.mu.Unlock()
	if g.fail != nil {
		return model.WalletTransferUnknown, nil
	}
	return g.Store.PayGiftQuote(ctx, q, password)
}

// marketWindow is the demo's window at the Gift Market.
func marketWindow(t *testing.T, size image.Point) (*columnHarness, *marketGate) {
	t.Helper()
	t.Chdir(assetsRoot)
	h := newColumnHarness(t, size)
	gate := &marketGate{Store: h.a.store.(*mockstore.Store)}
	h.a.market.store = gate
	h.a.openSection(h.context(), section{kind: sectionMarket})
	h.market()
	return h, gate
}

// market waits for the listings asked for.
func (h *columnHarness) market() {
	h.t.Helper()
	m := h.a.market
	waitFor(h.t, "the listings", h.frame, func() bool { return m.first == nil && m.catalog == nil && m.money == nil })
	h.frames(2)
}

// offer opens the dialog of the first gift that is for, and gives it.
func (h *columnHarness) offer(is func(model.GiftListing) bool) model.GiftListing {
	h.t.Helper()
	for next := ""; ; {
		page, err := h.a.store.(*mockstore.Store).GiftListings(h.t.Context(), model.GiftMarketFilter{}, next)
		if err != nil {
			h.t.Fatal(err)
		}
		for _, g := range page.Listings {
			if is(g) {
				h.a.market.openListing(g)
				h.frames(3)
				return g
			}
		}
		if next = page.Next; next == "" {
			h.t.Fatal("the demo has no such listing")
		}
	}
}

func marketBuyText(p model.GiftPayment, amount int64) string {
	l := localization.For("ru")
	return l.Format("gift_market.buy", map[string]string{"cost": marketCost(p, amount, l)})
}

func (h *columnHarness) settleMarket() {
	h.t.Helper()
	b := &h.a.market.buying
	waitFor(h.t, "the purchase's outcome", h.frame, func() bool { return b.paid == nil && b.quotes == nil })
	h.frames(3)
}

// A gift is bought once, however many times the button is pressed, after the
// price was asked about; it leaves the market, and the window tells so.
func TestGiftMarketBuys(t *testing.T) {
	h, gate := marketWindow(t, phoneSize)
	m := h.a.market
	gate.hold = make(chan struct{})
	g := h.offer(func(g model.GiftListing) bool { return g.Stars > 0 && g.Stars < 500 && g.Nanograms > 0 })
	count := m.count
	buy := marketBuyText(model.PayStars, g.Stars)
	h.press(buy)
	h.frames(2)
	m.buying.message.editor.SetText(" Себе ")
	h.frames(1)
	h.press(buy)
	h.frames(2)
	if len(gate.paid) != 0 || m.buying.stage != buyReview {
		t.Fatalf("%d payments before the price was agreed to, at step %d", len(gate.paid), m.buying.stage)
	}
	at := center(semanticsOf(&h.router).control(t, semantic.Button, buy).Desc.Bounds)
	h.finger().tap(at)
	h.finger().tap(at)
	h.escape()
	if !m.buying.modal.Shown() || m.buying.modal.closing {
		t.Fatal("Back closed the dialog of a payment going on")
	}
	close(gate.hold)
	h.settleMarket()
	if len(gate.paid) != 1 {
		t.Fatalf("%d payments", len(gate.paid))
	}
	if p := gate.paid[0]; p.Payment != model.PayStars || p.To != 0 || p.Message.Text != "Себе" || !p.HideName || p.Price() != g.Stars {
		t.Errorf("paid for %+v", p)
	}
	h.frames(3)
	if m.dialogShown() || m.count != count-1 || slices.ContainsFunc(m.listings, func(o model.GiftListing) bool { return o.Gift.Slug == g.Gift.Slug }) {
		t.Errorf("after the purchase: a dialog %v, %d gifts of %d", m.dialogShown(), m.count, count)
	}
	if !strings.Contains(m.toast.Text(), giftFullName(g.Gift)) {
		t.Errorf("told %q", m.toast.Text())
	}
}

// A new price is paid only once agreed to, and an outcome not known lets
// nobody pay again.
func TestGiftMarketRefusals(t *testing.T) {
	h, gate := marketWindow(t, phoneSize)
	m := h.a.market
	g := h.offer(func(g model.GiftListing) bool { return g.Gift.Number == 104 })
	for range 3 {
		h.press(marketBuyText(model.PayStars, g.Stars))
		h.frames(2)
	}
	h.settleMarket()
	raised := g.Stars + 100
	if m.buying.stage != buyCompose || !h.shows(marketBuyText(model.PayStars, raised)) || len(gate.paid) != 1 {
		t.Fatalf("after the price changed: step %d, note %q, %d payments", m.buying.stage, m.buying.note, len(gate.paid))
	}
	gate.fail = &model.GiftError{Problem: model.GiftUnknown, Err: errors.New("no answer")}
	for range 2 {
		h.press(marketBuyText(model.PayStars, raised))
		h.frames(2)
	}
	h.settleMarket()
	if len(gate.paid) != 2 || gate.paid[1].Price() != raised || !m.buying.unknown {
		t.Fatalf("%d payments, the last for %d", len(gate.paid), gate.paid[len(gate.paid)-1].Price())
	}
	m.buying.next.click.Click()
	m.buying.confirm.click.Click()
	h.frames(3)
	if len(gate.paid) != 2 {
		t.Fatal("paid again with the outcome not known")
	}
}

// A gift of the blockchain is signed for by the wallet after all it takes was
// shown, with the password, which is not kept.
func TestGiftMarketWallet(t *testing.T) {
	h, gate := marketWindow(t, phoneSize)
	m := h.a.market
	g := h.offer(func(g model.GiftListing) bool { return g.FixedSale && g.Nanograms < 700_000_000 })
	for range 2 {
		h.press(marketBuyText(model.PayWallet, int64(g.Nanograms)))
		h.frames(2)
	}
	h.settleMarket()
	if len(gate.quoted) != 1 || len(gate.signed) != 0 || m.buying.stage != buyReview {
		t.Fatalf("%d quotes, %d signed, step %d, %q", len(gate.quoted), len(gate.signed), m.buying.stage, m.buying.note)
	}
	total := marketBuyText(model.PayWallet, int64(m.buying.quote.Total))
	if m.buying.quote.Total <= g.Nanograms || !h.shows(total) {
		t.Fatalf("the button does not have all of the cost, %d", m.buying.quote.Total)
	}
	h.press(total)
	h.settleMarket()
	if m.buying.stage != buyPassword {
		t.Fatalf("step %d: %q", m.buying.stage, m.buying.note)
	}
	m.buying.password.editor.SetText("secret")
	h.frames(1)
	password := m.buying.password
	h.press(total)
	h.settleMarket()
	if !slices.Equal(gate.signed, []string{"", "secret"}) || password.editor.Len() != 0 {
		t.Errorf("signed with %q, the field has %d characters", gate.signed, password.editor.Len())
	}
	if h.frames(3); m.dialogShown() || m.toast.Text() == "" {
		t.Errorf("after the transfer: a dialog %v, told %q", m.dialogShown(), m.toast.Text())
	}
}

// A gift for another is bought for who was chosen, of those who take unique
// gifts; one that goes to the wallet that pays is not offered so.
func TestGiftMarketForAnother(t *testing.T) {
	h, gate := marketWindow(t, phoneSize)
	l := localization.For("ru")
	h.offer(func(g model.GiftListing) bool { return g.OnChain && !g.FixedSale })
	if h.shows(l.T("gift_market.buy_as_gift")) {
		t.Error("a gift that goes to the wallet is offered for another")
	}
	g := h.offer(func(g model.GiftListing) bool { return g.Stars > 0 && g.Stars < 500 && !g.Mine })
	h.press(l.T("gift_market.buy_as_gift"))
	h.frames(3)
	for _, c := range h.a.market.takerChats() {
		if c.ID == 9 {
			t.Error("one who takes no gifts is offered")
		}
	}
	h.finger().tap(center(semanticsOf(&h.router).control(t, semantic.CheckBox, "Мама").Desc.Bounds))
	waitFor(t, "what she takes", h.frame, func() bool { return h.a.market.buying.taking == nil })
	h.frames(2)
	for range 2 {
		h.press(marketBuyText(model.PayStars, g.Stars))
		h.frames(2)
	}
	h.settleMarket()
	if len(gate.paid) != 1 || gate.paid[0].To != 5 || gate.paid[0].HideName {
		t.Fatalf("paid for %+v", gate.paid)
	}
	if got := h.lastGift(5); got == nil || got.Slug != g.Gift.Slug {
		t.Errorf("the chat has %+v", got)
	}
}

// The search waits for the typing to end, and a filter asks for its listings
// alone; the models chosen go with their collection.
func TestGiftMarketFilters(t *testing.T) {
	h, gate := marketWindow(t, image.Pt(1000, 700))
	m, l := h.a.market, localization.For("ru")
	last := func() model.GiftMarketFilter {
		gate.mu.Lock()
		defer gate.mu.Unlock()
		return gate.filters[len(gate.filters)-1]
	}
	asked := len(gate.filters)
	for _, text := range []string{"М", "Мя", "Мята"} {
		m.search.SetText(text)
		h.frames(3)
	}
	if len(gate.filters) != asked {
		t.Fatal("asked while the query is typed")
	}
	h.idle(marketSearchDelay + 100*time.Millisecond)
	h.market()
	if len(gate.filters) != asked+1 || last().Query != "Мята" {
		t.Fatalf("%d requests for the query, the last %+v", len(gate.filters)-asked, last())
	}
	for _, g := range m.listings {
		if g.Gift.Backdrop != "Мята" {
			t.Errorf("found %s of %s", giftFullName(g.Gift), g.Gift.Backdrop)
		}
	}
	m.search.SetText("")
	h.frames(2)
	h.market()

	tick := func(name string) {
		h.finger().tap(center(semanticsOf(&h.router).control(t, semantic.CheckBox, name).Desc.Bounds))
		h.frames(1)
	}
	h.press(l.T("gift_market.collection"))
	h.frames(3)
	tick("Кепка")
	h.press(l.T("gift_market.show"))
	h.market()
	h.press(l.T("gift_market.model"))
	h.frames(3)
	tick("Космонавт")
	h.press(l.T("gift_market.show"))
	h.market()
	if f := last(); !slices.Equal(f.Collections, []string{"202"}) || len(f.Chosen(model.GiftModels)) != 1 || len(m.listings) == 0 {
		t.Fatalf("filter %+v, %d gifts", f, len(m.listings))
	}
	h.press("Кепка")
	h.frames(3)
	tick("Кепка")
	tick("Кольцо")
	h.press(l.T("gift_market.show"))
	h.market()
	if f := last(); !slices.Equal(f.Collections, []string{"201"}) || len(f.Attributes) != 0 {
		t.Errorf("the filter of another collection %+v", f)
	}
}

// The owner of a gift opens from its dialog, and Back shows the gift again,
// still for sale.
func TestGiftMarketOwner(t *testing.T) {
	h, _ := marketWindow(t, phoneSize)
	a := h.a
	g := h.offer(func(g model.GiftListing) bool { return g.Stars > 0 && g.Gift.OwnerID == 2 })
	d := a.market.listing
	h.pressPeer("Анна Смирнова")
	h.frames(3)
	if !a.info.visible || a.info.chat.ID != 2 || a.market.listing != nil {
		t.Fatalf("the info is open %v, of %d", a.info.visible, a.info.chat.ID)
	}
	h.press(localization.For("ru").T("settings.back"))
	h.frames(3)
	if a.info.visible || a.market.listing != d || !h.shows(marketBuyText(model.PayStars, g.Stars)) {
		t.Fatalf("back: the info is open %v, the gift %v", a.info.visible, a.market.listing == d)
	}
}

// Telegram may have no market for the account.
func TestGiftMarketEntry(t *testing.T) {
	h := newColumnHarness(t, image.Pt(1000, 700))
	gate := &marketGate{Store: h.a.store.(*mockstore.Store)}
	h.a.market.store = gate
	has := func() bool {
		return slices.ContainsFunc(h.a.navigationSlots(), func(e drawerEntry) bool { return e.key.section.kind == sectionMarket })
	}
	if !has() {
		t.Error("the menu has no market")
	}
	gate.closed = true
	if has() {
		t.Error("the menu has a market Telegram does not give")
	}
}

// A dialog that fails closes itself, and the market stays.
func TestGiftMarketRecovers(t *testing.T) {
	h, _ := marketWindow(t, phoneSize)
	m := h.a.market
	g := h.offer(func(g model.GiftListing) bool { return g.Stars > 0 && !g.Mine })
	h.press(marketBuyText(model.PayStars, g.Stars))
	h.frames(2)
	m.buying.hide = nil
	var failure any
	func() {
		defer func() { failure = recover() }()
		h.frame()
	}()
	if failure == nil {
		t.Fatal("the fault did not panic")
	}
	if !h.a.RecoverFrame() {
		t.Fatal("not recovered")
	}
	h.frames(3)
	if m.dialogShown() || h.a.section.kind != sectionMarket || m.toast.Text() == "" {
		t.Errorf("after the panic: a dialog %v, section %d, told %q", m.dialogShown(), h.a.section.kind, m.toast.Text())
	}
}
