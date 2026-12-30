// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"strconv"
	"time"

	"gio-mw/token"
	"gio-mw/widget/slider"
	"gio-mw/widget/toggle"

	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// boostRulesPause is how long a choice rests before it is asked of Telegram: a
// slider dragged goes through all on its way.
const boostRulesPause = 700 * time.Millisecond

// boostRules is the card that frees who boosts a group of its restrictions,
// which Telegram Desktop has among the group's permissions. A choice is saved
// by itself.
type boostRules struct {
	store      model.BoostStore
	chat       int64
	invalidate func()

	*boostControls
	height heightTransition
	saved  int
	saving chan error
	asked  int
}

func newBoostRules(store model.BoostStore, chat int64, rules model.BoostRules, invalidate func()) *boostRules {
	return &boostRules{store: store, chat: chat, invalidate: invalidate, saved: rules.ToLift, boostControls: newBoostControls(rules.ToLift)}
}

// boostControls tracks the choice. The boosts page debounces it, while
// group permissions commit it with the other settings on Save.
type boostControls struct {
	on      *toggle.Toggle[string]
	boosts  *slider.Slider
	want    int
	changed time.Time
}

func newBoostControls(want int) *boostControls {
	r := &boostControls{want: want}
	r.on = toggle.NewToggle([]string{"on"}, nil, func(values []string) {
		if len(values) == 0 {
			r.want = 0
		} else if r.want == 0 {
			r.want = r.boosts.GetValue()
		}
		r.changed = time.Time{}
	})
	options := make([]int, model.MaxBoostsToLift)
	for i := range options {
		options[i] = i + 1
	}
	r.boosts = slider.StandardSlider(options, max(1, want), func(n int) { r.want, r.changed = n, time.Time{} })
	r.show()
	return r
}

// show puts the controls at the choice.
func (r *boostControls) show() {
	if r.want == 0 {
		r.on.SetValues(nil)
		return
	}
	r.on.SetValues([]string{"on"})
	r.boosts.SetValue(r.want)
}

// save asks for the choice, in a time of its own: it does not end with the
// page.
func (r *boostRules) save() {
	saving := make(chan error, 1)
	r.saving, r.asked = saving, r.want
	store, chat, want, invalidate := r.store, r.chat, r.want, r.invalidate
	go func() {
		defer invalidate()
		defer crash.Recover("boosts to lift restrictions", func(e *crash.Panic) { saving <- e })
		ctx, cancel := context.WithTimeout(context.Background(), boostTimeout)
		defer cancel()
		saving <- store.SetBoostsToLift(ctx, chat, want)
	}()
}

// flush saves a choice that was still resting, as the page goes.
func (r *boostRules) flush() {
	if r != nil && r.saving == nil && r.want != r.saved {
		r.save()
	}
}

func (r *boostRules) update(gtx layout.Context, failed func(error)) {
	if r == nil {
		return
	}
	select {
	case err := <-r.saving:
		r.saving = nil
		if err == nil {
			r.saved = r.asked
			break
		}
		failed(err)
		if r.want == r.asked {
			r.want = r.saved
			r.show()
		}
	default:
	}
	r.on.Update(gtx)
	if r.want == r.saved || r.saving != nil {
		return
	}
	if r.changed.IsZero() {
		r.changed = gtx.Now
	}
	if at := r.changed.Add(boostRulesPause); gtx.Now.Before(at) {
		gtx.Execute(op.InvalidateCmd{At: at})
		return
	}
	r.save()
}

func (r *boostControls) layout(gtx layout.Context, l localization.Catalog) layout.Dimensions {
	sc := scheme(gtx)
	inset := layout.Inset{Left: 8, Right: 8}
	hint := "boost.free_about"
	if r.want > 0 {
		hint = "boost.free_about_on"
	}
	rows := []layout.FlexChild{layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return r.on.Layout(gtx, map[string]string{"on": l.T("boost.free")})
	})}
	if r.want > 0 {
		rows = append(rows, layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
				return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
					layout.Flexed(1, r.boosts.Layout),
					layout.Rigid(layout.Spacer{Width: 12}.Layout),
					layout.Rigid(func(gtx layout.Context) layout.Dimensions {
						return boostPill(gtx, iconBoost, strconv.Itoa(r.want), sc.PrimaryContainer)
					}))
			})
		}))
	}
	rows = append(rows, vspace(4), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
		return inset.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return label(gtx, l.T(hint), token.TypestyleBodySmall, sc.SurfaceVariant.OnColor, 0)
		})
	}), vspace(6))
	before := r.want
	d := layout.Flex{Axis: layout.Vertical}.Layout(gtx, rows...)
	if r.want != before {
		gtx.Execute(op.InvalidateCmd{})
	}
	return d
}
