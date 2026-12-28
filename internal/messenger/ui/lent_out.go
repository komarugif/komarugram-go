// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"image"
	"time"

	"gio-mw/token"
	"gio-mw/widget/button"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// lentPatience is how long the other client may take to give the account back
// before the window says that it does not answer.
const lentPatience = 10 * time.Second

// lentOutView covers the window while another client has its account
// (Services.LentOut): there is nothing of the account to show then, and
// nothing in the window may change it. It offers to take the account back, and
// the way to the other accounts, whose menu it covers.
type lentOutView struct {
	height   heightTransition
	lent     func() bool
	takeBack func()
	take     *button.Button
	// asked is when the account was asked for, zero before.
	asked    time.Time
	accounts model.Accounts
	current  func() string
	others   []model.AccountInfo
	open     map[string]*button.Button
	list     layout.List
}

func newLentOutView(services Services, current func() string) *lentOutView {
	return &lentOutView{
		lent: services.LentOut, takeBack: services.TakeBack, take: button.Filled(),
		accounts: services.Accounts, current: current,
		open: map[string]*button.Button{}, list: layout.List{Axis: layout.Vertical},
	}
}

// Shown reports whether the account is lent.
func (v *lentOutView) Shown() bool {
	if v == nil || v.lent == nil || !v.lent() {
		if v != nil {
			v.asked = time.Time{}
		}
		return false
	}
	return true
}

func (v *lentOutView) Update(gtx layout.Context) {
	if v.asked.IsZero() && v.take.Clicked(gtx) && v.takeBack != nil {
		v.asked = gtx.Now
		v.takeBack()
	}
	v.others = v.others[:0]
	if v.accounts == nil {
		return
	}
	current := v.current()
	for _, a := range v.accounts.All() {
		if a.ID == current {
			continue
		}
		v.others = append(v.others, a)
		if v.open[a.ID] == nil {
			v.open[a.ID] = button.Text()
		}
		if v.open[a.ID].Clicked(gtx) {
			v.accounts.Open(a.ID)
		}
	}
}

func (v *lentOutView) Layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := gtx.Constraints.Max
	fillRect(gtx, sc.SurfaceContainerLow, size)
	body, action := "lent.body", "lent.take_back"
	if !v.asked.IsZero() {
		action = "lent.taking_back"
		if late := v.asked.Add(lentPatience); gtx.Now.Before(late) {
			gtx.Execute(op.InvalidateCmd{At: late})
		} else {
			body = "lent.no_answer"
		}
		v.take.Disable()
	} else {
		v.take.Enable()
	}
	layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min = image.Point{}
		return layout.UniformInset(16).Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(unit.Dp(420)))
			return v.height.Card(gtx, func(gtx layout.Context) layout.Dimensions {
				rows := []layout.FlexChild{
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T("lent.title"), token.TypestyleHeadlineSmall, sc.Surface.OnColor, 0)
					}),
					vspace(12),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return label(gtx, l.T(body), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
					}),
					vspace(20),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions { return v.take.Layout(gtx, l.T(action)) }),
				}
				if len(v.others) > 0 {
					rows = append(rows, vspace(20),
						layout.Rigid(func(gtx layout.Context) layout.Dimensions {
							return label(gtx, l.T("lent.others"), token.TypestyleTitleSmall, sc.SurfaceVariant.OnColor, 1)
						}), vspace(4),
						layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
							gtx.Constraints.Min = image.Point{}
							return v.list.Layout(gtx, len(v.others), func(gtx layout.Context, i int) layout.Dimensions {
								return v.open[v.others[i].ID].Layout(gtx, v.others[i].Name)
							})
						}))
				}
				return layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
			}, defaultCardPadding)
		})
	})
	return layout.Dimensions{Size: size}
}
