// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"math"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/scroll"

	"gioui.org/layout"
	"gioui.org/op"

	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

var iconWalletStaking = wdk.RequireIconWidget(icons.ActionTrendingUp)

// walletStaking is what the Money section shows of the Grams in staking: a
// row with the stake and what it brings, a row with what is on its way back,
// and the dialog either opens. The client does not stake or unstake, so
// there is no row for a wallet with no stake, which Telegram Desktop offers
// to make one.
type walletStaking struct {
	stake, pending settingsItem
	dialog         modal
	body           scroll.List
	close          surface
}

func (w *walletStaking) dismiss() bool {
	shown := w.dialog.Shown()
	w.dialog.Hide()
	return shown
}

// update handles the rows and the dialog, and tells whether the dialog is
// shown: the page under it takes no clicks then.
func (w *walletStaking) update(gtx layout.Context, staking *model.WalletStaking) bool {
	if w.dialog.Shown() {
		w.dialog.Update(gtx, false)
		if staking == nil || w.close.Clicked(gtx) {
			w.dialog.Close()
		}
		return true
	}
	stake, pending := w.stake.click.Clicked(gtx), w.pending.click.Clicked(gtx)
	if staking != nil && (stake || pending) {
		w.body.Axis = layout.Vertical
		w.body.Position = layout.Position{}
		w.dialog.Open()
		return true
	}
	return false
}

// rows are the section's rows, with the space over each.
func (w *walletStaking) rows(l localization.Catalog, staking *model.WalletStaking, private bool) []layout.FlexChild {
	var rows []layout.FlexChild
	if staking == nil {
		return rows
	}
	if staking.Staked > 0 {
		rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			rate := map[string]string{"rate": walletStakingRate(staking.Rate)}
			about := l.Format("wallet.staking_rate_value", rate)
			if yearly := staking.Yearly(); yearly > 0 && !private {
				rate["amount"] = walletStakingGrams(yearly, false)
				about = l.Format("wallet.staking_yearly", rate)
			}
			title := l.Format("wallet.staking_staked", map[string]string{"amount": walletStakingGrams(staking.Staked, private)})
			return w.stake.Layout(gtx, iconWalletStaking, title, about)
		}))
	}
	if staking.Pending > 0 {
		rows = append(rows, vspace(12), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			title := l.Format("wallet.staking_returning", map[string]string{"amount": walletStakingGrams(staking.Pending, private)})
			return w.pending.Layout(gtx, iconHistory, title, walletStakingUnlocks(gtx, l, staking.RoundCloses))
		}))
	}
	return rows
}

func (w *walletStaking) layout(gtx layout.Context, l localization.Catalog, staking *model.WalletStaking, private bool) {
	if !w.dialog.Shown() {
		return
	}
	if staking == nil {
		// The stake went while the dialog told of it.
		w.dialog.Hide()
		return
	}
	w.dialog.confirms(&w.close.click)
	w.dialog.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(420))
		return w.dialog.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			sc := scheme(gtx)
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("wallet.staking_title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
				vspace(12),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return w.body.Layout(gtx, 1, func(gtx layout.Context, _ int) layout.Dimensions {
						return w.layoutDetails(gtx, l, *staking, private)
					})
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.X = gtx.Constraints.Max.X
					return layout.E.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return textButton(gtx, &w.close, l.T("frozen.close"))
					})
				}),
			)
		}, defaultCardPadding)
	})
}

func (w *walletStaking) layoutDetails(gtx layout.Context, l localization.Catalog, staking model.WalletStaking, private bool) layout.Dimensions {
	sc := scheme(gtx)
	var rows []infoRow
	row := func(key, value string) {
		rows = append(rows, infoRow{label: l.T(key), value: value})
	}
	// Exact to the nanogram here, which the row in the section rounds.
	amount := func(nano uint64) string {
		if private {
			return walletStakingGrams(nano, true)
		}
		return chatWalletGrams(nano)
	}
	if staking.Staked > 0 {
		row("wallet.staking_staked_label", amount(staking.Staked))
		row("wallet.staking_rate", l.Format("wallet.staking_rate_value", map[string]string{"rate": walletStakingRate(staking.Rate)}))
		if yearly := staking.Yearly(); yearly > 0 && !private {
			row("wallet.staking_year", "≈ "+walletStakingGrams(yearly, false))
		}
	}
	if staking.Earned > 0 && !private {
		row("wallet.staking_earned", amount(staking.Earned))
	}
	if staking.Pending > 0 {
		row("wallet.staking_pending", amount(staking.Pending)+"\n"+walletStakingUnlocks(gtx, l, staking.RoundCloses))
	}
	about := l.T("wallet.staking_about")
	if staking.Halted {
		about = l.T("wallet.staking_halted") + "\n\n" + about
	}
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return infoTable(gtx, rows, false) }),
		vspace(12),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return label(gtx, about, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
		}),
	)
}

// walletStakingGrams is an amount as the profile's balance pill has it: the
// stake grows all the time, and nine digits of it say nothing in a line.
// Visual privacy rounds it to whole Grams, as the balance.
func walletStakingGrams(nano uint64, private bool) string {
	if private {
		return walletRoundGrams(nano) + " GRAM"
	}
	whole, fraction := walletPillGrams(nano)
	return whole + fraction + " GRAM"
}

// walletStakingRate is the percents of a yearly rate, to a tenth, as
// Telegram Desktop rounds them.
func walletStakingRate(rate float64) string {
	return strconv.FormatFloat(math.Round(rate*1000)/10, 'f', -1, 64)
}

// walletStakingUnlocks tells when the withdrawn Grams come, and has the
// window drawn again when what it says changes.
func walletStakingUnlocks(gtx layout.Context, l localization.Catalog, closes time.Time) string {
	left := closes.Sub(gtx.Now)
	if left <= 0 {
		// The payout is made once the round has ended, or Telegram has not
		// told of it yet.
		return l.T("wallet.staking_unlocks_soon")
	}
	unit := time.Hour
	switch {
	case left < time.Minute:
		unit = time.Second
	case left < time.Hour:
		unit = time.Minute
	}
	step := left % unit
	if step == 0 {
		step = unit
	}
	gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(step)})
	return l.Format("wallet.staking_unlocks", map[string]string{"time": waitText(left, l)})
}
