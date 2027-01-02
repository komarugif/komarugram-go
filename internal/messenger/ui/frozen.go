// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"
	"log"
	"strings"

	"gio-mw/token"
	"gio-mw/wdk"
	"gio-mw/widget/button"

	"gioui.org/layout"
	"golang.org/x/exp/shiny/materialdesign/icons"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

var (
	iconFrozenTerms    = wdk.RequireIconWidget(icons.ContentBlock)
	iconFrozenReadOnly = wdk.RequireIconWidget(icons.ActionLock)
	iconFrozenAppeal   = wdk.RequireIconWidget(icons.ActionHourglassEmpty)
)

// frozenView shows that Telegram froze the window's account, as Telegram
// Desktop does: a bar over the chat list and one in place of the composer,
// either of which opens a dialog that tells what freezing means and until
// when it can be appealed. Editing the profile opens the dialog too.
//
// An account paused until its SIM card is confirmed (model.SimBind) can do as
// little, and is shown the same way, in words of its own; its dialog opens by
// itself, as nothing else tells why no messages come. One that is only limited
// has the bar over the list.
type frozenView struct {
	source model.FreezeSource
	sim    model.SimBindSource
	me     func() model.Profile
	check  *button.Button
	// told is set once the dialog opened for the pause there is.
	told          bool
	modal         modal
	appeal, close *button.Button
	bar, composer surface
}

func newFrozenView(store model.Store) *frozenView {
	source, _ := store.(model.FreezeSource)
	sim, _ := store.(model.SimBindSource)
	return &frozenView{source: source, sim: sim, me: store.Me, appeal: button.Filled(), check: button.Filled(), close: button.Text()}
}

// simBind is what the account's SIM card withholds from it.
func (f *frozenView) simBind() (state model.SimBind, checking bool) {
	if f == nil || f.sim == nil {
		return model.SimFree, false
	}
	return f.sim.SimBind()
}

// forSim is whether it is the SIM card the bars and the dialog tell of: a
// frozen account that is also limited is told of its freeze.
func (f *frozenView) forSim() bool {
	state, _ := f.simBind()
	return state == model.SimPaused || state == model.SimLimited && !f.Freeze().Frozen()
}

// Told reports whether the bar over the chat list is shown.
func (f *frozenView) Told() bool { return f.Freeze().Frozen() || f.forSim() }

// Freeze returns the account's freeze, the zero one when it is not frozen.
func (f *frozenView) Freeze() model.Freeze {
	if f == nil || f.source == nil {
		return model.Freeze{}
	}
	return f.source.Freeze()
}

// Frozen reports whether the account can change nothing at Telegram: it is
// frozen, or paused.
func (f *frozenView) Frozen() bool {
	state, _ := f.simBind()
	return state == model.SimPaused || f.Freeze().Frozen()
}

// Show opens the dialog.
func (f *frozenView) Show() {
	if !f.modal.Shown() {
		f.modal.Open()
	}
}

// Update opens the dialog from the bars and handles its buttons.
func (f *frozenView) Update(gtx layout.Context) {
	if f.bar.Clicked(gtx) || f.composer.Clicked(gtx) {
		f.Show()
	}
	if state, _ := f.simBind(); state != model.SimPaused {
		f.told = false
	} else if !f.told {
		f.told = true
		f.Show()
	}
	if !f.modal.Shown() {
		return
	}
	if !f.Told() {
		// The card was confirmed.
		f.modal.Close()
		return
	}
	if f.check.Clicked(gtx) && f.sim != nil {
		f.sim.CheckSimBind()
	}
	if f.close.Clicked(gtx) {
		f.modal.Close()
	}
	if f.appeal.Clicked(gtx) {
		if url := f.Freeze().AppealURL; url != "" {
			go func() {
				defer crash.Recover("open appeal", nil)
				if err := openBrowser(url); err != nil {
					log.Printf("open appeal: %v", err)
				}
			}()
		}
	}
}

// layoutBar draws the bar over the chat list.
func (f *frozenView) layoutBar(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(56))
	fillRect(gtx, sc.SurfaceContainerLow, size)
	title := l.T("frozen.bar_title")
	if f.forSim() {
		title = f.simBar(l)
	}
	style := surfaceStyle{background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
	f.bar.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return layoutNotice(gtx, title, l.T("frozen.details"), size)
	})
	fillRect(gtx, sc.OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
	return layout.Dimensions{Size: size}
}

// layoutComposer draws the bar in place of the composer, of size.
func (f *frozenView) layoutComposer(gtx layout.Context, l localization.Catalog, size image.Point, radius int) layout.Dimensions {
	sc := scheme(gtx)
	title := l.T("frozen.restrict_title")
	if f.forSim() {
		title = f.simBar(l)
	}
	style := surfaceStyle{radius: radius, background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title}
	return f.composer.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		return layoutNotice(gtx, title, l.T("frozen.details"), size)
	})
}

// Layout draws the dialog when it is open.
func (f *frozenView) Layout(gtx layout.Context, l localization.Catalog) {
	if !f.modal.Shown() {
		return
	}
	if f.forSim() {
		f.layoutSim(gtx, l)
		return
	}
	sc := scheme(gtx)
	info := f.Freeze()
	until := "—"
	if !info.Until.IsZero() {
		until = info.Until.Local().Format("02.01.2006")
	}
	row := func(icon wdk.IconWidget, title, text string) layout.FlexChild {
		return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return layout.Inset{Top: 8, Bottom: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{}.Layout(gtx,
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return icon(gtx, sc.Primary.Color)
					}),
					layout.Rigid(layout.Spacer{Width: 16}.Layout),
					layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, title, token.TypestyleTitleSmall, sc.Surface.OnColor, 2)
							}),
							vspace(2),
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return label(gtx, text, token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
							}),
						)
					}),
				)
			})
		})
	}
	f.modal.confirms(f.appeal.Clickable(), f.close.Clickable())
	f.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return f.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, l.T("frozen.title"), token.TypestyleTitleLarge, sc.Surface.OnColor, 2)
				}),
				vspace(16),
				row(iconFrozenTerms, l.T("frozen.subtitle1"), l.T("frozen.text1")),
				row(iconFrozenReadOnly, l.T("frozen.subtitle2"), l.T("frozen.text2")),
				row(iconFrozenAppeal, l.T("frozen.subtitle3"), l.Format("frozen.text3", map[string]string{"link": "@SpamBot", "date": until})),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return f.close.Layout(gtx, l.T("frozen.close"))
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if info.AppealURL == "" {
								return layout.Dimensions{}
							}
							return f.appeal.Layout(gtx, l.T("frozen.appeal"))
						}),
					)
				}),
			)
		}, defaultCardPadding)
	})
}

// simBar is the title of the bars of an account whose SIM card is to be
// confirmed.
func (f *frozenView) simBar(l localization.Catalog) string {
	if state, _ := f.simBind(); state == model.SimLimited {
		return l.T("sim.bar_limited")
	}
	return l.T("sim.bar_paused")
}

// layoutSim draws the dialog of an account whose SIM card is to be confirmed,
// as Telegram Desktop's SimLockWidget words it: that takes a phone with the
// card. What is saved stays to be read under it.
func (f *frozenView) layoutSim(gtx layout.Context, l localization.Catalog) {
	sc := scheme(gtx)
	state, checking := f.simBind()
	about := "sim.paused"
	if state == model.SimLimited {
		about = "sim.limited"
	}
	number := l.T("sim.number_unknown")
	if phone := f.me().Phone; phone != "" {
		// On one line, as its groups belong together.
		number = l.Format("sim.number", map[string]string{"phone": strings.ReplaceAll(contactPhone(phone), " ", "\u00a0")})
	}
	f.modal.confirms(f.check.Clickable(), f.close.Clickable())
	f.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(440))
		return f.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			text := func(s string, col token.MatColor) layout.FlexChild {
				return layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, s, token.TypestyleBodyMedium, col, 0)
				})
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("sim.title"), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				vspace(12),
				text(l.T(about), sc.Surface.OnColor),
				vspace(8),
				text(l.Format("sim.how", map[string]string{"number": number}), sc.Surface.OnColor),
				vspace(8),
				text(l.T(about+"_after"), sc.SurfaceVariant.OnColor),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return layout.Flex{Spacing: layout.SpaceStart, Alignment: layout.Middle}.Layout(gtx,
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return f.close.Layout(gtx, l.T("frozen.close"))
						}),
						layout.Rigid(layout.Spacer{Width: 8}.Layout),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							if checking {
								return f.check.Layout(gtx.Disabled(), l.T("sim.checking"))
							}
							return f.check.Layout(gtx, l.T("sim.check"))
						}),
					)
				}),
			)
		}, defaultCardPadding)
	})
}

// simErrorText is what a request refused for the account's SIM card tells,
// empty for any other error.
func simErrorText(err error, l localization.Catalog) string {
	switch {
	case errors.Is(err, model.ErrSimPaused):
		return l.T("sim.refused_paused")
	case errors.Is(err, model.ErrSimLimited):
		return l.T("sim.refused_limited")
	}
	return ""
}
