// SPDX-License-Identifier: Unlicense OR MIT

package mockstore

import (
	"context"
	"crypto/rand"
	"slices"
	"strconv"
	"time"

	"komarugram/internal/messenger/model"
)

// The demo's Money section: a wallet with a balance, activity of every
// kind the UI must tell apart, and collectibles, as Telegram's wallet
// would answer after a refresh. The demo has no provider to wait on.

const demoWalletBalance = 1_000_000_000

// demoWallet is what the section shows.
var demoWallet = model.WalletAccount{
	FreeTransfers:     5,
	GaslessKnown:      true,
	Address:           "0QDVFpbPruKp0vUAhGl9TtYsj5T1q9KfEhy84ebLMNCypC2Z",
	Balance:           strconv.FormatUint(demoWalletBalance, 10),
	Status:            model.WalletActive,
	BackupEnabled:     true,
	RecoveryAvailable: true,
	RecoveryRevision:  1,
	BackupAvailable:   true,
	Account:           model.WalletReady,
	Activity:          model.WalletReady,
	Collectibles:      model.WalletReady,
}

// demoWalletStaking is the stake beside the balance, a part of it on its way
// back.
var demoWalletStaking = model.WalletStaking{
	Staked: 12_500_123_456, Pending: 1_500_000_000, Rate: 0.042, Earned: 217_384_950,
}

// demoWalletTransactions is the activity, the newest first, covering
// every row kind: a plain transfer in and out, a sponsored one, one with
// an encrypted comment, a bounced one, a key rotation, a collectible move
// and what was done with the staking pool.
var demoWalletTransactions = []model.WalletTransaction{
	{
		ID: "t1", Incoming: true, Amount: "2500000000", Fee: "0",
		TxHash:  "0000000000000000000000000000000000000000000000000000000000000001",
		Date:    time.Date(2026, 11, 30, 12, 4, 0, 0, time.Local),
		Comment: "За обед",
		Peer:    model.WalletPeer{UserID: LandmarkChat, Address: demoWalletAddresses[0].Address},
	},
	{
		ID: "t2", Incoming: false, Gasless: true, Amount: "1000000000", Fee: "12000000",
		TxHash:  "0000000000000000000000000000000000000000000000000000000000000002",
		Date:    time.Date(2026, 11, 28, 19, 33, 0, 0, time.Local),
		Comment: "Кофе на всех",
		Peer:    model.WalletPeer{UserID: DemoWeatherBot, Address: demoWalletAddresses[1].Address},
	},
	{
		ID: "t3", Incoming: true, CommentEncrypted: true, Amount: "500000000", Fee: "0",
		Date: time.Date(2026, 11, 25, 9, 15, 0, 0, time.Local),
		Peer: model.WalletPeer{Address: "0QC1kS0tiT7d0OqbfYITkDbOmqi0kLHLcOa2MOCjo2oCg-jL"},
	},
	{
		ID: "t4", Incoming: false, Failed: true, Amount: "999900000000", Fee: "1300000",
		Date: time.Date(2026, 11, 20, 17, 2, 0, 0, time.Local),
		Peer: model.WalletPeer{Address: "0QDyxnTG4iZAoz4rFtHtQ3mwUGX04JBFMvX3qOpyddkkqOHO"},
	},
	{
		ID: "t5", KeyChange: true, Fee: "1040000",
		Date: time.Date(2026, 11, 18, 11, 46, 0, 0, time.Local),
	},
	{
		ID: "t6", Incoming: true, Amount: "1",
		Date:        time.Date(2026, 11, 12, 15, 20, 0, 0, time.Local),
		Peer:        model.WalletPeer{Address: demoWalletCollectibles[0].Address},
		Collectible: &demoWalletCollectibles[0],
	},
	{
		ID: "t7", Staking: model.WalletStakingRequest, Amount: "0", Fee: "6100000",
		Date: time.Date(2026, 11, 10, 8, 41, 0, 0, time.Local),
	},
	{
		ID: "t8", Incoming: true, Staking: model.WalletStakingWithdrawal, Amount: "3000000000", Fee: "0",
		Date: time.Date(2026, 11, 6, 21, 10, 0, 0, time.Local),
	},
	{
		ID: "t9", Staking: model.WalletStakingDeposit, Amount: "17000000000", Fee: "9400000",
		Date: time.Date(2026, 11, 2, 10, 5, 0, 0, time.Local),
	},
}

// demoWalletCollectibles is what the wallet owns: a username on chain
// and a gift that was moved to the wallet.
var demoWalletCollectibles = []model.WalletCollectible{
	{
		Address:           "EQBSZt7fJYIqUsJ6MM02asDMkSVdZgjlIighVsgCUf_YKzSk",
		CollectionAddress: "EQA-aZ6MFhWZK3sKFbKYyTaHn2ID9yTfS-FmWfcsKlAv5spv",
		Index:             "komo",
		Name:              "komo.t.me",
		Description:       "A Telegram username kept on chain",
		Kind:              model.WalletCollectibleUsername,
	},
	{
		Address:           "EQBWJ-LPP_RG3k5lRQ8XnJ-athxf5qSKXS9tnwcuNp6vLLl2t",
		CollectionAddress: "EQA-aZ6MFhWZK3sKFbKYyTaHn2ID9yTfS-FmWfcsKlAv5spv",
		Index:             "773",
		Name:              "Gift 773",
		Description:       "A unique gift moved onto the wallet",
		Kind:              model.WalletCollectibleGift,
	},
}

// demoWalletAddresses is who the wallet can send to.
var demoWalletAddresses = []model.WalletAddress{
	{UserID: LandmarkChat, Address: "0QCGZzBiX_aa2fWqBr5nD0QVbdPSUcTBhnb_pcytdpJcdLlO"},
	{UserID: DemoWeatherBot, Address: "0QBjTcBlVI3vWtVRQ8XnJ-athxf5qSKXS9tnwcuNp6vLLl2t"},
}

// WalletAccount implements model.WalletSection for -demo.
func (s *Store) WalletAccount() model.WalletAccount {
	s.mu.Lock()
	defer s.mu.Unlock()
	account := demoWallet
	account.Balance = strconv.FormatUint(demoWalletBalance-s.walletSpent, 10)
	account.FreeTransfers = s.demoFreeTransfersLocked(time.Now())
	staking := demoWalletStaking
	staking.RoundCloses = s.created.Add(5*time.Hour + 12*time.Minute)
	account.Staking = &staking
	return account
}

func (s *Store) demoFreeTransfersLocked(now time.Time) int {
	year, month, day := now.Date()
	start := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	left := demoWallet.FreeTransfers
	for _, row := range s.walletSent {
		if row.Date.Before(start) {
			break
		}
		if row.Gasless {
			left--
		}
	}
	return max(0, left)
}

// WalletTransactions implements model.WalletSection for -demo.
func (s *Store) WalletTransactions() []model.WalletTransaction {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Concat(s.walletSent, demoWalletTransactions)
}

// WalletCollectibles implements model.WalletSection for -demo.
func (s *Store) WalletCollectibles() []model.WalletCollectible {
	return demoWalletCollectibles
}

// WalletAddresses implements model.WalletSection for -demo.
func (s *Store) WalletAddresses() []model.WalletAddress {
	return slices.Clone(demoWalletAddresses)
}

func (s *Store) WalletSendDemo(recipient model.WalletAddress, nanograms uint64) bool {
	if nanograms == 0 || !slices.Contains(demoWalletAddresses, recipient) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if nanograms > demoWalletBalance-s.walletSpent {
		return false
	}
	s.walletSpent += nanograms
	s.walletSent = slices.Insert(s.walletSent, 0, model.WalletTransaction{
		ID:     "demo-send-" + strconv.Itoa(len(s.walletSent)+1),
		Amount: strconv.FormatUint(nanograms, 10),
		Fee:    "0",
		Date:   time.Now(),
		Peer:   model.WalletPeer{UserID: recipient.UserID, Address: recipient.Address},
	})
	return true
}

// WalletRefresh implements model.WalletSection for -demo: the demo is
// already loaded, there is nothing to ask again.
func (s *Store) WalletRefresh() {}

func (s *Store) WalletRecoveryPhrase(ctx context.Context, revision uint64, _ []byte) ([]byte, error) {
	if revision != demoWallet.RecoveryRevision {
		return nil, model.ErrWalletPhraseUnavailable
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	// Deliberately not a valid recovery phrase.
	return []byte("demo sample only shown here for testing this feature with fake words"), nil
}

func (s *Store) WalletChatAvailable(chat int64) bool { return chat == LandmarkChat }

func (s *Store) WalletChatRecipient(ctx context.Context, chat int64) (model.WalletChatTarget, error) {
	if err := ctx.Err(); err != nil {
		return model.WalletChatTarget{}, err
	}
	if !s.WalletChatAvailable(chat) {
		return model.WalletChatTarget{}, model.ErrWalletChatRecipient
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return model.WalletChatTarget{
		ChatID: chat, Sender: demoWallet.Address, Recipient: demoWalletAddresses[0].Address,
		Minimum: 100_000_000, Balance: demoWalletBalance - s.walletSpent,
	}, nil
}

func (s *Store) WalletQuoteChatTransfer(ctx context.Context, chat int64, amount uint64) (model.WalletChatQuote, error) {
	var quote model.WalletChatQuote
	target, err := s.WalletChatRecipient(ctx, chat)
	if err != nil {
		return quote, err
	}
	const fee = 494_942
	if amount < target.Minimum || amount > target.Balance {
		return quote, model.ErrWalletInsufficientFunds
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	quote = model.WalletChatQuote{Target: target, Amount: amount, Fee: fee, Total: amount + fee, ID: rand.Text()}
	if s.demoFreeTransfersLocked(time.Now()) > 0 {
		quote.Gasless, quote.FallbackFee = true, fee
		quote.Fee, quote.Total = 0, amount
	}
	if quote.Total > demoWalletBalance-s.walletSpent {
		return model.WalletChatQuote{}, model.ErrWalletInsufficientFunds
	}
	s.walletChatQuote = quote
	return quote, nil
}

func (s *Store) WalletSendChatTransfer(ctx context.Context, quote model.WalletChatQuote, _ []byte) (model.WalletTransferPhase, error) {
	if err := ctx.Err(); err != nil {
		return model.WalletTransferFailed, err
	}
	if !s.WalletChatAvailable(quote.Target.ChatID) {
		return model.WalletTransferFailed, model.ErrWalletChatUnavailable
	}
	chat := quote.Target.ChatID
	s.History(chat)
	s.mu.Lock()
	if quote.ID == "" || quote != s.walletChatQuote || quote.Total > demoWalletBalance-s.walletSpent {
		s.mu.Unlock()
		return model.WalletTransferFailed, model.ErrWalletChatQuote
	}
	s.walletChatQuote = model.WalletChatQuote{}
	s.walletSpent += quote.Total
	now := time.Now()
	s.walletSent = slices.Insert(s.walletSent, 0, model.WalletTransaction{
		ID: quote.ID, Amount: strconv.FormatUint(quote.Amount, 10), Fee: strconv.FormatUint(quote.Fee, 10),
		Date: now, Gasless: quote.Gasless, Peer: model.WalletPeer{UserID: chat, Address: quote.Target.Recipient},
	})
	h := s.histories[chat]
	id := model.MessageID(1)
	if n := len(h.Messages); n != 0 {
		id = h.Messages[n-1].Key.MessageID + 1
	}
	message := model.Message{Key: model.MessageKey{AccountID: "demo", ChatID: chat, MessageID: id},
		Date: now, SenderID: s.me.ID, Kind: model.MessageService, Outgoing: true, ContentRevision: 1,
		Service: &model.ServiceAction{Kind: model.ServiceGramTransfer, Count: int64(quote.Amount),
			GramTransfer: &model.GramTransferMessage{Address: quote.Target.Recipient}},
	}
	h.Messages = append(slices.Clone(h.Messages), message)
	h.Revision++
	s.histories[chat] = h
	changed := s.changed
	s.mu.Unlock()
	if changed != nil {
		changed()
	}
	if quote.Gasless {
		return model.WalletTransferSponsored, nil
	}
	return model.WalletTransferSubmitted, nil
}
