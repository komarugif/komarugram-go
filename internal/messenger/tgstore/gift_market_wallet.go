// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/gotd/td/tg"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wallet"
)

// A gift of the blockchain is bought as Telegram Desktop buys it
// (star_gift_onchain_buy_box.cpp): Telegram makes the message that pays the
// contract (payments.buyStarGiftOnchain), for the price the user saw; the
// account's wallet signs it, and Telegram sends it on, as any transfer of the
// wallet (wallet_chat.go).

// giftQuoteAge is how long a transfer offered may be signed.
const giftQuoteAge = 2 * time.Minute

// contractSendMode is the mode the wallet engine sends messages with: the
// fee is paid beside the amount, and errors are not fatal. A message that
// asks for another cannot be made.
const contractSendMode = 3

// giftWallet is what of the wallet engine buys a gift.
type giftWallet interface {
	EstimateTonConnectSend(ctx context.Context, request []byte) (uint64, error)
	SendTonConnectRequest(ctx context.Context, request []byte, submit func(context.Context, []byte) error) (wallet.SendResult, string, error)
	ResolveChatTransfer(ctx context.Context) (wallet.SendStatus, error)
	Close(ctx context.Context) error
}

func (s *Store) openGiftWallet(ctx context.Context, api *tg.Client, address string, key []byte, secret *chatWalletSecret) (giftWallet, error) {
	if s.giftMarket.wallet != nil {
		return s.giftMarket.wallet(ctx, api, address, key, secret)
	}
	return s.walletChatEngine(ctx, api, address, key, secret)
}

func (s *Store) giftWalletPhrase(ctx context.Context, api *tg.Client, address string, key, password []byte) ([]byte, error) {
	if s.giftMarket.phrase != nil {
		return s.giftMarket.phrase(ctx, api, address, key, password)
	}
	return s.chatWalletPhrase(ctx, api, address, key, password)
}

// saleMessage is what the wallet pays for a gift of price, as Telegram
// answered; gas is what is paid over the price.
func saleMessage(answer tg.PaymentsStarGiftOnchainSalePayloadClass, price uint64) (m wallet.ContractMessage, gas uint64, err error) {
	switch a := answer.(type) {
	case *tg.PaymentsStarGiftOnchainSalePayload:
		if a.Amount <= 0 || uint64(a.Amount) != price {
			return m, 0, fmt.Errorf("the sale asks for %d nanograms, not %d", a.Amount, price)
		}
		return wallet.ContractMessage{Destination: a.NftAddress, Nanograms: price, Body: a.Payload}, 0, nil
	case *tg.PaymentsStarGiftOnchainFixedSalePayload:
		if len(a.Messages) != 1 || len(a.GaslessMessages) != 0 {
			return m, 0, &model.GiftError{Problem: model.GiftSaleUnsupported, Err: fmt.Errorf("a fixed sale of %d messages", len(a.Messages))}
		}
		raw := a.Messages[0]
		if _, init := raw.GetInitState(); init || raw.Mode != contractSendMode {
			return m, 0, &model.GiftError{Problem: model.GiftSaleUnsupported, Err: fmt.Errorf("a fixed sale with mode %d, a contract to deploy: %t", raw.Mode, init)}
		}
		// The price is the contract's to check; what it takes for its work is
		// told to the user before anything is signed.
		if raw.Value <= 0 || uint64(raw.Value) < price {
			return m, 0, fmt.Errorf("the sale asks for %d nanograms, less than %d", raw.Value, price)
		}
		return wallet.ContractMessage{Destination: raw.Destination, Nanograms: uint64(raw.Value), Body: raw.Body}, uint64(raw.Value) - price, nil
	}
	return m, 0, fmt.Errorf("a sale in %T", answer)
}

// QuoteGift implements model.GiftMarket.
func (s *Store) QuoteGift(ctx context.Context, p model.GiftPurchase) (model.GiftWalletQuote, error) {
	var quote model.GiftWalletQuote
	if p.Payment != model.PayWallet || !slices.Contains(p.Listing.Payments(), model.PayWallet) || p.Listing.Gift.Slug == "" || p.Listing.Nanograms > math.MaxInt64 {
		return quote, &model.GiftError{Problem: model.GiftNotForSale}
	}
	self := p.To == 0 || p.To == s.Me().ID
	if !self && !p.Listing.ForOthers() {
		return quote, &model.GiftError{Problem: model.GiftRefused}
	}
	if !s.WalletAddressAvailable() {
		return quote, model.ErrWalletChatUnavailable
	}
	if !s.walletChatMu.TryLock() {
		return quote, model.ErrWalletChatPending
	}
	defer s.walletChatMu.Unlock()
	ctx, api, _, done, err := s.walletTransferOperation(ctx, 0)
	if err != nil {
		return quote, err
	}
	defer done()
	target, state, err := s.walletSenderState(ctx, api)
	if err != nil {
		return quote, err
	}
	price := p.Listing.Nanograms
	if price > target.Balance {
		return quote, model.ErrWalletInsufficientFunds
	}
	to, words, err := s.listingTaker(ctx, api, p.To)
	if err != nil {
		return quote, s.purchaseProblem(ctx, api, p, err, false)
	}
	request := &tg.PaymentsBuyStarGiftOnchainRequest{ShowName: !p.HideName, Slug: p.Listing.Gift.Slug, ExpectedAmount: int64(price)}
	if !self {
		request.SetPeer(to)
	}
	if message := p.Message.Trimmed(); words && message.Text != "" {
		request.SetMessage(tg.TextWithEntities{Text: message.Text, Entities: inputEntities(message.Entities)})
	}
	answer, err := api.PaymentsBuyStarGiftOnchain(ctx, request)
	if err != nil {
		return quote, s.purchaseProblem(ctx, api, p, err, false)
	}
	message, gas, err := saleMessage(answer, price)
	if err != nil {
		return quote, s.purchaseProblem(ctx, api, p, err, false)
	}
	if destination := model.WalletMainnetAddress(message.Destination); destination == "" || destination == target.Sender {
		return quote, &model.GiftError{Err: errors.New("the sale names no contract to pay")}
	}
	id := "gift:" + p.Listing.Gift.Slug + ":" + rand.Text()
	signed, err := wallet.ContractRequest(id, []wallet.ContractMessage{message})
	if err != nil {
		return quote, &model.GiftError{Err: err}
	}
	engine, err := s.openGiftWallet(ctx, api, target.Sender, state.PublicKey, &chatWalletSecret{})
	if err != nil {
		return quote, err
	}
	defer engine.Close(context.Background())
	if err := chatWalletSendReady(ctx, engine); err != nil {
		return quote, err
	}
	total, err := engine.EstimateTonConnectSend(ctx, signed)
	if err != nil {
		return quote, err
	}
	if total < message.Nanograms {
		return quote, &model.GiftError{Err: fmt.Errorf("the transfer of %d nanograms costs %d", message.Nanograms, total)}
	}
	if total > target.Balance {
		return quote, model.ErrWalletInsufficientFunds
	}
	quote = model.GiftWalletQuote{ID: id, Purchase: p, Price: price, Gas: gas, Fee: total - message.Nanograms, Total: total, Balance: target.Balance}
	g := &s.giftMarket
	g.mu.Lock()
	g.quote, g.request, g.sender, g.at = quote, signed, target.Sender, time.Now()
	g.mu.Unlock()
	return quote, nil
}

// PayGiftQuote implements model.GiftMarket. What is signed is the message the
// quote was made of, whatever the sale is by now: its contract refuses a
// price of before, and the money comes back.
func (s *Store) PayGiftQuote(ctx context.Context, quote model.GiftWalletQuote, password []byte) (model.WalletTransferPhase, error) {
	if !s.WalletAddressAvailable() {
		return model.WalletTransferFailed, model.ErrWalletChatUnavailable
	}
	if !s.walletChatMu.TryLock() {
		return model.WalletTransferFailed, model.ErrWalletChatPending
	}
	defer s.walletChatMu.Unlock()
	g := &s.giftMarket
	sender := ""
	current := func() ([]byte, bool) {
		g.mu.Lock()
		defer g.mu.Unlock()
		sender = g.sender
		return g.request, quote.ID != "" && reflect.DeepEqual(quote, g.quote) && time.Since(g.at) <= giftQuoteAge
	}
	if _, ok := current(); !ok {
		return model.WalletTransferFailed, model.ErrWalletChatQuote
	}
	ctx, api, _, done, err := s.walletTransferOperation(ctx, 0)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	defer done()
	target, state, err := s.walletSenderState(ctx, api)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	if target.Sender != sender {
		return model.WalletTransferFailed, model.ErrWalletChatQuote
	}
	if quote.Total > target.Balance {
		return model.WalletTransferFailed, model.ErrWalletInsufficientFunds
	}
	secret := &chatWalletSecret{}
	engine, err := s.openGiftWallet(ctx, api, target.Sender, state.PublicKey, secret)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	defer engine.Close(context.Background())
	if err := chatWalletSendReady(ctx, engine); err != nil {
		return model.WalletTransferFailed, err
	}
	if secret.phrase, err = s.giftWalletPhrase(ctx, api, target.Sender, state.PublicKey, password); err != nil {
		return model.WalletTransferFailed, err
	}
	defer clear(secret.phrase)
	request, ok := current()
	if !ok {
		return model.WalletTransferFailed, model.ErrWalletChatQuote
	}
	// From here on the transfer is tried once.
	g.mu.Lock()
	g.quote, g.request = model.GiftWalletQuote{}, nil
	g.mu.Unlock()
	attempted := false
	result, _, err := engine.SendTonConnectRequest(ctx, request, func(ctx context.Context, normal []byte) error {
		if attempted {
			return errors.New("wallet: Telegram submission already started")
		}
		attempted = true
		hash := sha256.Sum256([]byte(quote.ID))
		randomID := int64(binary.LittleEndian.Uint64(hash[:8]))
		if randomID == 0 {
			randomID = 1
		}
		_, err := s.submitChatWalletTransfer(ctx, api, &tg.InputUserEmpty{}, randomID, normal, nil)
		return err
	})
	switch {
	case err == nil && result.Phase == "submitted":
		s.WalletRefresh()
		return model.WalletTransferSubmitted, nil
	case attempted || result.Phase == "submissionUnknown":
		return model.WalletTransferUnknown, nil
	case err == nil:
		err = errors.New("wallet: could not submit the purchase")
	}
	return model.WalletTransferFailed, err
}
