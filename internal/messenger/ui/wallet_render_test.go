// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"testing"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// TestRenderWallet saves the Money section, for looking at it:
//
//	WALLET_PNG=/tmp/wallet.png go test ./internal/messenger/ui -run RenderWallet
//
// WALLET_SECTION=collectibles draws the collectibles tab, keys the keys
// screen, skeleton the section while its parts load, failed what they tell
// when they did not come, and dark the home screen of a dark theme. The
// names beside the path (WALLET_PNG=wallet.png) save those too:
// /tmp/wallet-<section>.png.
func TestRenderWallet(t *testing.T) {
	path := os.Getenv("WALLET_PNG")
	if path == "" {
		t.Skip("set WALLET_PNG to a file name")
	}
	base := path
	if ext := len(base) - 4; ext > 0 && base[ext:] == ".png" {
		base = base[:ext]
	}
	variant := os.Getenv("WALLET_SECTION")
	out := func(name string) string {
		if name == "" {
			return path
		}
		return base + "-" + name + ".png"
	}
	size := image.Pt(640, 900)
	dark := variant == "dark"
	h := newWalletApp(t, size)
	if dark {
		if err := h.prefs.SetTheme(preferences.ThemeDark); err != nil {
			t.Fatal(err)
		}
		variant = ""
	}
	p := h.app.wallet
	switch variant {
	case "":
	case "collectibles":
		p.active = walletTabCollectibles
	case "keys":
		p.screen = walletScreenKeys
	case "skeleton", "failed":
		account := model.WalletAccount{Account: model.WalletFailed}
		if variant == "skeleton" {
			account.Account, account.Activity, account.Collectibles = model.WalletLoading, model.WalletLoading, model.WalletLoading
		}
		p.source = walletPhases{account}
	default:
		t.Fatalf("unknown WALLET_SECTION %q", variant)
	}
	h.frame(nil)
	h.now = h.now.Add(tabSwitchDuration)
	h.render(out(variant), h.draw)
	if variant == "" {
		// The same shot of the dark theme, for the card's white text.
		if err := h.prefs.SetTheme(preferences.ThemeDark); err != nil {
			t.Fatal(err)
		}
		h.frame(nil)
		h.now = h.now.Add(tabSwitchDuration)
		h.render(out("dark"), h.draw)
	}
}
