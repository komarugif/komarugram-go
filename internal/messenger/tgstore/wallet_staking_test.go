// SPDX-License-Identifier: Unlicense OR MIT

package tgstore

import (
	"errors"
	"math"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/gotd/td/bin"
	"github.com/gotd/td/tg"
	"github.com/gotd/td/tgerr"

	"komarugram/internal/messenger/model"
)

// stakingAPI answers as a wallet with balance, and with what answer gives
// for the stake.
func stakingAPI(t *testing.T, balance *int64, answer func() (bin.Encoder, error)) *tg.Client {
	return composerAPI(func(in bin.Encoder) (bin.Encoder, error) {
		switch in.(type) {
		case *tg.WalletGetStateRequest:
			return &tg.WalletState{Address: walletTestBounce, Balance: *balance}, nil
		case *tg.WalletGetTransactionsRequest:
			rows := []tg.WalletTransaction{
				{ID: "in", Amount: 5, Incoming: true, Peer: &tg.WalletTransactionPeerStaking{Action: &tg.WalletStakingActionWithdraw{}}},
				{ID: "ask", Peer: &tg.WalletTransactionPeerStaking{Action: &tg.WalletStakingActionWithdrawPending{}}},
				{ID: "out", Amount: -5, Peer: &tg.WalletTransactionPeerStaking{Action: &tg.WalletStakingActionDeposit{}}},
			}
			return &tg.WalletTransactions{Transactions: rows}, nil
		case *tg.WalletGetNftsRequest:
			return &tg.WalletNftItems{}, nil
		case *tg.WalletGetGaslessInfoRequest:
			return nil, errors.New("no terms")
		case *tg.WalletTonConnectGetSessionsRequest:
			return nil, errors.New("no dApps")
		case *tg.WalletGetStakingInfoRequest:
			return answer()
		}
		t.Errorf("unexpected wallet request: %T", in)
		return nil, errors.New("unexpected request")
	})
}

func TestWalletStaking(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := New(nil)
		defer s.Close()
		// mu guards what the answers are made of: a read that waits for its
		// time is a goroutine of the store's.
		var mu sync.Mutex
		server := func(change func()) { mu.Lock(); defer mu.Unlock(); change() }
		asked, balance := 0, int64(1_000)
		closes := time.Now().Add(time.Hour)
		info := &tg.WalletStakingInfo{Apr: 0.05, Staked: 2_000, PendingTon: 300, RoundClosesAt: int(closes.Unix())}
		info.SetEarnedTotal(70)
		var fail error
		api := stakingAPI(t, &balance, func() (bin.Encoder, error) {
			mu.Lock()
			defer mu.Unlock()
			asked++
			if fail != nil {
				return nil, fail
			}
			answer := *info
			return &answer, nil
		})
		s.connectWallet(t.Context(), api)

		// An account Telegram does not give staking to is not asked about.
		s.WalletRefresh()
		synctest.Wait()
		if asked != 0 || s.WalletAccount().Staking != nil {
			t.Fatalf("asked %d times about staking the account has not", asked)
		}

		s.walletStaking.Store(true)
		s.WalletRefresh()
		synctest.Wait()
		got := s.WalletAccount().Staking
		if got == nil || got.Staked != 2_000 || got.Pending != 300 || got.Earned != 70 || got.Yearly() != 100 || got.RoundCloses.Unix() != closes.Unix() {
			t.Fatalf("staking: %+v", got)
		}
		var actions []model.WalletStakingAction
		for _, row := range s.WalletTransactions() {
			actions = append(actions, row.Staking)
		}
		if len(actions) != 3 || actions[0] != model.WalletStakingWithdrawal || actions[1] != model.WalletStakingRequest || actions[2] != model.WalletStakingDeposit {
			t.Fatalf("staking transactions: %v", actions)
		}

		// The round over, the payout is looked for.
		server(func() { info.PendingTon = 0 })
		time.Sleep(time.Hour + time.Minute)
		synctest.Wait()
		if got := s.WalletAccount().Staking; asked != 2 || got.Pending != 0 {
			t.Fatalf("after the round: asked %d times, %+v", asked, got)
		}
		time.Sleep(24 * time.Hour)
		if asked != 2 {
			t.Fatalf("with nothing to wait for, asked %d times", asked)
		}

		// The pool not answering does not lose the stake.
		server(func() { fail = tgerr.New(400, "WALLET_STAKING_POOL_UNREACHABLE") })
		s.WalletRefresh()
		synctest.Wait()
		if s.WalletAccount().Staking == nil {
			t.Fatal("a failed read took the stake away")
		}

		// A deposit from another client: the first answer is from before it.
		server(func() { fail, asked, balance = nil, 0, 400 })
		if err := s.Handle(t.Context(), &tg.UpdateShort{Update: &tg.UpdateWalletState{
			State: &tg.WalletState{Address: walletTestBounce, Balance: balance},
		}}); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		server(func() { info.Staked = 2_600 })
		time.Sleep(walletStakingAge + time.Second)
		synctest.Wait()
		if got := s.WalletAccount().Staking; asked != 2 || got.Staked != 2_600 {
			t.Fatalf("after a deposit: asked %d times, %+v", asked, got)
		}

		server(func() { fail = tgerr.New(400, "WALLET_STAKING_DISABLED") })
		s.WalletRefresh()
		synctest.Wait()
		if s.WalletAccount().Staking != nil {
			t.Fatal("staking stays shown for an account that has none now")
		}
	})
}

func TestWalletStakingAnswers(t *testing.T) {
	if got, err := walletStakingFrom(&tg.WalletStakingInfo{Apr: 0.04, Available: 5}); got != nil || err != nil {
		t.Fatalf("a wallet with no stake: %+v, %v", got, err)
	}
	for _, info := range []tg.WalletStakingInfo{
		{Staked: -1}, {PendingTon: -1, Staked: 1}, {Staked: 1, Apr: math.NaN()}, {Staked: 1, Apr: math.Inf(1)}, {Staked: 1, Apr: -1},
	} {
		if got, err := walletStakingFrom(&info); err == nil {
			t.Errorf("%+v was taken for %+v", info, got)
		}
	}
	if got := (model.WalletStaking{Staked: math.MaxInt64, Rate: 1e9}).Yearly(); got != 0 {
		t.Errorf("a year past what fits: %d", got)
	}
}
