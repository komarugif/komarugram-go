// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"context"
	"errors"
	"log"
	"math"
	"time"

	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/model"
)

const (
	// walletStakingAge is how old Telegram's answer about the pool can be:
	// it keeps one for a couple of minutes.
	walletStakingAge = 150 * time.Second
	// walletStakingPayout is how long after the end of a round its payouts
	// are looked for.
	walletStakingPayout = 30 * time.Second
)

// readWalletStakingLocked asks what the wallet has in Gram staking, with
// each state of the wallet: an update of the state is all Telegram tells of
// a deposit, a withdrawal or a payout. moved is set when the balance has
// changed, maybe by one of them: the answer may be from before it then, and
// is asked for once more. So it is when the round of a withdrawal ends.
// Telegram sends wallet_staking in the app config to the accounts that have
// staking.
func (s *Store) readWalletStakingLocked(moved bool) {
	w := &s.money
	if !s.walletStaking.Load() {
		w.staking = nil
		return
	}
	ctx, api := w.refresh, w.api
	if ctx == nil || api == nil {
		return
	}
	s.history.wg.Go(func() {
		defer crash.Recover("wallet staking", nil)
		for {
			staking, err := readWalletStaking(ctx, api)
			if err != nil && ctx.Err() == nil {
				// The pool may not answer for a while. What was known of
				// the stake stays shown: gone, it would look lost.
				log.Printf("tgstore: wallet staking: %v", err)
			}
			current := func() bool {
				s.history.mu.Lock()
				defer s.history.mu.Unlock()
				if w.refresh != ctx || ctx.Err() != nil {
					return false
				}
				if err == nil {
					w.staking = staking
				}
				return true
			}()
			if !current {
				return
			}
			if err == nil {
				s.changed()
			}
			var wait time.Duration
			if moved {
				moved, wait = false, walletStakingAge
			} else if staking != nil && staking.Pending > 0 {
				wait = time.Until(staking.RoundCloses.Add(walletStakingPayout))
			}
			if wait <= 0 {
				return
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
			}
		}
	})
}

// readWalletStaking is nil with no error for a wallet that has none.
func readWalletStaking(ctx context.Context, api *tg.Client) (*model.WalletStaking, error) {
	ctx, cancel := context.WithTimeout(ctx, walletReadTimeout)
	defer cancel()
	answer, err := api.WalletGetStakingInfo(ctx)
	if tgerr.Is(err, "WALLET_STAKING_DISABLED", "WALLET_CREATING", "WALLET_UNAVAILABLE") {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return walletStakingFrom(answer)
}

// walletStakingFrom reads Telegram's answer, and refuses one that cannot be:
// it is money the user is told of. An account with nothing staked and
// nothing on its way back has no staking to show.
func walletStakingFrom(info *tg.WalletStakingInfo) (*model.WalletStaking, error) {
	earned, _ := info.GetEarnedTotal()
	if info.Staked < 0 || info.PendingTon < 0 ||
		math.IsNaN(info.Apr) || math.IsInf(info.Apr, 0) || info.Apr < 0 {
		return nil, errors.New("an answer that cannot be")
	}
	if info.Staked == 0 && info.PendingTon == 0 {
		return nil, nil
	}
	staking := &model.WalletStaking{
		Staked: uint64(info.Staked), Pending: uint64(info.PendingTon),
		Rate: info.Apr, Earned: uint64(max(earned, 0)), Halted: info.Halted,
	}
	if info.RoundClosesAt > 0 {
		staking.RoundCloses = time.Unix(int64(info.RoundClosesAt), 0)
	}
	return staking, nil
}

func walletStakingAction(action tg.WalletStakingActionClass) model.WalletStakingAction {
	switch action.(type) {
	case *tg.WalletStakingActionDeposit:
		return model.WalletStakingDeposit
	case *tg.WalletStakingActionWithdraw:
		return model.WalletStakingWithdrawal
	case *tg.WalletStakingActionWithdrawPending:
		return model.WalletStakingRequest
	}
	return model.WalletStakingNone
}
