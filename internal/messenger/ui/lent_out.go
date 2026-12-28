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
	// following is set in a window that shows the account all the same, from
	// what the other client keeps: a bar over its chats, and the place of its
	// field, offer to take the account back then.
	following bool
	bar       surface
	composer  surface
}

func newLentOutView(services Services, current func() string) *lentOutView {
	return &lentOutView{
		lent: services.LentOut, takeBack: services.TakeBack, take: button.Filled(),
		accounts: services.Accounts, current: current,
		open: map[string]*button.Button{}, list: layout.List{Axis: layout.Vertical},
		following: services.Following,
	}
}

// Shown reports whether the account is lent.
func (v *lentOutView) Shown() bool {
	if v == nil || v.lent == nil || !v.lent() {
		if v != nil && !v.following {
			v.asked = time.Time{}
		}
		return false
	}
	return true
}

// ask asks for the account, once.
func (v *lentOutView) ask(now time.Time) {
	if v.asked.IsZero() && v.takeBack != nil {
		v.asked = now
		v.takeBack()
	}
}

// updateBar takes the clicks on the bar and on the place of the field.
func (v *lentOutView) updateBar(gtx layout.Context) {
	if v == nil || !v.following {
		return
	}
	if v.bar.Clicked(gtx) || v.composer.Clicked(gtx) {
		v.ask(gtx.Now)
	}
}

// action is the text of what takes the account back.
func (v *lentOutView) action(gtx layout.Context, l localization.Catalog) string {
	switch {
	case v.asked.IsZero():
		return l.T("lent.take_back")
	case gtx.Now.Before(v.asked.Add(lentPatience)):
		gtx.Execute(op.InvalidateCmd{At: v.asked.Add(lentPatience)})
		return l.T("lent.taking_back")
	}
	return l.T("lent.no_answer_short")
}

const lentBarHeight = 56

// layoutBar draws the bar over the chats of a window that follows.
func (v *lentOutView) layoutBar(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	size := image.Pt(gtx.Constraints.Max.X, gtx.Dp(lentBarHeight))
	fillRect(gtx, sc.SurfaceContainerLow, size)
	title, action := l.T("lent.title"), v.action(gtx, l)
	style := surfaceStyle{background: sc.Surface.OnColor.SetOpacity(0), content: sc.Surface.OnColor, button: title + ". " + action}
	v.bar.Layout(gtx, size, style, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints = layout.Exact(size)
		return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			gtx.Constraints.Min = image.Point{}
			return layout.Flex{Axis: layout.Vertical, Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, title, token.TypestyleTitleSmall, sc.Surface.OnColor, 1)
				}),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return centeredLabel(gtx, action, token.TypestyleBodySmall, sc.Primary.Color, 1)
				}),
			)
		})
	})
	fillRect(gtx, sc.OutlineVariant, image.Pt(size.X, gtx.Dp(1)))
	return layout.Dimensions{Size: size}
}

// layoutComposer draws the place of the field of a window that follows.
func (v *lentOutView) layoutComposer(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	return layout.Center.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		if !v.asked.IsZero() {
			gtx = gtx.Disabled()
		}
		return textButton(gtx, &v.composer, v.action(gtx, l))
	})
}

func (v *lentOutView) Update(gtx layout.Context) {
	if v.take.Clicked(gtx) {
		v.ask(gtx.Now)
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
