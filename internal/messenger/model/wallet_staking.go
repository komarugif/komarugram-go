// SPDX-License-Identifier: Unlicense OR MIT

package model

import (
	"math"
	"time"
)

// WalletStaking is what the wallet has in Gram staking: a pool takes the
// Grams, adds to them about every 18 hours, and gives them back at once or
// when its round ends. All amounts are in nanograms.
type WalletStaking struct {
	// Staked is in the pool and earns.
	Staked uint64
	// Pending is withdrawn already, and comes at RoundCloses.
	Pending     uint64
	RoundCloses time.Time
	// Rate is what a year adds, as a part of what is staked: 0.042 for 4.2%.
	Rate float64
	// Earned is all the pool has added so far, 0 when Telegram does not say.
	Earned uint64
	// Halted is set while the pool is paused, for what comes in and goes out.
	Halted bool
}

// Yearly is what the pool adds to the staked in a year at its rate now.
func (s WalletStaking) Yearly() uint64 {
	yearly := math.Round(float64(s.Staked) * s.Rate)
	if !(yearly > 0) || yearly >= 1<<63 {
		return 0
	}
	return uint64(yearly)
}

// WalletStakingAction is what a transaction did with the staking pool.
type WalletStakingAction uint8

const (
	WalletStakingNone WalletStakingAction = iota
	// WalletStakingDeposit put Grams into the pool.
	WalletStakingDeposit
	// WalletStakingWithdrawal brought them back.
	WalletStakingWithdrawal
	// WalletStakingRequest asked for them back at the end of the round: it
	// moves nothing, and the withdrawal comes as a transaction of its own.
	WalletStakingRequest
)
