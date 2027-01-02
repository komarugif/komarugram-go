// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wallet"
)

// marketServer answers as Telegram's market does. No test of it reaches
// Telegram: the calls below pay.
type marketServer struct {
	mu           sync.Mutex
	stars, grams int64
	wallet       int64
	// gift is what is for sale, and form the price a payment for it asks.
	gift tg.StarGiftUnique
	form int64
	user tg.UserFull
	// hash is of the attributes told.
	hash int64
	// formErr, payErr and saleErr refuse the form, the payment and the sale.
	formErr, payErr, saleErr error
	sale                     tg.PaymentsStarGiftOnchainSalePayloadClass

	listings []*tg.PaymentsGetResaleStarGiftsMergedRequest
	unlisted []*tg.PaymentsGetUnlistedStarGiftsRequest
	forms    []*tg.InputInvoiceStarGiftResale
	payments []*tg.PaymentsSendStarsFormRequest
	sales    []*tg.PaymentsBuyStarGiftOnchainRequest
	sent     []*tg.WalletSendTransferRequest
}

var (
	marketOwn      = model.WalletMainnetAddress("0:" + strings.Repeat("2", 64))
	marketContract = "0:" + strings.Repeat("7", 64)
	marketBody     = []byte{0xb5, 0xee, 0x9c, 0x72, 9}
)

func (m *marketServer) answer(in bin.Encoder) (bin.Encoder, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	switch r := in.(type) {
	case *tg.UsersGetFullUserRequest:
		return &tg.UsersUserFull{FullUser: m.user}, nil
	case *tg.PaymentsGetStarsStatusRequest:
		if r.Ton {
			return &tg.PaymentsStarsStatus{Balance: &tg.StarsTonAmount{Amount: m.grams}}, nil
		}
		return &tg.PaymentsStarsStatus{Balance: &tg.StarsAmount{Amount: m.stars}}, nil
	case *tg.PaymentsGetResaleStarGiftsMergedRequest:
		m.listings = append(m.listings, r)
		gift := m.gift
		out := &tg.PaymentsResaleStarGifts{Count: 1, Gifts: []tg.StarGiftClass{&gift}}
		if r.AttributesHash != m.hash {
			out.SetAttributes([]tg.StarGiftAttributeClass{
				&tg.StarGiftAttributeModel{Name: "Rare one", Document: giftTestSticker(301), Rarity: &tg.StarGiftAttributeRarityRare{}},
				&tg.StarGiftAttributeModel{Name: "Common", Document: giftTestSticker(302), Rarity: &tg.StarGiftAttributeRarity{Permille: 20}},
				&tg.StarGiftAttributePattern{Name: "Star", Document: giftTestSticker(303), Rarity: &tg.StarGiftAttributeRarity{Permille: 5}},
				&tg.StarGiftAttributeBackdrop{Name: "Blue", BackdropID: 4, CenterColor: 0xff0102, Rarity: &tg.StarGiftAttributeRarity{Permille: 7}},
			})
			out.SetAttributesHash(m.hash)
		}
		out.SetCounters([]tg.StarGiftAttributeCounter{{Attribute: &tg.StarGiftAttributeIDModel{DocumentID: 302}, Count: 6}, {Attribute: &tg.StarGiftAttributeIDBackdrop{BackdropID: 4}, Count: 3}})
		out.SetUnlistedCount(12)
		return out, nil
	case *tg.PaymentsGetUnlistedStarGiftsRequest:
		m.unlisted = append(m.unlisted, r)
		gift := m.gift
		gift.ResellAmount = nil
		gift.Flags.Unset(4)
		return &tg.PaymentsUnlistedStarGifts{Count: 1, Gifts: []tg.StarGiftClass{&gift}}, nil
	case *tg.PaymentsGetUniqueStarGiftRequest:
		gift := m.gift
		return &tg.PaymentsUniqueStarGift{Gift: &gift}, nil
	case *tg.PaymentsGetPaymentFormRequest:
		invoice := r.Invoice.(*tg.InputInvoiceStarGiftResale)
		m.forms = append(m.forms, invoice)
		if m.formErr != nil {
			return nil, m.formErr
		}
		currency := "XTR"
		if invoice.Ton {
			currency = "TON"
		}
		return &tg.PaymentsPaymentFormStarGift{FormID: int64(700 + len(m.forms)), Invoice: tg.Invoice{Currency: currency, Prices: []tg.LabeledPrice{{Label: "Gift", Amount: m.form}}}}, nil
	case *tg.PaymentsSendStarsFormRequest:
		m.payments = append(m.payments, r)
		if m.payErr != nil {
			return nil, m.payErr
		}
		m.stars -= m.form
		return &tg.PaymentsPaymentResult{Updates: &tg.Updates{}}, nil
	case *tg.PaymentsBuyStarGiftOnchainRequest:
		m.sales = append(m.sales, r)
		if m.saleErr != nil {
			return nil, m.saleErr
		}
		return m.sale, nil
	case *tg.WalletGetStateRequest:
		return &tg.WalletState{Address: marketOwn, Balance: m.wallet, PublicKey: make([]byte, 32), BackupEnabled: true, CanExportPhrase: true}, nil
	case *tg.WalletSendTransferRequest:
		m.sent = append(m.sent, r)
		return &tg.Updates{Updates: []tg.UpdateClass{&tg.UpdateSentWalletTransaction{MsgHash: strings.Repeat("c", 64)}}}, nil
	}
	return nil, fmt.Errorf("unexpected %T", in)
}

func marketGift(prices ...tg.StarsAmountClass) tg.StarGiftUnique {
	g := tg.StarGiftUnique{ID: 900, GiftID: 5, Title: "Plush", Slug: "Plush-42", Num: 42, AvailabilityIssued: 10, AvailabilityTotal: 20,
		Attributes: []tg.StarGiftAttributeClass{
			&tg.StarGiftAttributeModel{Name: "Rare one", Document: giftTestSticker(301), Rarity: &tg.StarGiftAttributeRarityRare{}},
			&tg.StarGiftAttributePattern{Name: "Star", Document: giftTestSticker(303), Rarity: &tg.StarGiftAttributeRarity{Permille: 5}},
			&tg.StarGiftAttributeBackdrop{Name: "Blue", BackdropID: 4, Rarity: &tg.StarGiftAttributeRarity{Permille: 7}},
		}}
	g.SetOwnerID(&tg.PeerUser{UserID: giftTestUser})
	if len(prices) > 0 {
		g.SetResellAmount(prices)
	}
	return g
}

// newMarketServer is a store of an account with 100 Stars, 5 Grams kept by
// Telegram and 10 in its wallet, and a gift for 60 Stars or 2 Grams.
func newMarketServer(t *testing.T) (*Store, *marketServer) {
	s := testStore(t)
	s.mu.Lock()
	s.me = model.Profile{ID: 7, FirstName: "Me"}
	s.premium = model.PremiumFromConfig(false, map[string]any{"premium_purchase_blocked": false})
	s.giftMarketTerms = giftMarketFromConfig(nil)
	s.wallet = model.WalletConfig{Available: true, MinimumTransfer: 1}
	s.mu.Unlock()
	s.rememberPeers([]tg.UserClass{&tg.User{ID: giftTestUser, AccessHash: 4, FirstName: "Ann"}}, nil)
	m := &marketServer{stars: 100, grams: 5_000_000_000, wallet: 10_000_000_000, form: 60, hash: 77,
		gift: marketGift(&tg.StarsAmount{Amount: 60}, &tg.StarsTonAmount{Amount: 2_000_000_000})}
	m.user = tg.UserFull{ID: giftTestUser}
	s.history.api = composerAPI(m.answer)
	s.money.api, s.money.session = s.history.api, t.Context()
	return s, m
}

// listed is the gift for sale as the market shows it.
func listed(t *testing.T, s *Store, f model.GiftMarketFilter) model.GiftListing {
	t.Helper()
	page, err := s.GiftListings(t.Context(), f, "")
	if err != nil || len(page.Listings) != 1 {
		t.Fatalf("listings: %+v, %v", page, err)
	}
	return page.Listings[0]
}

func giftProblemIs(t *testing.T, err error, want model.GiftProblem) *model.GiftError {
	t.Helper()
	var e *model.GiftError
	if !errors.As(err, &e) || e.Problem != want {
		t.Fatalf("got %v, not problem %d", err, want)
	}
	return e
}

func TestGiftMarketConfig(t *testing.T) {
	got := giftMarketFromConfig(map[string]any{})
	if want := (model.GiftMarketTerms{Available: true, Stars: true, Grams: true, Collections: 5}); got != want {
		t.Errorf("by default %+v", got)
	}
	got = giftMarketFromConfig(map[string]any{"stargifts_ton_resale": "visible", "stargifts_merged_resale_collections_limit": 3.})
	if want := (model.GiftMarketTerms{Available: true, Stars: true, Grams: true, Currency: model.GiftForStars, Collections: 3}); got != want {
		t.Errorf("with Grams when asked for %+v", got)
	}
	got = giftMarketFromConfig(map[string]any{"stargifts_stars_resale": "hidden"})
	if got.Stars || !got.Available || got.Currency != model.GiftForGrams {
		t.Errorf("without Stars %+v", got)
	}
	if giftMarketFromConfig(map[string]any{"stargifts_merged_resale_enabled": false}).Available {
		t.Error("the market is there though Telegram has it off")
	}
}

// The filter reaches Telegram, and the attributes it does not repeat are
// kept, with the counts of each answer.
func TestGiftListings(t *testing.T) {
	s, m := newMarketServer(t)
	f := model.GiftMarketFilter{Query: " plush ", Collections: []string{"5"}, Sort: model.GiftSortPriceDown,
		Attributes: []model.GiftAttributeID{{Kind: model.GiftModels, ID: 302}, {Kind: model.GiftBackdrops, ID: 4}}}
	for i := range 2 {
		page, err := s.GiftListings(t.Context(), f, "")
		if err != nil {
			t.Fatal(err)
		}
		r := m.listings[i]
		if !r.SortByPrice || !r.SortDesc || r.SortByNum || !r.StarsOnly || !r.TonOnly || r.Query != "plush" || !slices.Equal(r.GiftIDs, []int64{5}) || len(r.Attributes) != 2 {
			t.Errorf("request %+v", r)
		}
		if want := int64(77 * i); r.AttributesHash != want {
			t.Errorf("request %d has the hash %d", i, r.AttributesHash)
		}
		models := page.Attributes[model.GiftModels]
		if len(models) != 2 || models[0].Name != "Common" || models[0].Count != 6 || models[1].Rarity != model.RarityRare || models[1].Count != 0 || models[0].Sticker == nil {
			t.Errorf("answer %d: models %+v", i, models)
		}
		if b := page.Attributes[model.GiftBackdrops]; len(b) != 1 || b[0].ID != 4 || b[0].Count != 3 || b[0].CenterColor != 0xff0102 {
			t.Errorf("answer %d: backdrops %+v", i, b)
		}
		if page.Unlisted != 12 || page.Count != 1 {
			t.Errorf("answer %d: %d not for sale of %d", i, page.Unlisted, page.Count)
		}
	}
	g := listed(t, s, model.GiftMarketFilter{Currency: model.GiftForStars})
	if r := m.listings[2]; !r.StarsOnly || r.TonOnly || r.AttributesHash != 0 || len(r.GiftIDs) != 0 {
		t.Errorf("for Stars alone %+v", r)
	}
	if g.Stars != 60 || g.Nanograms != 2_000_000_000 || g.Mine || g.Gift.OwnerPeer != "Ann" || g.Gift.Sticker == nil || g.Gift.Pattern == nil ||
		!slices.Equal(g.Payments(), []model.GiftPayment{model.PayStars, model.PayGramBalance}) {
		t.Errorf("listing %+v", g)
	}

	// Those not for sale are found by their number, and cost nothing.
	g = listed(t, s, model.GiftMarketFilter{Unlisted: true, Collections: []string{"5"}, Query: "#42"})
	if len(m.unlisted) != 1 || m.unlisted[0].GiftNum != 42 || len(g.Payments()) != 0 {
		t.Errorf("not for sale: %+v, listing %+v", m.unlisted, g)
	}
}

// The reference of a picture of the market is renewed by what it came with.
func TestGiftMarketRenewsPictures(t *testing.T) {
	s, m := newMarketServer(t)
	page, err := s.GiftListings(t.Context(), model.GiftMarketFilter{Collections: []string{"5"}}, "")
	if err != nil {
		t.Fatal(err)
	}
	common := page.Attributes[model.GiftModels][0].Sticker
	s.history.mu.Lock()
	clear(s.history.refs)
	s.history.mu.Unlock()
	if ok, err := s.renewCatalogGift(t.Context(), s.history.api, common.ID); !ok || err != nil {
		t.Fatal(ok, err)
	}
	s.history.mu.Lock()
	_, found := s.history.refs[common.ID]
	s.history.mu.Unlock()
	if !found || m.listings[len(m.listings)-1].AttributesHash != 0 {
		t.Error("the picture of a model has no reference after its renewal")
	}
}

// A purchase pays the form of its own invoice, in the currency chosen.
func TestBuyGift(t *testing.T) {
	s, m := newMarketServer(t)
	p := model.GiftPurchase{Listing: listed(t, s, model.GiftMarketFilter{}), Payment: model.PayStars, To: giftTestUser,
		Message: model.RichText{Text: " For you "}, HideName: true}
	receipt, err := s.BuyGift(t.Context(), p)
	if err != nil || receipt.Spent != 60 || receipt.Balance != 40 {
		t.Fatalf("%+v, %v", receipt, err)
	}
	invoice := m.forms[0]
	to, _ := invoice.ToID.(*tg.InputPeerUser)
	if invoice.Slug != "Plush-42" || invoice.Ton || invoice.ShowName || to == nil || to.UserID != giftTestUser || invoice.Message.Text != "For you" {
		t.Errorf("invoice %+v", invoice)
	}
	if len(m.payments) != 1 || m.payments[0].FormID != 701 || m.payments[0].Invoice.(*tg.InputInvoiceStarGiftResale).Slug != "Plush-42" {
		t.Errorf("payments %+v", m.payments)
	}

	m.form = 2_000_000_000
	p = model.GiftPurchase{Listing: p.Listing, Payment: model.PayGramBalance}
	if receipt, err = s.BuyGift(t.Context(), p); err != nil || receipt.Spent != 2_000_000_000 {
		t.Fatalf("for Grams: %+v, %v", receipt, err)
	}
	if _, self := m.forms[1].ToID.(*tg.InputPeerSelf); !self || !m.forms[1].Ton || !m.forms[1].ShowName {
		t.Errorf("the invoice for Grams %+v", m.forms[1])
	}
}

// Nothing is paid for another price, without the money, for who takes no such
// gifts, or for a gift sold meanwhile; an answer lost is told as such.
func TestBuyGiftRefusals(t *testing.T) {
	for _, c := range []struct {
		name    string
		change  func(*marketServer)
		payment model.GiftPayment
		to      int64
		want    model.GiftProblem
		price   int64
		missing int64
		pays    int
	}{
		{name: "price", change: func(m *marketServer) { m.form = 75 }, want: model.GiftPriceChanged, price: 75},
		{name: "stars", change: func(m *marketServer) { m.stars = 20 }, want: model.GiftNoStars, missing: 40},
		{name: "grams", change: func(m *marketServer) { m.form, m.grams = 2_000_000_000, 500_000_000 }, payment: model.PayGramBalance, want: model.GiftNoStars, missing: 1_500_000_000},
		{name: "recipient", change: func(m *marketServer) {
			m.user.SetDisallowedGifts(tg.DisallowedGiftsSettings{DisallowUniqueStargifts: true})
		}, to: giftTestUser, want: model.GiftRefused},
		{name: "sold", change: func(m *marketServer) {
			m.formErr = tgerr.New(400, "STARGIFT_SOMETHING")
			m.gift = marketGift()
		}, want: model.GiftNotForSale},
		{name: "sold as paid", change: func(m *marketServer) { m.payErr = tgerr.New(400, "STARGIFT_RESELL_NOT_ALLOWED") }, want: model.GiftNotForSale, pays: 1},
		{name: "dearer as paid", change: func(m *marketServer) {
			m.payErr = tgerr.New(400, "STARS_FORM_AMOUNT_MISMATCH")
			m.gift = marketGift(&tg.StarsAmount{Amount: 90})
		}, want: model.GiftPriceChanged, price: 90, pays: 1},
		{name: "answer lost", change: func(m *marketServer) { m.payErr = errors.New("connection lost") }, want: model.GiftUnknown, pays: 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, m := newMarketServer(t)
			p := model.GiftPurchase{Listing: listed(t, s, model.GiftMarketFilter{}), Payment: c.payment, To: c.to}
			c.change(m)
			_, err := s.BuyGift(t.Context(), p)
			e := giftProblemIs(t, err, c.want)
			if e.Price != c.price || e.Missing != c.missing || len(m.payments) != c.pays {
				t.Errorf("price %d, missing %d, %d payments", e.Price, e.Missing, len(m.payments))
			}
		})
	}
}

// fakeGiftWallet is a wallet whose fee is 7 nanograms, which signs as asked.
type fakeGiftWallet struct {
	secret  *chatWalletSecret
	signed  []string
	pending bool
	lost    bool
}

func (f *fakeGiftWallet) EstimateTonConnectSend(_ context.Context, request []byte) (uint64, error) {
	var r struct {
		Intent struct {
			Messages []struct {
				Amount struct {
					Nanograms json.Number `json:"nanograms"`
				} `json:"amount"`
			} `json:"messages"`
		} `json:"intent"`
	}
	if err := json.Unmarshal(request, &r); err != nil {
		return 0, err
	}
	amount, err := r.Intent.Messages[0].Amount.Nanograms.Int64()
	return uint64(amount) + 7, err
}

func (f *fakeGiftWallet) SendTonConnectRequest(ctx context.Context, request []byte, submit func(context.Context, []byte) error) (wallet.SendResult, string, error) {
	if string(f.secret.phrase) != "phrase" {
		return wallet.SendResult{}, "", wallet.ErrNoSecret
	}
	f.signed = append(f.signed, string(request))
	if err := submit(ctx, []byte("signed")); err != nil || f.lost {
		return wallet.SendResult{}, "", errors.New("no answer")
	}
	return wallet.SendResult{Phase: "submitted"}, "", nil
}

func (f *fakeGiftWallet) ResolveChatTransfer(context.Context) (wallet.SendStatus, error) {
	if f.pending {
		return wallet.SendStatus{Phase: "submitted"}, nil
	}
	return wallet.SendStatus{Phase: "idle"}, nil
}
func (*fakeGiftWallet) Close(context.Context) error { return nil }

// useFakeWallet has the store sign with a fake wallet, unlocked by the
// password "cloud".
func useFakeWallet(s *Store) *fakeGiftWallet {
	f := &fakeGiftWallet{}
	s.giftMarket.wallet = func(_ context.Context, _ *tg.Client, _ string, _ []byte, secret *chatWalletSecret) (giftWallet, error) {
		f.secret = secret
		return f, nil
	}
	s.giftMarket.phrase = func(_ context.Context, _ *tg.Client, _ string, _, password []byte) ([]byte, error) {
		if string(password) != "cloud" {
			return nil, model.ErrWalletPhrasePassword
		}
		return []byte("phrase"), nil
	}
	return f
}

// onchain has the gift sold on the blockchain, by a fixed sale or not.
func (m *marketServer) onchain(fixed bool) {
	m.gift = marketGift(&tg.StarsTonAmount{Amount: 2_000_000_000})
	m.gift.OnchainSale, m.gift.FixedSale = true, fixed
	m.sale = &tg.PaymentsStarGiftOnchainSalePayload{NftAddress: marketContract, Amount: 2_000_000_000, Payload: marketBody}
	if fixed {
		m.sale = &tg.PaymentsStarGiftOnchainFixedSalePayload{SaleAddress: marketContract, Messages: []tg.PaymentsStarGiftOnchainOfferTxMessage{
			{Destination: marketContract, Value: 2_050_000_000, Mode: 3, Body: marketBody},
		}}
	}
}

// A gift of the blockchain is paid by the wallet: with what Telegram made,
// once the user saw what it all costs.
func TestBuyGiftWithWallet(t *testing.T) {
	s, m := newMarketServer(t)
	w := useFakeWallet(s)
	m.onchain(false)
	g := listed(t, s, model.GiftMarketFilter{})
	if !slices.Equal(g.Payments(), []model.GiftPayment{model.PayWallet}) || g.ForOthers() {
		t.Fatalf("listing %+v", g)
	}
	p := model.GiftPurchase{Listing: g, Payment: model.PayWallet, Message: model.RichText{Text: "mine"}}
	quote, err := s.QuoteGift(t.Context(), p)
	if err != nil {
		t.Fatal(err)
	}
	if quote.Price != 2_000_000_000 || quote.Gas != 0 || quote.Fee != 7 || quote.Total != 2_000_000_007 || len(w.signed) != 0 {
		t.Errorf("quote %+v, %d signed", quote, len(w.signed))
	}
	if r := m.sales[0]; r.Slug != "Plush-42" || r.ExpectedAmount != 2_000_000_000 || r.Peer != nil || !r.ShowName || r.Message.Text != "mine" {
		t.Errorf("sale %+v", r)
	}
	if _, err := s.PayGiftQuote(t.Context(), quote, nil); !errors.Is(err, model.ErrWalletPhrasePassword) || len(m.sent) != 0 {
		t.Fatalf("without the password: %v, %d sent", err, len(m.sent))
	}
	phase, err := s.PayGiftQuote(t.Context(), quote, []byte("cloud"))
	if err != nil || phase != model.WalletTransferSubmitted {
		t.Fatal(phase, err)
	}
	if len(m.sent) != 1 || !bytes.Equal(m.sent[0].DataNormal, []byte("signed")) || len(w.signed) != 1 || !strings.Contains(w.signed[0], `"kind":"rawPayload"`) || !strings.Contains(w.signed[0], `"bounce":true`) {
		t.Errorf("sent %+v, signed %s", m.sent, w.signed)
	}
	// The same quote pays once.
	if _, err := s.PayGiftQuote(t.Context(), quote, []byte("cloud")); !errors.Is(err, model.ErrWalletChatQuote) || len(m.sent) != 1 {
		t.Errorf("again: %v, %d sent", err, len(m.sent))
	}

	// The answer lost after the transfer went out is not a failure.
	w.lost = true
	if quote, err = s.QuoteGift(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if phase, err = s.PayGiftQuote(t.Context(), quote, []byte("cloud")); err != nil || phase != model.WalletTransferUnknown {
		t.Errorf("with the answer lost: %v, %v", phase, err)
	}
}

// A fixed sale tells what its contract takes, and may go to another.
func TestBuyGiftFixedSale(t *testing.T) {
	s, m := newMarketServer(t)
	useFakeWallet(s)
	m.onchain(true)
	p := model.GiftPurchase{Listing: listed(t, s, model.GiftMarketFilter{}), Payment: model.PayWallet, To: giftTestUser}
	quote, err := s.QuoteGift(t.Context(), p)
	if err != nil || quote.Gas != 50_000_000 || quote.Total != 2_050_000_007 {
		t.Fatalf("%+v, %v", quote, err)
	}
	if to, _ := m.sales[0].Peer.(*tg.InputPeerUser); to == nil || to.UserID != giftTestUser {
		t.Errorf("sale %+v", m.sales[0])
	}
}

func TestBuyGiftWithWalletRefusals(t *testing.T) {
	quote := func(t *testing.T, to int64, change func(*marketServer, *fakeGiftWallet)) error {
		s, m := newMarketServer(t)
		w := useFakeWallet(s)
		m.onchain(false)
		p := model.GiftPurchase{Listing: listed(t, s, model.GiftMarketFilter{}), Payment: model.PayWallet, To: to}
		change(m, w)
		_, err := s.QuoteGift(t.Context(), p)
		return err
	}
	giftProblemIs(t, quote(t, giftTestUser, func(*marketServer, *fakeGiftWallet) {}), model.GiftRefused)
	e := giftProblemIs(t, quote(t, 0, func(m *marketServer, _ *fakeGiftWallet) {
		m.saleErr = tgerr.New(400, "STARGIFT_ONCHAIN_PRICE_CHANGED")
		m.gift.SetResellAmount([]tg.StarsAmountClass{&tg.StarsTonAmount{Amount: 3_000_000_000}})
	}), model.GiftPriceChanged)
	if e.Price != 3_000_000_000 {
		t.Errorf("the new price is %d", e.Price)
	}
	giftProblemIs(t, quote(t, 0, func(m *marketServer, _ *fakeGiftWallet) {
		m.saleErr = tgerr.New(400, "STARGIFT_ONCHAIN_NOT_FOR_SALE")
	}), model.GiftNotForSale)
	// Telegram may not ask for more than the user agreed to.
	giftProblemIs(t, quote(t, 0, func(m *marketServer, _ *fakeGiftWallet) {
		m.sale.(*tg.PaymentsStarGiftOnchainSalePayload).Amount++
	}), model.GiftFailed)
	giftProblemIs(t, quote(t, 0, func(m *marketServer, _ *fakeGiftWallet) {
		m.onchain(true)
		m.sale.(*tg.PaymentsStarGiftOnchainFixedSalePayload).Messages[0].Mode = 64
	}), model.GiftSaleUnsupported)
	if err := quote(t, 0, func(m *marketServer, _ *fakeGiftWallet) { m.wallet = 2_000_000_003 }); !errors.Is(err, model.ErrWalletInsufficientFunds) {
		t.Errorf("with no money for the fee: %v", err)
	}
	if err := quote(t, 0, func(_ *marketServer, w *fakeGiftWallet) { w.pending = true }); !errors.Is(err, model.ErrWalletChatPending) {
		t.Errorf("with a transfer on its way: %v", err)
	}
}

// The gifts of an auction are not in the shop, but may be resold.
func TestGiftCollections(t *testing.T) {
	s, g := newGiftServer(t)
	auction := &tg.StarGift{ID: 8, Title: "Bell", Auction: true, New: true, Sticker: giftTestSticker(72)}
	auction.SetAvailabilityResale(3)
	auction.SetResellMinStars(500)
	old := &tg.StarGift{ID: 6, Title: "Cap", Sticker: giftTestSticker(73)}
	old.SetAvailabilityResale(9)
	old.SetResellMinStars(125)
	g.catalog = append(g.catalog, old, auction)
	got, err := s.GiftCollections(t.Context())
	if err != nil || len(got) != 2 || got[0].Title != "Bell" || got[0].Stars != 500 || got[1].ID != "6" || got[1].Listed != 9 || got[1].Sticker == nil {
		t.Fatalf("%+v, %v", got, err)
	}
}
