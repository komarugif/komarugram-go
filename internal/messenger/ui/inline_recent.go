// SPDX-License-Identifier: Unlicense OR MIT

package ui

import (
	"context"
	"image"
	"strings"
	"time"

	"gio-mw/token"
	"gio-mw/wdk/keynav"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"

	"komarugram/internal/crash"
	"komarugram/internal/messenger/localization"
	"komarugram/internal/messenger/model"
)

// Suggestions belong to a prefix, before a username and a space become
// a query. Choosing one only fills the field. No message is sent.
type inlineSuggestions struct {
	text      string
	dismissed bool
	rows      []*inlineSuggestion
	selected  int
	list      layout.List
	removing  <-chan error
}

type inlineSuggestion struct {
	bot            model.InlineBot
	choose, remove surface
}

func (c *messageComposer) suggesting() bool {
	b := &c.suggestions
	return !b.dismissed && len(b.rows) > 0 && !c.inline.active() && !c.pickerOpen && !c.attachOpen && c.form == 0 && !c.fieldMenu.open
}

func (c *messageComposer) updateSuggestions(d *messageDraft, p *chatPage, allowed bool) {
	b := &c.suggestions
	select {
	case err := <-b.removing:
		b.removing = nil
		if err != nil {
			p.toast.Show(mediaErrorText(err))
		}
	default:
	}
	source, ok := c.source.(model.RecentInlineSource)
	text := d.text
	if !ok || !allowed || d.editing != nil || c.inline.active() || len(d.entities) > 0 || !strings.HasPrefix(text, "@") || len(text) > 33 || strings.ContainsAny(text, " \t\r\n") || !c.permissions(c.chat).Allows(model.SendInline) {
		text = ""
	}
	if b.text != text {
		*b = inlineSuggestions{text: text, selected: -1, list: layout.List{Axis: layout.Vertical}, removing: b.removing}
	}
	if text == "" || b.dismissed {
		return
	}
	prefix := strings.ToLower(text[1:])
	old := b.rows
	b.rows = nil
	for _, bot := range source.RecentInlineBots() {
		if !strings.HasPrefix(strings.ToLower(bot.Username), prefix) {
			continue
		}
		var row *inlineSuggestion
		for _, prev := range old {
			if prev.bot.ID == bot.ID {
				row = prev
				break
			}
		}
		if row == nil {
			row = new(inlineSuggestion)
		}
		row.bot = bot
		b.rows = append(b.rows, row)
	}
	if b.selected >= len(b.rows) || b.selected >= 0 && b.rows[b.selected] != old[b.selected] {
		b.selected = -1
	}
}

func (c *messageComposer) chooseSuggestion(gtx layout.Context, d *messageDraft, row *inlineSuggestion) {
	d.editor.SetText("@" + row.bot.Username + " ")
	d.editor.SetCaret(d.editor.Len(), d.editor.Len())
	d.entities = nil
	c.textChanged(d)
	c.suggestions.dismissed = true
	gtx.Execute(key.FocusCmd{Tag: &d.editor})
	gtx.Execute(op.InvalidateCmd{})
}

func (c *messageComposer) suggestionKeys(gtx layout.Context, d *messageDraft) {
	if !c.suggesting() || !gtx.Focused(&d.editor) {
		return
	}
	b := &c.suggestions
	filters := []event.Filter{key.Filter{Focus: &d.editor, Name: key.NameEscape}, key.Filter{Focus: &d.editor, Name: key.NameUpArrow}, key.Filter{Focus: &d.editor, Name: key.NameDownArrow}}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			return
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press {
			continue
		}
		gtx.Execute(op.InvalidateCmd{})
		switch e.Name {
		case key.NameEscape:
			b.dismissed = true
			return
		case key.NameUpArrow:
			if b.selected < 0 {
				b.selected = len(b.rows) - 1
			} else {
				b.selected = max(0, b.selected-1)
			}
		case key.NameDownArrow:
			b.selected = min(len(b.rows)-1, b.selected+1)
		}
		if pos := b.list.Position; b.selected < pos.First || b.selected >= pos.First+pos.Count || b.selected == pos.First+pos.Count-1 && pos.OffsetLast < 0 {
			b.list.ScrollTo(b.selected)
		}
	}
}

func (c *messageComposer) removeSuggestion(id int64) {
	b := &c.suggestions
	if b.removing != nil {
		return
	}
	source := c.source.(model.RecentInlineSource)
	done := make(chan error, 1)
	b.removing = done
	go func() {
		var err error
		defer func() { done <- err; c.invalidate() }()
		defer crash.Recover("remove recent inline bot", func(e *crash.Panic) { err = e })
		ctx, cancel := context.WithTimeout(c.ctx, 30*time.Second)
		defer cancel()
		err = source.RemoveRecentInlineBot(ctx, id)
	}()
}

func (c *messageComposer) layoutSuggestions(gtx layout.Context, p *chatPage, pad, above int, l localization.Catalog) {
	b := &c.suggestions
	gap, rowH := gtx.Dp(4), gtx.Dp(56)
	bottom := above - 2*gap
	width := min(gtx.Dp(420), gtx.Constraints.Max.X-2*pad)
	height := min(bottom-2*gap, min(len(b.rows), 5)*rowH+2*gap)
	if height <= 2*gap || width < gtx.Dp(100) {
		return
	}
	rect := image.Rect(pad, bottom-height, pad+width, bottom)
	inRect(gtx, rect, func(gtx layout.Context) layout.Dimensions {
		size := gtx.Constraints.Max
		radius := gtx.Dp(12)
		sc := scheme(gtx)
		defer clip.UniformRRect(image.Rectangle{Max: size}, radius).Push(gtx.Ops).Pop()
		overlayFill(gtx, p.menuBackdrop(), size, rect.Min, sc.SurfaceContainerHigh, radius)
		inRect(gtx, image.Rectangle{Max: size}.Inset(gap), func(gtx layout.Context) layout.Dimensions {
			return keynav.PlainList(gtx, &b.list, len(b.rows), func(gtx layout.Context, i int) layout.Dimensions {
				row := b.rows[i]
				bot := row.bot
				name := "@" + bot.Username
				if row.choose.Clicked(gtx) {
					c.chooseSuggestion(gtx, c.draft(c.chat), row)
				}
				if row.remove.Clicked(gtx) {
					c.removeSuggestion(bot.ID)
				}
				bg := sc.Surface.OnColor.SetOpacity(0)
				if b.selected == i {
					bg = sc.SecondaryContainer.Color
				}
				style := surfaceStyle{radius: gtx.Dp(8), background: bg, content: sc.Surface.OnColor, button: name}
				w := gtx.Constraints.Max.X
				x := w - gtx.Dp(48)
				row.choose.Layout(gtx, image.Pt(x, rowH), style, func(gtx layout.Context) layout.Dimensions {
					gtx.Constraints = layout.Exact(image.Pt(x, rowH))
					return layout.Inset{Left: 8, Right: 8}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
						return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
							layout.Rigid(func(gtx layout.Context) layout.Dimensions {
								return p.peerAvatar(gtx, bot.ID, bot.Name, 36)
							}), layout.Rigid(layout.Spacer{Width: 12}.Layout),
							layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
								gtx.Constraints.Min = image.Point{}
								return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return label(gtx, bot.Name, token.TypestyleBodyMediumEmphasized, style.content, 1)
									}),
									layout.Rigid(func(gtx layout.Context) layout.Dimensions {
										return label(gtx, name, token.TypestyleBodySmall, sc.Primary.Color, 1)
									}))
							}))
					})
				})
				offset(gtx, image.Pt(x, gap), func(gtx layout.Context) layout.Dimensions {
					if b.removing != nil {
						gtx = gtx.Disabled()
					}
					return navigationButtonColor(gtx, &row.remove, iconClear, l.T("composer.recent_remove")+" "+name, sc.SurfaceVariant.OnColor)
				})
				return layout.Dimensions{Size: image.Pt(w, rowH)}
			})
		})
		return layout.Dimensions{Size: size}
	})
}
