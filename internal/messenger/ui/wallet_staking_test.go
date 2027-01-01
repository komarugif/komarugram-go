// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"testing"

	"gioui.org/io/semantic"

	"komarugram/internal/messenger/model"
)

// The Money section tells of a stake only where there is one, and the
// dialog of it goes with it.
func TestWalletStakingRows(t *testing.T) {
	h := newWalletApp(t, image.Pt(640, 900))
	p, l := h.app.wallet, h.app.catalog()
	account := h.store.WalletAccount()
	r, nodes := h.page()
	title := p.staking.stake.name
	h.click(r, nodes, title)
	waitFor(t, "the dialog of the stake", func() { h.frame(nil) }, p.staking.dialog.Entered)

	account.Staking = nil
	p.source = walletAccountOverride{WalletSection: h.store, account: account}
	waitFor(t, "the dialog of a stake that is gone to close", func() { h.frame(nil) }, func() bool { return !p.staking.dialog.Shown() })
	_, nodes = h.page()
	if len(nodes.controls(semantic.Button, title)) != 0 {
		t.Fatal("a wallet with no stake still shows one")
	}

	// All of it withdrawn: only what is on its way back is left to tell of.
	account.Staking = &model.WalletStaking{Pending: 2_000_000_000}
	p.source = walletAccountOverride{WalletSection: h.store, account: account}
	_, nodes = h.page()
	nodes.control(t, semantic.Button, l.Format("wallet.staking_returning", map[string]string{"amount": "2 GRAM"}))
	if len(nodes.controls(semantic.Button, title)) != 0 {
		t.Fatal("a stake withdrawn is told of as staked")
	}
}
