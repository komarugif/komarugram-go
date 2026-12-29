// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"errors"
	"image"

	"gio-mw/token"
	"gio-mw/widget/checkbox"
	"gio-mw/widget/scroll"

	"gioui.org/layout"

	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// callAsk asks one thing about a call, over its room or over the main window:
// to leave it, end it, or remove somebody from it.
type callAsk struct {
	modal       modal
	title, text string
	// action is the text of the button that does it, in the error color where it
	// takes something away.
	action string
	danger bool
	// box offers more, "" for nothing.
	box     string
	boxes   *checkbox.Checkboxes[string]
	do      func(box bool)
	no, yes surface
}

func (d *callAsk) open(ask callAsk) {
	*d = ask
	d.boxes = checkbox.NewCheckboxes([]string{"box"}, nil, nil)
	d.modal.Open()
}

func (d *callAsk) layout(gtx layout.Context, l localization.Catalog) {
	if !d.modal.Shown() {
		return
	}
	d.modal.Update(gtx, false)
	d.boxes.Update(gtx)
	if !d.modal.closing {
		switch {
		case d.no.Clicked(gtx):
			d.modal.Close()
		case d.yes.Clicked(gtx):
			d.modal.Close()
			d.do(checked(d.boxes))
		}
	}
	d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		gtx.Constraints.Max.X = min(gtx.Constraints.Max.X, gtx.Dp(400))
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			parts := []layout.FlexChild{
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, d.title, token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				vspace(12),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, d.text, token.TypestyleBodyMedium, sc.Surface.OnColor, 0)
				}),
			}
			if d.box != "" {
				parts = append(parts, vspace(8), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return d.boxes.Layout(gtx, map[string]string{"box": d.box})
				}))
			}
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx, append(parts, vspace(16), layout.Rigid(func(gtx layout.Context) layout.Dimensions {
				color := sc.Primary.Color
				if d.danger {
					color = sc.Error.Color
				}
				return callButtons(gtx, l, &d.no, &d.yes, d.action, color)
			}))...)
		}, defaultCardPadding)
	})
}

// callButtons are those of a dialog of a call: to do nothing, and to do it.
func callButtons(gtx layout.Context, l localization.Catalog, no, yes *surface, action string, color token.MatColor) layout.Dimensions {
	gtx.Constraints.Min.X = gtx.Constraints.Max.X
	return layout.Flex{Spacing: layout.SpaceStart}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButton(gtx, no, l.T("history.cancel")) }),
		layout.Rigid(func(gtx layout.Context) layout.Dimensions { return textButtonColor(gtx, yes, action, color) }),
	)
}

// callLeaveAsk asks whether to leave the call of p; end is told whether to end
// it for all, which an admin is offered.
func callLeaveAsk(c *model.GroupCall, l localization.Catalog, leave func(end bool)) callAsk {
	ask := callAsk{
		title: l.T(callKey("group_call.leave_title", c.Channel)), text: l.T(callKey("group_call.leave_sure", c.Channel)),
		action: l.T("group_call.leave"), danger: true, do: leave,
	}
	if c.CanManage {
		ask.box = l.T(callKey("group_call.also_end", c.Channel))
	}
	return ask
}

// callAs asks whom the account enters a call as, which the others there see:
// asked each time there is a choice, and before the first entering at all.
type callAs struct {
	modal   modal
	channel bool
	rows    []callAsRow
	picked  int
	list    scroll.List
	do      func(as model.Chat)
	no, yes surface
}

type callAsRow struct {
	chat model.Chat
	row  chatPickerRow
}

func (d *callAs) open(channel bool, chats []model.Chat, do func(model.Chat)) {
	*d = callAs{channel: channel, do: do, list: scroll.List{List: layout.List{Axis: layout.Vertical}}, rows: make([]callAsRow, len(chats))}
	for i, c := range chats {
		d.rows[i].chat = c
	}
	d.modal.Open()
}

func (d *callAs) layout(gtx layout.Context, l localization.Catalog, draw avatarLayout) {
	if !d.modal.Shown() {
		return
	}
	d.modal.Update(gtx, false)
	if !d.modal.closing {
		for i := range d.rows {
			if d.rows[i].row.Clicked(gtx) {
				d.picked = i
			}
		}
		switch {
		case d.no.Clicked(gtx):
			d.modal.Close()
		case d.yes.Clicked(gtx):
			d.modal.Close()
			d.do(d.rows[d.picked].chat)
		}
	}
	d.modal.Layout(gtx, false, func(gtx layout.Context) layout.Dimensions {
		sc := scheme(gtx)
		size := image.Pt(min(gtx.Constraints.Max.X, gtx.Dp(400)), min(gtx.Constraints.Max.Y, gtx.Dp(520)))
		gtx.Constraints = layout.Constraints{Min: image.Pt(size.X, 0), Max: size}
		return d.modal.Card(gtx, func(gtx layout.Context) layout.Dimensions {
			return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T(callKey("group_call.join_as", d.channel)), token.TypestyleTitleMedium, sc.Surface.OnColor, 2)
				}),
				vspace(8),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return label(gtx, l.T("group_call.join_as_seen"), token.TypestyleBodyMedium, sc.SurfaceVariant.OnColor, 0)
				}),
				vspace(12),
				layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints.Min.Y = 0
					return d.list.Layout(gtx, len(d.rows), func(gtx layout.Context, i int) layout.Dimensions {
						r := &d.rows[i]
						detail := chatStatus(r.chat, l)
						if r.chat.Kind == model.KindUser {
							detail = l.T("group_call.join_as_personal")
						}
						return r.row.layout(gtx, r.chat, l.ChatTitle(r.chat), detail, nil, draw, i == d.picked, false)
					})
				}),
				vspace(16),
				layout.Rigid(func(gtx layout.Context) layout.Dimensions {
					return callButtons(gtx, l, &d.no, &d.yes, l.T("group_call.join"), sc.Primary.Color)
				}),
			)
		}, defaultCardPadding)
	})
}

// callOver tells whether err says the call is no more.
func callOver(err error) bool { return errors.Is(err, model.ErrNoCall) }
