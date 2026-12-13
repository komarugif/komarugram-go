// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"time"

	"github.com/gotd/td/tg"
	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

type walletGaslessInfo struct {
	available bool
	relayer   string
	resetAt   time.Time
	minimum   uint64
	left      int
}

func (i walletGaslessInfo) current(now time.Time) bool {
	return (i.available || (i.left == 0 && !i.resetAt.IsZero())) &&
		(i.resetAt.IsZero() || now.Before(i.resetAt))
}

func (i walletGaslessInfo) eligible(now time.Time, config model.WalletConfig, target model.WalletChatTarget, amount uint64) bool {
	destination := model.WalletMainnetAddress(target.Recipient)
	return i.available && i.current(now) && i.left > 0 && amount > 0 &&
		amount >= max(i.minimum, config.MinimumTransfer, config.GaslessMinimum) &&
		destination != "" && destination != target.Sender
}

func walletGaslessFromUpdate(update *tg.UpdateWalletGaslessInfo) walletGaslessInfo {
	relayer := model.WalletMainnetAddress(update.RelayerAddress)
	if update.Left < 0 || update.ResetAt < 0 {
		return walletGaslessInfo{}
	}
	info := walletGaslessInfo{
		available: update.Available && relayer != "" && update.MinAmount > 0,
		relayer:   relayer, left: update.Left, minimum: uint64(max(update.MinAmount, 0)),
	}
	if update.ResetAt > 0 {
		info.resetAt = time.Unix(int64(update.ResetAt), 0)
	}
	return info
}

func walletTransferUpdates(updates tg.UpdatesClass) []tg.UpdateClass {
	switch u := updates.(type) {
	case *tg.Updates:
		return u.Updates
	case *tg.UpdatesCombined:
		return u.Updates
	case *tg.UpdateShort:
		return []tg.UpdateClass{u.Update}
	}
	return nil
}

func readWalletGaslessInfo(ctx context.Context, api *tg.Client) (walletGaslessInfo, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	updates, err := api.WalletGetGaslessInfo(ctx)
	if err != nil {
		return walletGaslessInfo{}, err
	}
	all := walletTransferUpdates(updates)
	for i := len(all) - 1; i >= 0; i-- {
		if update, ok := all[i].(*tg.UpdateWalletGaslessInfo); ok {
			return walletGaslessFromUpdate(update), nil
		}
	}
	return walletGaslessInfo{}, errors.New("wallet: Telegram did not return sponsored transfer terms")
}

// readWalletGaslessInfoLocked populates Money when its account state loads.
// Pushed quota updates supersede an in-flight read.
func (s *Store) readWalletGaslessInfoLocked() {
	w := &s.money
	ctx, api, revision := w.refresh, w.api, w.gaslessRevision
	if ctx == nil || api == nil {
		return
	}
	s.history.wg.Go(func() {
		defer crash.Recover("wallet gasless info", nil)
		info, err := readWalletGaslessInfo(ctx, api)
		if err != nil {
			return
		}
		current := func() bool {
			s.history.mu.Lock()
			defer s.history.mu.Unlock()
			if w.refresh != ctx || w.gaslessRevision != revision || ctx.Err() != nil {
				return false
			}
			w.gasless = info
			return true
		}()
		if current {
			s.changed()
		}
	})
}

func (s *Store) applyWalletGaslessUpdate(update *tg.UpdateWalletGaslessInfo) {
	info := walletGaslessFromUpdate(update)
	s.history.mu.Lock()
	w := &s.money
	current := !s.history.closing && w.api != nil && w.account.Address != "" && w.session.Err() == nil
	if current {
		w.gasless, w.gaslessRevision = info, w.gaslessRevision+1
	}
	s.history.mu.Unlock()
	if current {
		s.changed()
	}
}
