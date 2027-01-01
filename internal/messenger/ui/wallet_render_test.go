// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"os"
	"slices"
	"testing"
	"time"

	"gio-mw/exp/powersave"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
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
// when they did not come, receive the deposit address and QR code, send the
// demo transfer review, mainnet-send the first mainnet transfer review,
// and gasless-send the review with Telegram covering the fee,
// testnet-send the testnet review, send-card the
// send button across widths, transfer-progress the in-flight activity, phrase the
// demo recovery phrase, staking and staking-private the stake's rows with the
// pointer over one, its dialog and its transactions, private the covered wallet, navigation the sidebar
// in All Chats and Money with the More menu and the compact drawer, and dark the home screen of a dark theme. The
// names beside the path (WALLET_PNG=wallet.png) save those too:
// /tmp/wallet-<section>.png.
func TestRenderWallet(t *testing.T) { rendering(t, walletRender) }

func walletRender(t *testing.T) {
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
		h := newWalletApp(t, image.Pt(1100, 850))
		a := h.app
		a.window.Motion.SetMode(powersave.ModeOff)
		var router input.Router
		draw := func(gtx layout.Context) {
			gtx.Source = router.Source()
			a.window.Motion.Frame(gtx)
			a.Update(gtx)
			a.Layout(gtx)
			router.Frame(gtx.Ops)
		}
		a.section = folderSection(0, false)
		h.render(out("nav-all"), draw)
		folders := h.store.Folders()
		if len(a.sidebar.shown) != len(folders)+3 {
			t.Fatalf("sidebar has %d rows, want %d folders and three other rows", len(a.sidebar.shown), len(folders))
		}
		for i, folder := range folders {
			if e := a.sidebar.shown[i]; e.folder == nil || e.folder.ID != folder.ID {
				t.Fatalf("sidebar is missing folder %d at row %d", folder.ID, i)
			}
		}
		checkOrder := func(entries []drawerEntry, want ...string) {
			t.Helper()
			got := make([]string, 0, len(entries))
			for _, e := range entries {
				got = append(got, navigationID(e))
			}
			if !slices.Equal(got, want) {
				t.Fatalf("navigation order %v, want %v", got, want)
			}
		}
		checkOrder(a.sidebar.shown[len(folders):], "search", "profile", "news")
		checkOrder(a.sidebar.overflow, "saved", "wallet", "gift_market", "downloads", "settings", "theme", "ghost")
		a.changeVisibility(func(v *preferences.Visibility) { v.Journal.Sidebar = true })
		checkOrder(a.navigationSlots()[6:], "gift_market", "downloads", "journal", "settings", "theme", "ghost")
		a.changeVisibility(func(v *preferences.Visibility) { v.Journal.Sidebar = false })
		a.sidebar.more.click.Click()
		h.render(out("nav-more"), draw)
		l := a.catalog()
		money := semanticsOf(&router).controls(semantic.Button, l.T("nav.wallet"))
		if !a.sidebar.moreOpen || len(money) != 1 {
			t.Fatal("Money is missing from More")
		}
		at := center(money[0].Desc.Bounds)
		router.Queue(pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: at})
		draw(h.context())
		router.Queue(pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: at})
		h.render(out("nav-money"), draw)
		if a.section.kind != sectionMoney || a.sidebar.moreOpen {
			t.Fatal("selecting Money did not navigate and close More")
		}
		a.sidebar.more.click.Click()
		h.render(out("nav-more-money"), draw)
		menus := preferences.Menus{
			menuSidebar: {
				Order:  []string{"downloads", "settings", preferences.FolderMenuItem, "wallet", "profile"},
				Hidden: []string{"downloads"},
			},
		}
		if err := h.prefs.SetMenus(menus); err != nil {
			t.Fatal(err)
		}
		h.render(out("nav-custom"), draw)
		checkOrder(a.sidebar.shown[:2], "settings", preferences.FolderMenuItem)
		checkOrder(a.sidebar.shown[1+len(folders):], "wallet", "profile")
		checkOrder(a.sidebar.overflow, "search", "news", "saved", "gift_market", "theme", "ghost")

		h.size.X = 780
		a.openSection(h.context(), folderSection(0, false))
		draw(h.context())
		if !a.compact {
			t.Fatal("expected compact navigation")
		}
		a.drawer.open(a.overlay, a.layoutDrawer)
		renderDrawer := func(name string, keys ...string) {
			t.Helper()
			h.render(out(name), draw)
			rows := make(map[string]int)
			semanticsOf(&router).walk(func(node input.SemanticNode, _ int) {
				rows[node.Desc.Label] = node.Desc.Bounds.Min.Y
			})
			if _, visible := rows[l.T("nav.downloads")]; visible {
				t.Fatal("drawer shows Downloads hidden in the shared settings")
			}
			last := -1
			for _, key := range keys {
				if y, ok := rows[l.T(key)]; !ok || y <= last {
					t.Fatalf("%s: expected rows in order %v, %s at %d after %d", name, keys, key, y, last)
				} else {
					last = y
				}
			}
		}
		renderDrawer("nav-drawer-shared", "nav.settings", "nav.wallet", "nav.profile")
		menus[menuSidebar] = preferences.MenuLayout{
			Order:  []string{"downloads", "profile", "settings", "wallet"},
			Hidden: []string{"downloads"},
		}
		if err := h.prefs.SetMenus(menus); err != nil {
			t.Fatal(err)
		}
		renderDrawer("nav-drawer-reordered", "nav.profile", "nav.settings", "nav.wallet")
		return
	}
	size := renderSize(image.Pt(640, 900), 1.25)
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
	case "send-card":
		h.app.window.Motion.SetMode(powersave.ModeOn)
		draw := func(gtx layout.Context) {
			h.app.window.Motion.Frame(gtx)
			h.draw(gtx)
		}
		h.render(out("send-card-wide"), draw)
		h.size.X = 490
		h.render(out("send-card-resize"), draw)
		h.now = h.now.Add(80 * time.Millisecond)
		h.render(out("send-card-moving"), draw)
		h.now = h.now.Add(time.Second)
		h.render(out("send-card-compact"), draw)
		return
	case "transfer-progress":
		p.source = &walletTestnetFixture{
			WalletSection: h.store,
			state: model.WalletTransferState{
				Phase: model.WalletTransferSubmitted, CheckAfter: h.now.Add(time.Hour),
				Recipient: walletTestnetDestination, Nanograms: 150_000_000,
			},
		}
		p.explorer.testnet = true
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
		nodes := semanticsOf(&router)
		bodyOffset := h.context().Dp(105)
		var body image.Point
		for _, shot := range []struct{ name, label string }{
			{"left", "wallet.balance_copy_hint"}, {"right", "wallet.open_explorer"}, {"leave", ""},
		} {
			pos := image.Pt(0, 0)
			if shot.label != "" {
				buttons := nodes.controls(semantic.Button, h.app.catalog().T(shot.label))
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
				start := p.card.hover.position
				h.now = h.now.Add(50 * time.Millisecond)
				h.render(out("hover-return"), draw)
				if p.card.hover.position.X <= 0 || p.card.hover.position.X >= start.X {
					t.Fatalf("card did not ease back from %v: got %v", start, p.card.hover.position)
				}
			}
			h.now = h.now.Add(time.Second)
			h.render(out("hover-"+shot.name), draw)
			if shot.name == "left" && p.card.hover.position.X >= 0 || shot.name == "right" && p.card.hover.position.X <= 0 || shot.name == "leave" && p.card.hover.position.X != 0 {
				t.Fatalf("%s: unexpected tilt %v", shot.name, p.card.hover.position)
			}
		}
		h.app.window.Motion.SetMode(powersave.ModeOff)
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: layout.FPt(body)})
		h.render(out("hover-still"), draw)
		if p.card.hover.shine != 1 || p.card.hover.position != (f32.Point{}) {
			t.Fatal("hover with animations off should light the stationary card")
		}
		return
	case "collectibles":
		p.active = walletTabCollectibles
	case "receive":
		r, nodes := h.page()
		h.click(r, nodes, h.app.catalog().T("wallet.add_funds"))
		waitFor(t, "the receive dialog to enter", func() { h.frame(nil) }, p.receive.modal.Entered)
	case "send":
		l := h.app.catalog()
		r, nodes := h.page()
		h.click(r, nodes, l.T("wallet.send"))
		waitFor(t, "the demo transfer dialog to enter", func() { h.frame(nil) }, p.send.modal.Entered)
		r, nodes = h.page()
		h.click(r, nodes, walletSendRecipientName(h.store.WalletAddresses()[0], p.peer))
		p.send.amount.editor.SetText("0,25")
		h.click(r, nodes, l.T("wallet.send_review"))
		if !p.send.review {
			t.Fatal("expected to review the demo transfer")
		}
		h.now = h.now.Add(time.Second)
	case "mainnet-send", "gasless-send":
		h.reviewMainnetTransfer(variant == "gasless-send")
	case "testnet-send":
		source := &walletTestnetFixture{WalletSection: h.store}
		p.source = source
		p.explorer.testnet = true
		l := h.app.catalog()
		r, nodes := h.page()
		h.click(r, nodes, l.T("wallet.send"))
		waitFor(t, "the testnet transfer dialog to enter", func() { h.frame(nil) }, p.send.modal.Entered)
		p.send.address.editor.SetText(walletTestnetDestination)
		p.send.amount.editor.SetText("0,25")
		r, nodes = h.page()
		h.click(r, nodes, l.T("wallet.send_review"))
		if !p.send.review {
			t.Fatal("expected to review the testnet transfer")
		}
		source.estimate <- model.WalletFeeEstimate{Fee: 494938, Total: 250494938}
		h.now = h.now.Add(time.Second)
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
	case "staking", "staking-private":
		if variant == "staking-private" {
			if err := h.prefs.SetVisualPrivacy(true); err != nil {
				t.Fatal(err)
			}
		}
		account := h.store.WalletAccount()
		account.Staking.RoundCloses = h.now.Add(5*time.Hour + 12*time.Minute)
		p.source = walletAccountOverride{WalletSection: h.store, account: account}
		var router input.Router
		draw := func(gtx layout.Context) {
			gtx.Source = router.Source()
			h.draw(gtx)
			router.Frame(gtx.Ops)
		}
		draw(h.context())
		title := p.staking.stake.name
		b := semanticsOf(&router).control(t, semantic.Button, title).Desc.Bounds
		router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: center(b)})
		draw(h.context())
		h.now = h.now.Add(time.Second)
		h.render(out(variant), draw)
		h.click(&router, semanticsOf(&router), title)
		waitFor(t, "the dialog of the stake to enter", func() { h.frame(nil) }, p.staking.dialog.Entered)
		h.render(out(variant+"-dialog"), h.draw)
		// What was done with the pool is at the end of the demo's activity.
		p.staking.dismiss()
		p.list.Position = layout.Position{BeforeEnd: true, Offset: 1 << 20}
		h.render(out(variant+"-rows"), h.draw)
		return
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
