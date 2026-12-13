// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"time"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
)

func (s *Store) WalletAddressAvailable() bool {
	if !s.Wallet().Available {
		return false
	}
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	return !s.history.closing && s.money.api != nil && s.money.session.Err() == nil
}

func (s *Store) WalletQuoteAddressTransfer(ctx context.Context, address string, amount uint64) (model.WalletChatQuote, error) {
	if !s.WalletAddressAvailable() {
		return model.WalletChatQuote{}, model.ErrWalletChatUnavailable
	}
	return s.quoteWalletTransfer(ctx, 0, address, amount)
}

func (s *Store) WalletSendAddressTransfer(ctx context.Context, quote model.WalletChatQuote, password []byte) (model.WalletTransferPhase, error) {
	if quote.Target.ChatID != 0 || !s.WalletAddressAvailable() {
		return model.WalletTransferFailed, model.ErrWalletChatUnavailable
	}
	return s.sendWalletTransfer(ctx, quote, password)
}

// walletTransferOperation ties a send or fee preview to the live session and
// keeps the account journal open until the operation finishes.
func (s *Store) walletTransferOperation(ctx context.Context, chat int64) (context.Context, *tg.Client, peerRecord, func(), error) {
	if chat != 0 {
		ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
		return ctx, api, peer, done, err
	}
	c := s.history
	c.mu.Lock()
	defer c.mu.Unlock()
	w := &s.money
	if c.closing || w.api == nil || w.session.Err() != nil {
		return nil, nil, peerRecord{}, nil, model.ErrWalletChatUnavailable
	}
	c.wg.Add(1)
	child, cancel := context.WithTimeout(ctx, time.Minute)
	stop := context.AfterFunc(w.session, cancel)
	return child, w.api, peerRecord{}, func() { stop(); cancel(); c.wg.Done() }, nil
}

func (s *Store) walletTransferTarget(ctx context.Context, api *tg.Client, peer peerRecord, address string) (model.WalletChatTarget, *tg.WalletState, error) {
	if peer.ID != 0 {
		return s.walletChatTarget(ctx, api, peer)
	}
	destination := model.WalletMainnetDestination(address)
	if destination == "" {
		return model.WalletChatTarget{}, nil, model.ErrWalletAddressRecipient
	}
	target, state, err := s.walletSenderState(ctx, api)
	if err != nil {
		return target, nil, err
	}
	if model.WalletMainnetAddress(destination) == target.Sender {
		return model.WalletChatTarget{}, nil, model.ErrWalletAddressRecipient
	}
	target.Recipient = destination
	return target, state, nil
}
