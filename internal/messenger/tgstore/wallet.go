// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

const walletReadTimeout = 30 * time.Second

type walletSection struct {
	requested bool
	api       *tg.Client
	session   context.Context
	// A refresh or a pushed state supersedes the older state and list requests.
	refresh context.Context
	cancel  context.CancelFunc
	loading bool

	account         model.WalletAccount
	activity        walletList[model.WalletTransaction]
	collectibles    walletList[model.WalletCollectible]
	recoveryKey     [32]byte
	recoveryCancel  context.CancelFunc
	gasless         walletGaslessInfo
	gaslessRevision uint64

	// The connected dApps and the requests of theirs that wait, reread by
	// pollWalletDapps.
	dapps        []model.WalletDapp
	dappRequests []*walletDappRequest
	dappPolling  bool
}

type walletList[T any] struct {
	rows  []T
	next  string
	phase model.WalletPhase
}

var (
	_ model.WalletSection    = (*Store)(nil)
	_ model.WalletPagination = (*Store)(nil)
)

func (s *Store) WalletAccount() model.WalletAccount {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	w := &s.money
	account := w.account
	if w.gasless.current(time.Now()) {
		account.FreeTransfers, account.GaslessKnown = w.gasless.left, true
		account.GaslessResetAt = w.gasless.resetAt
	}
	account.Activity, account.Collectibles = w.activity.phase, w.collectibles.phase
	canPage := !w.loading && w.refresh != nil && w.refresh.Err() == nil
	account.MoreActivity = canPage && w.activity.next != "" && w.activity.phase != model.WalletLoading
	account.MoreCollectibles = canPage && w.collectibles.next != "" && w.collectibles.phase != model.WalletLoading
	return account
}

func (s *Store) WalletTransactions() []model.WalletTransaction {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	rows := slices.Clone(s.money.activity.rows)
	for i := range rows {
		if nft := rows[i].Collectible; nft != nil {
			copy := *nft
			rows[i].Collectible = &copy
		}
	}
	return rows
}

func (s *Store) WalletCollectibles() []model.WalletCollectible {
	s.history.mu.Lock()
	defer s.history.mu.Unlock()
	return slices.Clone(s.money.collectibles.rows)
}

// WalletAddresses has no candidates until there is a recipient picker.
func (s *Store) WalletAddresses() []model.WalletAddress { return nil }

func (s *Store) WalletRefresh() {
	if !s.Wallet().Available {
		return
	}
	c := s.history
	c.mu.Lock()
	w := &s.money
	if c.closing || w.loading {
		c.mu.Unlock()
		return
	}
	w.requested = true
	s.readWalletStateLocked()
	c.mu.Unlock()
	s.changed()
}

// connectWallet makes the account's main MTProto session available after
// app config has been read. The wallet loads once the user has opened Money.
func (s *Store) connectWallet(ctx context.Context, api *tg.Client) {
	available := s.Wallet().Available
	c := s.history
	c.mu.Lock()
	w := &s.money
	if c.closing || !available {
		c.mu.Unlock()
		return
	}
	w.session, w.api = ctx, api
	if w.requested {
		s.readWalletStateLocked()
	}
	c.mu.Unlock()
	s.changed()
}

func (w *walletSection) stopRefresh() {
	if w.cancel != nil {
		w.cancel()
	}
	w.refresh, w.cancel, w.loading = nil, nil, false
	for _, phase := range []*model.WalletPhase{&w.account.Account, &w.activity.phase, &w.collectibles.phase} {
		if *phase == model.WalletLoading {
			*phase = model.WalletFailed
		}
	}
}

func (w *walletSection) disconnect() {
	w.stopRefresh()
	w.cancelRecovery()
	w.account.RecoveryAvailable = false
	w.gasless = walletGaslessInfo{}
	w.session, w.api = nil, nil
}

func (w *walletSection) beginRefresh() context.Context {
	w.stopRefresh()
	w.refresh, w.cancel = context.WithCancel(w.session)
	return w.refresh
}

func (s *Store) readWalletStateLocked() {
	w := &s.money
	if w.api == nil || w.session.Err() != nil {
		if w.account.Account != model.WalletReady {
			w.account.Account = model.WalletFailed
		}
		return
	}
	ctx, api := w.beginRefresh(), w.api
	w.loading = true
	if w.account.Account != model.WalletReady {
		w.account.Account = model.WalletLoading
	}
	s.history.wg.Go(func() {
		done := false
		finish := func(state tg.WalletStateClass, err error) {
			if done {
				// A panic after the state was applied — in the change
				// the UI is told of, say — is not the state's own
				// failure, and the applied state is not to be
				// unmade by the recovery.
				return
			}
			done = true
			current := func() bool {
				s.history.mu.Lock()
				defer s.history.mu.Unlock()
				if w.refresh != ctx {
					return false
				}
				w.loading = false
				s.setWalletStateLocked(state, err)
				return true
			}()
			if current {
				s.changed()
			}
		}
		defer crash.Recover("wallet state", func(p *crash.Panic) { finish(nil, p) })
		request, cancel := context.WithTimeout(ctx, walletReadTimeout)
		defer cancel()
		state, err := api.WalletGetState(request)
		var stickers []model.WalletCardSticker
		var hasStickers bool
		if err == nil && ctx.Err() == nil {
			if _, ok := state.(*tg.WalletState); ok {
				if full, e := api.UsersGetFullUser(request, &tg.InputUserSelf{}); e == nil {
					if card, ok := full.FullUser.GetWalletCard(); ok {
						stickers = s.walletCardStickers(request, card.Stickers)
						hasStickers = true
					}
				}
			}
		}
		if hasStickers {
			s.history.mu.Lock()
			if w.refresh == ctx {
				w.account.Stickers = stickers
			}
			s.history.mu.Unlock()
		}
		finish(state, err)
	})
}

// applyWalletReceipt rereads the wallet's state: a transaction Telegram
// tells of — a gasless send's receipt, which the relayer answers after the
// send was submitted — has moved the balance and the history.
func (s *Store) applyWalletReceipt() {
	c := s.history
	c.mu.Lock()
	w := &s.money
	if c.closing || !w.requested || w.api == nil || w.session.Err() != nil {
		c.mu.Unlock()
		return
	}
	s.readWalletStateLocked()
	c.mu.Unlock()
	s.changed()
}

func (s *Store) applyWalletUpdate(state tg.WalletStateClass) {
	if !s.Wallet().Available {
		return
	}
	c := s.history
	current := func() bool {
		c.mu.Lock()
		defer c.mu.Unlock()
		w := &s.money
		if c.closing || !w.requested || w.api == nil || w.session.Err() != nil {
			return false
		}
		w.beginRefresh()
		s.setWalletStateLocked(state, nil)
		return true
	}()
	if current {
		s.changed()
		s.pollWalletDapps()
	}
}

func (s *Store) setWalletStateLocked(state tg.WalletStateClass, err error) {
	w := &s.money
	account := model.WalletAccount{Account: model.WalletReady, Status: model.WalletUnknown, RecoveryRevision: w.account.RecoveryRevision, Stickers: w.account.Stickers}
	var recoveryKey [32]byte
	switch state := state.(type) {
	case *tg.WalletState:
		account.Address, _ = model.WalletAddressForms(state.Address)
		if account.Address == "" || state.Balance < 0 {
			w.account.Account = model.WalletFailed
			return
		}
		account.Balance = strconv.FormatInt(state.Balance, 10)
		account.BackupAvailable, account.BackupEnabled = state.CanEnableBackup, state.BackupEnabled
		account.RecoveryAvailable = state.BackupEnabled && state.CanExportPhrase && len(state.PublicKey) == len(recoveryKey)
		if account.RecoveryAvailable {
			copy(recoveryKey[:], state.PublicKey)
		}
	case *tg.WalletStateEmpty:
		account.Provisioning = state.Creating
		account.Status = model.WalletNonexistent
	default:
		if !tgerr.Is(err, "WALLET_UNAVAILABLE") {
			w.account.Account = model.WalletFailed
			return
		}
		account.Unavailable = true
	}
	if account.Address != w.account.Address {
		w.activity = walletList[model.WalletTransaction]{}
		w.collectibles = walletList[model.WalletCollectible]{}
		w.gasless = walletGaslessInfo{}
	}
	if account.Address != w.account.Address || recoveryKey != w.recoveryKey || account.RecoveryAvailable != w.account.RecoveryAvailable {
		w.cancelRecovery()
		w.recoveryKey = recoveryKey
		account.RecoveryRevision = w.account.RecoveryRevision
	}
	w.account = account
	if account.Address != "" {
		s.readWalletActivityLocked(false)
		s.readWalletCollectiblesLocked(false)
		s.readWalletGaslessInfoLocked()
	}
}

func (s *Store) WalletMoreActivity() {
	if !s.Wallet().Available {
		return
	}
	s.history.mu.Lock()
	started := s.readWalletActivityLocked(true)
	s.history.mu.Unlock()
	if started {
		s.changed()
	}
}

func (s *Store) WalletMoreCollectibles() {
	if !s.Wallet().Available {
		return
	}
	s.history.mu.Lock()
	started := s.readWalletCollectiblesLocked(true)
	s.history.mu.Unlock()
	if started {
		s.changed()
	}
}

func (s *Store) readWalletActivityLocked(more bool) bool {
	return readWalletListLocked(s, &s.money.activity, more, readWalletTransactions, func(t model.WalletTransaction) string { return t.ID })
}

func (s *Store) readWalletCollectiblesLocked(more bool) bool {
	return readWalletListLocked(s, &s.money.collectibles, more, readWalletNfts, func(c model.WalletCollectible) string { return c.Address })
}

func readWalletListLocked[T any](s *Store, list *walletList[T], more bool, fetch func(context.Context, *tg.Client, string) ([]T, string, error), id func(T) string) bool {
	w := &s.money
	if w.refresh == nil || w.refresh.Err() != nil || w.loading || list.phase == model.WalletLoading {
		return false
	}
	offset := ""
	if more {
		offset = list.next
		if offset == "" {
			return false
		}
	} else {
		list.next = ""
	}
	ctx, api := w.refresh, w.api
	list.phase = model.WalletLoading
	s.history.wg.Go(func() {
		done := false
		finish := func(rows []T, next string, err error) {
			if done {
				// As the state's own: a panic in the change the UI
				// is told of is not the list's failure to load.
				return
			}
			done = true
			current := func() bool {
				s.history.mu.Lock()
				defer s.history.mu.Unlock()
				if w.refresh != ctx {
					return false
				}
				list.finish(rows, next, offset, err, id)
				return true
			}()
			if current {
				s.changed()
			}
		}
		defer crash.Recover("wallet list", func(p *crash.Panic) { finish(nil, "", p) })
		request, cancel := context.WithTimeout(ctx, walletReadTimeout)
		defer cancel()
		rows, next, err := fetch(request, api, offset)
		finish(rows, next, err)
	})
	return true
}

func (list *walletList[T]) finish(rows []T, next, offset string, err error, id func(T) string) {
	if err != nil {
		list.phase = model.WalletFailed
		return
	}
	if next == offset {
		next = ""
	}
	var result []T
	seen := make(map[string]bool, len(rows))
	if offset != "" {
		result = list.rows
		for _, row := range result {
			seen[id(row)] = true
		}
	}
	for _, row := range rows {
		key := id(row)
		if key != "" && !seen[key] {
			result = append(result, row)
			seen[key] = true
		}
	}
	list.rows, list.next, list.phase = result, next, model.WalletReady
}

func readWalletTransactions(ctx context.Context, api *tg.Client, offset string) ([]model.WalletTransaction, string, error) {
	page, err := api.WalletGetTransactions(ctx, &tg.WalletGetTransactionsRequest{Offset: offset, Limit: 50})
	if err != nil {
		return nil, "", err
	}
	names := make(map[int64]string, len(page.Users)+len(page.Chats))
	for _, user := range page.Users {
		if user, ok := user.(*tg.User); ok {
			names[user.ID] = personName(user)
		}
	}
	for _, chat := range page.Chats {
		switch chat := chat.(type) {
		case *tg.Channel:
			names[peerID(&tg.PeerChannel{ChannelID: chat.ID})] = chat.Title
		case *tg.ChannelForbidden:
			names[peerID(&tg.PeerChannel{ChannelID: chat.ID})] = chat.Title
		}
	}
	rows := make([]model.WalletTransaction, 0, len(page.Transactions))
	for _, t := range page.Transactions {
		rows = append(rows, walletTransaction(t, names))
	}
	next, _ := page.GetNextOffset()
	return rows, next, nil
}

func walletTransaction(t tg.WalletTransaction, names map[int64]string) model.WalletTransaction {
	// A negative amount or key rotation is an outflow even if incoming is set.
	magnitude := uint64(t.Amount)
	if t.Amount < 0 {
		magnitude = -magnitude
	}
	hash, _ := t.GetTxHash()
	row := model.WalletTransaction{
		ID: t.ID, TxHash: model.WalletTransactionHash(hash), Incoming: t.Incoming && !t.KeyChange && t.Amount >= 0,
		Gasless: t.Gasless, Failed: t.Failed, KeyChange: t.KeyChange,
		Amount: strconv.FormatUint(magnitude, 10), Fee: strconv.FormatInt(t.Fee, 10),
		Date: time.Unix(int64(t.Date), 0), CommentEncrypted: t.CommentEncrypted,
	}
	if !t.CommentEncrypted {
		row.Comment = t.Comment
	}
	if t.KeyChange {
		return row
	}
	switch p := t.Peer.(type) {
	case *tg.WalletTransactionPeerUser:
		row.Peer = model.WalletPeer{UserID: p.UserID, Name: names[p.UserID], Address: p.Address, Domain: p.Domain}
	case *tg.WalletTransactionPeerChannel:
		row.Peer = model.WalletPeer{Name: names[peerID(&tg.PeerChannel{ChannelID: p.ChannelID})], Address: p.Address, Domain: p.Domain}
	case *tg.WalletTransactionPeerAddress:
		row.Peer = model.WalletPeer{Address: p.Address, Domain: p.Domain}
	case *tg.WalletTransactionPeerOnramp:
		row.Peer = model.WalletPeer{Address: p.Address, Domain: p.Domain, Onramp: strings.TrimSpace(p.ProviderName)}
	}
	if nft, ok := t.GetNft(); ok {
		if item, ok := walletCollectible(nft); ok {
			row.Collectible = &item
		}
	}
	return row
}

func readWalletNfts(ctx context.Context, api *tg.Client, offset string) ([]model.WalletCollectible, string, error) {
	page, err := api.WalletGetNfts(ctx, &tg.WalletGetNftsRequest{Offset: offset, Limit: 20})
	if err != nil {
		return nil, "", err
	}
	rows := make([]model.WalletCollectible, 0, len(page.Items))
	for _, nft := range page.Items {
		if item, ok := walletCollectible(nft); ok {
			rows = append(rows, item)
		}
	}
	next, _ := page.GetNextOffset()
	return rows, next, nil
}

func walletCollectible(nft tg.WalletNftItem) (model.WalletCollectible, bool) {
	_, address := model.WalletAddressForms(nft.Address)
	if address == "" {
		return model.WalletCollectible{}, false
	}
	_, collection := model.WalletAddressForms(nft.CollectionAddress)
	item := model.WalletCollectible{
		Address: address, CollectionAddress: collection, Index: nft.Index,
		Name: nft.Name, Description: nft.Description, Kind: model.WalletCollectibleNft,
	}
	switch collection {
	case "0:0e41dc1dc3c9067ed24248580e12b3359818d83dee0304fabcf80845eafafdb2":
		item.Kind = model.WalletCollectibleNumber
	case "0:80d78a35f955a14b679faa887ff4cd5bfc0f43b4a4eea2a7e6927f3701b273c2":
		item.Kind = model.WalletCollectibleUsername
	}
	return item, true
}
