// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"gio-mw/exp"
	"gio-mw/exp/appearance"
	"gio-mw/wdk"

	"gioui.org/f32"
	"gioui.org/gpu/headless"
	"gioui.org/io/clipboard"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/appwindow"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/mockstore"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/preferences"
	"komarugram/internal/miniappprefs"
	"komarugram/internal/motion"
	"komarugram/pkg/miniapp"
)

// walletApp is the Money section of a window as the client makes it: the
// window's App, New on the demo's store, its section opened, as the sidebar
// opens it.
type walletApp struct {
	t     *testing.T
	app   *App
	prefs *preferences.Store
	store *mockstore.Store
	size  image.Point
	now   time.Time
	ops   op.Ops
}

// newWalletApp opens the Money section of a window of the demo, and draws
// it once, as the window shows it first.
func newWalletApp(t *testing.T, size image.Point) *walletApp {
	t.Helper()
	skipFrames(t)
	// A system that tells its scheme, light, as most do, and its accent
	// color, as KDE Plasma and Windows do: Breeze's blue.
	system := appearance.Fixed(appearance.Light).WithAccent(color.NRGBA{R: 61, G: 174, B: 233, A: 255})
	w := &appwindow.Window{Motion: motion.Unwatched(), Appearance: system}
	t.Cleanup(w.Motion.Close)
	w.SetTranslucency(false, false)
	prefs := newSettingsPrefs(t)
	services := Services{Preferences: prefs, MiniApps: miniappprefs.New(miniapp.Ephemeral)}
	now := time.Now()
	store := mockstore.New(now, 0)
	a := New(w, store, services)
	t.Cleanup(a.Close)
	h := &walletApp{t: t, app: a, prefs: prefs, store: store, size: size, now: now}
	if a.wallet == nil {
		t.Fatal("the demo store has no wallet section")
	}
	h.frame(func(gtx layout.Context) { a.openSection(gtx, section{kind: sectionMoney}) })
	h.frame(nil)
	return h
}

// context is a frame's context, the theme as the window's.
func (h *walletApp) context() layout.Context {
	settleBubble()
	h.ops.Reset()
	h.now = h.now.Add(time.Second / 60)
	gtx := layout.Context{Ops: &h.ops, Now: h.now, Constraints: layout.Exact(h.size), Metric: unit.Metric{PxPerDp: 1.25, PxPerSp: 1.25}, Values: map[string]any{}}
	wdk.InitMaterialThemeInContext(gtx, testTheme(gtx, appColors{h.app.accent(), h.prefs.Global().NeutralSurfaces}.scheme(h.app.dark())))
	return gtx
}

// draw draws the section as the window does.
func (h *walletApp) draw(gtx layout.Context) {
	settleBubble()
	a := h.app
	l := localization.For(h.prefs.Global().Language)
	a.images.BeginFrame()
	// The root surface, which sections drawn by exp widgets read.
	exp.Background(gtx)
	withEffects(gtx, &a.effects, true)
	a.wallet.Update(gtx, l, a.private())
	a.wallet.Layout(gtx, l, a.private())
	a.images.EndFrame()
}

// frame draws a frame, after before when it is set.
func (h *walletApp) frame(before func(gtx layout.Context)) {
	settleBubble()
	gtx := h.context()
	if before != nil {
		before(gtx)
	}
	h.draw(gtx)
}

// page draws the section with a router's input, and returns the semantics
// of what it drew.
func (h *walletApp) page() (*input.Router, semanticTree) {
	var router input.Router
	gtx := h.context()
	gtx.Source = router.Source()
	h.draw(gtx)
	router.Frame(gtx.Ops)
	return &router, semanticsOf(&router)
}

// click presses and releases the pointer at the middle of the labeled
// button's bounds.
func (h *walletApp) click(r *input.Router, nodes semanticTree, label string) {
	h.t.Helper()
	h.clickButton(r, nodes.control(h.t, semantic.Button, label))
}

func (h *walletApp) clickButton(r *input.Router, button input.SemanticNode) {
	point := center(button.Desc.Bounds)
	drawPage := func() {
		gtx := h.context()
		gtx.Source = r.Source()
		h.draw(gtx)
		r.Frame(gtx.Ops)
	}
	drawPage()
	for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
		r.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: point})
		drawPage()
	}
}

// render draws the section on a GPU and saves it to path, a PNG.
func (h *walletApp) render(path string, draw func(layout.Context)) {
	h.t.Helper()
	win, err := headless.NewWindow(h.size.X, h.size.Y)
	if err != nil {
		h.t.Fatal(err)
	}
	defer win.Release()
	// The pictures the frames before asked for (avatars, covers) are
	// there in the one shot, as on the screen a moment later.
	for range 2 {
		draw(h.context())
	}
	gtx := h.context()
	draw(gtx)
	if err := win.Frame(gtx.Ops); err != nil {
		h.t.Fatal(err)
	}
	img := image.NewRGBA(image.Rectangle{Max: h.size})
	if err := win.Screenshot(img); err != nil {
		h.t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		h.t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		h.t.Fatal(err)
	}
}

// The Money section opens from the sidebar, and its screens and tabs answer.
func TestWalletSection(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	if p.screen != walletScreenHome || p.active != walletTabActivity {
		t.Fatal("the section did not open on its home screen")
	}
	if len(p.rows) != len(h.store.WalletTransactions()) {
		t.Fatalf("the activity drew %d rows, want %d", len(p.rows), len(h.store.WalletTransactions()))
	}
	// The keys entry opens the keys screen, the back button returns. The
	// back button is the header's first: the page's inset and half its
	// 48 dp target into it.
	h.app.wallet.keys.click.Click()
	h.frame(nil)
	if p.screen != walletScreenKeys {
		t.Fatal("the keys entry did not open the keys screen")
	}
	gtx := h.context()
	back := image.Pt(gtx.Dp(24+24), gtx.Dp(24+24))
	var router input.Router
	drawPage := func() {
		gtx := h.context()
		gtx.Source = router.Source()
		h.draw(gtx)
		router.Frame(gtx.Ops)
	}
	drawPage()
	for _, kind := range []pointer.Kind{pointer.Press, pointer.Release} {
		router.Queue(pointer.Event{Kind: kind, Source: pointer.Mouse, Buttons: pointer.ButtonPrimary, Position: layout.FPt(back)})
		drawPage()
	}
	if p.screen != walletScreenHome {
		t.Fatal("the back button did not return to the home screen")
	}
	// The tabs switch between the activity and the collectibles, by click.
	r, nodes := h.page()
	h.click(r, nodes, "Коллекционные предметы")
	if p.active != walletTabCollectibles {
		t.Fatal("the collectibles tab did not switch")
	}
	r, nodes = h.page()
	h.click(r, nodes, "Переводы")
	if p.active != walletTabActivity {
		t.Fatal("the activity tab did not switch back")
	}
	// The Wallet row of the sidebar opens the section, as its click does.
	if got := (section{kind: sectionMoney}).showsChats(); got {
		t.Fatal("the Money section must not show the chat list")
	}
	h.app.openNavigation(h.context(), folderSection(0, false))
	for _, entry := range navigationSlots(false, false, h.app.catalog()) {
		if navigationID(entry) == "wallet" {
			h.app.openNavigation(h.context(), entry.key.section)
			break
		}
	}
	if h.app.section.kind != sectionMoney {
		t.Fatal("the wallet row did not open the Money section")
	}
}

func TestWalletCardActions(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	account := h.store.WalletAccount()
	account.Balance = "1678901234"
	h.app.wallet.source = walletAccountOverride{WalletSection: h.store, account: account}
	l := h.app.catalog()
	const formatted = "0QDV FpbP ruKp 0vUA hGl9 TtYs\nj5T1 q9Kf Ehy8 4ebL MNCy pC2Z"
	for _, private := range []bool{false, true} {
		if err := h.prefs.SetVisualPrivacy(private); err != nil {
			t.Fatal(err)
		}
		r, nodes := h.page()
		if visible := len(nodes.labeled(formatted)) != 0; visible == private {
			t.Fatalf("formatted address visible = %t with visual privacy %t", visible, private)
		}
		h.click(r, nodes, l.T("wallet.balance_copy_hint"))
		if _, value, ok := r.WriteClipboard(); !ok || string(value) != "1.678901234" {
			t.Fatalf("copied balance with visual privacy %t = %q", private, value)
		}
		addressButtons := nodes.controls(semantic.Button, l.T("wallet.receive_copy_hint"))
		if len(addressButtons) != 2 {
			t.Fatalf("found %d address copy targets, want address and icon", len(addressButtons))
		}
		for _, button := range addressButtons {
			h.clickButton(r, button)
			if _, value, ok := r.WriteClipboard(); !ok || string(value) != account.Address {
				t.Fatalf("copied address with visual privacy %t = %q", private, value)
			}
		}
	}
}

func TestWalletCardSettlesWhileOverlayIsOpen(t *testing.T) {
	tests := []struct {
		name, action string
		setup        func(*walletApp)
		shown        func(*walletPage) bool
	}{
		{name: "receive", action: "wallet.add_funds", shown: func(p *walletPage) bool { return p.receive.modal.Shown() }},
		{name: "demo send", action: "wallet.send", shown: func(p *walletPage) bool { return p.send.modal.Shown() }},
		{
			name: "mainnet send", action: "wallet.send",
			setup: func(h *walletApp) { h.app.wallet.source = &walletMainnetFixture{WalletSection: h.store} },
			shown: func(p *walletPage) bool { return p.mainnetSend.Shown() },
		},
		{
			name: "testnet send", action: "wallet.send",
			setup: func(h *walletApp) { h.app.wallet.source = &walletTestnetFixture{WalletSection: h.store} },
			shown: func(p *walletPage) bool { return p.send.modal.Shown() },
		},
		{name: "explorer", action: "wallet.open_explorer", shown: func(p *walletPage) bool { return p.explorer.open }},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			h := newWalletApp(t, image.Pt(760, 900))
			p := h.app.wallet
			if test.setup != nil {
				test.setup(h)
			}
			action := h.app.catalog().T(test.action)
			router, nodes := h.page()
			buttons := nodes.controls(semantic.Button, action)
			if len(buttons) == 0 {
				t.Fatalf("no button labeled %q", action)
			}
			draw := func() {
				gtx := h.context()
				gtx.Source = router.Source()
				h.draw(gtx)
				router.Frame(gtx.Ops)
			}
			bounds := buttons[0].Desc.Bounds
			point := layout.FPt(bounds.Min.Add(bounds.Size().Div(2)))
			router.Queue(pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: point})
			draw()
			h.now = h.now.Add(time.Second)
			draw()
			if p.card.hover.position == (f32.Point{}) || p.card.hover.shine == 0 {
				t.Fatal("hover did not tilt and light the card")
			}
			h.click(router, semanticsOf(router), action)
			if !test.shown(p) {
				t.Fatal("the card action did not open its overlay")
			}
			waitFor(t, "the covered card to settle with the pointer still over it", func() {
				if _, requested := router.WakeupTime(); !requested {
					t.Fatal("the card stopped requesting frames before it settled")
				}
				draw()
			}, func() bool {
				return p.card.hover.position == (f32.Point{}) && p.card.hover.shine == 0
			})
			if !test.shown(p) {
				t.Fatal("the card only settled after the overlay closed")
			}
		})
	}
}

func TestWalletReceive(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	l := h.app.catalog()
	open := func() {
		t.Helper()
		r, nodes := h.page()
		h.click(r, nodes, l.T("wallet.add_funds"))
		waitFor(t, "the receive dialog to enter", func() { h.frame(nil) }, p.receive.modal.Entered)
	}
	open()
	r, nodes := h.page()
	h.click(r, nodes, l.T("wallet.receive_copy_address"))
	if typ, value, ok := r.WriteClipboard(); !ok || typ != clipboard.TypeText || string(value) != h.store.WalletAccount().Address {
		t.Fatalf("copied address = %q (%s)", value, typ)
	}
	h.click(r, nodes, l.T("wallet.receive_copy_qr"))
	if typ, value, ok := r.WriteClipboard(); !ok || typ != "image/png" {
		t.Fatalf("copied QR type = %q, present = %t", typ, ok)
	} else if _, err := png.DecodeConfig(bytes.NewReader(value)); err != nil {
		t.Fatalf("copied QR is not a PNG: %v", err)
	}
	h.click(r, nodes, l.T("viewer.close"))
	waitFor(t, "the receive dialog to close", func() { h.frame(nil) }, func() bool {
		return !p.receive.modal.Shown()
	})

	open()
	if err := h.prefs.SetVisualPrivacy(true); err != nil {
		t.Fatal(err)
	}
	_, nodes = h.page()
	if p.receive.modal.Shown() || len(nodes.controls(semantic.Button, l.T("wallet.add_funds"))) != 0 {
		t.Fatal("visual privacy left the receive dialog or its trigger active")
	}
	if err := h.prefs.SetVisualPrivacy(false); err != nil {
		t.Fatal(err)
	}

	open()
	account := h.store.WalletAccount()
	account.Address = ""
	p.source = walletAccountOverride{WalletSection: h.store, account: account}
	h.frame(nil)
	if p.receive.modal.Shown() {
		t.Fatal("the dialog stayed open after the receiving address became unavailable")
	}
}

func TestWalletDemoSend(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	l := h.app.catalog()
	recipient := h.store.WalletAddresses()[0]
	before := h.store.WalletTransactions()
	r, nodes := h.page()
	h.click(r, nodes, l.T("wallet.send"))
	waitFor(t, "the demo transfer dialog to enter", func() { h.frame(nil) }, p.send.modal.Entered)

	r, nodes = h.page()
	h.click(r, nodes, walletSendRecipientName(recipient, p.peer))
	p.send.amount.editor.SetText("1,000000001")
	h.click(r, nodes, l.T("wallet.send_review"))
	if p.send.review || p.send.errorKey != "wallet.send_insufficient" {
		t.Fatal("an amount above the balance reached review")
	}

	p.send.amount.editor.SetText("0,123456789")
	h.now = h.now.Add(time.Second)
	r, nodes = h.page()
	h.click(r, nodes, l.T("wallet.send_review"))
	if !p.send.review || p.send.nanograms != 123456789 {
		t.Fatal("the reviewed amount differs from the entered amount")
	}
	if len(h.store.WalletTransactions()) != len(before) {
		t.Fatal("review recorded a transfer before confirmation")
	}

	h.now = h.now.Add(time.Second)
	r, nodes = h.page()
	h.click(r, nodes, l.T("wallet.send_demo_confirm"))
	after := h.store.WalletTransactions()
	if len(after) != len(before)+1 || after[0].Amount != "123456789" || after[0].Peer.Address != recipient.Address {
		t.Fatal("confirmation did not record the reviewed demo transfer")
	}
	if p.send.modal.Shown() || h.store.WalletAccount().Balance != "876543211" {
		t.Fatal("confirmation did not close the dialog and update the balance")
	}
}

type walletMainnetFixture struct {
	model.WalletSection
	sent    chan model.WalletChatQuote
	gasless bool
}

func (s *walletMainnetFixture) WalletAccount() model.WalletAccount {
	account := s.WalletSection.WalletAccount()
	account.Status = model.WalletUninit
	account.Address = model.WalletMainnetAddress("0:" + strings.Repeat("12", 32))
	return account
}

func (*walletMainnetFixture) WalletAddressAvailable() bool { return true }

func (s *walletMainnetFixture) WalletQuoteAddressTransfer(_ context.Context, address string, amount uint64) (model.WalletChatQuote, error) {
	const fee = 542_946
	quote := model.WalletChatQuote{Target: model.WalletChatTarget{Sender: s.WalletAccount().Address, Recipient: address},
		ID: "mainnet-review", Amount: amount, Fee: fee, Total: amount + fee}
	if s.gasless {
		quote.Gasless, quote.FallbackFee = true, fee
		quote.Fee, quote.Total = 0, amount
	}
	return quote, nil
}

func (s *walletMainnetFixture) WalletSendAddressTransfer(_ context.Context, quote model.WalletChatQuote, _ []byte) (model.WalletTransferPhase, error) {
	s.sent <- quote
	if quote.Gasless {
		return model.WalletTransferSponsored, nil
	}
	return model.WalletTransferSubmitted, nil
}

func (h *walletApp) reviewMainnetTransfer(gasless bool) (*walletMainnetFixture, string) {
	h.t.Helper()
	p := h.app.wallet
	source := &walletMainnetFixture{WalletSection: h.store, sent: make(chan model.WalletChatQuote, 1), gasless: gasless}
	p.source = source
	l := h.app.catalog()
	r, nodes := h.page()
	h.click(r, nodes, l.T("wallet.send"))
	waitFor(h.t, "the Money transfer dialog", func() { h.frame(nil) }, p.mainnetSend.modal.Entered)
	address := model.WalletMainnetAddress("0:" + strings.Repeat("34", 32))
	p.mainnetSend.address.editor.SetText(address)
	p.mainnetSend.amount.editor.SetText("0,25")
	r, nodes = h.page()
	h.click(r, nodes, l.T("wallet.send_review"))
	waitFor(h.t, "the network fee", func() { h.frame(nil) }, func() bool {
		return p.mainnetSend.stage == chatWalletReview
	})
	return source, address
}

func TestWalletMainnetSendBeforeDeployment(t *testing.T) {
	t.Run("ordinary", func(t *testing.T) { checkWalletMainnetSend(t, false, 250_542_946) })
	t.Run("gasless", func(t *testing.T) { checkWalletMainnetSend(t, true, 250_000_000) })
}

func checkWalletMainnetSend(t *testing.T, gasless bool, total uint64) {
	t.Helper()
	h := newWalletApp(t, image.Pt(760, 900))
	source, address := h.reviewMainnetTransfer(gasless)
	want := h.app.wallet.mainnetSend.quote
	if want.Target.Recipient != address || want.Total != total || want.Gasless != gasless || len(source.sent) != 0 {
		t.Fatalf("unexpected review before confirmation: %+v", want)
	}
	r, nodes := h.page()
	h.click(r, nodes, h.app.catalog().T("wallet.send_address_confirm"))
	waitFor(t, "the submitted transfer to close", func() { h.frame(nil) }, func() bool {
		return !h.app.wallet.mainnetSend.Shown()
	})
	select {
	case got := <-source.sent:
		if got != want {
			t.Fatalf("submitted %+v, reviewed %+v", got, want)
		}
	default:
		t.Fatal("confirmation did not submit the reviewed transfer")
	}
}

func TestWalletSendNanograms(t *testing.T) {
	for input, want := range map[string]uint64{
		"1": 1_000_000_000, "0,000000001": 1, ".5": 500_000_000, " 0.050 ": 50_000_000,
		"": 0, "0": 0, "-1": 0, "1e2": 0, "1.2.3": 0, "0.0000000001": 0, "18446744074": 0,
	} {
		if got := walletSendNanograms(input); got != want {
			t.Errorf("walletSendNanograms(%q) = %d, want %d", input, got, want)
		}
	}
}

const (
	walletTestnetSource      = "0QAREREREREREREREREREREREREREREREREREREREREREQBc"
	walletTestnetDestination = "kQAiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiZI"
)

type walletTestnetFixture struct {
	model.WalletSection
	state     model.WalletTransferState
	recipient string
	amount    uint64
	checks    int
	estimate  chan model.WalletFeeEstimate
	activity  []model.WalletTransaction
}

func (s *walletTestnetFixture) WalletAccount() model.WalletAccount {
	account := s.WalletSection.WalletAccount()
	account.Address, account.Status = walletTestnetSource, model.WalletUninit
	return account
}

func (s *walletTestnetFixture) WalletTransfer() model.WalletTransferState { return s.state }

func (s *walletTestnetFixture) WalletTransactions() []model.WalletTransaction {
	return append(slices.Clone(s.activity), s.WalletSection.WalletTransactions()...)
}

func (s *walletTestnetFixture) WalletEstimateTestnet(string, uint64) <-chan model.WalletFeeEstimate {
	s.estimate = make(chan model.WalletFeeEstimate, 1)
	return s.estimate
}

func (s *walletTestnetFixture) WalletSendTestnet(recipient string, nanograms uint64) bool {
	s.recipient, s.amount = recipient, nanograms
	s.state.Phase = model.WalletTransferSubmitted
	s.state.Recipient, s.state.Nanograms = recipient, nanograms
	return true
}

func (s *walletTestnetFixture) WalletCheckTransfer() {
	s.checks++
	s.state.Phase = model.WalletTransferConfirmed
}

func TestWalletTestnetSend(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p, l := h.app.wallet, h.app.catalog()
	source := &walletTestnetFixture{
		WalletSection: h.store,
		state:         model.WalletTransferState{CheckAfter: h.now.Add(time.Hour)},
	}
	p.source = source

	r, nodes := h.page()
	h.click(r, nodes, l.T("wallet.send"))
	waitFor(t, "the testnet transfer dialog to enter", func() { h.frame(nil) }, p.send.modal.Entered)

	p.send.address.editor.SetText("EQAiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIiIp3C")
	p.send.amount.editor.SetText("0,123456789")
	r, nodes = h.page()
	h.click(r, nodes, l.T("wallet.send_review"))
	if p.send.review || p.send.errorKey != "wallet.send_testnet_invalid_address" {
		t.Fatal("a mainnet address reached testnet review")
	}
	p.send.address.editor.SetText(walletTestnetDestination)
	p.send.amount.editor.SetText("1")
	r, nodes = h.page()
	h.click(r, nodes, l.T("wallet.send_review"))
	if p.send.review || p.send.errorKey != "wallet.send_testnet_reserve" {
		t.Fatal("the full balance reached review without room for fees")
	}
	p.send.amount.editor.SetText("0,123456789")
	r, nodes = h.page()
	h.click(r, nodes, l.T("wallet.send_review"))
	if !p.send.review || source.amount != 0 {
		t.Fatal("review must not start a transfer")
	}
	h.now = h.now.Add(time.Second)
	r, nodes = h.page()
	if len(nodes.controls(semantic.Button, l.T("wallet.send_testnet_confirm"))) != 0 {
		t.Fatal("confirmation is available before the fee estimate")
	}
	source.estimate <- model.WalletFeeEstimate{Err: errors.New("fixture timeout")}
	r, nodes = h.page()
	if len(nodes.controls(semantic.Button, l.T("wallet.send_testnet_confirm"))) != 0 {
		t.Fatal("confirmation is available after a failed fee estimate")
	}
	h.click(r, nodes, l.T("connection.retry"))
	source.estimate <- model.WalletFeeEstimate{Fee: 494938, Total: 123951727}
	h.now = h.now.Add(time.Second)
	r, nodes = h.page()
	if p.send.estimate.Total != 123951727 {
		t.Fatal("the review lost the successful fee estimate")
	}
	h.click(r, nodes, l.T("wallet.send_testnet_confirm"))
	if source.recipient != walletTestnetDestination || source.amount != 123456789 {
		t.Fatal("confirmation did not submit the reviewed address and exact amount")
	}
	r, nodes = h.page()
	// The card's send button is there, disabled.
	if slices.ContainsFunc(nodes.controls(semantic.Button, l.T("wallet.send")), func(n input.SemanticNode) bool { return !n.Desc.Disabled }) {
		t.Fatal("another send was enabled before on-chain resolution")
	}
	h.click(r, nodes, l.T("wallet.send_testnet_check"))
	if source.checks != 1 || source.state.Phase != model.WalletTransferConfirmed {
		t.Fatal("the check button did not resolve the pending transfer")
	}
	source.state.TxHash = "672f9a2c439b78aa4420ce2acf6e9a80db2f4d70e79f9fe05525b4780c8179aa"
	source.activity = []model.WalletTransaction{{
		ID: "confirmed-send", TxHash: source.state.TxHash, Amount: "123456789",
		Peer: model.WalletPeer{Address: source.recipient}, Date: h.now,
	}}
	h.frame(nil)
	links := 0
	for _, link := range p.transactionLinks {
		if link.hash == source.state.TxHash {
			links++
		}
	}
	if links != 1 {
		t.Fatal("confirmation must use a single transaction row")
	}
}

func (h *walletApp) openExplorerMenu(trigger string) (*input.Router, semanticTree) {
	r, nodes := h.page()
	h.click(r, nodes, trigger)
	h.now = h.now.Add(menuEnterDuration)
	return h.page()
}

func TestWalletExplorerMenu(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	l := h.app.catalog()
	address := h.store.WalletAccount().Address
	for _, private := range []bool{false, true} {
		if err := h.prefs.SetVisualPrivacy(private); err != nil {
			t.Fatal(err)
		}
		for _, explorer := range []struct{ host, base string }{
			{"gram.org", "https://gram.org/address/"},
			{"tonviewer.com", "https://tonviewer.com/"},
			{"tonscan.org", "https://tonscan.org/address/"},
		} {
			browserOpened.Store("")
			r, nodes := h.openExplorerMenu(l.T("wallet.open_explorer"))
			if !h.app.wallet.explorer.open || browserOpened.Load() != "" {
				t.Fatal("the explorer button did not wait for a choice")
			}
			h.click(r, nodes, explorer.host)
			waitFor(t, "the wallet page at "+explorer.host, func() { h.frame(nil) }, func() bool {
				return browserOpened.Load() == explorer.base+address
			})
		}
	}
	browserOpened.Store("")
	r, nodes := h.openExplorerMenu(l.T("wallet.open_explorer"))
	h.click(r, nodes, l.T("wallet.explorer_help"))
	if !h.app.wallet.explorer.guide.Shown() || h.app.wallet.explorer.open || browserOpened.Load() != "" {
		t.Fatal("the help item did not open the in-app guide")
	}
	h.now = h.now.Add(modalEnterDuration)
	r, nodes = h.page()
	h.click(r, nodes, l.T("frozen.close"))
	waitFor(t, "the explorer guide to close", func() { h.frame(nil) }, func() bool {
		return !h.app.wallet.explorer.guide.Shown()
	})
}

func TestWalletTransactionExplorer(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	l := h.app.catalog()
	rows := h.store.WalletTransactions()
	for i, explorer := range []struct{ host, base string }{
		{"gram.org", "https://gram.org/tx/"},
		{"tonviewer.com", "https://tonviewer.com/transaction/"},
		{"tonscan.org", "https://tonscan.org/tx/"},
	} {
		tx := rows[i%2]
		browserOpened.Store("")
		r, nodes := h.openExplorerMenu(walletRowOf(l, tx, h.now, p.peer).title)
		if !p.explorer.open || browserOpened.Load() != "" {
			t.Fatal("a transaction click did not wait for an explorer choice")
		}
		h.click(r, nodes, explorer.host)
		waitFor(t, "the transaction at "+explorer.host, func() { h.frame(nil) }, func() bool {
			return browserOpened.Load() == explorer.base+tx.TxHash
		})
	}
	_, nodes := h.page()
	title := walletRowOf(l, rows[2], h.now, p.peer).title
	for _, row := range nodes.controls(semantic.Button, title) {
		if !row.Desc.Disabled {
			t.Fatal("a row without a hash offered an explorer link")
		}
	}
}

func TestWalletRefreshKeepsVisibleListHeight(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	ready := h.store.WalletAccount()
	refreshing := ready
	refreshing.Activity, refreshing.Collectibles = model.WalletLoading, model.WalletLoading
	for _, list := range []func(layout.Context, model.WalletAccount, localization.Catalog) layout.Dimensions{p.layoutActivity, p.layoutCollectibles} {
		draw := func(account model.WalletAccount) int {
			gtx := h.context()
			gtx.Constraints.Min.Y = 0
			return list(gtx, account, h.app.catalog()).Size.Y
		}
		if loaded, refreshing := draw(ready), draw(refreshing); loaded <= 0 || loaded != refreshing {
			t.Fatalf("refreshing resized a populated list from %d to %d", loaded, refreshing)
		}
	}
}

func TestWalletRecoveryConfirmationAndDismiss(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	p.screen = walletScreenKeys
	l := h.app.catalog()
	r, nodes := h.page()
	h.click(r, nodes, l.T("wallet.keys_show_phrase"))
	if p.recovery.phase != walletRecoveryConfirm || p.recovery.job != nil || !p.recovery.Shown() {
		t.Fatal("opening the phrase did not wait for confirmation")
	}
	waitFor(t, "the confirmation dialog to enter", func() { h.frame(nil) }, p.recovery.Entered)
	r, nodes = h.page()
	buttons := nodes.controls(semantic.Button, l.T("wallet.keys_show_phrase"))
	if len(buttons) == 0 {
		t.Fatal("no confirmation button")
	}
	h.clickButton(r, buttons[len(buttons)-1])
	waitFor(t, "the demo recovery phrase", func() { h.frame(nil) }, func() bool {
		return p.recovery.phase == walletRecoveryShown
	})
	phrase := p.recovery.phrase
	h.app.SetFocused(false)
	if p.recovery.Shown() || p.recovery.phrase != nil || p.recovery.shaper != nil {
		t.Fatal("losing window focus did not dismiss the phrase")
	}
	for _, b := range phrase {
		if b != 0 {
			t.Fatal("the dismissed dialog retained plaintext")
		}
	}
}

type walletRecoveryPasswordFixture struct {
	*mockstore.Store
}

func (s walletRecoveryPasswordFixture) WalletRecoveryPhrase(ctx context.Context, revision uint64, password []byte) ([]byte, error) {
	switch string(password) {
	case "":
		return nil, model.ErrWalletPhrasePassword
	case "example":
		return s.Store.WalletRecoveryPhrase(ctx, revision, nil)
	default:
		return nil, model.ErrWalletPhrasePasswordInvalid
	}
}

func TestWalletRecoveryPasswordRetry(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	source := walletRecoveryPasswordFixture{h.store}
	p.source = source
	p.screen = walletScreenKeys
	p.recovery.open(h.store.WalletAccount().RecoveryRevision)
	p.recovery.start(source, nil, nil)
	settled := func() bool {
		return p.recovery.Entered() && p.recovery.height.value == p.recovery.height.target
	}
	waitFor(t, "the password prompt", func() { h.frame(nil) }, func() bool {
		return p.recovery.phase == walletRecoveryPassword && settled()
	})
	if p.recovery.password.editor.Mask == 0 {
		t.Fatal("the cloud password field is visible")
	}
	l := h.app.catalog()
	p.recovery.password.editor.SetText("wrong")
	r, nodes := h.page()
	h.click(r, nodes, l.T("editor.continue"))
	waitFor(t, "the password retry", func() { h.frame(nil) }, func() bool {
		return p.recovery.phase == walletRecoveryPassword && p.recovery.invalid && settled()
	})
	if p.recovery.password.Text() != "" {
		t.Fatal("the wrong password remained in the field")
	}
	p.recovery.password.editor.SetText("example")
	r, nodes = h.page()
	h.click(r, nodes, l.T("editor.continue"))
	waitFor(t, "the recovered phrase", func() { h.frame(nil) }, func() bool {
		return p.recovery.phase == walletRecoveryShown
	})
	if p.recovery.password != nil {
		t.Fatal("the dialog retained a password field after recovery")
	}
}

type walletAccountOverride struct {
	model.WalletSection
	account model.WalletAccount
}

func (w walletAccountOverride) WalletAccount() model.WalletAccount { return w.account }

// A transaction's row tells who it was with, what kind it was and how much
// it moved, as Telegram Desktop's rows do.
func TestWalletRowContent(t *testing.T) {
	l := localization.For("ru")
	store := mockstore.New(time.Now(), 0)
	peer := func(id int64) (model.Chat, bool) {
		for _, c := range store.Chats() {
			if c.ID == id {
				return c, true
			}
		}
		return model.Chat{}, false
	}
	landmark, _ := peer(mockstore.LandmarkChat)
	weather, _ := peer(mockstore.DemoWeatherBot)
	now := time.Now()
	rows := map[string]walletRowContent{}
	for _, tr := range store.WalletTransactions() {
		rows[tr.ID] = walletRowOf(l, tr, now, peer)
	}
	if c := rows["t1"]; c.title != landmark.Title || c.subtitle != "Входящий перевод" || c.amount != "+2.5" || c.comment != "За обед" {
		t.Fatalf("t1: %+v", c)
	}
	if c := rows["t2"]; c.incoming || c.title != weather.Title || c.amount != "−1.00" || c.chat == nil {
		// A Telegram user the wallet knows: the name is the title, the
		// kind the subtitle; the fee is not the amount.
		t.Fatalf("t2: %+v", c)
	}
	if c := rows["t3"]; c.title != "0QC1…g-jL" || c.comment != "Этот комментарий не удалось расшифровать." || c.amount != "+0.5" {
		t.Fatalf("t3: %+v", c)
	}
	if c := rows["t4"]; c.subtitle != "Неудачно" || c.amount != "−999.9" {
		t.Fatalf("t4: %+v", c)
	}
	if c := rows["t5"]; !c.keyChange || c.title != "Смена ключа" || c.amount != "−0.00104" {
		t.Fatalf("t5: %+v", c)
	}
	if c := rows["t6"]; !c.collectible || c.title != "EQBS…KzSk" || c.subtitle != "Входящий коллекционный предмет" || c.amount != "komo.t.me" {
		t.Fatalf("t6: %+v", c)
	}
	// A request moves no Grams, and shows no amount.
	if c := rows["t7"]; c.title != "Стейкинг Gram" || c.subtitle != "Запрошен вывод" || c.amount != "" {
		t.Fatalf("t7: %+v", c)
	}
	if c := rows["t8"]; c.subtitle != "Вывод из стейкинга" || c.amount != "+3.00" {
		t.Fatalf("t8: %+v", c)
	}
	if c := rows["t9"]; c.subtitle != "Внесено в стейкинг" || c.amount != "−17.00" {
		t.Fatalf("t9: %+v", c)
	}
	// A peer no one resolves keeps its address for a title.
	if c := walletRowOf(l, model.WalletTransaction{Peer: model.WalletPeer{Address: "EQAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}}, now, peer); c.title != "EQAA…AAAA" {
		t.Fatalf("short address: %+v", c)
	}
}

// Grams are written as Telegram Desktop writes them: the whole grams, the
// fraction with its trailing zeros off, at least two digits.
func TestWalletGrams(t *testing.T) {
	for _, test := range []struct {
		nano         uint64
		major, minor string
		signed       string
	}{
		{1_000_000_000, "1", ".00", "+1.00"},
		{2_500_000_000, "2", ".5", "+2.5"},
		{500_000_000, "0", ".5", "+0.5"},
		{1_040_000, "0", ".00104", "−0.00104"},
		{999_900_000_000, "999", ".9", "−999.9"},
		{1, "0", ".000000001", "+0.000000001"},
		{0, "0", ".00", "+0.00"},
	} {
		major, minor := walletGrams(test.nano)
		if major != test.major || minor != test.minor {
			t.Fatalf("walletGrams(%d) = %q, %q, want %q, %q", test.nano, major, minor, test.major, test.minor)
		}
		if got := walletAmount(test.nano, test.signed[0] == '+'); got != test.signed {
			t.Fatalf("walletAmount(%d) = %q, want %q", test.nano, got, test.signed)
		}
	}
}

// The parts of the section that load on their own show their skeleton while
// they load and their failure when they did not come.
func TestWalletPhases(t *testing.T) {
	h := newWalletApp(t, image.Pt(760, 900))
	p := h.app.wallet
	loaded := p.source
	p.source = walletPhases{model.WalletAccount{Account: model.WalletLoading, Activity: model.WalletLoading, Collectibles: model.WalletLoading}}
	p.rows = map[string]*walletRow{}
	h.frame(nil)
	if len(p.rows) != 0 {
		t.Fatal("the skeleton drew rows")
	}
	p.source = walletPhases{model.WalletAccount{Account: model.WalletFailed, Activity: model.WalletFailed, Collectibles: model.WalletFailed}}
	h.frame(nil)
	p.source = walletPhases{model.WalletAccount{Account: model.WalletReady, Activity: model.WalletReady, Collectibles: model.WalletReady}}
	h.frame(nil)
	if len(p.rows) != 0 {
		t.Fatal("an account with no transactions drew rows")
	}
	p.source = loaded
	h.frame(nil)
	if len(p.rows) != len(h.store.WalletTransactions()) {
		t.Fatal("the ready activity did not come back")
	}
}

// walletPhases is a wallet whose parts never load: what they show is their
// skeleton or their failure.
type walletPhases struct {
	account model.WalletAccount
}

func (w walletPhases) WalletAccount() model.WalletAccount          { return w.account }
func (walletPhases) WalletTransactions() []model.WalletTransaction { return nil }
func (walletPhases) WalletCollectibles() []model.WalletCollectible { return nil }
func (walletPhases) WalletAddresses() []model.WalletAddress        { return nil }
func (walletPhases) WalletRefresh()                                {}

// The avatar of a transfer is as large as the marks of the other rows,
// whatever the screen's density: its size went to pixels twice, and the
// avatars reached the names beside them.
func TestWalletAvatarSize(t *testing.T) {
	h := newWalletApp(t, image.Pt(800, 1125))
	seen := 0
	h.app.wallet.avatar = func(gtx layout.Context, _ int64, _ model.ChatKind, _ string, size unit.Dp) layout.Dimensions {
		seen++
		if size != walletAvatarSize {
			t.Errorf("an avatar of %v dp, the marks are of %v", size, walletAvatarSize)
		}
		return layout.Dimensions{Size: image.Pt(gtx.Dp(size), gtx.Dp(size))}
	}
	h.frame(nil)
	if seen == 0 {
		t.Fatal("no transfer with an avatar was drawn")
	}
}
