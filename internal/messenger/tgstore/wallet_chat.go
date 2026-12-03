// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"errors"
	"time"

	"github.com/gotd/td/tg"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/wallet"
)

var _ model.WalletChatSender = (*Store)(nil)

func (s *Store) WalletChatAvailable(chat int64) bool {
	if chat <= 0 || chat == s.Me().ID || !s.Wallet().Available || !wallet.ChatTransferModuleConfigured() {
		return false
	}
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	peer := s.history.peers[chat]
	return peer.Kind == "user" && s.history.api != nil && !s.history.closing
}

func (s *Store) WalletChatRecipient(ctx context.Context, chat int64) (model.WalletChatTarget, error) {
	if !s.WalletChatAvailable(chat) {
		return model.WalletChatTarget{}, model.ErrWalletChatUnavailable
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return model.WalletChatTarget{}, err
	}
	defer done()
	target, _, err := s.walletChatTarget(ctx, api, peer)
	return target, err
}

func (s *Store) walletChatTarget(ctx context.Context, api *tg.Client, peer peerRecord) (model.WalletChatTarget, *tg.WalletState, error) {
	var target model.WalletChatTarget
	if peer.Kind != "user" {
		return target, nil, model.ErrWalletChatUnavailable
	}
	input := &tg.InputUser{UserID: peer.ID, AccessHash: peer.Hash}
	full, err := api.UsersGetFullUser(ctx, input)
	if err != nil {
		return target, nil, err
	}
	if full == nil || full.FullUser.Blocked || full.FullUser.SendPaidMessagesStars > 0 {
		return target, nil, model.ErrWalletChatUnavailable
	}
	for _, entry := range full.Users {
		if user, ok := entry.(*tg.User); ok && user.ID == peer.ID && (user.Bot || user.Deleted) {
			return target, nil, model.ErrWalletChatUnavailable
		}
	}
	state, err := api.WalletGetState(ctx)
	if err != nil {
		return target, nil, err
	}
	active, ok := state.(*tg.WalletState)
	if !ok || active == nil || active.Balance < 0 {
		return target, nil, model.ErrWalletChatUnavailable
	}
	sender := model.WalletMainnetAddress(active.Address)
	if sender == "" || !active.BackupEnabled || !active.CanExportPhrase || len(active.PublicKey) != 32 {
		return target, nil, model.ErrWalletChatBackup
	}
	answer, err := api.WalletGetUserAddresses(ctx, &tg.WalletGetUserAddressesRequest{
		Force: true, ID: []tg.InputUserClass{input},
	})
	if err != nil {
		return target, nil, err
	}
	var recipient string
	if answer != nil {
		for _, address := range answer.Addresses {
			if address.UserID == peer.ID {
				candidate := model.WalletMainnetAddress(address.Address)
				if recipient != "" && candidate != recipient {
					return target, nil, model.ErrWalletChatRecipient
				}
				recipient = candidate
			}
		}
	}
	if recipient == "" || recipient == sender {
		return target, nil, model.ErrWalletChatRecipient
	}
	return model.WalletChatTarget{
		ChatID: peer.ID, Sender: sender, Recipient: recipient, Balance: uint64(active.Balance),
		Minimum: s.Wallet().MinimumTransfer,
	}, active, nil
}

func (s *Store) WalletQuoteChatTransfer(ctx context.Context, chat int64, amount uint64) (model.WalletChatQuote, error) {
	var quote model.WalletChatQuote
	if !s.WalletChatAvailable(chat) || !s.walletChatMu.TryLock() {
		return quote, model.ErrWalletChatUnavailable
	}
	defer s.walletChatMu.Unlock()
	ctx, api, peer, _, done, err := s.peerOperation(ctx, chat)
	if err != nil {
		return quote, err
	}
	defer done()
	target, active, err := s.walletChatTarget(ctx, api, peer)
	if err != nil {
		return quote, err
	}
	if amount == 0 || amount < target.Minimum || amount >= target.Balance {
		return quote, model.ErrWalletInsufficientFunds
	}
	engine, err := s.walletChatEngine(ctx, api, target.Sender, active.PublicKey, &chatWalletSecret{})
	if err != nil {
		return quote, err
	}
	defer engine.Close(context.Background())
	if err := chatWalletSendReady(ctx, engine); err != nil {
		return quote, err
	}
	total, err := engine.EstimateChatTransfer(ctx, target.Recipient, amount)
	if err != nil {
		return quote, err
	}
	if total > target.Balance {
		return quote, model.ErrWalletInsufficientFunds
	}
	quote = model.WalletChatQuote{Target: target, Amount: amount, Fee: total - amount, Total: total, ID: rand.Text()}
	s.walletChatQuote, s.walletChatQuoteTime = quote, time.Now()
	return quote, nil
}

func (s *Store) WalletSendChatTransfer(ctx context.Context, quote model.WalletChatQuote, password []byte) (model.WalletTransferPhase, error) {
	if !s.WalletChatAvailable(quote.Target.ChatID) || !s.walletChatMu.TryLock() {
		return model.WalletTransferFailed, model.ErrWalletChatUnavailable
	}
	defer s.walletChatMu.Unlock()
	if quote.ID == "" || quote != s.walletChatQuote || time.Since(s.walletChatQuoteTime) > 2*time.Minute {
		return model.WalletTransferFailed, model.ErrWalletChatQuote
	}
	ctx, api, peer, _, done, err := s.peerOperation(ctx, quote.Target.ChatID)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	defer done()
	target, active, err := s.walletChatTarget(ctx, api, peer)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	if target.Recipient != quote.Target.Recipient || target.Sender != quote.Target.Sender ||
		quote.Amount < target.Minimum {
		return model.WalletTransferFailed, model.ErrWalletChatQuote
	}
	if quote.Total > target.Balance {
		return model.WalletTransferFailed, model.ErrWalletInsufficientFunds
	}
	secret := &chatWalletSecret{}
	engine, err := s.walletChatEngine(ctx, api, target.Sender, active.PublicKey, secret)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	defer engine.Close(context.Background())
	if err := chatWalletSendReady(ctx, engine); err != nil {
		return model.WalletTransferFailed, err
	}
	secret.phrase, err = s.chatWalletPhrase(ctx, api, target.Sender, active.PublicKey, password)
	if err != nil {
		return model.WalletTransferFailed, err
	}
	defer clear(secret.phrase)
	s.walletChatQuote = model.WalletChatQuote{}
	attempted := false
	result, err := engine.SendChatTransfer(ctx, quote.ID, target.Recipient, quote.Amount, func(ctx context.Context, boc []byte) error {
		if attempted {
			return errors.New("wallet: Telegram submission already started")
		}
		attempted = true
		hash := sha256.Sum256([]byte(quote.ID))
		randomID := int64(binary.LittleEndian.Uint64(hash[:8]))
		if randomID == 0 {
			randomID = 1
		}
		return s.submitChatWalletTransfer(ctx, api, &tg.InputUser{UserID: peer.ID, AccessHash: peer.Hash}, randomID, boc)
	})
	if err == nil && result.Phase == "submitted" {
		s.WalletRefresh()
		return model.WalletTransferSubmitted, nil
	}
	if attempted || result.Phase == "submissionUnknown" {
		return model.WalletTransferUnknown, nil
	}
	if err == nil {
		err = errors.New("wallet: could not submit chat transfer")
	}
	return model.WalletTransferFailed, err
}

func (s *Store) submitChatWalletTransfer(ctx context.Context, api *tg.Client, user *tg.InputUser, randomID int64, boc []byte) error {
	updates, err := api.WalletSendTransfer(ctx, &tg.WalletSendTransferRequest{DataNormal: boc, UserID: user, RandomID: randomID})
	if err != nil {
		return err
	}
	_ = s.Handle(ctx, updates)
	var all []tg.UpdateClass
	switch u := updates.(type) {
	case *tg.Updates:
		all = u.Updates
	case *tg.UpdatesCombined:
		all = u.Updates
	case *tg.UpdateShort:
		all = []tg.UpdateClass{u.Update}
	}
	var hash string
	for _, update := range all {
		if receipt, ok := update.(*tg.UpdateSentWalletTransaction); ok {
			next := model.WalletTransactionHash(receipt.MsgHash)
			if receipt.Gasless || next == "" || (hash != "" && hash != next) {
				return errors.New("wallet: invalid Telegram transfer receipt")
			}
			hash = next
		}
	}
	if hash == "" {
		return errors.New("wallet: Telegram did not return a transfer receipt")
	}
	return nil
}

func chatWalletSendReady(ctx context.Context, engine *wallet.Engine) error {
	state, err := engine.ResolveChatTransfer(ctx)
	if err != nil {
		return err
	}
	switch state.Phase {
	case "idle", "confirmed", "expired", "replaced", "sequenceNumberConsumed", "failed", "cancelled":
		return nil
	}
	return model.ErrWalletChatPending
}

func (s *Store) walletChatEngine(ctx context.Context, api *tg.Client, address string, key []byte, secret *chatWalletSecret) (*wallet.Engine, error) {
	cache := s.historyCache()
	if cache == nil {
		return nil, errors.New("wallet: account journal is unavailable")
	}
	// Rust represents the public key's byte vector as a JSON array.
	keyArray := make([]int, len(key))
	for i, b := range key {
		keyArray[i] = int(b)
	}
	kept, err := json.Marshal(map[string]any{
		"recordId": address, "address": address, "network": "mainnet", "publicKey": keyArray,
		"secretRef": map[string]string{"value": "chat-wallet"},
	})
	if err != nil {
		return nil, err
	}
	engine, err := wallet.NewEngine(ctx, wallet.Host{
		Provider: wallet.MainnetReadProvider{Telegram: wallet.ToncenterProvider{API: api}},
		Secrets:  secret, Journal: chatWalletJournal{ctx: ctx, cache: cache},
	})
	if err != nil {
		return nil, err
	}
	if !engine.SupportsChatTransfers() {
		engine.Close(context.Background())
		return nil, model.ErrWalletChatUnavailable
	}
	if err := engine.OpenClient(ctx, kept); err != nil {
		engine.Close(context.Background())
		return nil, err
	}
	return engine, nil
}

func (s *Store) chatWalletPhrase(ctx context.Context, api *tg.Client, address string, publicKey []byte, password []byte) ([]byte, error) {
	parts, err := walletExportPhrase(ctx, api, password)
	if err != nil {
		return nil, err
	}
	home := s.Me().DC
	s.history.mu.Lock()
	pool := s.history.pool
	s.history.mu.Unlock()
	phrase, err := walletReadPhraseParts(ctx, parts, func(dc int) *tg.Client {
		if dc == home {
			return api
		}
		if pool == nil {
			return nil
		}
		return pool.Client(ctx, dc)
	}, walletRecoveryTrace{})
	if err != nil {
		return nil, err
	}
	derived, signing, err := wallet.RecoveryIdentity(ctx, phrase, false)
	if err != nil || model.WalletMainnetAddress(derived) != address || !bytes.Equal(signing, publicKey) {
		clear(phrase)
		return nil, model.ErrWalletChatBackup
	}
	return phrase, nil
}

type chatWalletSecret struct{ phrase []byte }

func (s *chatWalletSecret) Read(reason wallet.Reason, _, ref string) ([]byte, error) {
	if reason != wallet.ReasonSignTransfer || ref != "chat-wallet" || len(s.phrase) == 0 {
		return nil, wallet.ErrNoSecret
	}
	return s.phrase, nil
}
func (*chatWalletSecret) Store(string, []byte, bool) error { return wallet.ErrNoSecret }
func (*chatWalletSecret) Delete(string) error              { return wallet.ErrNoSecret }

// The store's walletChatMu serializes all engine calls to this account's
// journal. SQLite commits each replacement before the engine may submit.
type chatWalletJournal struct {
	ctx   context.Context
	cache historyCache
}

func (j chatWalletJournal) Load(recordID, slot string) (record wallet.JournalRecord, found bool, err error) {
	found, err = j.cache.Get(j.ctx, "wallet-journal/"+recordID+"/"+slot, &record)
	return record, found, err
}

func (j chatWalletJournal) CompareExchange(m wallet.JournalMutation) (wallet.JournalResult, error) {
	current, found, err := j.Load(m.RecordID, m.Slot)
	if err != nil {
		return wallet.JournalResult{}, err
	}
	if !found && m.ExpectedVersion == nil || found && m.ExpectedVersion != nil && current.Version == *m.ExpectedVersion {
		if err := j.cache.Put(j.ctx, "wallet-journal/"+m.RecordID+"/"+m.Slot, m.Replacement); err != nil {
			return wallet.JournalResult{}, err
		}
		return wallet.JournalResult{Applied: true, Current: &m.Replacement}, nil
	}
	if found {
		return wallet.JournalResult{Current: &current}, nil
	}
	return wallet.JournalResult{}, nil
}
