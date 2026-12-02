// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"testing"
	"time"

	"gio-mw/exp/powersave"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"

	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
)

// TestRenderWallet saves the Money section, for looking at it:
//
//	WALLET_PNG=/tmp/wallet.png go test ./internal/messenger/ui -run RenderWallet
//
// WALLET_SECTION=hover draws the card following the mouse and settling after it leaves.
// WALLET_SECTION=collectibles draws the collectibles tab, keys the keys
// screen, skeleton the section while its parts load, failed what they tell
// when they did not come, phrase the demo recovery phrase, private the covered wallet, navigation the sidebar
// in All Chats and Money, and dark the home screen of a dark theme. The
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
	if variant == "navigation" {
		h := newWalletApp(t, image.Pt(105, 900))
		a := h.app
		l := a.catalog()
		entries := navigationEntries(a.navigationSlots(menuSidebar), h.store.Folders(), h.store.Chats(), false, l)
		draw := func(gtx layout.Context) {
			a.sidebar.Layout(gtx, a.section, entries, a.dark(), l)
		}
		a.section = folderSection(0, false)
		h.render(out("nav-all"), draw)
		a.openNavigation(h.context(), section{kind: sectionMoney})
		draw(h.context())
		h.now = h.now.Add(tabSwitchDuration)
		h.render(out("nav-money"), draw)
		return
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
	case "hover":
		h.app.window.Motion.SetMode(powersave.ModeOn)
		var router input.Router
		draw := func(gtx layout.Context) {
			gtx.Source = router.Source()
			h.app.window.Motion.Frame(gtx)
			h.app.Update(gtx)
			h.app.Layout(gtx)
			router.Frame(gtx.Ops)
		}
		draw(h.context())
		nodes := router.AppendSemantics(nil)
		bodyOffset := h.context().Dp(105)
		var body image.Point
		for _, shot := range []struct{ name, label string }{
			{"left", "wallet.balance_copy_hint"}, {"right", "wallet.open_explorer"}, {"leave", ""},
		} {
			pos := image.Pt(0, 0)
			if shot.label != "" {
				buttons := walletButtons(nodes, h.app.catalog().T(shot.label))
				if len(buttons) == 0 {
					t.Fatalf("no button for %s", shot.label)
				}
				b := buttons[0].Desc.Bounds
				pos = b.Min.Add(b.Size().Div(2))
				// Exercise the bare face below both controls.
				pos.Y += bodyOffset
				body = pos
			}
			router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(pos)})
			draw(h.context())
			if shot.name == "leave" {
				start := p.hover.position
				h.now = h.now.Add(50 * time.Millisecond)
				h.render(out("hover-return"), draw)
				if p.hover.position.X <= 0 || p.hover.position.X >= start.X {
					t.Fatalf("card did not ease back from %v: got %v", start, p.hover.position)
				}
			}
			h.now = h.now.Add(time.Second)
			h.render(out("hover-"+shot.name), draw)
			if shot.name == "left" && p.hover.position.X >= 0 || shot.name == "right" && p.hover.position.X <= 0 || shot.name == "leave" && p.hover.position.X != 0 {
				t.Fatalf("%s: unexpected tilt %v", shot.name, p.hover.position)
			}
		}
		h.app.window.Motion.SetMode(powersave.ModeOff)
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(body)})
		h.render(out("hover-still"), draw)
		if p.hover.shine != 1 || p.hover.position != (f32.Point{}) {
			t.Fatal("hover with animations off should light the stationary card")
		}
		return
	case "collectibles":
		p.active = walletTabCollectibles
	case "keys":
		p.screen = walletScreenKeys
	case "explorers", "explorer-help":
		r, nodes := h.openExplorerMenu(h.app.catalog().T("wallet.open_explorer"))
		if variant == "explorer-help" {
			h.click(r, nodes, h.app.catalog().T("wallet.explorer_help"))
		}
	case "transaction-explorers":
		tx := h.store.WalletTransactions()[0]
		h.openExplorerMenu(walletRowOf(h.app.catalog(), tx, h.now, p.peer).title)
	case "phrase":
		p.screen = walletScreenKeys
		p.recovery.open(h.store.WalletAccount().RecoveryRevision)
		p.recovery.start(h.store, nil, nil)
		waitFor(t, "the demo recovery phrase", func() { h.frame(nil) }, func() bool {
			return p.recovery.phase == walletRecoveryShown
		})
	case "phrase-failed":
		p.screen = walletScreenKeys
		p.recovery.open(h.store.WalletAccount().RecoveryRevision)
		p.recovery.phase = walletRecoveryFailed
		p.recovery.failure = &model.WalletPhraseFailure{
			Stage: model.WalletPhraseDecrypt, DC: 1, Bytes: 288, Detail: "ENVELOPE_AUTH",
			Holders: []model.WalletPhraseHolderResult{
				{Stage: model.WalletPhraseDecrypt, DC: 1, Bytes: 288, Detail: "ENVELOPE_AUTH"},
				{DC: 3, Bytes: 288, Detail: "OK"},
				{DC: 5, Bytes: 288, Detail: "OK"},
			},
		}
	case "private":
		if err := h.prefs.SetVisualPrivacy(true); err != nil {
			t.Fatal(err)
		}
		account := h.store.WalletAccount()
		account.Balance = "1678901234"
		p.source = walletAccountOverride{WalletSection: h.store, account: account}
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
