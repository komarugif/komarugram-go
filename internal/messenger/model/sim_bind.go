// SPDX-License-Identifier: Unlicense OR MIT

package model

import "errors"

// SimBind is what Telegram withholds from an account until the SIM card of
// its number is confirmed on a phone, as it asks of Indian numbers. It can
// only be confirmed in Telegram on a phone with the card.
type SimBind int

const (
	// SimFree is an account nothing is withheld from.
	SimFree SimBind = iota
	// SimLimited is one that works, but for some of it.
	SimLimited
	// SimPaused is one that does nothing at Telegram: no messages come or go.
	SimPaused
)

// ErrSimPaused and ErrSimLimited are of requests Telegram refused for the SIM
// card not being confirmed.
var (
	ErrSimPaused  = errors.New("the account is paused until its SIM card is confirmed (SIM_BIND_REQUIRED)")
	ErrSimLimited = errors.New("not available until the SIM card of the account is confirmed (SIM_BIND_LIMITED)")
)

// SimBindSource is a Store that knows what the SIM card withholds.
type SimBindSource interface {
	// SimBind is what is withheld, and checking is set while Telegram is
	// asked whether it still is.
	SimBind() (state SimBind, checking bool)
	// CheckSimBind asks Telegram again. The state changes by itself too.
	CheckSimBind()
}
