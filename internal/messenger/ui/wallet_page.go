// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"math"
	"strconv"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/button"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/io/clipboard"
	"gioui.org/io/input"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
	"gioui.org/widget"

	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/chatmedia"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/styledtext"
)

// The Money section: the account's Gram wallet, as Telegram Desktop's wallet
// panel (wallet_panel.cpp) shows it — a gradient balance card with the
// address, the activity and the collectibles under tabs, and the keys and
// their backup apart. It also shows the address and QR code for receiving GRAM.

// The section's screens: the home page and the keys apart.
const (
	walletScreenHome = iota
	walletScreenKeys
)

// The tabs of the home page: the activity and the collectibles.
const (
	walletTabActivity = iota
	walletTabCollectibles
	walletTabsCount = 2
)

var (
	iconWalletLock = wdk.RequireIconWidget(icons.ActionLock)
	iconWalletCopy = wdk.RequireIconWidget(icons.ContentContentCopy)
	iconWalletGift = wdk.RequireIconWidget(icons.ActionCardGiftcard)
)

const (
	// walletCardHeight is the balance card's height: the balance, the
	// account's name and address (st::walletCardHeight).
	walletCardHeight = unit.Dp(190)
	// walletCardRadius is the balance card's corner radius
	// (st::walletCardRadius).
	walletCardRadius   = unit.Dp(16)
	walletCardButton   = unit.Dp(48)
	walletCardIcon     = unit.Dp(20)
	walletCardRight    = unit.Dp(12)
	walletCardInset    = unit.Dp(20)
	walletCardAddressY = unit.Dp(118)
	// walletRowHeight is the height of a transaction's row.
	walletRowHeight = unit.Dp(64)
	// walletAvatarSize is the round mark a transaction's row starts with.
	walletAvatarSize = unit.Dp(40)
	// walletThumbSize is the side of a collectible's rounded thumbnail.
	walletThumbSize = unit.Dp(48)
)

// walletCardWhite is the card's white: what its own texts are drawn in.
var walletCardWhite = token.NewMatColorFromHexRGB(0xffffff)

// walletPage is the Money section of the account.
type walletPage struct {
	scrollPage
	source model.WalletSection
	// me is the account, whose name the balance card carries.
	me func() model.Profile
	// peer resolves a Telegram user a transaction was with.
	peer   func(int64) (model.Chat, bool)
	avatar avatarLayout
	// media and images draw the pictures of collectibles, when the
	// provider sent them.
	media  *chatmedia.Manager
	images *imageOps

	screen                             int
	active                             int
	tab                                tabRow
	back                               *button.Button
	copyBalance, copyAddress, copyIcon surface
	receiveButton                      surface
	receive                            walletReceiveDialog
	sendButton                         surface
	send                               walletSendDialog
	mainnetSend                        chatWalletDialog
	sendPosition                       wdk.FloatTween
	checkTransfer                      surface
	transferRow                        walletRow
	transferLoading                    loadingIndicator
	explorer                           walletExplorer
	keys                               settingsItem
	tips                               tooltips
	retryAccount, listAction           surface
	showRecovery                       surface
	recovery                           walletRecoveryDialog
	invalidate                         func()
	gaslessResetAt                     time.Time
	// rows are the transactions' rows, tiles the collectibles'.
	rows  map[string]*walletRow
	tiles map[string]*walletRow
	card  walletCardBackground
	hover walletCardHover
	// Links belong to the activity rows laid out in the last frame.
	activityAddress  string
	transactionLinks []walletTransactionLink
	// dapps is the connected dApps' list on the keys screen: a disconnect
	// button a row, the password one without a kept session key asks for,
	// and the outcome of the last disconnect.
	dapps         map[int64]*walletDappRow
	dappsPassword *textField
	dappsWork     chan error
	dappsStatus   string
}

// newWalletPage makes the section of source.
func newWalletPage(source model.WalletSection, me func() model.Profile, peer func(int64) (model.Chat, bool), media *chatmedia.Manager, images *imageOps) *walletPage {
	return &walletPage{
		source: source, me: me, peer: peer, media: media, images: images,
		back: button.Text(), rows: make(map[string]*walletRow), tiles: make(map[string]*walletRow),
		screen: walletScreenHome,
	}
}

// Update handles the card actions, tabs, and keys screen navigation.
func (p *walletPage) Update(gtx layout.Context, l localization.Catalog, private bool) {
	account := p.source.WalletAccount()
	// A disconnect of a connected dApp reports here: the password it asked
	// for turns into the field it is typed into, its word of failure
	// stays said, and its success clears both.
	select {
	case err := <-p.dappsWork:
		p.dappsWork = nil
		switch {
		case err == nil:
			p.dappsStatus, p.dappsPassword = "", nil
		case errors.Is(err, model.ErrWalletDappKeyNeeded):
			if p.dappsPassword == nil {
				p.dappsPassword = newTextField('•', "")
			}
			p.dappsStatus = l.T("wallet.dapp_need_password")
		default:
			p.dappsStatus = err.Error()
		}
	default:
	}
	if !account.GaslessResetAt.IsZero() && gtx.Now.Before(account.GaslessResetAt) {
		p.gaslessResetAt = account.GaslessResetAt
		gtx.Execute(op.InvalidateCmd{At: p.gaslessResetAt})
	} else if !p.gaslessResetAt.IsZero() && !gtx.Now.Before(p.gaslessResetAt) {
		p.gaslessResetAt = time.Time{}
		p.source.WalletRefresh()
	}
	sender, _ := p.source.(model.WalletDemoSender)
	testnet, _ := p.source.(model.WalletTestnetSender)
	mainnet, _ := p.source.(model.WalletAddressSender)
	canSendMainnet := walletCanSendMainnet(account, private, mainnet)
	if p.mainnetSend.Shown() {
		sameWallet := model.WalletMainnetAddress(account.Address) == p.mainnetSend.target.Sender
		if key := p.mainnetSend.update(gtx, canSendMainnet && sameWallet); key != "" {
			p.active = walletTabActivity
			p.list.Position = layout.Position{}
			p.toast.Show(l.T(key))
		}
		return
	}
	canSend := walletCanSendDemo(account, private, sender) || walletCanSendTestnet(account, private, testnet)
	if p.send.modal.Shown() {
		if !canSend || (p.send.address != nil) != (testnet != nil) {
			p.send.dismiss()
		} else if p.send.update(gtx, account, sender, testnet) {
			p.active = walletTabActivity
			p.list.Position = layout.Position{}
			if testnet == nil {
				p.toast.Show(l.T("wallet.send_demo_recorded"))
			}
		}
		return
	}
	canReceive := walletCanReceive(account, private)
	if p.receive.modal.Shown() {
		if !canReceive || account.Address != p.receive.address {
			p.receive.dismiss()
		} else {
			p.receive.update(gtx, l)
		}
		return
	}
	recovery, _ := p.source.(model.WalletRecovery)
	if p.recovery.Shown() {
		p.recovery.update(gtx, account, recovery, p.invalidate)
		return
	}
	if p.screen == walletScreenHome {
		var links []walletTransactionLink
		if p.active == walletTabActivity && p.activityAddress == account.Address {
			links = p.transactionLinks
		}
		if p.explorer.update(gtx, account.Address, links) {
			return
		}
		if p.receiveButton.Clicked(gtx) && canReceive {
			p.receive.open(account.Address)
			return
		}
		if p.sendButton.Clicked(gtx) {
			if canSendMainnet {
				p.mainnetSend.openAddress(mainnet, p.invalidate, account)
				return
			}
			if !canSend {
				return
			}
			if testnet != nil {
				p.send.openTestnet()
				return
			}
			recipients := p.source.WalletAddresses()
			if len(recipients) != 0 {
				p.send.open(recipients)
				return
			}
		}
		if testnet != nil {
			p.updateTestnetTransfer(gtx, testnet)
		}
	}
	if p.showRecovery.Clicked(gtx) && p.screen == walletScreenKeys && account.RecoveryAvailable && recovery != nil {
		p.recovery.open(account.RecoveryRevision)
		return
	}
	if p.retryAccount.Clicked(gtx) {
		p.source.WalletRefresh()
	}
	if p.listAction.Clicked(gtx) {
		phase, more := p.listPhase(account)
		if pages, ok := p.source.(model.WalletPagination); ok && more {
			if p.active == walletTabCollectibles {
				pages.WalletMoreCollectibles()
			} else {
				pages.WalletMoreActivity()
			}
		} else if phase == model.WalletFailed {
			p.source.WalletRefresh()
		}
	}
	var copied string
	if p.copyBalance.Clicked(gtx) && account.Balance != "" {
		major, minor := walletGrams(walletNano(account.Balance))
		copied = major + minor
	}
	copyAddress, copyIcon := p.copyAddress.Clicked(gtx), p.copyIcon.Clicked(gtx)
	if (copyAddress || copyIcon) && account.Address != "" {
		copied = account.Address
	}
	if copied != "" {
		gtx.Execute(clipboard.WriteCmd{Type: clipboard.TypeText, Data: io.NopCloser(strings.NewReader(copied))})
		p.toast.Show(l.T("info.copied"))
	}
	if p.keys.click.Clicked(gtx) {
		p.explorer.dismiss()
		p.screen = walletScreenKeys
		p.list.Position = layout.Position{}
	}
	if p.screen == walletScreenKeys && p.back.Clicked(gtx) {
		p.screen = walletScreenHome
		p.list.Position = layout.Position{}
	}
	if i, ok := p.tab.Clicked(gtx, p.active, walletTabsCount); ok {
		p.active = i
	}
}

// Layout draws the screen the section is on.
func (p *walletPage) Layout(gtx layout.Context, l localization.Catalog, private bool) layout.Dimensions {
	if p.media != nil {
		defer mediaFrame(gtx, p.media)()
	}
	tipArea := p.tips.begin(gtx)
	defer p.tips.layout(gtx)
	page := gtx
	if p.send.modal.Shown() || p.mainnetSend.Shown() || p.receive.modal.Shown() || p.recovery.Shown() || p.explorer.guide.Shown() {
		page = page.Disabled()
	}
	// The covered page can still animate the card back to rest.
	frameSource := gtx.Source
	p.transactionLinks = p.transactionLinks[:0]
	dims := p.layout(page, func(gtx layout.Context) layout.Dimensions {
		var children []layout.FlexChild
		if p.screen == walletScreenKeys {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return p.back.LayoutIconOnly(gtx, l.T("settings.back"), iconBack)
						}),
						layout.Rigid(layout.Spacer{Width: backButtonGap}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("wallet.keys_title"), token.TypestyleHeadlineSmall, scheme(gtx).Surface.OnColor, 1)
						}),
					)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.layoutKeys(gtx, l)
				}),
			)
		} else {
			children = append(children,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					title := "nav.wallet"
					if p.explorer.testnet {
						title = "wallet.testnet_title"
					}
					return label(gtx, l.T(title), token.TypestyleHeadlineSmall, scheme(gtx).Surface.OnColor, 1)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return p.layoutHome(gtx, l, private, frameSource)
				}),
			)
		}
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
	})
	tipArea.Pop()
	if p.screen == walletScreenHome {
		p.explorer.layout(gtx, l)
	}
	p.recovery.layout(gtx, l)
	p.receive.layout(gtx, l)
	p.send.layout(gtx, l, p.peer)
	if p.mainnetSend.Shown() {
		p.mainnetSend.layout(gtx, l)
	}
	return dims
}

// layoutHome draws the balance card, the buttons that come with their
// own work, and the card of the lists under them.
func (p *walletPage) layoutHome(gtx layout.Context, l localization.Catalog, private bool, frameSource input.Source) layout.Dimensions {
	account := p.source.WalletAccount()
	testnet, _ := p.source.(model.WalletTestnetSender)
	switch {
	case account.Unavailable:
		return walletStatement(gtx, l.T("wallet.unavailable"))
	case account.Provisioning && account.Account == model.WalletReady:
		return walletStatement(gtx, l.T("wallet.provisioning"))
	case account.Address == "" && account.Account == model.WalletReady:
		return walletStatement(gtx, l.T("wallet.missing"))
	case account.Address == "" && account.Account == model.WalletFailed:
		return p.layoutAccountFailure(gtx, l)
	case account.Address == "":
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.layoutCard(gtx, account, l, private, frameSource)
			}),
			vspace(12),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.layoutList(gtx, account, l)
			}),
		)
	}

	children := []layout.FlexChild{
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutCard(gtx, account, l, private, frameSource)
		}),
	}
	if account.Account == model.WalletFailed {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutAccountFailure(gtx, l)
		}))
	}
	if account.GaslessKnown {
		children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			// What the count below is: Telegram's sponsorship of the
			// day's first transfers, the rest at the network's own
			// price.
			return label(gtx, l.Count("wallet.about_fees_text", account.FreeTransfers, nil), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 2)
		}), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.Count("wallet.gasless_left", account.FreeTransfers, nil), token.TypestyleBodySmall, scheme(gtx).SurfaceVariant.OnColor, 2)
		}))
	}
	if testnet == nil {
		children = append(children, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			p.keys.label = l.T("wallet.keys_title")
			return p.keys.Layout(gtx, iconWalletLock, l.T("wallet.keys_title"), p.backupState(l))
		}))
	}
	children = append(children, vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutList(gtx, account, l)
		}),
	)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (p *walletPage) layoutAccountFailure(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return walletRetry(gtx, &p.retryAccount, l.T("wallet.state_error"), l.T("connection.retry"))
}

func walletRetry(gtx layout.Context, retry *surface, message, action string) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return walletStatement(gtx, message)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = gtx.Constraints.Max.X
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return textButton(gtx, retry, action)
			})
		}),
	)
}

// layoutList draws the card of the lists — the tabs at its top, the way
// the client's dialogs with tabs hold them, and what the chosen tab shows
// under them, in every phase: the tabs stay while their content loads.
func (p *walletPage) layoutList(gtx layout.Context, account model.WalletAccount, l localization.Catalog) layout.Dimensions {
	return card(gtx, func(gtx layout.Context) layout.Dimensions {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(44))
				radius := gtx.Dp(16)
				defer (clip.RRect{Rect: image.Rectangle{Max: size}, NW: radius, NE: radius}).Push(gtx.Ops).Pop()
				gtx.Constraints = layout.Exact(size)
				return p.tab.Layout(gtx, []string{l.T("wallet.rows_title"), l.T("wallet.rows_collectibles")}, p.active)
			}),
			layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return layout.Inset{Top: 8, Left: 6, Right: 6, Bottom: 6}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
					if p.active == walletTabCollectibles {
						return p.layoutCollectibles(gtx, account, l)
					}
					return p.layoutActivity(gtx, account, l)
				})
			}),
		)
	}, 0)
}

// layoutCard draws the balance card: the gradient Telegram Desktop paints
// (wallet_card_gradient.cpp), the balance on it, the account's name and
// address, and the actions at its corner.
func (p *walletPage) layoutCard(gtx layout.Context, account model.WalletAccount, l localization.Catalog, private bool, frameSource input.Source) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(walletCardHeight))
	ready := account.Address != "" && (account.Account == model.WalletReady || account.Account == model.WalletFailed)
	pose := p.hover.update(gtx, size, ready, frameSource)
	if ready {
		if gtx.Source.Enabled() {
			defer p.hover.listen(gtx, size)
		}
		defer pose.outline(gtx, size, gtx.Dp(walletCardRadius)).Pop()
		p.card.draw(gtx, size, pose)
		pose.drawShine(gtx, size)
	} else {
		fillRounded(gtx, sc.SurfaceContainerHigh, size, gtx.Dp(walletCardRadius))
		defer clip.Rect(image.Rectangle{Max: size}).Push(gtx.Ops).Pop()
	}
	white := walletCardWhite
	edge, inset := gtx.Dp(walletCardRight), gtx.Dp(walletCardInset)
	addressY := gtx.Dp(walletCardAddressY)
	addressWidth := max(0, size.X-2*inset)
	var address walletAddressBlock
	var addressSize image.Point
	if ready {
		if private {
			addressSize = walletAddressCoverSize(gtx)
		} else {
			address = recordWalletAddress(gtx, account.Address, white)
			addressSize = address.dims.Size
		}
	}
	canReceive := walletCanReceive(account, private)
	actionCount := 2
	if canReceive {
		actionCount++
	}
	buttonSide := min(gtx.Dp(walletCardButton), max(1, (size.X-2*edge)/(actionCount+1)))
	iconSide := min(gtx.Dp(walletCardIcon), buttonSide)
	actionsX := max(0, size.X-edge-actionCount*buttonSide)
	balanceY := gtx.Dp(36)
	var send walletCardSendPlacement
	if ready {
		send = p.placeCardSend(gtx, size, addressSize, buttonSide)
		actionsX = max(0, actionsX-send.rowInset)
		if send.bounds.Min.Y < addressY+addressSize.Y+gtx.Dp(4) && send.bounds.Max.Y > addressY-gtx.Dp(4) {
			addressWidth = min(addressWidth, max(0, send.bounds.Min.X-inset-gtx.Dp(12)))
		}
		if actionsX < gtx.Dp(200) {
			balanceY = edge + buttonSide + gtx.Dp(4)
		}
	}
	layer := func(at image.Point, depth float32, draw layout.Widget) {
		defer op.Affine(pose.layer(gtx, at, depth)).Push(gtx.Ops).Pop()
		draw(gtx)
	}
	switch account.Status {
	case model.WalletUninit:
		if ready {
			p.layoutCardStatus(gtx, l.T("wallet.status_uninit"), white, actionsX)
		}
	case model.WalletFrozen:
		if ready {
			p.layoutCardStatus(gtx, l.T("wallet.status_frozen"), white, actionsX)
		}
	}
	if ready {
		layer(image.Pt(inset, balanceY), 4, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			right := actionsX - gtx.Dp(8)
			if balanceY >= edge+buttonSide {
				right = size.X - inset
			}
			gtx.Constraints.Max.X = max(0, right-inset)
			return p.layoutCopyValue(gtx, &p.copyBalance, l.T("wallet.balance_copy_hint"), func(gtx layout.Context) layout.Dimensions {
				return layoutWalletBalance(gtx, walletNano(account.Balance), private)
			})
		})
	} else {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(36)), 4, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, white.SetOpacity(0.14), image.Pt(gtx.Dp(150), gtx.Dp(28)), gtx.Dp(14))
			return layout.Dimensions{}
		})
	}
	// The account's name and the address under it.
	name := ""
	if p.me != nil {
		name = p.me().Name()
	}
	if ready && name != "" {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(92)), 3, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, name, token.TypestyleLabelLarge, white, 1)
		})
	} else if !ready {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(92)), 3, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, white.SetOpacity(0.10), image.Pt(gtx.Dp(120), gtx.Dp(18)), gtx.Dp(4))
			return layout.Dimensions{}
		})
	}
	if ready {
		layer(image.Pt(inset, addressY), 2, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			gtx.Constraints.Max.X = addressWidth
			return p.layoutCopyValue(gtx, &p.copyAddress, l.T("wallet.receive_copy_hint"), func(gtx layout.Context) layout.Dimensions {
				if private {
					return layoutWalletAddressCover(gtx, white)
				}
				return address.Layout(gtx)
			})
		})
	} else {
		layer(image.Pt(gtx.Dp(20), gtx.Dp(118)), 2, func(gtx layout.Context) layout.Dimensions {
			fillRounded(gtx, white.SetOpacity(0.10), image.Pt(gtx.Dp(220), gtx.Dp(16)), gtx.Dp(4))
			return layout.Dimensions{}
		})
	}
	if ready {
		action := func(button *surface, icon wdk.IconWidget, hint string) {
			layer(image.Pt(actionsX, edge), 0, func(gtx layout.Context) layout.Dimensions {
				return p.layoutCardButton(gtx, button, icon, hint, buttonSide, iconSide)
			})
			actionsX += buttonSide
		}
		if canReceive {
			action(&p.receiveButton, iconQRCode, l.T("wallet.add_funds"))
		}
		action(&p.explorer.button, iconOpenInNew, l.T("wallet.open_explorer"))
		action(&p.copyIcon, iconWalletCopy, l.T("wallet.receive_copy_hint"))
		demo, _ := p.source.(model.WalletDemoSender)
		testnet, _ := p.source.(model.WalletTestnetSender)
		mainnet, _ := p.source.(model.WalletAddressSender)
		layer(send.bounds.Min, 0, func(gtx layout.Context) layout.Dimensions {
			return p.layoutCardSend(gtx, l, send.bounds.Dx(), send.iconSize,
				walletCanSendDemo(account, private, demo) || walletCanSendTestnet(account, private, testnet) ||
					walletCanSendMainnet(account, private, mainnet))
		})
	}
	return layout.Dimensions{Size: size}
}

func layoutWalletAddress(gtx layout.Context, address string, private bool, col token.MatColor) layout.Dimensions {
	if private {
		return layoutWalletAddressCover(gtx, col)
	}
	return recordWalletAddress(gtx, address, col).Layout(gtx)
}

const walletAddressScale = 1.5

func walletAddressCoverSize(gtx layout.Context) image.Point {
	style := wdk.GetMaterialTheme(gtx).Typescale[token.TypestyleLabelMedium]
	return image.Pt(gtx.Dp(walletAddressScale*220), gtx.Sp(2*walletAddressScale*style.LineHeight))
}

func layoutWalletAddressCover(gtx layout.Context, col token.MatColor) layout.Dimensions {
	cover := walletAddressCoverSize(gtx)
	cover.X = min(cover.X, gtx.Constraints.Max.X)
	if cover.X == 0 {
		return layout.Dimensions{}
	}
	paintSpoiler(gtx, cover, f32.Point{}, 0, col.SetOpacity(0.2).AsNRGBA(), dustOver{col: col.AsNRGBA()}, spoilerJoin{}, nil)
	return layout.Dimensions{Size: cover}
}

type walletAddressBlock struct {
	dims  layout.Dimensions
	call  op.CallOp
	label string
}

func recordWalletAddress(gtx layout.Context, address string, col token.MatColor) walletAddressBlock {
	theme := wdk.GetMaterialTheme(gtx)
	style := theme.Typescale[token.TypestyleLabelMedium]
	formatted := walletCardAddress(address)
	mono := theme.Typescale[token.TypestylePreformatted].Font
	const groupWithSeparator = walletAddressGroupSize + 1
	spans := make([]styledtext.SpanStyle, 0, (len(formatted)+groupWithSeparator-1)/groupWithSeparator)
	for i := 0; i < len(formatted); i += groupWithSeparator {
		span := styledtext.SpanStyle{
			Font:    font.Font{Typeface: mono, Weight: style.Weight},
			Size:    walletAddressScale * style.Size,
			Content: formatted[i:min(i+groupWithSeparator, len(formatted))],
			Color:   col.SetOpacity(0.6).AsNRGBA(),
		}
		if len(spans)%2 == 0 {
			span.Font.Weight = font.Bold
			span.Color = col.AsNRGBA()
		}
		spans = append(spans, span)
	}
	text := styledtext.Text(theme.TextShaper, spans...)
	text.MaxLines = 2
	// Fit the two complete lines as a block when the card is narrow.
	wide := gtx
	wide.Constraints.Max.X = 1 << 20
	wide.Constraints.Min.X = 0
	macro := op.Record(gtx.Ops)
	dims := text.Layout(wide, nil)
	return walletAddressBlock{dims: dims, call: macro.Stop(), label: formatted}
}

func (b walletAddressBlock) Layout(gtx layout.Context) layout.Dimensions {
	width := gtx.Constraints.Max.X
	if width == 0 {
		return layout.Dimensions{}
	}
	dims := b.dims
	defer clip.Rect{Max: gtx.Constraints.Max}.Push(gtx.Ops).Pop()
	semantic.LabelOp(b.label).Add(gtx.Ops)
	if dims.Size.X > width {
		scale := float32(width) / float32(dims.Size.X)
		defer op.Affine(f32.AffineId().Scale(f32.Point{}, f32.Pt(scale, scale))).Push(gtx.Ops).Pop()
		dims.Size = image.Pt(width, int(math.Ceil(float64(float32(dims.Size.Y)*scale))))
	}
	b.call.Add(gtx.Ops)
	return dims
}

func (p *walletPage) dismissOverlays() bool {
	send := p.send.dismiss()
	if p.mainnetSend.Shown() {
		p.mainnetSend.close()
		send = true
	}
	receive := p.receive.dismiss()
	recovery := p.recovery.dismiss()
	return p.explorer.dismiss() || recovery || receive || send
}

func (p *walletPage) layoutCardButton(gtx layout.Context, target *surface, icon wdk.IconWidget, hint string, side, iconSide int) layout.Dimensions {
	size := image.Pt(side, side)
	return target.Layout(gtx, size, surfaceStyle{
		radius: side / 2, content: walletCardWhite, button: hint, tips: &p.tips,
	}, func(gtx layout.Context) layout.Dimensions {
		return walletCardIconLayout(gtx, icon, walletCardWhite, side, iconSide)
	})
}

func walletCardIconLayout(gtx layout.Context, icon wdk.IconWidget, col token.MatColor, side, iconSide int) layout.Dimensions {
	inset := (side - iconSide) / 2
	return offset(gtx, image.Pt(inset, inset), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(iconSide, iconSide), func(gtx layout.Context) layout.Dimensions {
			return icon(gtx, col)
		})
	})
}

// layoutCopyValue makes the drawn value the card's copy target.
func (p *walletPage) layoutCopyValue(gtx layout.Context, target *surface, hint string, value layout.Widget) layout.Dimensions {
	macro := op.Record(gtx.Ops)
	dims := value(gtx)
	call := macro.Stop()
	return target.Layout(gtx, dims.Size, surfaceStyle{
		radius: gtx.Dp(4), content: walletCardWhite, button: hint, tips: &p.tips,
	}, func(gtx layout.Context) layout.Dimensions {
		call.Add(gtx.Ops)
		return dims
	})
}

func layoutWalletBalance(gtx layout.Context, nano uint64, private bool) layout.Dimensions {
	var major, minor string
	if private {
		const gram = 1_000_000_000
		major = "≈" + strconv.FormatUint(nano/gram+(nano%gram+gram/2)/gram, 10)
	} else {
		major, minor = walletGrams(nano)
	}
	white := walletCardWhite
	return layout.Flex{Alignment: layout.Baseline}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints = layout.Exact(image.Pt(gtx.Dp(20), gtx.Dp(20)))
			return iconWallet(gtx, white)
		}),
		layout.Rigid(layout.Spacer{Width: 6}.Layout),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, major, token.TypestyleTitleLarge, white, 1)
		}),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, minor, token.TypestyleTitleMedium, white, 1)
		}),
	)
}

// layoutCardStatus draws the wallet's state as a plate on the card, at its
// top left.
func (p *walletPage) layoutCardStatus(gtx layout.Context, text string, white token.MatColor, right int) {
	if right <= gtx.Dp(40) {
		return
	}
	offset(gtx, image.Pt(gtx.Dp(12), gtx.Dp(12)), func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = 0
		gtx.Constraints.Max.X = right - gtx.Dp(12+20+6)
		macro := op.Record(gtx.Ops)
		dims := label(gtx, text, token.TypestyleLabelMedium, white, 1)
		textCall := macro.Stop()
		plate := image.Pt(dims.Size.X+gtx.Dp(20), dims.Size.Y+gtx.Dp(8))
		fillRounded(gtx, token.NewMatColorFromHexRGBA(0x33000000), plate, plate.Y/2)
		offset(gtx, image.Pt(gtx.Dp(10), (plate.Y-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			textCall.Add(gtx.Ops)
			return dims
		})
		return layout.Dimensions{Size: plate}
	})
}

// layoutActivity draws the transactions, or their skeleton while they load,
// or the failure when the provider did not answer.
func (p *walletPage) layoutActivity(gtx layout.Context, account model.WalletAccount, l localization.Catalog) layout.Dimensions {
	p.activityAddress = account.Address
	list := p.source.WalletTransactions()
	var transfer model.WalletTransferState
	if source, ok := p.source.(model.WalletTestnetSender); ok {
		transfer = source.WalletTransfer()
	}
	confirmed := -1
	if transfer.TxHash != "" {
		for i, t := range list {
			if !t.Incoming && t.TxHash == transfer.TxHash {
				confirmed = i
				break
			}
		}
	}
	pendingRow := transfer.Phase != model.WalletTransferIdle && confirmed == -1
	if len(list) == 0 && !pendingRow && (account.Activity == model.WalletIdle || account.Activity == model.WalletLoading) {
		return walletSkeleton(gtx, 4)
	}
	now := gtx.Now
	children := make([]layout.FlexChild, 0, len(list)+2)
	count := len(list)
	if pendingRow {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutTestnetTransfer(gtx, l, transfer)
		}))
		count++
	}
	for i, t := range list {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			var status string
			if i == confirmed && !t.Failed {
				status = walletTransferLabel(l, transfer.Phase)
			}
			return p.layoutRow(gtx, t, now, l, status)
		}))
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.layoutListFooter(gtx, account.Activity, account.MoreActivity, count, l)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// layoutRow draws one transaction, as Telegram Desktop's history rows do
// (RowContentFromItem): the peer's avatar or the mark of the row's kind, the
// peer's name, its domain or its address, the comment under them, and the
// amount with its sign and the date beside them.
func (p *walletPage) layoutRow(gtx layout.Context, t model.WalletTransaction, now time.Time, l localization.Catalog, status string) layout.Dimensions {
	c := walletRowOf(l, t, now, p.peer)
	if status != "" {
		c.subtitle = status
	}
	r := p.row(t.ID)
	if t.TxHash == "" || p.activityAddress == "" {
		gtx = gtx.Disabled()
	} else {
		p.transactionLinks = append(p.transactionLinks, walletTransactionLink{hash: t.TxHash, row: &r.row})
	}
	return p.layoutWalletRow(gtx, l, &r.row, c, c.title)
}

func (p *walletPage) layoutWalletRow(gtx layout.Context, l localization.Catalog, target *surface, c walletRowContent, hint string) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(walletRowHeight))
	style := surfaceStyle{radius: gtx.Dp(12), content: sc.Surface.OnColor, button: hint}
	return target.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		avatarPx := gtx.Dp(walletAvatarSize)
		offset(gtx, image.Pt(gtx.Dp(12), (size.Y-avatarPx)/2), func(gtx layout.Context) layout.Dimensions {
			if c.progress {
				fillRounded(gtx, sc.SurfaceContainerHighest, image.Pt(avatarPx, avatarPx), avatarPx/2)
				inset := gtx.Dp(9)
				return offset(gtx, image.Pt(inset, inset), func(gtx layout.Context) layout.Dimensions {
					return p.transferLoading.sized(gtx, l, walletAvatarSize-18)
				})
			}
			return p.layoutPeerMark(gtx, c, avatarPx)
		})
		// The title and the lines under it, in the room the amount and the
		// date leave.
		x := gtx.Dp(12) + avatarPx + gtx.Dp(14)
		rightWidth := min(gtx.Dp(112), size.X/3)
		rightX := max(0, size.X-gtx.Dp(14)-rightWidth)
		text := gtx
		text.Constraints.Max.X = max(0, rightX-x-gtx.Dp(8))
		text.Constraints.Min.X = 0
		macro := op.Record(gtx.Ops)
		title := label(text, c.title, token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
		titleCall := macro.Stop()
		macro = op.Record(gtx.Ops)
		subtitle := layout.Dimensions{}
		if lines := walletRowLines(gtx, c); len(lines) > 0 {
			subtitle = layout.Flex{Axis: layout.Vertical}.Layout(text, lines...)
		}
		subCall := macro.Stop()
		top := (size.Y - title.Size.Y - subtitle.Size.Y) / 2
		offset(gtx, image.Pt(x, top), func(gtx layout.Context) layout.Dimensions {
			titleCall.Add(gtx.Ops)
			return title
		})
		offset(gtx, image.Pt(x, top+title.Size.Y), func(gtx layout.Context) layout.Dimensions {
			subCall.Add(gtx.Ops)
			return subtitle
		})
		amountY := gtx.Dp(22)
		if c.date != "" {
			offset(gtx, image.Pt(rightX, gtx.Dp(10)), func(gtx layout.Context) layout.Dimensions {
				gtx.Constraints.Min.X = 0
				gtx.Constraints.Max.X = rightWidth
				return label(gtx, c.date, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
			})
			amountY = size.Y - gtx.Dp(28)
		}
		offset(gtx, image.Pt(rightX, amountY), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = 0
			gtx.Constraints.Max.X = rightWidth
			return label(gtx, c.amount, token.TypestyleTitleSmall, colorAmount(sc, c.incoming, c.failed), 1)
		})
		return layout.Dimensions{Size: size}
	})
}

// walletRowLines is what the row shows under its title: the kind of the
// transfer and the comment, plain or the one that did not decrypt.
func walletRowLines(gtx layout.Context, c walletRowContent) []layout.FlexChild {
	sc := scheme(gtx)
	var lines []layout.FlexChild
	for _, line := range []string{c.subtitle, c.comment} {
		if line == "" {
			continue
		}
		lines = append(lines, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, line, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
		}))
	}
	return lines
}

// layoutPeerMark draws the round mark a row starts with: the peer's avatar,
// the arrow of a transfer, the key of a rotation, or the gift of a
// collectible move.
func (p *walletPage) layoutPeerMark(gtx layout.Context, c walletRowContent, size int) layout.Dimensions {
	sc := scheme(gtx)
	if c.chat != nil && p.avatar != nil {
		return p.avatar(gtx, c.chat.ID, c.chat.Kind, c.chat.Title, unit.Dp(size))
	}
	fillRounded(gtx, sc.SurfaceContainerHighest, image.Pt(size, size), size/2)
	icon := size / 2
	var col token.MatColor
	switch {
	case c.keyChange:
		col = sc.SurfaceVariant.OnColor
	case c.collectible:
		col = sc.Primary.Color
	case c.incoming:
		col = onlineColor
	default:
		col = sc.SurfaceVariant.OnColor
	}
	return offset(gtx, image.Pt((size-icon)/2, (size-icon)/2), func(gtx layout.Context) layout.Dimensions {
		return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions {
			switch {
			case c.keyChange:
				return iconWalletKey(gtx, col)
			case c.collectible:
				return iconWalletGift(gtx, col)
			default:
				return walletArrow(gtx, col, c.incoming)
			}
		})
	})
}

// layoutCollectibles draws the collectibles the wallet owns as rows — the
// composition both Telegram Desktop (wallet_collectibles.cpp's CollectibleRow)
// and Telegram for Android (CollectibleCell) use: a rounded thumbnail, the
// name, what it is, and the kind of it — or their skeleton while they load,
// or the failure when the provider did not answer.
func (p *walletPage) layoutCollectibles(gtx layout.Context, account model.WalletAccount, l localization.Catalog) layout.Dimensions {
	list := p.source.WalletCollectibles()
	if len(list) == 0 && (account.Collectibles == model.WalletIdle || account.Collectibles == model.WalletLoading) {
		return walletSkeleton(gtx, 3)
	}
	children := make([]layout.FlexChild, 0, len(list)+1)
	for _, c := range list {
		children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return p.layoutCollectible(gtx, c, l)
		}))
	}
	children = append(children, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return p.layoutListFooter(gtx, account.Collectibles, account.MoreCollectibles, len(list), l)
	}))
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

func (p *walletPage) listPhase(account model.WalletAccount) (model.WalletPhase, bool) {
	if p.active == walletTabCollectibles {
		return account.Collectibles, account.MoreCollectibles
	}
	return account.Activity, account.MoreActivity
}

func (p *walletPage) layoutListFooter(gtx layout.Context, phase model.WalletPhase, more bool, count int, l localization.Catalog) layout.Dimensions {
	switch {
	case phase == model.WalletFailed:
		return walletRetry(gtx, &p.listAction, l.T("wallet.list_error"), l.T("connection.retry"))
	case more:
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return textButton(gtx, &p.listAction, l.T("shared.more"))
		})
	case count == 0:
		return walletStatement(gtx, l.T("shared.empty"))
	default:
		return layout.Dimensions{}
	}
}

// layoutCollectible draws one collectible's row: the thumbnail at its
// start, the name and what it is beside it, and the chip of its kind at its
// end.
func (p *walletPage) layoutCollectible(gtx layout.Context, c model.WalletCollectible, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	r := p.tile(c.Address)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(walletRowHeight))
	name := c.Name
	if name == "" {
		name = c.Index
	}
	// The texts are measured in recordings, so that each is drawn once,
	// where it belongs.
	thumb := gtx.Dp(walletThumbSize)
	x := gtx.Dp(12) + thumb + gtx.Dp(14)
	chipGtx := gtx
	chipGtx.Constraints.Max.X = size.X * 3 / 5
	chipMacro := op.Record(gtx.Ops)
	chip := walletChip(chipGtx, walletCollectibleChip(l, c))
	chipCall := chipMacro.Stop()
	chipX := max(0, size.X-gtx.Dp(14)-chip.Size.X)
	text := gtx
	text.Constraints.Min.X = 0
	text.Constraints.Max.X = max(0, chipX-x-gtx.Dp(8))
	macro := op.Record(gtx.Ops)
	title := label(text, name, token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
	titleCall := macro.Stop()
	macro = op.Record(gtx.Ops)
	subtitle := label(text, walletCollectibleAbout(l, c), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
	subCall := macro.Stop()
	style := surfaceStyle{radius: gtx.Dp(12), background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: name}
	return r.row.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		offset(gtx, image.Pt(gtx.Dp(12), (size.Y-thumb)/2), func(gtx layout.Context) layout.Dimensions {
			return p.layoutThumb(gtx, c, thumb)
		})
		top := (size.Y - title.Size.Y - subtitle.Size.Y - gtx.Dp(2)) / 2
		offset(gtx, image.Pt(x, top), func(gtx layout.Context) layout.Dimensions {
			titleCall.Add(gtx.Ops)
			return title
		})
		offset(gtx, image.Pt(x, top+title.Size.Y+gtx.Dp(2)), func(gtx layout.Context) layout.Dimensions {
			subCall.Add(gtx.Ops)
			return subtitle
		})
		offset(gtx, image.Pt(chipX, (size.Y-chip.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
			chipCall.Add(gtx.Ops)
			return chip
		})
		return layout.Dimensions{Size: size}
	})
}

// layoutThumb draws the collectible's picture, or the mark of its kind
// until the provider's comes, side wide.
func (p *walletPage) layoutThumb(gtx layout.Context, c model.WalletCollectible, side int) layout.Dimensions {
	sc := scheme(gtx)
	if p.layoutThumbImage(gtx, c, side) {
		return layout.Dimensions{Size: image.Pt(side, side)}
	}
	fillRounded(gtx, sc.SurfaceContainerHigh, image.Pt(side, side), gtx.Dp(10))
	switch walletCollectibleKind(c) {
	case walletCollectibleUsername:
		return offset(gtx, image.Pt(0, (side-gtx.Dp(24))/2), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = side
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, "@", token.TypestyleTitleLarge, sc.Primary.Color, 1)
			})
		})
	case walletCollectibleNumber:
		return offset(gtx, image.Pt(0, (side-gtx.Dp(24))/2), func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min.X = side
			return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return label(gtx, "#", token.TypestyleTitleLarge, sc.Primary.Color, 1)
			})
		})
	default:
		icon := side * 5 / 8
		return offset(gtx, image.Pt((side-icon)/2, (side-icon)/2), func(gtx layout.Context) layout.Dimensions {
			return exact(gtx, image.Pt(icon, icon), func(gtx layout.Context) layout.Dimensions {
				return iconWalletGift(gtx, sc.Primary.Color)
			})
		})
	}
}

// layoutThumbImage draws the collectible's own picture, and reports whether
// there was one to draw.
func (p *walletPage) layoutThumbImage(gtx layout.Context, c model.WalletCollectible, side int) bool {
	if c.Image == nil || p.media == nil || p.images == nil {
		return false
	}
	msg := model.Message{Key: model.MessageKey{ChatID: walletTileChat, MessageID: walletTileMessage(c)}, Kind: model.MessagePhoto, Media: c.Image}
	st := p.media.StatusFit(msg, false, image.Pt(side, side), true)
	if st.Frame == nil {
		return false
	}
	defer clip.UniformRRect(image.Rectangle{Max: image.Pt(side, side)}, gtx.Dp(10)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(image.Pt(side, side))
	widget.Image{Src: p.images.Op(st.Frame), Fit: widget.Cover}.Layout(gtx)
	return true
}

// walletTileChat is the message key the collectibles' pictures are asked
// under: no chat of theirs, their own namespace.
const walletTileChat = 0x77A11e7

// walletTileMessage is the message id of a collectible's picture, stable for
// its address.
func walletTileMessage(c model.WalletCollectible) model.MessageID {
	return model.MessageID(fnv32(c.Address))
}

// fnv32 is s's FNV-1a hash.
func fnv32(s string) uint32 {
	h := uint32(2166136261)
	for i := 0; i < len(s); i++ {
		h = (h ^ uint32(s[i])) * 16777619
	}
	return h
}

// The kinds of collectibles the wallet owns.
const (
	walletCollectibleGift = iota
	walletCollectibleUsername
	walletCollectibleNumber
	walletCollectibleNft
)

// walletCollectibleKind tells what c is: what the store knows, and a
// guess when it does not - a username by its domain, a number by its
// index, and the rest are gifts.
func walletCollectibleKind(c model.WalletCollectible) int {
	switch c.Kind {
	case model.WalletCollectibleUsername:
		return walletCollectibleUsername
	case model.WalletCollectibleNumber:
		return walletCollectibleNumber
	case model.WalletCollectibleGift:
		return walletCollectibleGift
	case model.WalletCollectibleNft:
		return walletCollectibleNft
	}
	name := c.Name
	if strings.HasSuffix(name, ".t.me") || strings.HasSuffix(name, ".ton") {
		return walletCollectibleUsername
	}
	if c.Index != "" && c.Index == strings.TrimSpace(c.Index) {
		if _, err := strconv.Atoi(c.Index); err == nil {
			return walletCollectibleNumber
		}
	}
	return walletCollectibleGift
}

// walletCollectibleChip is the row's chip: what kind of a collectible it is
// (lng_wallet_chip_*).
func walletCollectibleChip(l localization.Catalog, c model.WalletCollectible) string {
	switch walletCollectibleKind(c) {
	case walletCollectibleUsername:
		return l.T("wallet.chip_username")
	case walletCollectibleNumber:
		return l.T("wallet.chip_number")
	case walletCollectibleNft:
		return l.T("wallet.chip_nft")
	}
	return l.T("wallet.chip_gift")
}

// walletCollectibleAbout is what the collectible is, as Telegram Desktop
// words them (lng_wallet_collectible_*_about).
func walletCollectibleAbout(l localization.Catalog, c model.WalletCollectible) string {
	if c.Description != "" {
		return c.Description
	}
	switch walletCollectibleKind(c) {
	case walletCollectibleUsername:
		if name := strings.TrimSpace(c.Name); name != "" {
			return replaceAll(l.T("wallet.collectible_username_about"), map[string]string{"{username}": name})
		}
	case walletCollectibleNumber:
		if name := strings.TrimSpace(c.Name); strings.HasPrefix(name, "+") {
			return replaceAll(l.T("wallet.collectible_number_about"), map[string]string{"{number}": name})
		}
	}
	return l.T("wallet.collectible_nft_about")
}

// walletChip draws a small plate with text, as the rows' chips are.
func walletChip(gtx layout.Context, text string) layout.Dimensions {
	sc := scheme(gtx)
	// The text is measured in a recording, at its own size: the caller's
	// minimum width does not stretch the plate.
	gtx.Constraints.Min.X = 0
	gtx.Constraints.Max.X = max(0, gtx.Constraints.Max.X-gtx.Dp(16))
	macro := op.Record(gtx.Ops)
	dims := label(gtx, text, token.TypestyleLabelMedium, sc.SurfaceVariant.OnColor, 1)
	textCall := macro.Stop()
	size := image.Pt(dims.Size.X+gtx.Dp(16), dims.Size.Y+gtx.Dp(4))
	fillRounded(gtx, sc.SurfaceContainerHigh, size, size.Y/2)
	offset(gtx, image.Pt(gtx.Dp(8), (size.Y-dims.Size.Y)/2), func(gtx layout.Context) layout.Dimensions {
		textCall.Add(gtx.Ops)
		return dims
	})
	return layout.Dimensions{Size: size}
}

// layoutKeys draws the recovery phrase entry and the backup status.
func (p *walletPage) layoutKeys(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	account := p.source.WalletAccount()
	section := func(gtx layout.Context, title string, body layout.Widget) layout.Dimensions {
		return card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, title, token.TypestyleTitleMedium, sc.Surface.OnColor, 1)
				}),
				vspace(8),
				layout.Rigid(body),
			)
		}, defaultCardPadding)
	}
	phrase := func(gtx layout.Context) layout.Dimensions {
		return section(gtx, l.T("wallet.phrase_intro_title"), func(gtx layout.Context) layout.Dimensions {
			if _, ok := p.source.(model.WalletRecovery); ok && account.RecoveryAvailable {
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &p.showRecovery, l.T("wallet.keys_show_phrase"))
					}),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						// What the phrase is for: the wallet travels
						// to another device by it.
						return label(gtx, l.T("wallet.keys_phrase_about"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
					}),
				)
			}
			return label(gtx, l.T("wallet.phrase_unavailable"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		})
	}
	// The backup's state, and that managing it comes later.
	backup := func(gtx layout.Context) layout.Dimensions {
		state := l.T("wallet.coming_later")
		switch {
		case account.BackupEnabled:
			state = l.T("wallet.backup_on") + "\n\n" + l.T("wallet.backup_about_on")
		case account.BackupAvailable:
			state = l.T("wallet.backup_off") + "\n\n" + l.T("wallet.backup_about_on")
		}
		about := l.T("wallet.backup_about_unavailable")
		if account.BackupEnabled || account.BackupAvailable {
			about = ""
		}
		return section(gtx, l.T("wallet.backup_section"), func(gtx layout.Context) layout.Dimensions {
			children := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, state, token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
			}
			if about != "" {
				children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, about, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}))
			}
			children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, l.T("wallet.coming_later"), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 2)
			}))
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	}
	dapps := func(gtx layout.Context) layout.Dimensions {
		store, ok := p.source.(model.WalletDappStore)
		if !ok {
			return layout.Dimensions{}
		}
		connected := store.WalletDapps()
		if len(connected) == 0 {
			return layout.Dimensions{}
		}
		var children []layout.FlexChild
		for _, dapp := range connected {
			dapp := dapp
			if p.dapps == nil {
				p.dapps = map[int64]*walletDappRow{}
			}
			row := p.dapps[dapp.SessionID]
			if row == nil {
				row = &walletDappRow{disconnect: &surface{}}
				p.dapps[dapp.SessionID] = row
			}
			if row.disconnect.click.Clicked(gtx) {
				p.disconnectDapp(gtx, l, store, dapp.SessionID)
			}
			children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return row.layout(gtx, l, dapp, p.dappsPassword, p.dappsStatus != "")
			}))
		}
		if p.dappsPassword != nil {
			children = append(children, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return p.dappsPassword.Layout(gtx, l.T("wallet.dapp_password"), false)
			}))
		}
		if p.dappsStatus != "" {
			children = append(children, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				return label(gtx, p.dappsStatus, token.TypestyleBodyMedium, sc.Error.Color, 2)
			}))
		}
		return section(gtx, l.T("wallet.dapps_title"), func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
		})
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(phrase),
		vspace(12),
		layout.Rigid(backup),
		vspace(12),
		layout.Rigid(dapps),
	)
}

// walletDappRow is one connected dApp on the keys screen: what it is, and
// the disconnect that ends it.
type walletDappRow struct {
	disconnect *surface
}

func (row *walletDappRow) layout(gtx layout.Context, l localization.Catalog, dapp model.WalletDapp, password *textField, busy bool) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{}.Layout(gtx,
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, dapp.Dapp, token.TypestyleBodyMedium, sc.Surface.OnColor, 1)
						}),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, dapp.Domain, token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 1)
						}),
					)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					if busy {
						gtx = gtx.Disabled()
					}
					return textButton(gtx, row.disconnect, l.T("wallet.dapps_disconnect"))
				}),
			)
		}),
	)
}

// disconnectDapp ends the connection with the dApp, asking for the
// account's password when the session key was not kept.
func (p *walletPage) disconnectDapp(gtx layout.Context, l localization.Catalog, store model.WalletDappStore, sessionID int64) {
	if p.dappsWork != nil {
		return
	}
	var password []byte
	if p.dappsPassword != nil {
		var entered bytes.Buffer
		entered.Grow(p.dappsPassword.editor.Len())
		_, _ = p.dappsPassword.editor.WriteTo(&entered)
		p.dappsPassword.Clear()
		password = entered.Bytes()
	}
	if p.dappsPassword != nil && len(password) == 0 {
		p.dappsStatus = l.T("wallet.dapp_need_password")
		return
	}
	p.dappsWork = make(chan error, 1)
	done := p.dappsWork
	wake := func() {
		if p.invalidate != nil {
			p.invalidate()
		}
	}
	go func() {
		defer crash.Recover("dApp disconnect", func(p *crash.Panic) { done <- p; wake() })
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		done <- store.WalletDisconnectDapp(ctx, sessionID, password)
		clear(password)
		wake()
	}()
}

// backupState is the keys entry's subtitle: the backup's state in short.
func (p *walletPage) backupState(l localization.Catalog) string {
	account := p.source.WalletAccount()
	switch {
	case account.BackupEnabled:
		return l.T("wallet.backup_on")
	case account.BackupAvailable:
		return l.T("wallet.backup_off")
	}
	return l.T("wallet.coming_later")
}

// row is the row of the transaction id, tile the row of the collectible
// address, made when first drawn.
func (p *walletPage) row(id string) *walletRow  { return p.rowOf(p.rows, id) }
func (p *walletPage) tile(id string) *walletRow { return p.rowOf(p.tiles, id) }

func (p *walletPage) rowOf(rows map[string]*walletRow, id string) *walletRow {
	r := rows[id]
	if r == nil {
		r = &walletRow{}
		rows[id] = r
	}
	return r
}

// walletRow is the state of one transaction's row.
type walletRow struct {
	row surface
}

// walletRowContent is what a transaction's row shows, worked out as Telegram
// Desktop works it out (RowContentFromItem).
type walletRowContent struct {
	title, subtitle, comment string
	chat                     *model.Chat
	incoming, failed         bool
	keyChange, collectible   bool
	progress                 bool
	amount, date             string
}

// walletRowOf fills c from t: the peer's name or its domain or its address,
// the kind of the row, and the amount with its sign.
func walletRowOf(l localization.Catalog, t model.WalletTransaction, now time.Time, peer func(int64) (model.Chat, bool)) walletRowContent {
	c := walletRowContent{incoming: t.Incoming, failed: t.Failed, keyChange: t.KeyChange, date: walletDate(l, t.Date, now)}
	var chat *model.Chat
	if t.Peer.UserID != 0 && peer != nil {
		if found, ok := peer(t.Peer.UserID); ok {
			chat = &found
		}
	}
	nano := walletNano(t.Amount)
	switch {
	case t.KeyChange:
		// A key rotation leaves the fee as the wallet's outflow.
		if nano == 0 {
			nano = walletNano(t.Fee)
		}
		c.title = l.T("wallet.row_key_change")
		c.amount = walletAmount(nano, false)
		return c
	case t.Collectible != nil:
		// The collectible's name stands in the amount's place, as Telegram
		// Desktop's item amounts do.
		c.collectible = true
		c.amount = t.Collectible.Name
		if c.amount == "" {
			c.amount = t.Collectible.Index
		}
		kind := l.T("wallet.row_collectible_out")
		if t.Incoming {
			kind = l.T("wallet.row_collectible_in")
		}
		switch {
		case chat != nil:
			c.title, c.subtitle, c.chat = chat.Title, kind, chat
		case t.Peer.Name != "":
			c.title, c.subtitle = t.Peer.Name, kind
		case t.Peer.Domain != "":
			c.title, c.subtitle = t.Peer.Domain, kind
		case t.Peer.Address != "":
			c.title, c.subtitle = walletShortAddress(t.Peer.Address), kind
		default:
			c.title = kind
		}
		return c
	}
	c.amount = walletAmount(nano, t.Incoming)
	kind := l.T("wallet.row_outgoing")
	if t.Incoming {
		kind = l.T("wallet.row_incoming")
	}
	switch {
	case chat != nil:
		c.title, c.subtitle, c.chat = chat.Title, kind, chat
		if t.Peer.Domain != "" {
			c.subtitle = t.Peer.Domain
		}
	case t.Peer.Name != "":
		c.title, c.subtitle = t.Peer.Name, kind
	case t.Peer.Onramp != "":
		c.title, c.subtitle = t.Peer.Onramp, kind
	case t.Peer.Domain != "":
		c.title, c.subtitle = t.Peer.Domain, kind
	case t.Peer.Address != "":
		c.title, c.subtitle = walletShortAddress(t.Peer.Address), kind
	default:
		c.title = kind
	}
	if c.failed {
		c.subtitle = l.T("wallet.row_failed")
	} else if t.Gasless && !t.Incoming {
		c.subtitle = l.T("wallet.gasless_fee")
	}
	switch {
	case t.CommentEncrypted:
		c.comment = l.T("wallet.comment_encrypted")
	case t.Comment != "":
		c.comment = t.Comment
	}
	return c
}

// walletAmount writes nano as a signed amount of grams: the sign, the whole
// grams, and the fraction, as Telegram Desktop's GramMajorPart and
// GramMinorPart write it.
func walletAmount(nano uint64, incoming bool) string {
	major, minor := walletGrams(nano)
	sign := "−"
	if incoming {
		sign = "+"
	}
	return sign + major + minor
}

// walletGrams splits nano into the whole grams and the fraction after the
// decimal point, its trailing zeros off, at least two digits.
func walletGrams(nano uint64) (major, minor string) {
	return model.WalletGramParts(nano)
}

func walletNano(value string) uint64 {
	nano, err := strconv.ParseUint(strings.TrimPrefix(value, "-"), 10, 64)
	if err != nil {
		return 0
	}
	return nano
}

// walletDate is the transaction's date, as the history writes dates.
func walletDate(l localization.Catalog, date, now time.Time) string {
	if date.IsZero() {
		return ""
	}
	text, _ := formattedDate(l, date, now, model.DateShortDate|model.DateShortTime)
	return text
}

const walletAddressGroupSize = 4

// walletCardAddress groups the ASCII address across two lines.
func walletCardAddress(address string) string {
	const groupSize = walletAddressGroupSize
	groups := (len(address) + groupSize - 1) / groupSize
	firstLine := (groups + 1) / 2 * groupSize
	var formatted strings.Builder
	formatted.Grow(len(address) + max(0, groups-1))
	for i := 0; i < len(address); i += groupSize {
		switch {
		case i == firstLine:
			formatted.WriteByte('\n')
		case i > 0:
			formatted.WriteByte(' ')
		}
		formatted.WriteString(address[i:min(i+groupSize, len(address))])
	}
	return formatted.String()
}

// walletShortAddress is the address's first and last characters with an
// ellipsis between (ShortAddressForm).
func walletShortAddress(address string) string {
	const chars = 4
	if len(address) <= 2*chars {
		return address
	}
	return address[:chars] + "…" + address[len(address)-chars:]
}

// walletStatement is a line of the section's own state: what failed.
func walletStatement(gtx layout.Context, text string) layout.Dimensions {
	sc := scheme(gtx)
	return layout.Inset{Top: 16, Bottom: 16}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 2)
		})
	})
}

// walletSkeleton draws n placeholder rows, in the tone the history's
// skeletons take.
func walletSkeleton(gtx layout.Context, n int) layout.Dimensions {
	sc := scheme(gtx)
	line := sc.Surface.OnColor.SetOpacity(0.1).AsNRGBA()
	block := sc.Surface.OnColor.SetOpacity(0.07).AsNRGBA()
	rowHeight := gtx.Dp(walletRowHeight)
	avatar := gtx.Dp(walletAvatarSize)
	for i := range n {
		top := i * rowHeight
		paint.FillShape(gtx.Ops, block, clip.UniformRRect(image.Rect(gtx.Dp(12), top, gtx.Dp(12)+avatar, top+avatar), avatar/2).Op(gtx.Ops))
		x := gtx.Dp(12) + avatar + gtx.Dp(14)
		paint.FillShape(gtx.Ops, line, clip.UniformRRect(image.Rect(x, top+rowHeight/2-gtx.Dp(18), x+gtx.Dp(140), top+rowHeight/2+gtx.Dp(8)), gtx.Dp(13)).Op(gtx.Ops))
		paint.FillShape(gtx.Ops, line, clip.UniformRRect(image.Rect(x, top+rowHeight/2+gtx.Dp(10), x+gtx.Dp(90), top+rowHeight/2+gtx.Dp(22)), gtx.Dp(6)).Op(gtx.Ops))
	}
	return layout.Dimensions{Size: image.Pt(gtx.Constraints.Max.X, n*rowHeight)}
}

// colorAmount is the amount's color: the green of an incoming transfer, the
// dimmed text of a failed one, and the text of an outgoing.
func colorAmount(sc *token.Scheme, incoming, failed bool) token.MatColor {
	switch {
	case failed:
		return sc.SurfaceVariant.OnColor
	case incoming:
		return onlineColor
	}
	return sc.Surface.OnColor
}

// walletArrow draws the arrow of a transfer: into the wallet or out of it.
func walletArrow(gtx layout.Context, col token.MatColor, incoming bool) layout.Dimensions {
	side := min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	u := float32(side) / 24
	pt := func(x, y float32) f32.Point { return f32.Pt(x*u, y*u) }
	var path clip.Path
	path.Begin(gtx.Ops)
	if incoming {
		path.MoveTo(pt(7, 5))
		path.LineTo(pt(17, 15))
		path.LineTo(pt(17, 10))
		path.MoveTo(pt(17, 15))
		path.LineTo(pt(12, 15))
	} else {
		path.MoveTo(pt(17, 5))
		path.LineTo(pt(7, 15))
		path.LineTo(pt(7, 10))
		path.MoveTo(pt(7, 15))
		path.LineTo(pt(12, 15))
	}
	path.Close()
	paint.FillShape(gtx.Ops, col.AsNRGBA(), clip.Stroke{Path: path.End(), Width: 2 * u}.Op())
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

// iconWalletKey draws the key of a signing-key rotation, on the 24x24 icon
// grid: a round bow and a shaft with its bit.
func iconWalletKey(gtx layout.Context, c token.MatColor) layout.Dimensions {
	side := min(gtx.Constraints.Max.X, gtx.Constraints.Max.Y)
	u := float32(side) / 24
	pt := func(x, y float32) f32.Point { return f32.Pt(x*u, y*u) }
	var bow clip.Path
	bow.Begin(gtx.Ops)
	bow.MoveTo(pt(9, 4.5))
	for _, a := range [][2]float32{{0, -4.5}, {4.5, 0}, {0, 4.5}, {-4.5, 0}, {0, -4.5}} {
		bow.LineTo(pt(9+a[0], 9+a[1]))
		bow.LineTo(pt(9+a[0]*0.4+a[1]*-0.4, 9+a[1]*0.4+a[0]*0.4))
	}
	bow.Close()
	paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Outline{Path: bow.End()}.Op())
	var shaft clip.Path
	shaft.Begin(gtx.Ops)
	shaft.MoveTo(pt(12, 12))
	shaft.LineTo(pt(19.5, 19.5))
	shaft.Close()
	paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Stroke{Path: shaft.End(), Width: 2.2 * u}.Op())
	var bit clip.Path
	bit.Begin(gtx.Ops)
	bit.MoveTo(pt(15.5, 19.5))
	bit.LineTo(pt(19.5, 15.5))
	bit.Close()
	paint.FillShape(gtx.Ops, c.AsNRGBA(), clip.Stroke{Path: bit.End(), Width: 2.2 * u}.Op())
	return layout.Dimensions{Size: gtx.Constraints.Max}
}

// walletCardBackground draws Telegram Desktop's balance card gradient
// (wallet_card_gradient.cpp): a conic sweep of blues around the card's
// center, lifted toward the center's blue by a radial softness. Keep the
// last size so an interactive resize does not accumulate textures.
type walletCardBackground struct {
	size  image.Point
	image paint.ImageOp
}

// draw stretches the cached gradient to cover the projected face.
func (c *walletCardBackground) draw(gtx layout.Context, size image.Point, pose walletCardPose) {
	if size != c.size || c.image == (paint.ImageOp{}) {
		c.size = size
		c.image = paint.NewImageOp(c.render(size))
	}
	defer op.Affine(pose.cover(size)).Push(gtx.Ops).Pop()
	gtx.Constraints = layout.Exact(size)
	widget.Image{Src: c.image, Fit: widget.Cover}.Layout(gtx)
}

// walletCardSweep is the conic sweep's stops, in order around the center.
var walletCardSweep = [24]color.RGBA{
	{0x07, 0x73, 0xfe, 0xff}, {0x04, 0x6b, 0xfe, 0xff}, {0x03, 0x68, 0xfe, 0xff}, {0x04, 0x6c, 0xff, 0xff},
	{0x08, 0x72, 0xff, 0xff}, {0x0b, 0x7a, 0xff, 0xff}, {0x10, 0x84, 0xff, 0xff}, {0x15, 0x94, 0xff, 0xff},
	{0x1e, 0xa3, 0xfe, 0xff}, {0x1d, 0xa4, 0xfe, 0xff}, {0x16, 0x9c, 0xfe, 0xff}, {0x0e, 0x94, 0xff, 0xff},
	{0x09, 0x8c, 0xff, 0xff}, {0x04, 0x83, 0xff, 0xff}, {0x02, 0x7e, 0xff, 0xff}, {0x05, 0x7e, 0xff, 0xff},
	{0x09, 0x80, 0xff, 0xff}, {0x0c, 0x82, 0xff, 0xff}, {0x10, 0x83, 0xfe, 0xff}, {0x17, 0x8e, 0xfe, 0xff},
	{0x1b, 0x9a, 0xfe, 0xff}, {0x1a, 0x96, 0xfe, 0xff}, {0x14, 0x88, 0xff, 0xff}, {0x0d, 0x7d, 0xff, 0xff},
}

// walletCardSoftness is how much of the center's blue a pixel carries, by
// the part of the softness's radius its distance is.
var walletCardSoftness = [12]struct{ at, alpha float64 }{
	{0, 1}, {0.09, 0.87}, {0.18, 0.69}, {0.27, 0.46}, {0.36, 0.33}, {0.45, 0.24},
	{0.55, 0.18}, {0.64, 0.15}, {0.73, 0.11}, {0.82, 0.05}, {0.91, 0.03}, {1, 0},
}

// walletCardCenter is the center's blue, QColor(14, 127, 255).
var walletCardCenter = color.RGBA{0x0e, 0x7f, 0xff, 0xff}

// render makes the card's picture: the sweep over every pixel, mixed with
// the center's blue by the softness of its distance from the center.
func (c *walletCardBackground) render(size image.Point) *image.NRGBA {
	img := image.NewNRGBA(image.Rectangle{Max: size})
	cx, cy := float64(size.X)/2, float64(size.Y)/2
	// The softness's radius: the share of the card's width that Telegram
	// Desktop's narrow panel gives it (st::walletCardSoftness of a card
	// st::walletCardMargin inset in st::walletPanelSize).
	soft := float64(size.X) * 55 / 312
	sweep := float64(len(walletCardSweep))
	for y := 0; y < size.Y; y++ {
		for x := 0; x < size.X; x++ {
			dx, dy := float64(x)-cx, float64(y)-cy
			angle := math.Mod(-math.Atan2(dy, dx)+math.Pi/2+2*math.Pi, 2*math.Pi)
			pos := angle / (2 * math.Pi) * sweep
			i := int(pos) % len(walletCardSweep)
			f := pos - math.Floor(pos)
			a, b := walletCardSweep[i], walletCardSweep[(i+1)%len(walletCardSweep)]
			// The channels are bytes: widened before they are subtracted,
			// or the difference wraps around.
			r := float64(a.R) + f*(float64(b.R)-float64(a.R))
			g := float64(a.G) + f*(float64(b.G)-float64(a.G))
			bl := float64(a.B) + f*(float64(b.B)-float64(a.B))
			alpha := walletSoftnessAt(math.Min(math.Hypot(dx, dy)/soft, 1))
			r += alpha * (float64(walletCardCenter.R) - r)
			g += alpha * (float64(walletCardCenter.G) - g)
			bl += alpha * (float64(walletCardCenter.B) - bl)
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(r), G: uint8(g), B: uint8(bl), A: 255})
		}
	}
	return img
}

// walletSoftnessAt interpolates the softness's stops at part of its radius.
func walletSoftnessAt(part float64) float64 {
	for i := len(walletCardSoftness) - 1; i >= 0; i-- {
		if part >= walletCardSoftness[i].at {
			next := walletCardSoftness[min(i+1, len(walletCardSoftness)-1)]
			span := next.at - walletCardSoftness[i].at
			if span <= 0 {
				return walletCardSoftness[i].alpha
			}
			t := (part - walletCardSoftness[i].at) / span
			return walletCardSoftness[i].alpha + t*(next.alpha-walletCardSoftness[i].alpha)
		}
	}
	return 1
}
