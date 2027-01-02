// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"fmt"
	"strconv"
	"strings"

	"gio-mw/widget/slider"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
	"komarugram/internal/messenger/settingrules"
)

// The switch alone makes messages free. Keep the amount while it is off,
// including a price between two of the slider's usual stops.
type groupMessagePrice struct {
	enabled bool
	amount  *textField
	scale   *slider.Slider
	maximum int
}

func newGroupMessagePrice(b model.ChannelManage) *groupMessagePrice {
	if !b.CanEdit(model.ChannelGroupPrice) {
		return nil
	}
	p := &groupMessagePrice{enabled: b.StarsPerMessage > 0, maximum: b.Limits.PriceMax, amount: newNumberField("0123456789", key.HintNumeric)}
	p.amount.editor.MaxLen = 10
	n := b.StarsPerMessage
	if !p.enabled {
		n = min(10, p.maximum)
	}
	fillField(&p.amount.editor, strconv.Itoa(n))
	p.setScale(n)
	return p
}

func (p *groupMessagePrice) setScale(n int) {
	// StandardSlider needs at least three stops. The field works on its
	// own for smaller limits and for prices outside the current range.
	if p.maximum < 3 || n < 1 || n > p.maximum {
		return
	}
	values := channelPrices(p.maximum, n)
	p.scale = slider.StandardSlider(values[1:], n, func(value int) {
		fillField(&p.amount.editor, strconv.Itoa(value))
	})
}

func (p *groupMessagePrice) value() int {
	if !p.enabled {
		return 0
	}
	n, err := strconv.Atoi(p.amount.Text())
	if err != nil {
		return 0
	}
	return n
}

func (p *groupMessagePrice) valid() bool {
	if p == nil || !p.enabled {
		return true
	}
	n := p.value()
	return n >= 1 && n <= p.maximum
}

func (p *groupMessagePrice) update(gtx layout.Context) {
	p.amount.Submitted(gtx)
	if n := p.value(); p.scale == nil || p.scale.GetValue() != n {
		p.setScale(n)
	}
}

// Telegram specifies the group share in permille and the withdrawal
// rate in thousandths of a US cent per Star.
func groupPriceHint(l localization.Catalog, limits model.ChannelLimits, n int) string {
	percent := strconv.FormatFloat(float64(limits.Commission)/10, 'f', -1, 64)
	point := l.T("number.decimal")
	cents := int64(float64(n) * float64(limits.Commission) * float64(limits.WithdrawRate) / 1e6)
	return l.Format("manage_group.messagePriceHint", map[string]string{
		"percent": strings.Replace(percent, ".", point, 1) + "%",
		"amount":  "≈$" + decimalAmount(cents, 2, point),
	})
}

func (e *permissionEditor) priceCard(l localization.Catalog) layout.Widget {
	p := e.price
	if p == nil {
		return nil
	}
	rows := []layout.Widget{
		e.toggle("chargeStars", l.T("manage_group.chargeStars"), p.enabled, func(on bool) { p.enabled = on }),
		manageHint(l.T("manage_group.chargeStarsHint")),
	}
	if !p.enabled {
		return e.card(6, rows...)
	}
	title := l.T("manage_group.messagePrice")
	maximum := settingrules.GroupDigits(p.maximum)
	rows = append(rows, func(gtx layout.Context) layout.Dimensions {
		return layout.Inset{Left: 16, Right: 16, Top: 6, Bottom: 4}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions { return premiumStarIcon(gtx, giftStarColor, 22) }),
				layout.Rigid(layout.Spacer{Width: 10}.Layout),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					return p.amount.Layout(gtx, fmt.Sprintf("%s (1–%s)", title, maximum), !p.valid())
				}),
			)
		})
	})
	if p.scale != nil {
		p.scale.Label = title
		rows = append(rows, func(gtx layout.Context) layout.Dimensions {
			before := p.value()
			d := layout.Inset{Left: 16, Right: 16}.Layout(gtx, p.scale.Layout)
			if before != p.value() {
				gtx.Execute(op.InvalidateCmd{})
			}
			return d
		})
	}
	if p.valid() {
		rows = append(rows, manageHint(groupPriceHint(l, e.rules.Limits, p.value())))
	} else {
		rows = append(rows, manageHint(l.Format("privacy.rules.price_invalid", map[string]string{"max": maximum})))
	}
	return e.card(6, rows...)
}
